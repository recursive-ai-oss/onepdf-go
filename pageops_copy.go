package onepdf

import (
	"context"
)

// The graph copier behind ImportPages, Merge, Split and DuplicatePage. It copies the objects a page
// reaches from one document into another, each source object once however many pages use it. The work
// is a queue of object numbers, never a recursion on graph depth, and a value nested inside one object
// is copied under a depth counter, so a cyclic or very deep file ends in an error.

// pageopsKind says how a queued object is filled.
type pageopsKind uint8

const (
	pageopsPlain pageopsKind = iota
	pageopsAnnot
	pageopsField
)

// pageopsOCG is an optional content group that was copied.
type pageopsOCG struct {
	num int
	ref Ref
}

type pageopsItem struct {
	num     int // source object number
	ref     Ref // the object's number in the target
	kind    pageopsKind
	local   map[int]Ref // objects copied per page instance (annotations), nil for shared objects
	page    *Page       // the source page an annotation is on
	pageRef Ref         // the copy of that page
	direct  *Dict       // an annotation stored directly in /Annots
}

// pageopsCopier copies objects from src to dst.
type pageopsCopier struct {
	ctx      context.Context
	src, dst *Document
	mark     int  // with src == dst: source objects numbered at or above it are the copies being made
	share    bool // keep every reference to an existing object (DuplicatePage); only local objects are copied
	maxDepth int

	m          map[int]Ref // source object number to target reference
	local      map[int]Ref // the page instance being filled
	queue      []pageopsItem
	deferred   []pageopsItem // field nodes: filled after every page, when their widgets are known
	srcDrop    map[int]bool  // page tree objects of the source: references to them read as null
	pageMap    map[int]Ref   // imported source pages to their first copy
	fieldKept  map[int]bool  // field nodes that have an imported widget below them
	widgetInst map[int][]Ref // source widget annotation to its copies, in page order
	annotInst  map[int]Ref   // source annotation to its first copy
	annotPage  map[int]Ref   // copied annotation (target number) to the page copy it is on

	fields    bool
	structure bool

	drRename   map[string]string // source font resource name to the name it gets in the target's /DR
	usedNames  map[string]bool   // top-level field names taken in the target
	srcForm    *Dict
	needApp    bool // some widget could not be given an appearance: the target needs /NeedAppearances
	bakeApp    bool // the source has /NeedAppearances: text and choice widgets get a stored appearance
	rootFields []Ref
	renamed    []string

	dests       *pageopsDests
	instances   []pageopsInstance
	annotStruct map[Ref]int
	srcDests    *destTable
	ocgs        []pageopsOCG
	copied      int
}

func newPageopsCopier(ctx context.Context, src, dst *Document) *pageopsCopier {
	if ctx == nil {
		ctx = context.Background()
	}
	c := &pageopsCopier{ctx: ctx, src: src, dst: dst,
		m: map[int]Ref{}, srcDrop: map[int]bool{}, pageMap: map[int]Ref{}, fieldKept: map[int]bool{},
		widgetInst: map[int][]Ref{}, annotInst: map[int]Ref{}, annotPage: map[int]Ref{},
		usedNames: map[string]bool{}}
	c.maxDepth = int(bound(int64(dst.limits.MaxNesting)))
	if c.maxDepth <= 0 || c.maxDepth > 256 {
		c.maxDepth = 256
	}
	if src == dst {
		dst.mu.Lock()
		c.mark = dst.ed.next
		dst.mu.Unlock()
	}
	return c
}

// alloc reserves the next object number of the target.
func (c *pageopsCopier) alloc() (Ref, error) {
	if err := c.ctx.Err(); err != nil {
		return Ref{}, err
	}
	return c.dst.AddObject(NewDict())
}

// mapRef is what a reference of the source becomes in the target. A reference to a page that is not
// imported, or to the page tree, becomes null (ISO 32000-2 7.3.9).
func (c *pageopsCopier) mapRef(r Ref) (Object, error) {
	n := r.Number
	if c.share {
		if l, ok := c.local[n]; ok {
			return l, nil
		}
		return r, nil
	}
	if c.src == c.dst && n >= c.mark {
		return nil, nil
	}
	if c.src == c.dst {
		// Within one document a group is one object: copies would toggle separately (ISO 32000-2 8.11.4).
		if d, ok := c.src.Object(n); ok == nil {
			if x, isDict := d.(*Dict); isDict && c.isOCG(x) {
				c.noteOCG(n, r)
				return r, nil
			}
		}
	}
	if nr, ok := c.pageMap[n]; ok {
		return nr, nil
	}
	if c.srcDrop[n] {
		return nil, nil
	}
	if nr, ok := c.local[n]; ok {
		return nr, nil
	}
	if nr, ok := c.m[n]; ok {
		return nr, nil
	}
	nr, err := c.alloc()
	if err != nil {
		return nil, err
	}
	c.m[n] = nr
	kind := pageopsPlain
	if c.fieldKept[n] {
		kind = pageopsField
		c.deferred = append(c.deferred, pageopsItem{num: n, ref: nr, kind: kind})
		return nr, nil
	}
	c.queue = append(c.queue, pageopsItem{num: n, ref: nr, kind: kind})
	return nr, nil
}

// value copies one value of the source. References are mapped; containers are copied; the depth is bounded.
func (c *pageopsCopier) value(v Object, depth int) (Object, error) {
	switch x := v.(type) {
	case Ref:
		return c.mapRef(x)
	case *Dict:
		return c.dict(x, depth, nil)
	case *Array:
		if depth > c.maxDepth {
			return nil, limitErr("MaxNesting", int64(c.maxDepth))
		}
		out := &Array{items: make([]Object, len(x.items))}
		for i, e := range x.items {
			y, err := c.value(e, depth+1)
			if err != nil {
				return nil, err
			}
			out.items[i] = y
		}
		return out, nil
	}
	return v, nil
}

// dict copies a dictionary, leaving out the keys skip names.
func (c *pageopsCopier) dict(x *Dict, depth int, skip map[string]bool) (*Dict, error) {
	if depth > c.maxDepth {
		return nil, limitErr("MaxNesting", int64(c.maxDepth))
	}
	out := &Dict{keys: make([]string, 0, len(x.keys)), vals: make([]Object, 0, len(x.vals))}
	for i, k := range x.keys {
		if skip[k] {
			continue
		}
		val := x.vals[i]
		if val == nil {
			continue
		}
		if k == "DA" && c.drRename != nil {
			if s, ok := val.(String); ok {
				val = String(pageopsRenameFonts(string(s), c.drRename))
			}
		}
		y, err := c.value(val, depth+1)
		if err != nil {
			return nil, err
		}
		if y == nil {
			if _, isRef := val.(Ref); isRef {
				continue // a reference that leads nowhere is an absent entry
			}
		}
		out.keys = append(out.keys, k)
		out.vals = append(out.vals, y)
	}
	if len(out.keys) >= dictIndexMin {
		out.buildIndex()
	}
	return out, nil
}

// stream copies a stream with its stored bytes as they are.
func (c *pageopsCopier) stream(s *Stream) (*Stream, error) {
	d, err := c.dict(s.dict, 0, map[string]bool{"Length": true})
	if err != nil {
		return nil, err
	}
	raw, err := s.Raw()
	if err != nil {
		return nil, err
	}
	return &Stream{dict: d, data: append([]byte(nil), raw...)}, nil
}

// fill copies the object of a queue item into its reserved number.
func (c *pageopsCopier) fill(it pageopsItem) error {
	c.local = it.local
	defer func() { c.local = nil }()
	var obj Object
	var err error
	if it.direct != nil {
		obj = it.direct
	} else if obj, err = c.src.Object(it.num); err != nil {
		return err
	}
	var out Object
	switch x := obj.(type) {
	case nil:
		out = nil
	case *Dict:
		switch it.kind {
		case pageopsAnnot:
			out, err = c.annotation(x, it)
		case pageopsField:
			out, err = c.field(x, it)
		default:
			var d *Dict
			d, err = c.dict(x, 0, nil)
			if err == nil && c.isOCG(x) {
				c.noteOCG(it.num, it.ref)
			}
			out = d
		}
	case *Array:
		out, err = c.value(x, 0)
	case *Stream:
		out, err = c.stream(x)
	default:
		out = obj
	}
	if err != nil {
		return err
	}
	c.copied++
	if out == nil {
		// A missing source object: leave the reserved number as an empty dictionary rather than a hole.
		return nil
	}
	return c.dst.SetObject(it.ref.Number, out)
}

// noteOCG records a group the copied content uses, once.
func (c *pageopsCopier) noteOCG(num int, ref Ref) {
	for _, g := range c.ocgs {
		if g.num == num {
			return
		}
	}
	c.ocgs = append(c.ocgs, pageopsOCG{num, ref})
}

func (c *pageopsCopier) isOCG(x *Dict) bool {
	t, _ := x.Name("Type")
	return t == "OCG"
}

// drain fills the queue, then the deferred field nodes, until nothing is left.
func (c *pageopsCopier) drain() error {
	for len(c.queue) > 0 || len(c.deferred) > 0 {
		for len(c.queue) > 0 {
			it := c.queue[len(c.queue)-1]
			c.queue = c.queue[:len(c.queue)-1]
			if err := c.ctx.Err(); err != nil {
				return err
			}
			if err := c.fill(it); err != nil {
				return err
			}
		}
		if len(c.deferred) > 0 {
			it := c.deferred[0]
			c.deferred = c.deferred[1:]
			if err := c.fill(it); err != nil {
				return err
			}
		}
	}
	return nil
}

// pageopsRenameFonts replaces the font names of a default appearance string (ISO 32000-2 12.7.4.3):
// the name token before a Tf operator.
func pageopsRenameFonts(da string, rename map[string]string) string {
	if len(rename) == 0 {
		return da
	}
	b := []byte(da)
	var out []byte
	i := 0
	for i < len(b) {
		if b[i] == '/' {
			j := i + 1
			for j < len(b) && !pageopsDelim(b[j]) {
				j++
			}
			if to, ok := rename[string(b[i+1:j])]; ok && pageopsFollowedByTf(b[j:]) {
				out = append(out, '/')
				out = append(out, to...)
			} else {
				out = append(out, b[i:j]...)
			}
			i = j
			continue
		}
		out = append(out, b[i])
		i++
	}
	return string(out)
}

func pageopsDelim(c byte) bool {
	switch c {
	case ' ', '\t', '\r', '\n', '\f', 0, '/', '(', ')', '<', '>', '[', ']', '{', '}', '%':
		return true
	}
	return false
}

// pageopsFollowedByTf says whether the operand sequence after a name ends in Tf: "/Helv 12 Tf".
func pageopsFollowedByTf(rest []byte) bool {
	i := 0
	tokens := 0
	for i < len(rest) && tokens < 2 {
		for i < len(rest) && (rest[i] == ' ' || rest[i] == '\t' || rest[i] == '\r' || rest[i] == '\n') {
			i++
		}
		j := i
		for j < len(rest) && !pageopsDelim(rest[j]) {
			j++
		}
		if j == i {
			return false
		}
		tok := string(rest[i:j])
		if tok == "Tf" {
			return true
		}
		i = j
		tokens++
	}
	return false
}
