package onepdf

import (
	"math"
	"runtime"
	"sync"

	"recursiveai.org/go/onepdf/internal/deflate"
)

// pageBufPool holds the content buffers of committed pages. A page's content is written
// into a buffer that is free again once it has been compressed, and the next page is
// about as long, so it starts with room for it.
var pageBufPool = sync.Pool{New: func() any { return new([]byte) }}

// putPageBuf returns a page's content buffer after its last use. Buffers that grew very
// large are left to the collector.
func putPageBuf(b []byte) {
	if cap(b) > 0 && cap(b) <= 4<<20 {
		b = b[:0]
		pageBufPool.Put(&b)
	}
}

// leafSize is how many pages one node of the page tree holds.
const leafSize = 64

// StreamPage is a ContentBuilder for one page of a DocumentWriter. The page
// is written when it is committed. Before Commit it takes page boxes, links
// and tagged content.
type StreamPage struct {
	*ContentBuilder
	w         *DocumentWriter
	index     int
	ref       Ref
	width     float64
	height    float64
	rotate    int
	boxes     map[string]Rect
	userUnit  float64
	boxColors []boxColorInfo
	annots    []Ref
	spKey     int    // StructParents key, or -1
	spArr     *Array // the /ParentTree array of that key
	hasPg     bool
	committed bool
}

type boxColorInfo struct {
	box   PageBox
	entry *Dict
}

// PageIndex is the zero-based position of the page in the document.
func (p *StreamPage) PageIndex() int { return p.index }

// Reference is the reference the page is written under; it is valid before
// and after Commit.
func (p *StreamPage) Reference() Ref { return p.ref }

// Width is the page's media box width.
func (p *StreamPage) Width() float64 { return p.width }

// Height is the page's media box height.
func (p *StreamPage) Height() float64 { return p.height }

// IsCommitted reports whether the page has been written.
func (p *StreamPage) IsCommitted() bool { return p.committed }

// PrintMargins are widths on the four sides of a page, in points.
type PrintMargins struct{ Left, Bottom, Right, Top float64 }

// Uniform returns margins of the same width on every side.
func UniformMargins(v float64) PrintMargins { return PrintMargins{v, v, v, v} }

// PrinterMarks says which printer's marks are drawn in the slug. Crop marks
// are a horizontal and a vertical line at each trim corner reaching away from
// the page; registration marks are a circle with a cross hair centred on each
// side's trim edge. All of it is stroked in the registration colour as an
// artifact of type Page (ISO 32000-2 14.8.2.2), so tagged output ignores it.
type PrinterMarks struct {
	Crop, Registration bool
	// Offset is the gap between the bleed box and a mark; 3 when zero.
	Offset float64
	// Length of a crop mark; 14 when zero.
	Length float64
	// Circle is the diameter of a registration mark's circle; 10 when zero.
	Circle float64
	// LineWidth of the marks; 0.25 when zero.
	LineWidth float64
}

func (m PrinterMarks) resolved() PrinterMarks {
	if m.Offset == 0 {
		m.Offset = 3
	}
	if m.Length == 0 {
		m.Length = 14
	}
	if m.Circle == 0 {
		m.Circle = 10
	}
	if m.LineWidth == 0 {
		m.LineWidth = 0.25
	}
	return m
}

// MinimumSlug is the room the marks need on every side: the gap, the longest
// mark (a cross hair is 1.5 times its circle) and half the line width.
func (m PrinterMarks) MinimumSlug() float64 {
	m = m.resolved()
	longest := 0.0
	if m.Crop {
		longest = m.Length
	}
	if m.Registration {
		longest = math.Max(longest, float64(m.Circle*1.5))
	}
	if longest == 0 {
		return 0
	}
	return m.Offset + longest + contentHalf(m.LineWidth)
}

// PrintSetup describes the geometry of a print page: bleed and slug on each
// side, the rotation, and optional printer's marks.
type PrintSetup struct {
	Bleed, Slug PrintMargins
	Rotate      int
	Marks       *PrinterMarks
}

func (w *DocumentWriter) openPage(width, height float64, rotate int) (*StreamPage, error) {
	if err := w.check(); err != nil {
		return nil, err
	}
	if w.open != nil {
		return nil, builderErr("a page is still open: commit or close it first")
	}
	if !(width > 0) || !(height > 0) || !contentFinite(width, height) {
		return nil, argErr("a page needs a positive finite width and height")
	}
	if rotate%90 != 0 {
		return nil, argErr("a page's rotation is a multiple of 90")
	}
	rotate = ((rotate % 360) + 360) % 360
	var leaf Ref
	newLeaf := len(w.pageRefs)%leafSize == 0
	if newLeaf {
		if err := w.flushLeaf(); err != nil {
			return nil, err
		}
		var err error
		if leaf, err = w.alloc(); err != nil {
			return nil, err
		}
	}
	ref, err := w.alloc()
	if err != nil {
		return nil, err
	}
	if newLeaf {
		w.leaf, w.leafKids = leaf, NewArray()
	}
	p := &StreamPage{w: w, index: len(w.pageRefs), ref: ref, width: width, height: height, rotate: rotate, boxes: map[string]Rect{}, spKey: -1}
	p.ContentBuilder = newContentBuilder(writerHost{w})
	if bp := pageBufPool.Get().(*[]byte); cap(*bp) > 0 {
		p.ContentBuilder.w.buf = (*bp)[:0]
	}
	w.pageRefs = append(w.pageRefs, ref)
	w.pageObjs = append(w.pageObjs, height)
	w.leafKids.push(ref)
	w.open, w.last = p, p
	return p, nil
}

// flushLeaf writes the page tree node of the pages begun since the last one.
func (w *DocumentWriter) flushLeaf() error {
	if w.leafKids == nil {
		return nil
	}
	if w.leafKids.Len() == 0 {
		w.leafKids = nil
		return nil
	}
	d := NewDict()
	d.set("Type", Name("Pages"))
	d.set("Parent", w.root)
	d.set("Kids", w.leafKids)
	d.set("Count", Int(w.leafKids.Len()))
	if err := w.writeObject(w.leaf, d); err != nil {
		return err
	}
	w.leaves = append(w.leaves, w.leaf)
	w.leafCount = append(w.leafCount, w.leafKids.Len())
	w.leafKids = nil
	return nil
}

// BeginPage starts a page whose media box is [0 0 width height]. rotate is
// the page's /Rotate, a multiple of 90. Only one page is open at a time.
func (w *DocumentWriter) BeginPage(width, height float64, rotate int) (*StreamPage, error) {
	return w.openPage(width, height, rotate)
}

// BeginPrintPage starts a page for print production. The media box is the
// trim size plus the bleed and the slug on every side; the bleed box is the
// media box less the slug; the trim box is the bleed box less the bleed; and
// there is no crop box, so viewers show the whole media box and the marks in
// the slug (ISO 32000-2 14.11.2). Drawing coordinates start at the lower left
// of the media box. With setup.Marks, the marks are drawn first, under what
// is drawn next; a slug smaller than their MinimumSlug on a side that needs
// room is ErrArgument.
func (w *DocumentWriter) BeginPrintPage(trimWidth, trimHeight float64, s PrintSetup) (*StreamPage, error) {
	if !(trimWidth > 0) || !(trimHeight > 0) || !contentFinite(trimWidth, trimHeight) {
		return nil, argErr("a print page needs a positive trim size")
	}
	for _, m := range []PrintMargins{s.Bleed, s.Slug} {
		if !contentFinite(m.Left, m.Bottom, m.Right, m.Top) || m.Left < 0 || m.Bottom < 0 || m.Right < 0 || m.Top < 0 {
			return nil, argErr("bleed and slug widths are finite and not negative")
		}
	}
	var marks PrinterMarks
	if s.Marks != nil {
		marks = s.Marks.resolved()
		if need := marks.MinimumSlug(); need > 0 {
			for _, v := range []float64{s.Slug.Left, s.Slug.Bottom, s.Slug.Right, s.Slug.Top} {
				if v < need {
					return nil, argErr("a slug of %v is smaller than the %v the marks need", v, need)
				}
			}
		}
	}
	mw := trimWidth + s.Bleed.Left + s.Bleed.Right + s.Slug.Left + s.Slug.Right
	mh := trimHeight + s.Bleed.Bottom + s.Bleed.Top + s.Slug.Bottom + s.Slug.Top
	p, err := w.openPage(mw, mh, s.Rotate)
	if err != nil {
		return nil, err
	}
	p.boxes["BleedBox"] = Rect{X0: s.Slug.Left, Y0: s.Slug.Bottom, X1: mw - s.Slug.Right, Y1: mh - s.Slug.Top}
	p.boxes["TrimBox"] = Rect{X0: s.Slug.Left + s.Bleed.Left, Y0: s.Slug.Bottom + s.Bleed.Bottom, X1: mw - s.Slug.Right - s.Bleed.Right, Y1: mh - s.Slug.Top - s.Bleed.Top}
	if s.Marks != nil && (marks.Crop || marks.Registration) {
		p.drawMarks(marks)
	}
	return p, nil
}

// drawMarks draws printer's marks into the page's content, as one artifact.
func (p *StreamPage) drawMarks(m PrinterMarks) {
	bleed, trim := p.boxes["BleedBox"], p.boxes["TrimBox"]
	p.Save()
	p.BeginArtifact(ArtifactPage, ArtifactSubtypeNone, nil)
	p.SetStrokeRegistration()
	p.SetLineWidth(m.LineWidth)
	line := func(x0, y0, x1, y1 float64) {
		p.MoveTo(x0, y0)
		p.LineTo(x1, y1)
		p.Stroke()
	}
	off, ln := m.Offset, m.Length
	if m.Crop {
		for _, cy := range []float64{trim.Y0, trim.Y1} {
			line(bleed.X0-off-ln, cy, bleed.X0-off, cy)
			line(bleed.X1+off, cy, bleed.X1+off+ln, cy)
		}
		for _, cx := range []float64{trim.X0, trim.X1} {
			line(cx, bleed.Y0-off-ln, cx, bleed.Y0-off)
			line(cx, bleed.Y1+off, cx, bleed.Y1+off+ln)
		}
	}
	if m.Registration {
		c := m.Circle
		cr := float64(c * 1.5)
		mx, my := contentHalf(trim.X0+trim.X1), contentHalf(trim.Y0+trim.Y1)
		for _, ctr := range [][2]float64{{bleed.X0 - off - contentHalf(cr), my}, {bleed.X1 + off + contentHalf(cr), my}, {mx, bleed.Y0 - off - contentHalf(cr)}, {mx, bleed.Y1 + off + contentHalf(cr)}} {
			p.Ellipse(ctr[0]-contentHalf(c), ctr[1]-contentHalf(c), c, c)
			p.Stroke()
			line(ctr[0]-contentHalf(cr), ctr[1], ctr[0]+contentHalf(cr), ctr[1])
			line(ctr[0], ctr[1]-contentHalf(cr), ctr[0], ctr[1]+contentHalf(cr))
		}
	}
	p.EndMarkedContent()
	p.Restore()
}

// setBox sets a page box before Commit.
func (p *StreamPage) setBox(name string, r Rect) error {
	if p.committed || p.done {
		return builderErr("the page is closed")
	}
	if !r.IsFinite() || rectNoArea(r) {
		return argErr("a page box needs a finite rectangle with an area")
	}
	p.boxes[name] = r
	return nil
}

// SetCropBox sets the page's CropBox, the region a viewer shows.
func (p *StreamPage) SetCropBox(r Rect) error { return p.setBox("CropBox", r) }

// SetTrimBox sets the page's TrimBox, the finished page size.
func (p *StreamPage) SetTrimBox(r Rect) error { return p.setBox("TrimBox", r) }

// SetBleedBox sets the page's BleedBox.
func (p *StreamPage) SetBleedBox(r Rect) error { return p.setBox("BleedBox", r) }

// SetArtBox sets the page's ArtBox, the meaningful content.
func (p *StreamPage) SetArtBox(r Rect) error { return p.setBox("ArtBox", r) }

// SetUserUnit sets /UserUnit, the size of a unit in 1/72 inch (PDF 1.6).
func (p *StreamPage) SetUserUnit(u float64) error {
	if p.committed || p.done {
		return builderErr("the page is closed")
	}
	if !(u > 0) || math.IsInf(u, 0) {
		return argErr("a user unit is positive")
	}
	p.userUnit = u
	return nil
}

// SetBoxColor sets how viewers outline a page box (/BoxColorInfo, ISO 32000-2
// 14.11.2.2): colour, line width, and a solid or dashed line with its dash
// array, as Page.SetBoxColor does for a read document. The media box has none;
// a colour component outside 0 to 1, or a negative or non-finite width or dash,
// is ErrArgument. A second call for the same box replaces the first.
func (p *StreamPage) SetBoxColor(box PageBox, c BoxColor) error {
	if p.committed || p.done {
		return builderErr("the page is closed")
	}
	if box != CropBox && box != BleedBox && box != TrimBox && box != ArtBox {
		return argErr("the %s has no colour information", box)
	}
	e, err := boxColorEntry(c)
	if err != nil {
		return err
	}
	for i := range p.boxColors {
		if p.boxColors[i].box == box {
			p.boxColors[i].entry = e
			return nil
		}
	}
	p.boxColors = append(p.boxColors, boxColorInfo{box, e})
	return nil
}

// SetBoxColorInfo is SetBoxColor for a solid line given as red, green, blue
// and width. Components outside 0 to 1 are clamped.
func (p *StreamPage) SetBoxColorInfo(box PageBox, r, g, b, lineWidth float64) error {
	if !contentFinite(r, g, b, lineWidth) {
		return argErr("a box colour needs a page box other than MediaBox and finite numbers")
	}
	return p.SetBoxColor(box, BoxColor{R: clamp01c(r), G: clamp01c(g), B: clamp01c(b), LineWidth: lineWidth})
}

// Close drops the page without writing it. The page's reference stays
// reserved and is left free in the file; pages begun before keep their numbers.
// A page with tagged content cannot be dropped.
func (p *StreamPage) Close() error {
	if p.committed || p.done {
		return nil
	}
	if p.hasPg {
		return builderErr("a page with tagged content must be committed")
	}
	p.done = true
	w := p.w
	if w.open == p {
		w.open = nil
		// The page leaves the tree: take it out of the pending leaf and the index.
		w.pageRefs = w.pageRefs[:len(w.pageRefs)-1]
		w.pageObjs = w.pageObjs[:len(w.pageObjs)-1]
		_ = w.leafKids.RemoveAt(w.leafKids.Len() - 1)
	}
	return nil
}

// Commit writes the page: its content stream, its annotations and its page
// object. Open Save levels and marked-content sequences are closed first. It
// returns the first error a call recorded, in which case the page is dropped.
func (p *StreamPage) Commit() error {
	if p.committed {
		return builderErr("the page is already committed")
	}
	if p.done {
		if p.err != nil {
			return p.err
		}
		return builderErr("the page is closed")
	}
	if p.err != nil {
		err := p.err
		if !p.hasPg {
			_ = p.Close()
		}
		p.done = true
		return err
	}
	p.closeOpen()
	p.done = true
	return p.w.commitPage(p)
}

func (w *DocumentWriter) commitPage(p *StreamPage) error {
	res := p.resourceDict()
	if err := w.check(); err != nil {
		return err
	}
	cref, err := w.alloc()
	if err != nil {
		return err
	}
	cdict := NewDict()
	content := p.ContentBuilder.w.buf
	compress := w.cfg.compress && len(content) > 0
	if compress {
		cdict.set("Filter", Name("FlateDecode"))
	}
	pd := NewDict()
	pd.set("Type", Name("Page"))
	pd.set("Parent", w.leaf)
	pd.set("MediaBox", NewArray(Int(0), Int(0), numObject(p.width), numObject(p.height)))
	for _, name := range []string{"CropBox", "BleedBox", "TrimBox", "ArtBox"} {
		if r, ok := p.boxes[name]; ok {
			pd.set(name, NewArray(numObject(r.X0), numObject(r.Y0), numObject(r.X1), numObject(r.Y1)))
		}
	}
	if p.userUnit > 0 && p.userUnit != 1 {
		pd.set("UserUnit", numObject(p.userUnit))
	}
	if p.rotate != 0 {
		pd.set("Rotate", Int(p.rotate))
	}
	if len(p.boxColors) > 0 {
		bc := NewDict()
		for _, c := range p.boxColors {
			bc.set(c.box.String(), c.entry)
		}
		pd.set("BoxColorInfo", bc)
	}
	pd.set("Resources", res)
	pd.set("Contents", cref)
	if len(p.annots) > 0 {
		a := NewArray()
		for _, r := range p.annots {
			a.push(r)
		}
		pd.set("Annots", a)
	}
	if p.spKey >= 0 {
		pd.set("StructParents", Int(p.spKey))
		pd.set("Tabs", Name("S"))
	}
	if compress {
		// Compress beside the page that follows; drain writes the result in order. With one
		// processor the page is compressed here, but queued all the same: the order of the
		// objects in the file must not depend on the number of processors.
		ch := make(chan []byte, 1)
		if runtime.GOMAXPROCS(0) > 1 {
			go func() {
				ch <- deflate.ZlibFast(content)
				putPageBuf(content)
			}()
		} else {
			ch <- deflate.ZlibFast(content)
			putPageBuf(content)
		}
		w.pending = append(w.pending, &pendingPage{cref: cref, dict: cdict, data: ch, page: p.ref, pageDc: pd})
		for len(w.pending) > maxPendingPages {
			w.drainOne()
		}
	} else {
		if err := w.writeObject(cref, &Stream{dict: cdict, data: content}); err != nil {
			return err
		}
		if err := w.writeObject(p.ref, pd); err != nil {
			return err
		}
	}
	p.committed = true
	if w.open == p {
		w.open = nil
	}
	return nil
}

// ---- links ---------------------------------------------------------------------------------------------

// AddLink adds a link annotation over area that opens a URI. element, when
// not nil, is the structure element (of type Link) the annotation belongs to,
// tied with an object reference (ISO 32000-2 14.7.5.3); description is the
// annotation's /Contents, an alternate description for assistive technology.
func (p *StreamPage) AddLink(area Rect, uri string, element *StructNode, description string) error {
	a := NewDict()
	act := NewDict()
	act.set("S", Name("URI"))
	act.set("URI", String(uri))
	a.set("A", act)
	return p.addLink(area, a, element, description)
}

// AddLinkToDestination adds a link annotation that goes to a named
// destination, which may be defined before or after the link.
func (p *StreamPage) AddLinkToDestination(area Rect, destination string, element *StructNode, description string) error {
	a := NewDict()
	a.set("Dest", TextString(destination))
	return p.addLink(area, a, element, description)
}

func (p *StreamPage) addLink(area Rect, a *Dict, element *StructNode, description string) error {
	if p.committed || p.done {
		return builderErr("the page is closed")
	}
	if !area.IsFinite() {
		return argErr("a link area is not finite")
	}
	if element != nil && element.w != p.w {
		return argErr("the structure element belongs to another writer")
	}
	a.set("Type", Name("Annot"))
	a.set("Subtype", Name("Link"))
	a.set("Rect", NewArray(numObject(area.X0), numObject(area.Y0), numObject(area.X1), numObject(area.Y1)))
	a.set("Border", NewArray(Int(0), Int(0), Int(0)))
	if description != "" {
		a.set("Contents", TextString(description))
	}
	a.set("F", Int(4))
	if element != nil {
		if element.ended {
			return builderErr("the structure element has ended")
		}
		key := p.w.nextStructParent()
		a.set("StructParent", Int(key))
		p.w.parent[key] = element.ref
		a.set("P", p.ref)
		ref, err := p.w.emit(a)
		if err != nil {
			return err
		}
		o := NewDict()
		o.set("Type", Name("OBJR"))
		o.set("Obj", ref)
		o.set("Pg", p.ref)
		element.kids = append(element.kids, o)
		p.annots = append(p.annots, ref)
		return nil
	}
	a.set("P", p.ref)
	ref, err := p.w.emit(a)
	if err != nil {
		return err
	}
	p.annots = append(p.annots, ref)
	return nil
}

// nextStructParent hands out a /StructParents key.
func (w *DocumentWriter) nextStructParent() int {
	k := w.nextSP
	w.nextSP++
	w.spOrder = append(w.spOrder, k)
	return k
}
