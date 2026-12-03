package onepdf

import (
	"math"
	"strconv"
	"strings"
	"sync"
)

// Page geometry editing: boxes, rotation, user unit, box colours and print geometry (ISO 32000-2 7.7.3.3,
// 14.11.2). Every setter writes on the page itself; an inherited value is overridden, the page tree node
// is not changed. Each needs a document opened with WithEditing.

func (p *Page) pageopsEditable() error {
	if p.doc == nil {
		return editErr("the page belongs to no document")
	}
	return p.doc.editCheck(p.doc.newest)
}

// pageopsRefresh brings the page's cached values in line with its dictionary after an edit.
func (p *Page) pageopsRefresh() {
	d := p.dict
	p.inhMedia, p.inhCrop, p.inhRotate, p.inhRes = pageopsInherit(d, "MediaBox"), pageopsInherit(d, "CropBox"), pageopsInherit(d, "Rotate"), pageopsInherit(d, "Resources")
	p.geoOnce = sync.Once{}
}

// pageopsInherit reads an inheritable entry as the page tree gives it: the page's own, else the nearest ancestor's.
func pageopsInherit(d *Dict, key string) Object {
	for hops := 0; d != nil && hops < 64; hops++ {
		if d.Has(key) {
			return d.Raw(key)
		}
		d = d.Dict("Parent")
	}
	return nil
}

func pageopsAncestorHas(d *Dict, key string) bool {
	return pageopsInherit(d.Dict("Parent"), key) != nil
}

func pageopsRectArray(r Rect) *Array {
	return NewArray(numObject(r.Left), numObject(r.Bottom), numObject(r.Right), numObject(r.Top))
}

// normalRect orders the corners of r; it fails for a rectangle that is not finite or has no area.
func normalRect(r Rect) (Rect, error) {
	if !r.IsFinite() {
		return r, argErr("a page box needs four finite numbers")
	}
	if r.Left > r.Right {
		r.Left, r.Right = r.Right, r.Left
	}
	if r.Bottom > r.Top {
		r.Bottom, r.Top = r.Top, r.Bottom
	}
	if !(r.Right > r.Left) || !(r.Top > r.Bottom) {
		return r, argErr("a page box needs an area")
	}
	return r, nil
}

// SetBox sets one of the page's boxes. Any two opposite corners are accepted. A rectangle that is not
// finite or has no area is ErrArgument and nothing changes. Setting the media box also clips the page's
// own crop, bleed, trim and art boxes to it and removes one that no longer overlaps it, so what is
// stored matches what a reader reports.
func (p *Page) SetBox(b PageBox, r Rect) error {
	if err := p.pageopsEditable(); err != nil {
		return err
	}
	if b < CropBox || b > ArtBox {
		return argErr("unknown page box %d", int(b))
	}
	r, err := normalRect(r)
	if err != nil {
		return err
	}
	if err := p.dict.Put(b.String(), pageopsRectArray(r)); err != nil {
		return err
	}
	if b == MediaBox {
		for _, o := range [...]PageBox{CropBox, BleedBox, TrimBox, ArtBox} {
			a := p.dict.Array(o.String())
			if a == nil {
				continue
			}
			ob, ok := rectFrom(a)
			if !ok {
				continue
			}
			if c, ok := ob.Intersect(r); !ok {
				if err := p.dict.Remove(o.String()); err != nil {
					return err
				}
			} else if c != ob {
				if err := p.dict.Put(o.String(), pageopsRectArray(c)); err != nil {
					return err
				}
			}
		}
	}
	p.pageopsRefresh()
	return nil
}

// ClearBox returns a box to its default: the crop box to the media box, the others to the crop box. A
// crop box the page inherits is overridden on the page with the media box. The media box has no default,
// so clearing it is ErrArgument.
func (p *Page) ClearBox(b PageBox) error {
	if err := p.pageopsEditable(); err != nil {
		return err
	}
	switch b {
	case MediaBox:
		return argErr("the media box cannot be cleared")
	case CropBox:
		if pageopsAncestorHas(p.dict, "CropBox") {
			if err := p.dict.Put("CropBox", pageopsRectArray(p.MediaBox())); err != nil {
				return err
			}
		} else if err := p.dict.Remove("CropBox"); err != nil {
			return err
		}
	case BleedBox, TrimBox, ArtBox:
		if err := p.dict.Remove(b.String()); err != nil {
			return err
		}
	default:
		return argErr("unknown page box %d", int(b))
	}
	p.pageopsRefresh()
	return nil
}

// SetRotate sets the page's clockwise rotation in degrees. It must be a multiple of 90; negative values
// and values over 360 are normalised to 0, 90, 180 or 270. Anything else is ErrArgument.
func (p *Page) SetRotate(degrees int) error {
	if err := p.pageopsEditable(); err != nil {
		return err
	}
	deg, ok := pageopsQuarter(degrees)
	if !ok {
		return argErr("rotation %d is not a multiple of 90", degrees)
	}
	if err := p.dict.Put("Rotate", Int(deg)); err != nil {
		return err
	}
	p.pageopsRefresh()
	return nil
}

// ClearRotate returns the page to no rotation: its own /Rotate is removed, and a rotation inherited from
// the page tree is overridden with 0.
func (p *Page) ClearRotate() error {
	if err := p.pageopsEditable(); err != nil {
		return err
	}
	if pageopsAncestorHas(p.dict, "Rotate") {
		if err := p.dict.Put("Rotate", Int(0)); err != nil {
			return err
		}
	} else if err := p.dict.Remove("Rotate"); err != nil {
		return err
	}
	p.pageopsRefresh()
	return nil
}

func pageopsQuarter(degrees int) (int, bool) {
	if degrees%90 != 0 {
		return 0, false
	}
	n := degrees % 360
	if n < 0 {
		n += 360
	}
	return n, true
}

// SetUserUnit sets /UserUnit, the size of a default user space unit in 1/72 inch (ISO 32000-2 Table 31).
// It must be finite and positive, else ErrArgument. The document's version is raised to 1.6.
func (p *Page) SetUserUnit(u float64) error {
	if err := p.pageopsEditable(); err != nil {
		return err
	}
	if !(u > 0) || math.IsInf(u, 0) {
		return argErr("a user unit must be finite and positive")
	}
	if err := p.dict.Put("UserUnit", numObject(u)); err != nil {
		return err
	}
	if err := p.doc.pageopsRaiseVersion("1.6"); err != nil {
		return err
	}
	p.pageopsRefresh()
	return nil
}

// ClearUserUnit removes /UserUnit: a unit is 1/72 inch again.
func (p *Page) ClearUserUnit() error {
	if err := p.pageopsEditable(); err != nil {
		return err
	}
	if err := p.dict.Remove("UserUnit"); err != nil {
		return err
	}
	p.pageopsRefresh()
	return nil
}

// SetBoxColor sets how a viewer outlines the crop, bleed, trim or art box (ISO 32000-2 14.11.2.2).
// The media box has none, and colours outside 0 to 1 or a negative or non-finite line width are ErrArgument.
func (p *Page) SetBoxColor(b PageBox, c BoxColor) error {
	if err := p.pageopsEditable(); err != nil {
		return err
	}
	if b != CropBox && b != BleedBox && b != TrimBox && b != ArtBox {
		return argErr("the %s has no colour information", b)
	}
	for _, v := range [...]float64{c.R, c.G, c.B} {
		if !(v >= 0 && v <= 1) {
			return argErr("a box colour component must be between 0 and 1")
		}
	}
	if !(c.LineWidth >= 0) || math.IsInf(c.LineWidth, 0) {
		return argErr("a box line width must be finite and not negative")
	}
	e := NewDict()
	e.Set("C", NewArray(numObject(c.R), numObject(c.G), numObject(c.B)))
	e.Set("W", numObject(c.LineWidth))
	if c.Style == BoxDashed {
		e.Set("S", Name("D"))
		dash := NewArray()
		for _, v := range c.Dash {
			if !(v >= 0) || math.IsInf(v, 0) {
				return argErr("a dash length must be finite and not negative")
			}
			dash.Append(numObject(v))
		}
		if dash.Len() > 0 {
			e.Set("D", dash)
		}
	} else {
		e.Set("S", Name("S"))
	}
	info := p.dict.Dict("BoxColorInfo")
	if info == nil {
		if err := p.dict.Put("BoxColorInfo", NewDict()); err != nil {
			return err
		}
		info = p.dict.Dict("BoxColorInfo")
	}
	if err := info.Put(b.String(), e); err != nil {
		return err
	}
	p.pageopsRefresh()
	return nil
}

// ClearBoxColor removes the page's colour information for a box.
func (p *Page) ClearBoxColor(b PageBox) error {
	if err := p.pageopsEditable(); err != nil {
		return err
	}
	if info := p.dict.Dict("BoxColorInfo"); info != nil {
		if err := info.Remove(b.String()); err != nil {
			return err
		}
	}
	p.pageopsRefresh()
	return nil
}

// RotatePage adds degrees (a multiple of 90, any sign) to the rotation of the page at index. A page
// whose rotation is inherited gets its own value. An index out of range or a rotation that is not a
// multiple of 90 is ErrArgument.
func (d *Document) RotatePage(index, degrees int) error {
	p, err := d.pageopsPage(index)
	if err != nil {
		return err
	}
	if degrees%90 != 0 {
		return argErr("rotation %d is not a multiple of 90", degrees)
	}
	return p.SetRotate(p.Rotate() + degrees%360)
}

// SetPageRotation sets the rotation of the page at index (see Page.SetRotate).
func (d *Document) SetPageRotation(index, degrees int) error {
	p, err := d.pageopsPage(index)
	if err != nil {
		return err
	}
	return p.SetRotate(degrees)
}

func (d *Document) pageopsPage(index int) (*Page, error) {
	if err := d.editCheck(d.newest); err != nil {
		return nil, err
	}
	p, err := d.Page(index)
	if err != nil {
		return nil, argErr("page index %d out of range 0..%d", index, d.PageCount()-1)
	}
	return p, nil
}

// ---- print geometry -----------------------------------------------------------------------------

// Margins are widths on the four sides of a rectangle, in points.
type Margins struct {
	Left, Bottom, Right, Top float64
}

// UniformMargins is the same width on every side.
func UniformMargins(w float64) Margins { return Margins{w, w, w, w} }

func (m Margins) valid() bool {
	for _, v := range [...]float64{m.Left, m.Bottom, m.Right, m.Top} {
		if !(v >= 0) || math.IsInf(v, 0) {
			return false
		}
	}
	return true
}

func (m Margins) grow(r Rect) Rect {
	return Rect{r.Left - m.Left, r.Bottom - m.Bottom, r.Right + m.Right, r.Top + m.Top}
}

// PrinterMarks asks for printer's marks drawn in the slug (ISO 32000-2 14.11.3 names them; they are drawn
// as content). Crop marks are a horizontal and a vertical line at each trim corner, reaching away from the
// page; registration marks are a circle with a cross hair centred on each side's trim edge. All of it lies
// in the slug, Offset away from the bleed box, in registration colour (a /Separation /All colour space),
// as one artifact of type Page, so tagged output and PDF/UA ignore it.
type PrinterMarks struct {
	// Crop and Registration switch the two kinds on.
	Crop, Registration bool
	// Length is the length of a crop mark; the default is 15 pt.
	Length float64
	// RegistrationSize is the diameter of a registration mark; the default is 12 pt.
	RegistrationSize float64
	// LineWidth is the stroke width; the default is 0.25 pt.
	LineWidth float64
	// Offset is the gap between the bleed box and a mark; the default is 3 pt.
	Offset float64
}

func (m PrinterMarks) defaults() PrinterMarks {
	if m.Length <= 0 {
		m.Length = 15
	}
	if m.RegistrationSize <= 0 {
		m.RegistrationSize = 12
	}
	if m.LineWidth <= 0 {
		m.LineWidth = 0.25
	}
	if m.Offset <= 0 {
		m.Offset = 3
	}
	return m
}

// MinimumSlug is the slug width every side needs for the marks: the gap, the longest mark and half the
// line width (18.125 pt with the defaults and both kinds on). A kind that is off needs no room.
func (m PrinterMarks) MinimumSlug() float64 {
	m = m.defaults()
	longest := 0.0
	if m.Crop {
		longest = m.Length
	}
	if m.Registration {
		longest = max(longest, m.RegistrationSize)
	}
	if longest == 0 {
		return 0
	}
	return m.Offset + longest + float64(m.LineWidth/2)
}

func (m *PrinterMarks) active() bool { return m != nil && (m.Crop || m.Registration) }

func (m *PrinterMarks) check(slug Margins) error {
	if !m.active() {
		return nil
	}
	for _, v := range [...]float64{m.Length, m.RegistrationSize, m.LineWidth, m.Offset} {
		if v < 0 || math.IsInf(v, 0) || math.IsNaN(v) {
			return argErr("printer's mark sizes must be finite and not negative")
		}
	}
	need := m.MinimumSlug()
	if min(slug.Left, slug.Bottom, slug.Right, slug.Top) < need {
		return argErr("a slug of at least %s pt is needed for the marks", strconv.FormatFloat(need, 'f', -1, 64))
	}
	return nil
}

// SetPrintGeometry sets up a page for printing: the trim box is trim, the bleed box is the trim box grown
// by bleed, and the media box is the bleed box grown by slug, the room outside the bleed for marks and job
// information. The crop box is cleared, not set to the bleed box: the crop box is what a viewer displays and
// prints (14.11.2.2), and it would hide the slug. Content keeps its coordinates. With marks, they are
// added over the page's content as separate streams.
//
// trim must be finite with an area, bleed and slug finite and not negative, and a slug must be at least
// marks.MinimumSlug() on every side when marks are asked for; else ErrArgument and nothing changes.
func (p *Page) SetPrintGeometry(trim Rect, bleed, slug Margins, marks *PrinterMarks) error {
	if err := p.pageopsEditable(); err != nil {
		return err
	}
	if err := p.pageopsCheckGeometry(trim, bleed, slug, marks); err != nil {
		return err
	}
	return p.pageopsApplyGeometry(trim, bleed, slug, marks)
}

func (p *Page) pageopsCheckGeometry(trim Rect, bleed, slug Margins, marks *PrinterMarks) error {
	if _, err := normalRect(trim); err != nil {
		return err
	}
	if !bleed.valid() || !slug.valid() {
		return argErr("bleed and slug must be finite and not negative")
	}
	return marks.check(slug)
}

func (p *Page) pageopsApplyGeometry(trim Rect, bleed, slug Margins, marks *PrinterMarks) error {
	trim, _ = normalRect(trim)
	bl := bleed.grow(trim)
	media := slug.grow(bl)
	if err := p.dict.Put("MediaBox", pageopsRectArray(media)); err != nil {
		return err
	}
	if err := p.dict.Put("BleedBox", pageopsRectArray(bl)); err != nil {
		return err
	}
	if err := p.dict.Put("TrimBox", pageopsRectArray(trim)); err != nil {
		return err
	}
	p.pageopsRefresh()
	if err := p.ClearBox(CropBox); err != nil {
		return err
	}
	if marks.active() {
		return p.pageopsDrawMarks(trim, bl, marks.defaults())
	}
	return nil
}

// SetPrintGeometry applies Page.SetPrintGeometry to every page, keeping the trim box each page reports.
// Nothing changes when the arguments are refused.
func (d *Document) SetPrintGeometry(bleed, slug Margins, marks *PrinterMarks) error {
	if err := d.editCheck(d.newest); err != nil {
		return err
	}
	if !bleed.valid() || !slug.valid() {
		return argErr("bleed and slug must be finite and not negative")
	}
	if err := marks.check(slug); err != nil {
		return err
	}
	for _, p := range d.pagesFlat().pages {
		if err := p.pageopsApplyGeometry(p.TrimBox(), bleed, slug, marks); err != nil {
			return err
		}
	}
	return nil
}

// pageopsDrawMarks adds the printer's marks to the page's content.
func (p *Page) pageopsDrawMarks(trim, bl Rect, m PrinterMarks) error {
	d := p.doc
	var b strings.Builder
	num := func(v float64) string {
		s := strconv.FormatFloat(v, 'f', 4, 64)
		s = strings.TrimRight(strings.TrimRight(s, "0"), ".")
		if s == "" || s == "-0" {
			return "0"
		}
		return s
	}
	line := func(x0, y0, x1, y1 float64) {
		b.WriteString(num(x0) + " " + num(y0) + " m " + num(x1) + " " + num(y1) + " l S\n")
	}
	// The resources: a colour space of its own on the page.
	res := p.dict.Dict("Resources")
	if res == nil || !p.dict.Has("Resources") {
		var cp *Dict
		if res != nil {
			c, err := editClone(res)
			if err != nil {
				return err
			}
			cp = c.(*Dict)
		} else {
			cp = NewDict()
		}
		if err := p.dict.Put("Resources", cp); err != nil {
			return err
		}
		res = p.dict.Dict("Resources")
	}
	if res.Dict("ColorSpace") == nil {
		if err := res.Put("ColorSpace", NewDict()); err != nil {
			return err
		}
	}
	cs := res.Dict("ColorSpace")
	name := "RegAll"
	for k := 2; cs.Has(name); k++ {
		name = "RegAll" + strconv.Itoa(k)
	}
	fn := NewDict()
	fn.Set("FunctionType", Int(2))
	fn.Set("Domain", NewArray(Int(0), Int(1)))
	fn.Set("C0", NewArray(Int(1)))
	fn.Set("C1", NewArray(Int(0)))
	fn.Set("N", Int(1))
	if err := cs.Put(name, NewArray(Name("Separation"), Name("All"), Name("DeviceGray"), fn)); err != nil {
		return err
	}
	b.WriteString("/Artifact <</Type /Page>> BDC\n/" + name + " CS /" + name + " cs 1 SCN 1 scn\n")
	b.WriteString(num(m.LineWidth) + " w\n")
	if m.Crop {
		o, l := m.Offset, m.Length
		for _, x := range [...]struct{ t, edge, dir float64 }{{trim.Left, bl.Left, -1}, {trim.Right, bl.Right, 1}} {
			for _, y := range [...]float64{trim.Bottom, trim.Top} {
				line(x.edge+float64(x.dir*o), y, x.edge+float64(x.dir*(o+l)), y)
			}
		}
		for _, y := range [...]struct{ t, edge, dir float64 }{{trim.Bottom, bl.Bottom, -1}, {trim.Top, bl.Top, 1}} {
			for _, x := range [...]float64{trim.Left, trim.Right} {
				line(x, y.edge+float64(y.dir*o), x, y.edge+float64(y.dir*(o+l)))
			}
		}
	}
	if m.Registration {
		r := float64(m.RegistrationSize / 2)
		cx, cy := (trim.Left+trim.Right)/2, (trim.Bottom+trim.Top)/2
		centres := [...][2]float64{
			{bl.Left - m.Offset - r, cy}, {bl.Right + m.Offset + r, cy},
			{cx, bl.Bottom - m.Offset - r}, {cx, bl.Top + m.Offset + r},
		}
		const k = 0.5522847498
		for _, c := range centres {
			x, y := c[0], c[1]
			b.WriteString(num(x+r) + " " + num(y) + " m\n")
			b.WriteString(num(x+r) + " " + num(y+float64(k*r)) + " " + num(x+float64(k*r)) + " " + num(y+r) + " " + num(x) + " " + num(y+r) + " c\n")
			b.WriteString(num(x-float64(k*r)) + " " + num(y+r) + " " + num(x-r) + " " + num(y+float64(k*r)) + " " + num(x-r) + " " + num(y) + " c\n")
			b.WriteString(num(x-r) + " " + num(y-float64(k*r)) + " " + num(x-float64(k*r)) + " " + num(y-r) + " " + num(x) + " " + num(y-r) + " c\n")
			b.WriteString(num(x+float64(k*r)) + " " + num(y-r) + " " + num(x+r) + " " + num(y-float64(k*r)) + " " + num(x+r) + " " + num(y) + " c S\n")
			line(x-r, y, x+r, y)
			line(x, y-r, x, y+r)
		}
	}
	b.WriteString("EMC\n")
	mk := NewStream(NewDict(), nil)
	if err := mk.SetData([]byte("Q\nq\n"+b.String()+"Q\n"), true); err != nil {
		return err
	}
	pre := NewStream(NewDict(), nil)
	if err := pre.SetData([]byte("q\n"), false); err != nil {
		return err
	}
	preRef, err := d.AddObject(pre)
	if err != nil {
		return err
	}
	mkRef, err := d.AddObject(mk)
	if err != nil {
		return err
	}
	out := NewArray(preRef)
	switch c := p.dict.Raw("Contents").(type) {
	case nil:
	case Ref:
		if arr, ok := d.Resolve(c).(*Array); ok {
			for i := 0; i < arr.Len(); i++ {
				out.Append(arr.Raw(i))
			}
		} else {
			out.Append(c)
		}
	case *Array:
		for i := 0; i < c.Len(); i++ {
			out.Append(c.Raw(i))
		}
	}
	out.Append(mkRef)
	return p.dict.Put("Contents", out)
}
