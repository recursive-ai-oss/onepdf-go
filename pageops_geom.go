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
	return NewArray(numObject(r.X0), numObject(r.Y0), numObject(r.X1), numObject(r.Y1))
}

// normalRect orders the corners of r; it fails for a rectangle that is not finite or has no area.
func normalRect(r Rect) (Rect, error) {
	if !r.IsFinite() {
		return r, argErr("a page box needs four finite numbers")
	}
	if r.X0 > r.X1 {
		r.X0, r.X1 = r.X1, r.X0
	}
	if r.Y0 > r.Y1 {
		r.Y0, r.Y1 = r.Y1, r.Y0
	}
	if !(r.X1 > r.X0) || !(r.Y1 > r.Y0) {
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
	if !knownBox(b) {
		return argErr("unknown page box %q", string(b))
	}
	r, err := normalRect(r)
	if err != nil {
		return err
	}
	if err := p.dict.Set(b.String(), pageopsRectArray(r)); err != nil {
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
			if c, ok := rectOverlap(ob, r); !ok {
				if err := p.dict.Delete(o.String()); err != nil {
					return err
				}
			} else if c != ob {
				if err := p.dict.Set(o.String(), pageopsRectArray(c)); err != nil {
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
			if err := p.dict.Set("CropBox", pageopsRectArray(p.MediaBox())); err != nil {
				return err
			}
		} else if err := p.dict.Delete("CropBox"); err != nil {
			return err
		}
	case BleedBox, TrimBox, ArtBox:
		if err := p.dict.Delete(b.String()); err != nil {
			return err
		}
	default:
		return argErr("unknown page box %q", string(b))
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
	d := p.doc
	// /Rotate plays no part in deciding what is a page, so the flattened tree stays as it is and only
	// this page's cached values are refreshed. Rebuilding the tree after every page of a loop that
	// rotates them all made that loop quadratic.
	err := d.pageopsHold(func() error { return p.dict.Set("Rotate", Int(deg)) })
	if err != nil {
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
	err := p.doc.pageopsHold(func() error {
		if pageopsAncestorHas(p.dict, "Rotate") {
			return p.dict.Set("Rotate", Int(0))
		}
		return p.dict.Delete("Rotate")
	})
	if err != nil {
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
	if err := p.dict.Set("UserUnit", numObject(u)); err != nil {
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
	if err := p.dict.Delete("UserUnit"); err != nil {
		return err
	}
	p.pageopsRefresh()
	return nil
}

// boxColorEntry builds one /BoxColorInfo entry (ISO 32000-2 14.11.2.2, Table 363) from c.
func boxColorEntry(c BoxColor) (*Dict, error) {
	for _, v := range [...]float64{c.R, c.G, c.B} {
		if !(v >= 0 && v <= 1) {
			return nil, argErr("a box colour component must be between 0 and 1")
		}
	}
	if !(c.LineWidth >= 0) || math.IsInf(c.LineWidth, 0) {
		return nil, argErr("a box line width must be finite and not negative")
	}
	e := NewDict()
	e.set("C", NewArray(numObject(c.R), numObject(c.G), numObject(c.B)))
	e.set("W", numObject(c.LineWidth))
	if c.Style == BoxDashed {
		e.set("S", Name("D"))
		dash := NewArray()
		for _, v := range c.Dash {
			if !(v >= 0) || math.IsInf(v, 0) {
				return nil, argErr("a dash length must be finite and not negative")
			}
			dash.push(numObject(v))
		}
		if dash.Len() > 0 {
			e.set("D", dash)
		}
	} else {
		e.set("S", Name("S"))
	}
	return e, nil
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
	e, err := boxColorEntry(c)
	if err != nil {
		return err
	}
	info := p.dict.Dict("BoxColorInfo")
	if info == nil {
		if err := p.dict.Set("BoxColorInfo", NewDict()); err != nil {
			return err
		}
		info = p.dict.Dict("BoxColorInfo")
	}
	if err := info.Set(b.String(), e); err != nil {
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
		if err := info.Delete(b.String()); err != nil {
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

func pageopsMarksOn(m *PrinterMarks) bool { return m != nil && (m.Crop || m.Registration) }

func pageopsMarginsValid(m PrintMargins) bool {
	for _, v := range [...]float64{m.Left, m.Bottom, m.Right, m.Top} {
		if !(v >= 0) || math.IsInf(v, 0) {
			return false
		}
	}
	return true
}

func pageopsGrow(m PrintMargins, r Rect) Rect {
	return Rect{X0: r.X0 - m.Left, Y0: r.Y0 - m.Bottom, X1: r.X1 + m.Right, Y1: r.Y1 + m.Top}
}

func (m *PrinterMarks) check(slug PrintMargins) error {
	if !pageopsMarksOn(m) {
		return nil
	}
	for _, v := range [...]float64{m.Length, m.Circle, m.LineWidth, m.Offset} {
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
func (p *Page) SetPrintGeometry(trim Rect, bleed, slug PrintMargins, marks *PrinterMarks) error {
	if err := p.pageopsEditable(); err != nil {
		return err
	}
	if err := p.pageopsCheckGeometry(trim, bleed, slug, marks); err != nil {
		return err
	}
	return p.pageopsApplyGeometry(trim, bleed, slug, marks)
}

func (p *Page) pageopsCheckGeometry(trim Rect, bleed, slug PrintMargins, marks *PrinterMarks) error {
	if _, err := normalRect(trim); err != nil {
		return err
	}
	if !pageopsMarginsValid(bleed) || !pageopsMarginsValid(slug) {
		return argErr("bleed and slug must be finite and not negative")
	}
	return marks.check(slug)
}

func (p *Page) pageopsApplyGeometry(trim Rect, bleed, slug PrintMargins, marks *PrinterMarks) error {
	trim, _ = normalRect(trim)
	bl := pageopsGrow(bleed, trim)
	media := pageopsGrow(slug, bl)
	if err := p.dict.Set("MediaBox", pageopsRectArray(media)); err != nil {
		return err
	}
	if err := p.dict.Set("BleedBox", pageopsRectArray(bl)); err != nil {
		return err
	}
	if err := p.dict.Set("TrimBox", pageopsRectArray(trim)); err != nil {
		return err
	}
	p.pageopsRefresh()
	if err := p.ClearBox(CropBox); err != nil {
		return err
	}
	if pageopsMarksOn(marks) {
		return p.pageopsDrawMarks(trim, bl, marks.resolved())
	}
	return nil
}

// SetPrintGeometry applies Page.SetPrintGeometry to every page, keeping the trim box each page reports.
// Nothing changes when the arguments are refused.
func (d *Document) SetPrintGeometry(bleed, slug PrintMargins, marks *PrinterMarks) error {
	if err := d.editCheck(d.newest); err != nil {
		return err
	}
	if !pageopsMarginsValid(bleed) || !pageopsMarginsValid(slug) {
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
		if err := p.dict.Set("Resources", cp); err != nil {
			return err
		}
		res = p.dict.Dict("Resources")
	}
	if res.Dict("ColorSpace") == nil {
		if err := res.Set("ColorSpace", NewDict()); err != nil {
			return err
		}
	}
	cs := res.Dict("ColorSpace")
	name := "RegAll"
	for k := 2; cs.Has(name); k++ {
		name = "RegAll" + strconv.Itoa(k)
	}
	fn := NewDict()
	fn.set("FunctionType", Int(2))
	fn.set("Domain", NewArray(Int(0), Int(1)))
	fn.set("C0", NewArray(Int(1)))
	fn.set("C1", NewArray(Int(0)))
	fn.set("N", Int(1))
	if err := cs.Set(name, NewArray(Name("Separation"), Name("All"), Name("DeviceGray"), fn)); err != nil {
		return err
	}
	b.WriteString("/Artifact <</Type /Page>> BDC\n/" + name + " CS /" + name + " cs 1 SCN 1 scn\n")
	b.WriteString(num(m.LineWidth) + " w\n")
	if m.Crop {
		o, l := m.Offset, m.Length
		for _, x := range [...]struct{ t, edge, dir float64 }{{trim.X0, bl.X0, -1}, {trim.X1, bl.X1, 1}} {
			for _, y := range [...]float64{trim.Y0, trim.Y1} {
				line(x.edge+float64(x.dir*o), y, x.edge+float64(x.dir*(o+l)), y)
			}
		}
		for _, y := range [...]struct{ t, edge, dir float64 }{{trim.Y0, bl.Y0, -1}, {trim.Y1, bl.Y1, 1}} {
			for _, x := range [...]float64{trim.X0, trim.X1} {
				line(x, y.edge+float64(y.dir*o), x, y.edge+float64(y.dir*(o+l)))
			}
		}
	}
	if m.Registration {
		r := float64(m.Circle / 2)
		cx, cy := (trim.X0+trim.X1)/2, (trim.Y0+trim.Y1)/2
		centres := [...][2]float64{
			{bl.X0 - m.Offset - r, cy}, {bl.X1 + m.Offset + r, cy},
			{cx, bl.Y0 - m.Offset - r}, {cx, bl.Y1 + m.Offset + r},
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
				out.push(arr.Raw(i))
			}
		} else {
			out.push(c)
		}
	case *Array:
		for i := 0; i < c.Len(); i++ {
			out.push(c.Raw(i))
		}
	}
	out.push(mkRef)
	return p.dict.Set("Contents", out)
}
