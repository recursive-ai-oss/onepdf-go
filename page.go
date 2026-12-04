package onepdf

import (
	"errors"
	"fmt"
	"iter"
	"math"
	"sync"
	"sync/atomic"

	"recursiveai.org/go/onepdf/device"
)

// ErrPageRange is returned by Document.Page for an index outside 0..PageCount-1.
var ErrPageRange = errors.New("onepdf: page index out of range")

// PageBox names one of a page's five boxes (ISO 32000-2 14.11.2). It is the
// device package's type, so the same value selects a box for Page.Box and for
// the WithBox interpreter option. Its value is the box's key in the page
// dictionary, such as "CropBox". The zero value, and any unknown name, reads
// as the crop box, the one viewers show.
type PageBox = device.PageBox

// The page boxes.
const (
	CropBox  = device.CropBox
	MediaBox = device.MediaBox
	BleedBox = device.BleedBox
	TrimBox  = device.TrimBox
	ArtBox   = device.ArtBox
)

// Indexes into pageGeometry's arrays.
const (
	boxCrop = iota
	boxMedia
	boxBleed
	boxTrim
	boxArt
	boxCount
)

// knownBox reports whether b is one of the five boxes or the zero value (the crop box).
func knownBox(b PageBox) bool {
	switch b {
	case "", CropBox, MediaBox, BleedBox, TrimBox, ArtBox:
		return true
	}
	return false
}

// boxIndex maps a box name to its slot; the zero value and unknown names are the crop box.
func boxIndex(b PageBox) int {
	switch b {
	case MediaBox:
		return boxMedia
	case BleedBox:
		return boxBleed
	case TrimBox:
		return boxTrim
	case ArtBox:
		return boxArt
	}
	return boxCrop
}

// defaultMedia is the US Letter size readers assume when a page has no usable
// media box (ISO 32000-2 7.7.3.3 leaves the entry required; viewers fall back to Letter).
var defaultMedia = Rect{X0: 0, Y0: 0, X1: 612, Y1: 792}

// Page is one page of a document, read through the page tree with the
// inherited attributes (media box, crop box, rotation and resources) already
// applied (ISO 32000-2 7.7.3.4). Pages are cheap values owned by the Document:
// Document.Page returns the same *Page every time. A Page is safe for
// concurrent use.
//
// The page's own dictionary is Dict. Further per-page data (annotations,
// content streams, resources) is read lazily from it. The interpreter adds its
// methods to this type.
type Page struct {
	doc   *Document
	index int
	dict  *Dict

	// Inherited entries as stored, references unresolved; nil when absent at
	// every level. hasX says whether any level had the key (a null value
	// still stops the search, ISO 32000-2 7.7.3.4).
	inhMedia, inhCrop, inhRotate, inhRes Object

	geoOnce sync.Once
	geo     pageGeometry

	annotOnce sync.Once
	annots    []*Annotation
}

type pageGeometry struct {
	boxes    [boxCount]Rect
	explicit [boxCount]bool
	rotate   int
	unit     float64
}

// pageTable is the flattened page tree of a document.
type pageTable struct {
	once  sync.Once
	pages []*Page
	byObj map[int]int
	lost  []LostPage

	// fastOnce guards pcFast's answer (pagecount.go).
	fastOnce sync.Once
	fastN    int
	fastOK   bool

	// built is set once pages is complete; headMu guards head, the first
	// few pages made before that (pagecount.go).
	built  atomic.Bool
	headMu sync.Mutex
	head   map[int]*Page
}

// inherited carries the four inheritable entries down the page tree.
type inherited struct{ media, crop, rotate, res Object }

// pageEnter returns inh updated with the inheritable entries node n states itself.
func pageEnter(n *Dict, inh inherited) inherited {
	if n.Has("MediaBox") {
		inh.media = n.Raw("MediaBox")
	}
	if n.Has("CropBox") {
		inh.crop = n.Raw("CropBox")
	}
	if n.Has("Rotate") {
		inh.rotate = n.Raw("Rotate")
	}
	if n.Has("Resources") {
		inh.res = n.Raw("Resources")
	}
	return inh
}

func (d *Document) pagesFlat() *pageTable {
	t := &d.pageTab
	t.once.Do(func() {
		// headMu is held so that Page, which may make one of the first pages before the table
		// exists, cannot make a different *Page for the same index meanwhile.
		t.headMu.Lock()
		d.buildPages(t)
		t.built.Store(true)
		t.headMu.Unlock()
	})
	return t
}

// buildPages flattens the page tree (ISO 32000-2 7.7.3) with an explicit stack.
// /Count is not trusted: the pages are the leaves reached. An entry that does
// not lead to a page is dropped with a warning and listed in lost (see
// LostPages); a node reached twice, by a cycle or by sharing, counts once. A
// node with no /Kids is a page when its /Type is /Page, or when it has no
// /Type and has a /Contents, /MediaBox, /Resources or /Parent that resolves to
// a value (a key whose value is null or dangling is absent, as it is once the
// file is written and read again, so a plain save never changes the count); a /Type /Pages
// node without /Kids holds no page, and any other type is not a page.
func (d *Document) buildPages(t *pageTable) {
	t.byObj = map[int]int{}
	cat := d.Catalog()
	if cat == nil {
		return
	}
	root, ok := cat.Get("Pages").(*Dict)
	if !ok {
		return
	}
	type frame struct {
		node   *Dict
		num    int
		kids   *Array
		next   int
		inh    inherited
		parent int
	}
	kidsOf := func(n *Dict) *Array {
		k, _ := n.Get("Kids").(*Array)
		return k
	}
	visited := map[int]bool{}
	rootRef, _ := cat.Raw("Pages").(Ref)
	if rootRef.Number > 0 {
		visited[rootRef.Number] = true
	}
	entry := 0 // index the next entry would have if every entry were a page
	lose := func(reason LostPageReason, obj, parent int) {
		t.lost = append(t.lost, LostPage{Index: entry, Reason: reason, Object: obj, Parent: parent})
		entry++
		d.softWarn(obj, "a page tree entry does not lead to a page (%s)", reason)
	}
	maxDepth := int(bound(int64(d.limits.MaxNesting)))
	limit := d.limits.MaxObjects
	addPage := func(n *Dict, inh inherited) bool {
		p := t.head[len(t.pages)] // a page already handed out by Page keeps its identity
		if p == nil || n.Ref().IsZero() || p.dict.Ref() != n.Ref() {
			p = &Page{doc: d, index: len(t.pages), dict: n,
				inhMedia: inh.media, inhCrop: inh.crop, inhRotate: inh.rotate, inhRes: inh.res}
		}
		if r := n.Ref(); !r.IsZero() {
			if _, dup := t.byObj[r.Number]; !dup {
				t.byObj[r.Number] = p.index
			}
		}
		t.pages = append(t.pages, p)
		entry++
		if limit > 0 && len(t.pages) >= limit {
			d.note(DiagError, -1, -1, "page tree has more pages than MaxObjects; the rest is ignored")
			return false
		}
		return true
	}
	enter := pageEnter
	k := kidsOf(root)
	if k == nil {
		// A /Pages entry that is itself a page: a one-page document.
		if tp, _ := root.Name("Type"); tp != "Pages" {
			addPage(root, enter(root, inherited{}))
		}
		return
	}
	stack := []frame{{node: root, num: rootRef.Number, kids: k, inh: enter(root, inherited{})}}
	for len(stack) > 0 {
		f := &stack[len(stack)-1]
		if f.next >= f.kids.Len() {
			stack = stack[:len(stack)-1]
			continue
		}
		raw := f.kids.Raw(f.next)
		f.next++
		parent, inh := f.num, f.inh
		num := 0
		var obj Object
		if r, ok := raw.(Ref); ok {
			num = r.Number
			if visited[num] {
				lose(LostRepeated, num, parent)
				continue
			}
			visited[num] = true
			if obj = d.Resolve(raw); obj == nil {
				lose(LostMissingObject, num, parent)
				continue
			}
		} else if obj = raw; obj == nil {
			lose(LostNull, 0, parent)
			continue
		}
		n, ok := obj.(*Dict)
		if !ok {
			lose(LostNotADictionary, num, parent)
			continue
		}
		cinh := enter(n, inh)
		if kk := kidsOf(n); kk != nil {
			if maxDepth > 0 && len(stack) >= maxDepth {
				lose(LostTooDeep, num, parent)
				continue
			}
			stack = append(stack, frame{node: n, num: num, kids: kk, inh: cinh, parent: parent})
			if limit > 0 && len(stack) > limit {
				d.note(DiagError, -1, -1, "page tree is deeper than MaxObjects; the rest is ignored")
				return
			}
			continue
		}
		tp, hasType := n.Name("Type")
		switch {
		case tp == "Pages":
			// an interior node with no kids holds no page
		case tp == "Page", !hasType && (n.Get("Contents") != nil || n.Get("MediaBox") != nil || n.Get("Resources") != nil || n.Get("Parent") != nil):
			if !addPage(n, cinh) {
				return
			}
		default:
			lose(LostNotAPage, num, parent)
		}
	}
}

// Page returns page i, counting from zero, or ErrPageRange. The page tree is
// read once, on the first call of any page method, and cached.
func (d *Document) Page(i int) (*Page, error) {
	if p := d.pcHead(i); p != nil {
		return p, nil
	}
	t := d.pagesFlat()
	if i < 0 || i >= len(t.pages) {
		return nil, fmt.Errorf("%w: %d of %d", ErrPageRange, i, len(t.pages))
	}
	return t.pages[i], nil
}

// numPages is the number of pages the flattened page tree yields. It agrees with
// PageCount for the newest revision except for pages a damaged tree makes
// unreachable in one of the two walks.
func (d *Document) numPages() int { return len(d.pagesFlat().pages) }

// Pages iterates over every page in order, as Page(0), Page(1) and so on yield
// them. The error is the one Page would return for that index. The page tree is
// flattened up front and a page that does not read is left out of it (see
// LostPages), so today it is always nil; it is part of the signature so that a
// loop written as "for p, err := range doc.Pages()" keeps working if a page can
// fail to read later. Ranging with one variable, "for p := range doc.Pages()",
// ignores it.
func (d *Document) Pages() iter.Seq2[*Page, error] {
	return func(yield func(*Page, error) bool) {
		for _, p := range d.pagesFlat().pages {
			if !yield(p, nil) {
				return
			}
		}
	}
}

// PageIndex returns the zero-based index of the page whose dictionary is
// indirect object num, or -1 when no page has that object number.
func (d *Document) PageIndex(num int) int {
	if i, ok := d.pagesFlat().byObj[num]; ok {
		return i
	}
	return -1
}

// Dict returns the page's own dictionary (without inherited entries).
func (p *Page) Dict() *Dict { return p.dict }

// Ref returns the page dictionary's reference, or the zero Ref for a direct page.
func (p *Page) Ref() Ref { return p.dict.Ref() }

// Index returns the page's zero-based position in the document.
func (p *Page) Index() int { return p.index }

// Document returns the document the page belongs to.
func (p *Page) Document() *Document { return p.doc }

func (p *Page) resolveObj(o Object) Object { return p.doc.resolveAt(o, p.doc.newest) }

// Resources returns the page's resource dictionary, inherited from the page
// tree when the page has none of its own (ISO 32000-2 7.7.3.4). Resources of
// the page and its ancestors are not merged: the nearest one wins. It is nil
// when no level has a dictionary.
func (p *Page) Resources() *Dict {
	d, _ := p.resolveObj(p.inhRes).(*Dict)
	return d
}

// Contents returns the page's content streams in drawing order (ISO 32000-2
// 7.7.3.3). /Contents may be one stream or an array of them; entries that are
// not streams are skipped. A stream listed twice appears twice.
func (p *Page) Contents() []*Stream {
	switch c := p.dict.Get("Contents").(type) {
	case *Stream:
		return []*Stream{c}
	case *Array:
		var out []*Stream
		for i := 0; i < c.Len(); i++ {
			if s, ok := c.Get(i).(*Stream); ok {
				out = append(out, s)
			}
		}
		return out
	}
	return nil
}

func (p *Page) geometry() *pageGeometry {
	p.geoOnce.Do(func() { p.geo = p.readGeometry() })
	return &p.geo
}

func (p *Page) readGeometry() pageGeometry {
	var g pageGeometry
	d := p.doc
	pn := p.index
	box := func(raw Object, name string) (Rect, bool) {
		if raw == nil {
			return Rect{}, false
		}
		a, ok := p.resolveObj(raw).(*Array)
		if !ok {
			d.note(DiagWarning, p.dict.Ref().Number, -1, "page %d: %s is not an array; read as its default", pn, name)
			return Rect{}, false
		}
		r, ok := rectFrom(a)
		if !ok {
			d.note(DiagWarning, p.dict.Ref().Number, -1, "page %d: %s is not four finite numbers; read as its default", pn, name)
		}
		return r, ok
	}
	media, ok := box(p.inhMedia, "MediaBox")
	if !ok || rectNoArea(media) {
		// ISO 32000-2 Table 31: /MediaBox is required; without a usable one the page is US Letter.
		d.softWarn(p.dict.Ref().Number, "page %d has no usable /MediaBox; US Letter is used", pn)
		media = defaultMedia
		ok = false
	}
	g.boxes[boxMedia], g.explicit[boxMedia] = media, ok
	// Every other box is clipped to the media box; one that misses it, or has no
	// area once clipped, reads as its default (ISO 32000-2 14.11.2.1).
	clip := func(r Rect) (Rect, bool) {
		o, ok := rectOverlap(r, media)
		return o, ok
	}
	g.boxes[boxCrop] = media
	if r, ok := box(p.inhCrop, "CropBox"); ok {
		if c, ok := clip(r); ok {
			g.boxes[boxCrop], g.explicit[boxCrop] = c, true
		}
	}
	for _, b := range [...]PageBox{BleedBox, TrimBox, ArtBox} {
		bi := boxIndex(b)
		g.boxes[bi] = g.boxes[boxCrop]
		if r, ok := box(p.dict.Raw(string(b)), string(b)); ok {
			if c, ok := clip(r); ok {
				g.boxes[bi], g.explicit[bi] = c, true
			}
		}
	}
	rot := p.resolveObj(p.inhRotate)
	g.rotate = normalizeRotate(rot)
	if rot != nil {
		if _, isNum := toNumber(rot); !isNum {
			d.softWarn(p.dict.Ref().Number, "page %d: /Rotate is not a number; 0 is used", pn)
		} else if f, _ := toNumber(rot); f != math.Trunc(f) || math.Mod(f, 90) != 0 {
			d.softWarn(p.dict.Ref().Number, "page %d: /Rotate (%v) is not a multiple of 90; 0 is used", pn, f)
		}
	}
	g.unit = 1
	if u := toReal(p.dict.Get("UserUnit"), 1); u > 0 && !math.IsInf(u, 0) && !math.IsNaN(u) {
		g.unit = u
	}
	return g
}

// normalizeRotate reads /Rotate: a multiple of 90, in any sign and size,
// becomes 0, 90, 180 or 270; anything else is 0.
func normalizeRotate(o Object) int {
	var f float64
	switch n := o.(type) {
	case Int:
		f = float64(n)
	case Real:
		f = float64(n)
	default:
		return 0
	}
	if math.IsNaN(f) || math.IsInf(f, 0) || f != math.Trunc(f) || math.Abs(f) > 1<<40 {
		return 0
	}
	n := int64(f) % 360
	if n < 0 {
		n += 360
	}
	if n%90 != 0 {
		return 0
	}
	return int(n)
}

// MediaBox returns the page's media box: the physical page size. It is
// inherited, normalised, and defaults to US Letter when missing or malformed.
func (p *Page) MediaBox() Rect { return p.geometry().boxes[boxMedia] }

// CropBox returns the region a viewer shows: the crop box clipped to the media
// box, or the media box when the page has none (ISO 32000-2 7.7.3.3).
func (p *Page) CropBox() Rect { return p.geometry().boxes[boxCrop] }

// BleedBox returns the bleed box, clipped to the media box; it defaults to the crop box.
func (p *Page) BleedBox() Rect { return p.geometry().boxes[boxBleed] }

// TrimBox returns the trim box, clipped to the media box; it defaults to the crop box.
func (p *Page) TrimBox() Rect { return p.geometry().boxes[boxTrim] }

// ArtBox returns the art box, clipped to the media box; it defaults to the crop box.
func (p *Page) ArtBox() Rect { return p.geometry().boxes[boxArt] }

// Box returns the effective rectangle of the named box. An unknown box gives the crop box.
func (p *Page) Box(b PageBox) Rect {
	return p.geometry().boxes[boxIndex(b)]
}

// HasBox reports whether the page stores a usable entry for the box, directly
// or through the page tree, as opposed to reading the default. The media box
// counts as stored when it is valid.
func (p *Page) HasBox(b PageBox) bool {
	return p.geometry().explicit[boxIndex(b)]
}

// Rotate returns the clockwise rotation viewers apply when showing the page:
// 0, 90, 180 or 270. It is inherited; any multiple of 90 is reduced, and a
// value that is not a multiple of 90 reads as 0.
func (p *Page) Rotate() int { return p.geometry().rotate }

// UserUnit returns the size of a default user space unit in 1/72 inch
// (ISO 32000-2 Table 31). It is 1 when missing, zero, negative or not finite.
func (p *Page) UserUnit() float64 { return p.geometry().unit }

// PageSize is a size in points (1/72 inch).
type PageSize struct{ Width, Height float64 }

// WidthInches is the width in inches.
func (s PageSize) WidthInches() float64 { return s.Width / 72 }

// HeightInches is the height in inches.
func (s PageSize) HeightInches() float64 { return s.Height / 72 }

// WidthMillimeters is the width in millimetres.
func (s PageSize) WidthMillimeters() float64 { return s.Width / 72 * 25.4 }

// HeightMillimeters is the height in millimetres.
func (s PageSize) HeightMillimeters() float64 { return s.Height / 72 * 25.4 }

// DisplaySize returns the size of the box as a viewer shows it. With
// applyRotate, width and height swap for a page rotated by 90 or 270. With
// applyUserUnit, both are multiplied by the page's UserUnit.
func (p *Page) DisplaySize(b PageBox, applyRotate, applyUserUnit bool) PageSize {
	r := p.Box(b)
	w, h := r.Width(), r.Height()
	if applyRotate && (p.Rotate() == 90 || p.Rotate() == 270) {
		w, h = h, w
	}
	if applyUserUnit {
		u := p.UserUnit()
		w, h = w*u, h*u
	}
	return PageSize{w, h}
}

// BoxStyle is the line style of a BoxColor.
type BoxStyle int

// Line styles of a page-box outline.
const (
	BoxSolid BoxStyle = iota
	BoxDashed
)

// BoxColor describes how a viewer should outline a page box (ISO 32000-2
// 14.11.2.2, Table 395).
type BoxColor struct {
	// R, G and B are the line colour, each 0..1; default black.
	R, G, B float64
	// LineWidth is the outline width in points; default 1.
	LineWidth float64
	// Style is BoxSolid, or BoxDashed when /S is /D.
	Style BoxStyle
	// Dash is the dash array in points; default [3].
	Dash []float64
}

// BoxColor returns the page's /BoxColorInfo entry for the crop, bleed, trim or
// art box, with the defaults of Table 395 filled in. ok is false when the page
// has none (the media box never has one).
func (p *Page) BoxColor(b PageBox) (c BoxColor, ok bool) {
	if b == MediaBox {
		return BoxColor{}, false
	}
	info := p.dict.Dict("BoxColorInfo")
	e := info.Dict(string(b))
	if e == nil {
		return BoxColor{}, false
	}
	c = BoxColor{LineWidth: 1, Dash: []float64{3}}
	if a := e.Array("C"); a != nil && a.Len() == 3 {
		c.R, c.G, c.B = clamp01(a.Real(0, 0)), clamp01(a.Real(1, 0)), clamp01(a.Real(2, 0))
	}
	if e.Get("W") != nil {
		if w := toReal(e.Get("W"), 1); w >= 0 && !math.IsInf(w, 0) && !math.IsNaN(w) {
			c.LineWidth = w
		}
	}
	if n, ok := e.Name("S"); ok && n == "D" {
		c.Style = BoxDashed
	}
	if a := e.Array("D"); a != nil && a.Len() > 0 {
		dash := make([]float64, 0, a.Len())
		for i := 0; i < a.Len() && i < 64; i++ {
			dash = append(dash, a.Real(i, 0))
		}
		c.Dash = dash
	}
	return c, true
}

func clamp01(v float64) float64 {
	if !(v > 0) {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

func toNumber(o Object) (float64, bool) {
	switch v := o.(type) {
	case Int:
		return float64(v), true
	case Real:
		return float64(v), !math.IsNaN(float64(v)) && !math.IsInf(float64(v), 0)
	}
	return 0, false
}

// LostPageReason says why a page-tree entry did not lead to a page.
type LostPageReason int

// Reasons a page-tree entry is lost.
const (
	// LostNull is a direct null in /Kids.
	LostNull LostPageReason = iota
	// LostMissingObject is a reference to an object the file does not hold.
	LostMissingObject
	// LostNotADictionary is a number, name, array or other non-dictionary.
	LostNotADictionary
	// LostNotAPage is a dictionary that is neither a page nor a page-tree node.
	LostNotAPage
	// LostRepeated is a node already visited: a page listed twice, or a cycle.
	LostRepeated
	// LostTooDeep is a node nested deeper than Limits.MaxNesting.
	LostTooDeep
)

// String returns the reason as a lowercase hyphenated phrase, such as "missing-object".
func (r LostPageReason) String() string {
	switch r {
	case LostNull:
		return "null"
	case LostMissingObject:
		return "missing-object"
	case LostNotADictionary:
		return "not-a-dictionary"
	case LostNotAPage:
		return "not-a-page"
	case LostRepeated:
		return "repeated"
	case LostTooDeep:
		return "too-deep"
	}
	return "unknown"
}

// LostPage is a page-tree entry that did not lead to a page. A repaired file
// can declare pages it no longer holds; the tree still lists them.
type LostPage struct {
	// Index is the position the entry would have had if every entry were a
	// page. The pages after a lost entry are numbered without it.
	Index int
	// Reason says why the entry is lost.
	Reason LostPageReason
	// Object is the number of the object the entry points at, or 0 for a direct value.
	Object int
	// Parent is the number of the page-tree node that lists the entry, or 0 when that node is direct.
	Parent int
}

// LostPages lists the page-tree entries that did not lead to a page, in the
// order the tree declares them. The pages themselves are Page and Pages.
func (d *Document) LostPages() []LostPage { return d.pagesFlat().lost }
