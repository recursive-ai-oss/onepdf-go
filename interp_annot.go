package onepdf

import (
	"recursiveai.org/go/onepdf/device"
)

// Annotation flag bits (ISO 32000-2 12.5.3, Table 167).
const (
	annotInvisible = 1 << iota
	annotHidden
	annotPrint
	annotNoZoom
	annotNoRotate
	annotNoView
)

// annotations draws the page's annotation appearances after its content.
func (in *interp) annotations(p *Page) {
	arr, _ := p.dict.Get("Annots").(*Array)
	if arr == nil {
		return
	}
	for i := 0; i < arr.Len() && i < 1<<16 && in.err == nil; i++ {
		d, ok := arr.Get(i).(*Dict)
		if !ok {
			continue
		}
		in.annotation(p, d)
	}
}

func (in *interp) annotation(p *Page, d *Dict) {
	sub, _ := d.Name("Subtype")
	flags := int(d.IntOr("F", 0))
	if sub == "Popup" || flags&annotHidden != 0 {
		return
	}
	switch in.cfg.annots {
	case AnnotationsPrint:
		if flags&annotPrint == 0 {
			return
		}
	default:
		if flags&annotNoView != 0 {
			return
		}
	}
	if d.Has("OC") && !in.ocVisible(d.Raw("OC")) {
		return
	}
	rect, ok := rectOfArray(d.Array("Rect"))
	if !ok {
		return
	}
	app := in.normalAppearance(d)
	if app != nil && sub == "Widget" && in.cfg.generate {
		// ISO 32000-2 12.7.3: under /NeedAppearances the text and choice fields are rebuilt
		// from their values; buttons keep their stored art for the current state.
		if af := in.acroForm(); af != nil && af.BoolOr("NeedAppearances", false) {
			if ft, _ := in.fieldAttr(d, "FT").(Name); ft == "Tx" || ft == "Ch" {
				app = nil
			}
		}
	}
	generated := false
	if app == nil {
		if !in.cfg.generate {
			return
		}
		app, rect, generated = in.generateAppearance(p, d, string(sub), rect)
		if app == nil {
			return
		}
	}
	ad := app.Dict()
	bbox, hasBox := rectOfArray(ad.Array("BBox"))
	if !hasBox {
		return
	}
	// Algorithm 8.1 (ISO 32000-2 12.5.5): fit the transformed appearance box to the rectangle.
	tb := bbox.Transform(matrixOf(ad.Array("Matrix")))
	sx, sy := 1.0, 1.0
	if tb.Width() > 0 {
		sx = rect.Width() / tb.Width()
	}
	if tb.Height() > 0 {
		sy = rect.Height() / tb.Height()
	}
	a := device.Matrix{A: sx, D: sy, E: rect.X0 - float64(tb.X0*sx), F: rect.Y0 - float64(tb.Y0*sy)}

	saved, savedStack, savedClip := in.gs, in.stack, in.clipDepth
	in.stack = nil
	in.initialState(in.pageInfo.Base)
	in.gs.st.CTM = a.Mul(in.pageInfo.Base)
	in.base = in.pageInfo.Base
	ann := &device.Annotation{Subtype: string(sub), Rect: rect, Flags: flags, Generated: generated}
	annotIdentity(ann, d)
	in.dev.BeginAnnotation(ann)
	empty := &stream{res: NewDict()}
	in.drawForm(empty, app)
	in.dev.EndAnnotation()
	in.gs, in.stack, in.clipDepth = saved, savedStack, savedClip
}

// normalAppearance returns the annotation's normal appearance stream: /AP /N,
// or the entry of its state dictionary selected by /AS (ISO 32000-2 12.5.5).
func (in *interp) normalAppearance(d *Dict) *Stream {
	ap := d.Dict("AP")
	if ap == nil {
		return nil
	}
	switch n := ap.Get("N").(type) {
	case *Stream:
		return n
	case *Dict:
		if as, ok := d.Name("AS"); ok {
			if s, ok := n.Get(string(as)).(*Stream); ok {
				return s
			}
		}
	}
	return nil
}

// annotIdentity fills the identity fields of a device annotation from its dictionary.
func annotIdentity(a *device.Annotation, d *Dict) {
	text := func(key string) string {
		if s, ok := d.Text(key); ok {
			return s.Text()
		}
		return ""
	}
	a.Name, a.Contents, a.Title = text("NM"), text("Contents"), text("T")
	if n, ok := d.Name("AS"); ok {
		a.State = string(n)
	}
	// A reference to the annotation tells its object number; a direct
	// dictionary has none.
	a.Object = int(clampInt32(int64(d.Ref().Number)))
}
