package onepdf

import (
	"runtime"
	"sort"
	"strconv"
	"sync"

	"recursiveai.org/go/onepdf/internal/writer"
)

// bookmark is one outline entry added with AddBookmark.
type bookmark struct {
	title string
	level int
	page  int
	top   float64
	elem  *StructNode
}

// namedDest is a destination in the document's name tree.
type namedDest struct {
	name string
	page int
	top  float64
	elem *StructNode
}

// labelRange is a range of page labels.
type labelRange struct {
	first  int
	style  LabelStyle
	prefix string
	start  int
}

// destArray is the destination [page /XYZ null top null]. A top of 0 means the
// top of the page.
func (w *DocumentWriter) destArray(page int, top float64) *Array {
	if top == 0 {
		top = w.pageObjs[page]
	}
	return NewArray(w.pageRefs[page], Name("XYZ"), nil, numObject(top), nil)
}

func (w *DocumentWriter) checkDest(page int, top float64) error {
	if page < 0 || page >= len(w.pageRefs) {
		return argErr("page %d is not a page begun so far (0..%d)", page, len(w.pageRefs)-1)
	}
	if !contentFinite(top) {
		return argErr("a destination's top is not finite")
	}
	return nil
}

// AddBookmark adds an outline entry (ISO 32000-2 12.3.3) for the page begun at
// pageIndex, scrolled to the y position top (0 is the top of the page).
// Levels start at 0 and rise by at most one from the entry before; anything
// else, a page not begun yet or a title that is empty is ErrArgument.
func (w *DocumentWriter) AddBookmark(title string, level, pageIndex int, top float64) error {
	if err := w.check(); err != nil {
		return err
	}
	if err := w.checkDest(pageIndex, top); err != nil {
		return err
	}
	prev := -1
	if n := len(w.outline); n > 0 {
		prev = w.outline[n-1].level
	}
	if level < 0 || level > prev+1 {
		return argErr("a bookmark's level is 0 to %d here", prev+1)
	}
	w.outline = append(w.outline, bookmark{title: title, level: level, page: pageIndex, top: top})
	return nil
}

// SetBookmarkElement ties the bookmark at index to a structure element
// (/SE, ISO 32000-2 12.3.3).
func (w *DocumentWriter) SetBookmarkElement(index int, e *StructNode) error {
	if err := w.check(); err != nil {
		return err
	}
	if index < 0 || index >= len(w.outline) {
		return argErr("bookmark %d does not exist", index)
	}
	if e == nil || e.w != w {
		return argErr("the structure element belongs to another writer")
	}
	w.outline[index].elem = e
	return nil
}

// AddNamedDestination adds a destination to the name tree (ISO 32000-2
// 12.3.2.3), which links can name. A name used twice is ErrArgument.
func (w *DocumentWriter) AddNamedDestination(name string, pageIndex int, top float64) error {
	if err := w.check(); err != nil {
		return err
	}
	if name == "" {
		return argErr("a destination name cannot be empty")
	}
	if err := w.checkDest(pageIndex, top); err != nil {
		return err
	}
	for _, d := range w.dests {
		if d.name == name {
			return argErr("the destination %q exists", name)
		}
	}
	w.dests = append(w.dests, namedDest{name: name, page: pageIndex, top: top})
	return nil
}

// SetDestinationElement ties the named destination to a structure element.
func (w *DocumentWriter) SetDestinationElement(name string, e *StructNode) error {
	if err := w.check(); err != nil {
		return err
	}
	if e == nil || e.w != w {
		return argErr("the structure element belongs to another writer")
	}
	for i := range w.dests {
		if w.dests[i].name == name {
			w.dests[i].elem = e
			return nil
		}
	}
	return argErr("no destination named %q", name)
}

// AddPageLabelRange starts a range of page labels (ISO 32000-2 12.4.2) at a
// page begun already: its labels are prefix plus the number, counting from
// start (1 when start is below 1) in the style. Ranges come in page order; a
// document whose first range is not at page 0 gets plain decimal labels
// before it.
func (w *DocumentWriter) AddPageLabelRange(pageIndex int, style LabelStyle, prefix string, start int) error {
	if err := w.check(); err != nil {
		return err
	}
	if pageIndex < 0 || pageIndex >= len(w.pageRefs) {
		return argErr("page %d is not a page begun so far", pageIndex)
	}
	if n := len(w.labels); n > 0 && pageIndex <= w.labels[n-1].first {
		return argErr("page label ranges come in page order")
	}
	switch style {
	case LabelNone, LabelDecimal, LabelUpperRoman, LabelLowerRoman, LabelUpperAlpha, LabelLowerAlpha:
	default:
		return argErr("unknown page label style %q", rune(style))
	}
	if start < 1 {
		start = 1
	}
	w.labels = append(w.labels, labelRange{first: pageIndex, style: style, prefix: prefix, start: start})
	return nil
}

func (w *DocumentWriter) finishLabels(cat *Dict) {
	if len(w.labels) == 0 {
		return
	}
	nums := NewArray()
	if w.labels[0].first > 0 {
		nums.push(Int(0))
		d := NewDict()
		d.set("S", Name("D"))
		nums.push(d)
	}
	for _, r := range w.labels {
		nums.push(Int(r.first))
		d := NewDict()
		if r.style != LabelNone {
			d.set("S", Name(string(rune(r.style))))
		}
		if r.prefix != "" {
			d.set("P", TextString(r.prefix))
		}
		if r.start != 1 {
			d.set("St", Int(r.start))
		}
		nums.push(d)
	}
	pl := NewDict()
	pl.set("Nums", nums)
	cat.set("PageLabels", pl)
}

func (w *DocumentWriter) finishDests(cat *Dict) error {
	if len(w.dests) == 0 {
		return nil
	}
	ds := append([]namedDest(nil), w.dests...)
	sort.Slice(ds, func(i, j int) bool { return ds[i].name < ds[j].name })
	names := NewArray()
	for _, d := range ds {
		names.push(String(d.name))
		arr := w.destArray(d.page, d.top)
		if d.elem != nil {
			v := NewDict()
			v.set("D", arr)
			v.set("SE", d.elem.ref)
			names.push(v)
		} else {
			names.push(arr)
		}
	}
	dd := NewDict()
	dd.set("Names", names)
	nm := NewDict()
	nm.set("Dests", dd)
	cat.set("Names", nm)
	return nil
}

func (w *DocumentWriter) finishOutline(cat *Dict) error {
	n := len(w.outline)
	if n == 0 {
		return nil
	}
	root, err := w.alloc()
	if err != nil {
		return err
	}
	refs := make([]Ref, n)
	for i := range refs {
		if refs[i], err = w.alloc(); err != nil {
			return err
		}
	}
	parent := make([]int, n) // index of the parent, or -1
	first := make([]int, n)
	last := make([]int, n)
	prev := make([]int, n)
	next := make([]int, n)
	desc := make([]int, n)
	for i := range first {
		first[i], last[i], prev[i], next[i] = -1, -1, -1, -1
	}
	rootFirst, rootLast := -1, -1
	stack := []int{}
	for i, b := range w.outline {
		stack = stack[:b.level]
		p := -1
		if len(stack) > 0 {
			p = stack[len(stack)-1]
		}
		parent[i] = p
		var lastSibling *int
		if p < 0 {
			lastSibling = &rootLast
		} else {
			lastSibling = &last[p]
		}
		if *lastSibling >= 0 {
			next[*lastSibling] = i
			prev[i] = *lastSibling
		} else if p < 0 {
			rootFirst = i
		} else {
			first[p] = i
		}
		*lastSibling = i
		for _, a := range stack {
			desc[a]++
		}
		stack = append(stack, i)
	}
	ref := func(i int) Object {
		if i < 0 {
			return nil
		}
		return refs[i]
	}
	for i, b := range w.outline {
		d := NewDict()
		d.set("Title", TextString(b.title))
		if parent[i] < 0 {
			d.set("Parent", root)
		} else {
			d.set("Parent", refs[parent[i]])
		}
		if prev[i] >= 0 {
			d.set("Prev", ref(prev[i]))
		}
		if next[i] >= 0 {
			d.set("Next", ref(next[i]))
		}
		if first[i] >= 0 {
			d.set("First", ref(first[i]))
			d.set("Last", ref(last[i]))
			d.set("Count", Int(desc[i]))
		}
		d.set("Dest", w.destArray(b.page, b.top))
		if b.elem != nil {
			d.set("SE", b.elem.ref)
		}
		if err := w.writeObject(refs[i], d); err != nil {
			return err
		}
	}
	rd := NewDict()
	rd.set("Type", Name("Outlines"))
	rd.set("First", ref(rootFirst))
	rd.set("Last", ref(rootLast))
	total := 0
	for i := range w.outline {
		if parent[i] < 0 {
			total += 1 + desc[i]
		}
	}
	rd.set("Count", Int(total))
	if err := w.writeObject(root, rd); err != nil {
		return err
	}
	cat.set("Outlines", root)
	return nil
}

// ---- tagged structure -----------------------------------------------------------------------------------

// StructureOptions are the optional entries of a structure element. The zero value is
// valid and adds none: empty fields are left out.
type StructureOptions struct {
	// ID is the element's /ID, unique in the document.
	ID string
	// Title is /T, a human-readable title.
	Title string
	// ActualText is the text the element stands for.
	ActualText string
	// Alt is alternate text, for a figure.
	Alt string
	// Lang is a language tag for the element's content.
	Lang string
	// Expansion expands an abbreviation (/E).
	Expansion string
	// Attributes is an attribute object (/A), such as TableHeaderAttributes.
	Attributes *Dict
}

func structAttrs(owner string, kv ...any) *Dict {
	d := NewDict()
	d.set("O", Name(owner))
	for i := 0; i+1 < len(kv); i += 2 {
		d.set(kv[i].(string), kv[i+1].(Object))
	}
	return d
}

// TableHeaderAttributes is the attribute object of a TH cell: its scope
// ("Row", "Column" or "Both") and spans (ISO 32000-2 14.8.5.7).
func TableHeaderAttributes(scope string, colSpan, rowSpan int) *Dict {
	d := structAttrs("Table", "Scope", Name(scope))
	spans(d, colSpan, rowSpan)
	return d
}

// TableAttributes is the attribute object of a TD cell: its spans.
func TableAttributes(colSpan, rowSpan int) *Dict {
	d := structAttrs("Table")
	spans(d, colSpan, rowSpan)
	return d
}

// ListAttributes is the attribute object of a list: its numbering, such as
// "Decimal", "Disc" or "None" (ISO 32000-2 14.8.5.4).
func ListAttributes(numbering string) *Dict {
	return structAttrs("List", "ListNumbering", Name(numbering))
}

func spans(d *Dict, col, row int) {
	if col > 1 {
		d.set("ColSpan", Int(col))
	}
	if row > 1 {
		d.set("RowSpan", Int(row))
	}
}

// StructNode is a node of the structure tree a DocumentWriter writes. It
// is written when it ends, so memory follows the nesting depth, not the size
// of the document.
type StructNode struct {
	w      *DocumentWriter
	ref    Ref
	refObj Object // ref as an Object, converted once: the parent's children and the parent tree hold it
	typ    string
	parent *StructNode
	opts   *StructureOptions // nil when every option is empty, which is most elements
	kids   []Object
	kidBuf [1]Object // room for the one child most elements have
	pg     Ref       // the first page the element has content on
	ended  bool
}

// Type is the element's structure type, such as "P" or "Table".
func (e *StructNode) Type() string { return e.typ }

func (e *StructNode) options() StructureOptions {
	if e.opts == nil {
		return StructureOptions{}
	}
	return *e.opts
}

type structState struct {
	root      Ref
	started   bool
	stack     []*StructNode
	top       []Object
	openCount int
	queue     structQueue
	slab      []StructNode // the chunk the next elements are carved from
	kidSlab   []Object     // the chunk the next child lists are carved from
}

func (w *DocumentWriter) structStart() error {
	if w.structW.started {
		return nil
	}
	r, err := w.alloc()
	if err != nil {
		return err
	}
	w.structW.root, w.structW.started = r, true
	return nil
}

// BeginStructureElement begins a structure element under the innermost open
// element (or at the top of the tree). The first one makes the file tagged
// (ISO 32000-2 14.7, 14.8): /MarkInfo, /StructTreeRoot, /ParentTree and, on
// pages with tagged content, /StructParents and /Tabs /S. End it with
// EndStructureElement.
func (w *DocumentWriter) BeginStructureElement(typ string, o StructureOptions) (*StructNode, error) {
	parent := w.structTop()
	e, err := w.beginStruct(parent, typ, o)
	if err != nil {
		return nil, err
	}
	w.structW.stack = append(w.structW.stack, e)
	return e, nil
}

// BeginStructureElementUnder begins an element under an explicit parent, for
// content that continues on later pages, where several branches stay open,
// such as the cells of a table row that splits. Children are listed in the
// order they were begun. Like any begun element it becomes the innermost;
// end a specific one with EndStructureElementFor.
func (w *DocumentWriter) BeginStructureElementUnder(parent *StructNode, typ string, o StructureOptions) (*StructNode, error) {
	if parent == nil || parent.w != w {
		return nil, argErr("the parent belongs to another writer")
	}
	e, err := w.beginStruct(parent, typ, o)
	if err != nil {
		return nil, err
	}
	w.structW.stack = append(w.structW.stack, e)
	return e, nil
}

func (w *DocumentWriter) beginStruct(parent *StructNode, typ string, o StructureOptions) (*StructNode, error) {
	if err := w.check(); err != nil {
		return nil, err
	}
	if typ == "" {
		return nil, argErr("a structure element needs a type")
	}
	if parent != nil && parent.ended {
		return nil, builderErr("the parent element has ended")
	}
	if err := w.structStart(); err != nil {
		return nil, err
	}
	ref, err := w.alloc()
	if err != nil {
		return nil, err
	}
	// Elements are carved from chunks: a document has tens of thousands, and one allocation
	// serves a hundred or so of them. A chunk lives while any element of it does.
	st := &w.structW
	if len(st.slab) == cap(st.slab) {
		st.slab = make([]StructNode, 0, 128)
	}
	st.slab = append(st.slab, StructNode{w: w, ref: ref, refObj: ref, typ: typ, parent: parent})
	e := &st.slab[len(st.slab)-1]
	if o != (StructureOptions{}) {
		kept := o // a copy: taking o's address would put every call's argument on the heap
		e.opts = &kept
	}
	e.kids = e.kidBuf[:0]
	if parent != nil {
		if len(parent.kids) == 1 && cap(parent.kids) == 1 {
			// Leaving the inline slot: a second child usually means a row of cells. Room for
			// four comes from a chunk, in place of one allocation at two and another at four.
			if len(st.kidSlab)+4 > cap(st.kidSlab) {
				st.kidSlab = make([]Object, 0, 1024)
			}
			n := len(st.kidSlab)
			st.kidSlab = st.kidSlab[:n+4]
			k := st.kidSlab[n : n+1 : n+4]
			k[0] = parent.kids[0]
			parent.kids = k
		}
		parent.kids = append(parent.kids, e.refObj)
	} else {
		w.structW.top = append(w.structW.top, ref)
	}
	w.structW.openCount++
	return e, nil
}

// CurrentStructureElement is the element begun last that has not ended, or nil.
func (w *DocumentWriter) CurrentStructureElement() *StructNode { return w.structTop() }

// structTop is the innermost element still open. Elements ended out of order
// stay in the stack, marked ended, and are dropped here when they surface, so
// ending one costs nothing however deep the stack is.
func (w *DocumentWriter) structTop() *StructNode {
	st := w.structW.stack
	for len(st) > 0 && st[len(st)-1].ended {
		st[len(st)-1] = nil
		st = st[:len(st)-1]
	}
	w.structW.stack = st
	if len(st) == 0 {
		return nil
	}
	return st[len(st)-1]
}

// structCompact drops the ended entries left in the middle of the stack once
// they outnumber the open ones, so the stack stays proportional to the open
// elements and the cost is amortised over the endings.
func (w *DocumentWriter) structCompact() {
	st := w.structW.stack
	if len(st) < 64 || len(st) < 2*w.structW.openCount {
		return
	}
	j := 0
	for _, x := range st {
		if !x.ended {
			st[j] = x
			j++
		}
	}
	clear(st[j:])
	w.structW.stack = st[:j]
}

// EndStructureElement ends the innermost open element and writes it. With none
// open it is ErrNotEditable.
func (w *DocumentWriter) EndStructureElement() error {
	if err := w.check(); err != nil {
		return err
	}
	e := w.structTop()
	if e == nil {
		return builderErr("EndStructureElement without an open element")
	}
	w.structW.stack = w.structW.stack[:len(w.structW.stack)-1]
	return w.writeStruct(e)
}

// EndStructureElementFor ends a specific element, after its own children, and
// writes it.
func (w *DocumentWriter) EndStructureElementFor(e *StructNode) error {
	if err := w.check(); err != nil {
		return err
	}
	if e == nil || e.w != w {
		return argErr("the structure element belongs to another writer")
	}
	if e.ended {
		return builderErr("the structure element has already ended")
	}
	err := w.writeStruct(e)
	w.structCompact()
	return err
}

func (w *DocumentWriter) writeStruct(e *StructNode) error {
	e.ended = true
	w.structW.openCount--
	// An element is not written behind the pages waiting for their compression: object
	// order in a file is free, and waiting here would hold the caller until the page
	// before it is compressed, for every element.
	if e.opts != nil && e.opts.Attributes != nil {
		return w.writeObjectNow(e.ref, w.structDict(e))
	}
	if w.err != nil {
		return w.err
	}
	if !w.header {
		w.writeNow(nil)
	}
	// The common element has no attribute dictionary. It is queued, encoded in batches beside
	// the caller and written at the next write of anything else, in the order the elements
	// ended, so the file is the same as if each had been written when it ended.
	sq := &w.structW.queue
	sq.items = append(sq.items, e)
	if len(sq.items) >= structBatchSize && runtime.GOMAXPROCS(0) > 1 {
		sq.dispatch(w.structW.root)
		if len(sq.batches) >= structMaxBatches {
			w.flushStruct()
		}
	}
	return w.err
}

// structBatchSize is how many ended elements go to one encoding goroutine.
const structBatchSize = 256

// structMaxBatches bounds the encoded elements waiting for the output.
const structMaxBatches = 64

// structBatch is a run of ended elements being encoded to bytes.
type structBatch struct {
	elems []*StructNode
	done  chan struct{}
	buf   []byte
	start []int // where each element's object begins in buf
}

// structQueue holds the ended elements that are not written yet: batches handed to
// encoders, in order, then the items after them.
type structQueue struct {
	batches []*structBatch
	items   []*StructNode
}

var structBufPool sync.Pool

func (b *structBatch) encode(root Ref) {
	var buf []byte
	if v, ok := structBufPool.Get().(*[]byte); ok {
		buf = (*v)[:0]
	}
	enc := objEncoder{maxDepth: 64}
	b.start = make([]int, len(b.elems))
	for i, e := range b.elems {
		b.start[i] = len(buf)
		buf = appendStructObject(buf, &enc, root, e)
	}
	b.buf = buf
}

// dispatch hands the queued items to a goroutine that encodes them.
func (q *structQueue) dispatch(root Ref) {
	b := &structBatch{elems: q.items, done: make(chan struct{})}
	q.items = make([]*StructNode, 0, structBatchSize)
	q.batches = append(q.batches, b)
	go func() {
		b.encode(root)
		close(b.done)
	}()
}

// flushStruct writes every queued element to the output, in order. Every write of
// something else comes through here first, because the offsets of the elements and of what
// follows them depend on it.
func (w *DocumentWriter) flushStruct() {
	sq := &w.structW.queue
	if len(sq.batches) == 0 && len(sq.items) == 0 {
		return
	}
	for _, b := range sq.batches {
		<-b.done
		w.writeStructBatch(b)
	}
	clear(sq.batches)
	sq.batches = sq.batches[:0]
	if len(sq.items) > 0 {
		b := &structBatch{elems: sq.items}
		b.encode(w.structW.root)
		w.writeStructBatch(b)
		clear(sq.items)
		sq.items = sq.items[:0]
	}
}

func (w *DocumentWriter) writeStructBatch(b *structBatch) {
	base := w.n
	for i, e := range b.elems {
		w.offs[e.ref.Number-1] = base + int64(b.start[i])
	}
	w.rawOut(b.buf)
	buf := b.buf[:0]
	structBufPool.Put(&buf)
	b.buf, b.elems = nil, nil
}

// appendStructObject appends the whole indirect object of an element that has
// no attribute dictionary.
func appendStructObject(b []byte, enc *objEncoder, root Ref, e *StructNode) []byte {
	b = strconv.AppendInt(b, int64(e.ref.Number), 10)
	b = append(b, " 0 obj\n<</Type /StructElem/S "...)
	b = writer.AppendName(b, e.typ)
	b = append(b, "/P "...)
	parent := root
	if e.parent != nil {
		parent = e.parent.ref
	}
	b = appendRef(b, parent)
	if !e.pg.IsZero() {
		b = append(b, "/Pg "...)
		b = appendRef(b, e.pg)
	}
	o := e.options()
	str := func(k, v string) {
		if v != "" {
			b = append(b, '/')
			b = append(b, k...)
			b = append(b, ' ')
			b = writer.AppendString(b, string(TextString(v)))
		}
	}
	str("ID", o.ID)
	str("T", o.Title)
	str("Alt", o.Alt)
	str("ActualText", o.ActualText)
	str("Lang", o.Lang)
	str("E", o.Expansion)
	if len(e.kids) > 0 {
		b = append(b, "/K "...)
		if len(e.kids) == 1 {
			enc.buf = b
			_ = enc.encode(e.kids[0])
			b = enc.buf
		} else {
			b = append(b, '[')
			for i, k := range e.kids {
				if i > 0 {
					b = append(b, ' ')
				}
				enc.buf = b
				_ = enc.encode(k)
				b = enc.buf
			}
			b = append(b, ']')
		}
	}
	return append(b, ">>\nendobj\n"...)
}

func appendRef(b []byte, r Ref) []byte {
	b = strconv.AppendInt(b, int64(r.Number), 10)
	b = append(b, ' ')
	b = strconv.AppendInt(b, int64(r.Generation), 10)
	return append(b, " R"...)
}

// structDict is the dictionary of an element, the general form of what
// appendStructObject writes.
func (w *DocumentWriter) structDict(e *StructNode) *Dict {
	d := NewDict()
	d.set("Type", Name("StructElem"))
	d.set("S", Name(e.typ))
	if e.parent != nil {
		d.set("P", e.parent.ref)
	} else {
		d.set("P", w.structW.root)
	}
	if !e.pg.IsZero() {
		d.set("Pg", e.pg)
	}
	o := e.options()
	set := func(k, v string) {
		if v != "" {
			d.set(k, TextString(v))
		}
	}
	set("ID", o.ID)
	set("T", o.Title)
	set("Alt", o.Alt)
	set("ActualText", o.ActualText)
	set("Lang", o.Lang)
	set("E", o.Expansion)
	if o.Attributes != nil {
		d.set("A", o.Attributes)
	}
	switch len(e.kids) {
	case 0:
	case 1:
		d.set("K", e.kids[0])
	default:
		k := NewArray()
		for _, c := range e.kids {
			k.push(c)
		}
		d.set("K", k)
	}
	return d
}

// MapRole maps a custom structure type to a standard one (/RoleMap, ISO
// 32000-2 14.7.4.2).
func (w *DocumentWriter) MapRole(custom, standard string) error {
	if err := w.check(); err != nil {
		return err
	}
	if custom == "" || standard == "" {
		return argErr("a role mapping needs both names")
	}
	for i := range w.roleMap {
		if w.roleMap[i][0] == custom {
			w.roleMap[i][1] = standard
			return nil
		}
	}
	w.roleMap = append(w.roleMap, [2]string{custom, standard})
	return nil
}

// BeginTaggedContent begins a marked-content sequence for the element on this
// page and returns its identifier (/MCID); end it with EndMarkedContent. The
// tag is the element's type when empty. An element can take content from
// several pages. An element that has ended is ErrNotEditable.
func (p *StreamPage) BeginTaggedContent(e *StructNode, tag string) (int, error) {
	if !p.ok() {
		return 0, p.err
	}
	if e == nil || e.w != p.w {
		return 0, argErr("the structure element belongs to another writer")
	}
	if e.ended {
		return 0, builderErr("the structure element has ended")
	}
	if tag == "" {
		tag = e.typ
	}
	if p.spKey < 0 {
		p.spKey = p.w.nextStructParent()
		p.spArr = NewArray()
		p.w.parent[p.spKey] = p.spArr
	}
	arr := p.spArr
	mcid := arr.Len()
	arr.push(e.refObj)
	p.hasPg = true
	if e.pg.IsZero() {
		e.pg = p.ref
		e.kids = append(e.kids, boxInt(mcid))
	} else if e.pg == p.ref {
		e.kids = append(e.kids, boxInt(mcid))
	} else {
		m := NewDict()
		m.set("Type", Name("MCR"))
		m.set("Pg", p.ref)
		m.set("MCID", Int(mcid))
		e.kids = append(e.kids, m)
	}
	p.BeginMarkedContentID(tag, mcid)
	return mcid, p.err
}

// boxedInts holds small integers already converted to Object, so that a marked-content
// identifier added to an element's children does not allocate: Go boxes an integer above 255
// in a new value each time.
var boxedInts = func() (t [2048]Object) {
	for i := range t {
		t[i] = Int(i)
	}
	return
}()

func boxInt(n int) Object {
	if uint(n) < uint(len(boxedInts)) {
		return boxedInts[n]
	}
	return Int(n)
}

func (w *DocumentWriter) finishStructure(cat *Dict) error {
	if !w.structW.started {
		return nil
	}
	root := NewDict()
	root.set("Type", Name("StructTreeRoot"))
	switch len(w.structW.top) {
	case 0:
	case 1:
		root.set("K", w.structW.top[0])
	default:
		k := NewArray()
		for _, c := range w.structW.top {
			k.push(c)
		}
		root.set("K", k)
	}
	keys := append([]int(nil), w.spOrder...)
	sort.Ints(keys)
	nums := NewArray()
	for _, k := range keys {
		nums.push(Int(k))
		nums.push(w.parent[k])
	}
	pt := NewDict()
	pt.set("Nums", nums)
	root.set("ParentTree", pt)
	root.set("ParentTreeNextKey", Int(w.nextSP))
	if len(w.roleMap) > 0 {
		rm := NewDict()
		for _, p := range w.roleMap {
			rm.set(p[0], Name(p[1]))
		}
		root.set("RoleMap", rm)
	}
	if err := w.writeObject(w.structW.root, root); err != nil {
		return err
	}
	cat.set("StructTreeRoot", w.structW.root)
	mi := NewDict()
	mi.set("Marked", Bool(true))
	cat.set("MarkInfo", mi)
	return nil
}
