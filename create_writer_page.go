package onepdf

import (
	"math"
)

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
	spKey     int // StructParents key, or -1
	hasPg     bool
	committed bool
}

type boxColorInfo struct {
	box     PageBox
	r, g, b float64
	width   float64
	dash    []float64 // a dashed outline, or nil for a solid one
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
		return nil, editErr("a page is still open: commit or close it first")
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
	w.pageRefs = append(w.pageRefs, ref)
	w.pageObjs = append(w.pageObjs, height)
	w.leafKids.Append(ref)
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
	d.Set("Type", Name("Pages"))
	d.Set("Parent", w.root)
	d.Set("Kids", w.leafKids)
	d.Set("Count", Int(w.leafKids.Len()))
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
	p.boxes["BleedBox"] = Rect{Left: s.Slug.Left, Bottom: s.Slug.Bottom, Right: mw - s.Slug.Right, Top: mh - s.Slug.Top}
	p.boxes["TrimBox"] = Rect{Left: s.Slug.Left + s.Bleed.Left, Bottom: s.Slug.Bottom + s.Bleed.Bottom, Right: mw - s.Slug.Right - s.Bleed.Right, Top: mh - s.Slug.Top - s.Bleed.Top}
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
		for _, cy := range []float64{trim.Bottom, trim.Top} {
			line(bleed.Left-off-ln, cy, bleed.Left-off, cy)
			line(bleed.Right+off, cy, bleed.Right+off+ln, cy)
		}
		for _, cx := range []float64{trim.Left, trim.Right} {
			line(cx, bleed.Bottom-off-ln, cx, bleed.Bottom-off)
			line(cx, bleed.Top+off, cx, bleed.Top+off+ln)
		}
	}
	if m.Registration {
		c := m.Circle
		cr := float64(c * 1.5)
		mx, my := contentHalf(trim.Left+trim.Right), contentHalf(trim.Bottom+trim.Top)
		for _, ctr := range [][2]float64{{bleed.Left - off - contentHalf(cr), my}, {bleed.Right + off + contentHalf(cr), my}, {mx, bleed.Bottom - off - contentHalf(cr)}, {mx, bleed.Top + off + contentHalf(cr)}} {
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
		return editErr("the page is closed")
	}
	if !r.IsFinite() || r.IsEmpty() {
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
		return editErr("the page is closed")
	}
	if !(u > 0) || math.IsInf(u, 0) {
		return argErr("a user unit is positive")
	}
	p.userUnit = u
	return nil
}

// SetBoxColorInfo sets how viewers outline a page box (/BoxColorInfo, ISO
// 32000-2 14.11.2.2): the colour as red, green and blue and the line width.
func (p *StreamPage) SetBoxColorInfo(box PageBox, r, g, b, lineWidth float64) error {
	if p.committed || p.done {
		return editErr("the page is closed")
	}
	if box == MediaBox || box < CropBox || box > ArtBox || !contentFinite(r, g, b, lineWidth) {
		return argErr("a box colour needs a page box other than MediaBox and finite numbers")
	}
	p.boxColors = append(p.boxColors, boxColorInfo{box: box, r: clamp01c(r), g: clamp01c(g), b: clamp01c(b), width: lineWidth})
	return nil
}

// SetBoxColorDash makes viewers outline a box whose colour SetBoxColorInfo
// set with a dashed line (/S /D with the dash array, ISO 32000-2 Table 366).
// The dash lengths are finite and not negative, and not all zero.
func (p *StreamPage) SetBoxColorDash(box PageBox, dash []float64) error {
	sum := 0.0
	for _, d := range dash {
		if !contentFinite(d) || d < 0 {
			return argErr("a dash length is finite and not negative")
		}
		sum += d
	}
	if len(dash) == 0 || sum == 0 {
		return argErr("a dash pattern needs a length above zero")
	}
	for i := range p.boxColors {
		if p.boxColors[i].box == box {
			p.boxColors[i].dash = append([]float64(nil), dash...)
			return nil
		}
	}
	return argErr("set the box colour with SetBoxColorInfo first")
}

// Close drops the page without writing it. The page's reference stays
// reserved and is left free in the file; pages begun before keep their numbers.
// A page with tagged content cannot be dropped.
func (p *StreamPage) Close() error {
	if p.committed || p.done {
		return nil
	}
	if p.hasPg {
		return editErr("a page with tagged content must be committed")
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
		return editErr("the page is already committed")
	}
	if p.done {
		if p.err != nil {
			return p.err
		}
		return editErr("the page is closed")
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
	var cref Ref
	body := p.w.contentStream(NewDict(), p.ContentBuilder.w.buf)
	cref, err := w.emit(body)
	if err != nil {
		return err
	}
	pd := NewDict()
	pd.Set("Type", Name("Page"))
	pd.Set("Parent", w.leaf)
	pd.Set("MediaBox", NewArray(Int(0), Int(0), numObject(p.width), numObject(p.height)))
	for _, name := range []string{"CropBox", "BleedBox", "TrimBox", "ArtBox"} {
		if r, ok := p.boxes[name]; ok {
			pd.Set(name, NewArray(numObject(r.Left), numObject(r.Bottom), numObject(r.Right), numObject(r.Top)))
		}
	}
	if p.userUnit > 0 && p.userUnit != 1 {
		pd.Set("UserUnit", numObject(p.userUnit))
	}
	if p.rotate != 0 {
		pd.Set("Rotate", Int(p.rotate))
	}
	if len(p.boxColors) > 0 {
		bc := NewDict()
		for _, c := range p.boxColors {
			e := NewDict()
			e.Set("C", NewArray(Real(c.r), Real(c.g), Real(c.b)))
			e.Set("W", numObject(c.width))
			if len(c.dash) > 0 {
				e.Set("S", Name("D"))
				da := NewArray()
				for _, d := range c.dash {
					da.Append(numObject(d))
				}
				e.Set("D", da)
			}
			bc.Set(c.box.String(), e)
		}
		pd.Set("BoxColorInfo", bc)
	}
	pd.Set("Resources", res)
	pd.Set("Contents", cref)
	if len(p.annots) > 0 {
		a := NewArray()
		for _, r := range p.annots {
			a.Append(r)
		}
		pd.Set("Annots", a)
	}
	if p.spKey >= 0 {
		pd.Set("StructParents", Int(p.spKey))
		pd.Set("Tabs", Name("S"))
	}
	if err := w.writeObject(p.ref, pd); err != nil {
		return err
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
	act.Set("S", Name("URI"))
	act.Set("URI", String(uri))
	a.Set("A", act)
	return p.addLink(area, a, element, description)
}

// AddLinkToDestination adds a link annotation that goes to a named
// destination, which may be defined before or after the link.
func (p *StreamPage) AddLinkToDestination(area Rect, destination string, element *StructNode, description string) error {
	a := NewDict()
	a.Set("Dest", TextString(destination))
	return p.addLink(area, a, element, description)
}

func (p *StreamPage) addLink(area Rect, a *Dict, element *StructNode, description string) error {
	if p.committed || p.done {
		return editErr("the page is closed")
	}
	if !area.IsFinite() {
		return argErr("a link area is not finite")
	}
	if element != nil && element.w != p.w {
		return argErr("the structure element belongs to another writer")
	}
	a.Set("Type", Name("Annot"))
	a.Set("Subtype", Name("Link"))
	a.Set("Rect", NewArray(numObject(area.Left), numObject(area.Bottom), numObject(area.Right), numObject(area.Top)))
	a.Set("Border", NewArray(Int(0), Int(0), Int(0)))
	if description != "" {
		a.Set("Contents", TextString(description))
	}
	a.Set("F", Int(4))
	if element != nil {
		if element.ended {
			return editErr("the structure element has ended")
		}
		key := p.w.nextStructParent()
		a.Set("StructParent", Int(key))
		p.w.parent[key] = element.ref
		a.Set("P", p.ref)
		ref, err := p.w.emit(a)
		if err != nil {
			return err
		}
		o := NewDict()
		o.Set("Type", Name("OBJR"))
		o.Set("Obj", ref)
		o.Set("Pg", p.ref)
		element.kids = append(element.kids, o)
		p.annots = append(p.annots, ref)
		return nil
	}
	a.Set("P", p.ref)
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
