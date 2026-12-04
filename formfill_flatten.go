package onepdf

import (
	"context"
	"math"
	"strings"

	"recursiveai.org/go/onepdf/device"
)

// FlattenResult counts what Flatten did.
type FlattenResult struct {
	// Drawn is the number of annotation appearances drawn into the page content.
	Drawn int
	// Removed is the number of annotations taken off the pages, drawn or not (hidden ones and pop-ups included).
	Removed int
	// FieldsRemoved is the number of fields taken out of the form.
	FieldsRemoved int
	// SignedKept is the number of signed signature fields left in the form with their widgets.
	SignedKept int
	// FormRemoved reports that the document has no form afterwards: /AcroForm was dropped because
	// no field was left, or the document had none.
	FormRemoved bool
}

type flattenConfig struct {
	mode     AnnotationMode
	fields   bool
	markup   bool
	generate bool
	names    []string
	named    bool
}

// FlattenOption configures Flatten.
type FlattenOption interface {
	applyFlatten(*flattenConfig)
}

type flattenOpt func(*flattenConfig)

func (f flattenOpt) applyFlatten(c *flattenConfig) { f(c) }

// WithFlattenVisibility chooses which annotations are drawn: AnnotationsView (the default) draws what is
// not Hidden and not NoView; AnnotationsPrint draws what has the Print flag and is not Hidden.
// AnnotationsNone is refused with ErrArgument. Annotations that are not drawn are still removed.
func WithFlattenVisibility(m AnnotationMode) FlattenOption {
	return flattenOpt(func(c *flattenConfig) { c.mode = m })
}

// WithFlattenFields sets whether form fields are flattened (default true).
func WithFlattenFields(on bool) FlattenOption {
	return flattenOpt(func(c *flattenConfig) { c.fields = on })
}

// WithFlattenFieldNames limits field flattening to the named fields and the fields under them. Without
// this option every field is flattened, widgets outside the field tree included. An unknown name is a
// *FormError (FormUnknownField).
func WithFlattenFieldNames(names ...string) FlattenOption {
	return flattenOpt(func(c *flattenConfig) { c.names, c.named = names, true })
}

// WithFlattenMarkup also flattens every annotation other than widgets, links and pop-ups (off by default).
func WithFlattenMarkup() FlattenOption {
	return flattenOpt(func(c *flattenConfig) { c.markup = true })
}

// WithFlattenGeneratedAppearances sets whether a widget or markup annotation with no stored appearance
// gets one generated and drawn (default true), as Interpret does, including the /NeedAppearances rule.
func WithFlattenGeneratedAppearances(on bool) FlattenOption {
	return flattenOpt(func(c *flattenConfig) { c.generate = on })
}

// Flatten bakes the normal appearance of widgets (and, with WithFlattenMarkup, of the other annotations
// except links and pop-ups) into the page content and removes the annotations (ISO 32000-2 12.5.5).
//
// The appearance's /Matrix-transformed /BBox is fitted onto /Rect and drawn as `q a b c d e f cm
// /Name Do Q` in a content stream appended to the page; the original content is wrapped in q ... Q so a
// leaked graphics state cannot move the art. A stored appearance stream is used as the XObject itself
// (/Subtype /Form is added when missing); a missing one is generated and stored. An annotation with the
// NoRotate flag on a rotated page stays upright, pinned at the upper left corner of its rectangle.
// Annotations hidden by optional content are not drawn. Pop-ups go with their parent annotation.
//
// Flattened fields leave the field tree and /CO; parents left without children go too; /AcroForm is
// dropped when no field is left. Signed signature fields stay with their widgets. Structure tree entries
// that point at removed widgets are left as they are. Pages and Form values taken before the call are stale.
func (d *Document) Flatten(opts ...FlattenOption) (FlattenResult, error) {
	return d.FlattenContext(context.Background(), opts...)
}

// FlattenContext is Flatten that stops with ctx.Err() when ctx is done, between pages. The
// document then holds the pages already flattened and still lists the others' annotations; close it
// and reopen the source, or call Flatten again, which finishes the job.
func (d *Document) FlattenContext(ctx context.Context, opts ...FlattenOption) (FlattenResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	cfg := &flattenConfig{mode: AnnotationsView, fields: true, generate: true}
	for _, o := range opts {
		if o != nil {
			o.applyFlatten(cfg)
		}
	}
	var res FlattenResult
	if err := d.editCheck(d.newest); err != nil {
		return res, err
	}
	if cfg.mode != AnnotationsView && cfg.mode != AnnotationsPrint {
		return res, argErr("flatten visibility must be view or print")
	}
	form := d.Form()
	selected := map[*Field]bool{} // fields to flatten
	widgetOwner := map[*Dict]*Field{}
	if form != nil {
		for _, fl := range form.all {
			for _, w := range fl.widgets {
				if _, dup := widgetOwner[w]; !dup {
					widgetOwner[w] = fl
				}
			}
		}
		if cfg.fields {
			if cfg.named {
				for _, name := range cfg.names {
					fl := form.byName[name]
					if fl == nil {
						return res, formErr(FormUnknownField, name, "no field has this name")
					}
					for _, s := range fl.formfillSubtree() {
						selected[s] = true
					}
				}
			} else {
				for _, fl := range form.all {
					selected[fl] = true
				}
			}
		}
	}
	signed := map[*Field]bool{}
	for fl := range selected {
		if fl.IsSigned() {
			signed[fl] = true
		}
	}

	icfg := newInterpConfig([]InterpretOption{WithAnnotations(cfg.mode), WithGeneratedAppearances(cfg.generate)})
	in := newInterp(d, nil, nil, icfg)
	in.initOC()
	fonts := map[string]Ref{}
	var fm *AcroForm
	if form != nil {
		fm = form
	} else {
		fm = &AcroForm{doc: d}
	}

	pages := make([]*Page, 0, d.numPages())
	for p := range d.Pages() {
		pages = append(pages, p)
	}
	for _, p := range pages {
		if err := ctx.Err(); err != nil {
			return res, err
		}
		if err := fm.formfillFlattenPage(in, p, cfg, selected, signed, widgetOwner, fonts, &res); err != nil {
			return res, err
		}
	}

	if form == nil {
		res.FormRemoved = true
		return res, nil
	}
	err := form.formfillPruneFields(selected, signed, &res)
	return res, err
}

func (f *AcroForm) formfillFlattenPage(in *interp, p *Page, cfg *flattenConfig, selected, signed map[*Field]bool, owner map[*Dict]*Field, fonts map[string]Ref, res *FlattenResult) error {
	annots := p.dict.Array("Annots")
	if annots == nil {
		return nil
	}
	type entry struct {
		raw Object
		d   *Dict
	}
	var all []entry
	for i := 0; i < annots.Len(); i++ {
		d, _ := annots.Get(i).(*Dict)
		all = append(all, entry{annots.Raw(i), d})
	}
	remove := map[*Dict]bool{}
	var drawList []*Dict
	for _, e := range all {
		if e.d == nil {
			continue
		}
		sub, _ := e.d.Name("Subtype")
		switch sub {
		case "Link", "Popup":
			continue
		case "Widget":
			if !cfg.fields {
				continue
			}
			fl := owner[e.d]
			if fl == nil {
				if cfg.named {
					continue
				}
			} else if !selected[fl] || signed[fl] {
				continue
			}
		default:
			if !cfg.markup {
				continue
			}
		}
		remove[e.d] = true
		drawList = append(drawList, e.d)
	}
	// Pop-ups go with their parent (ISO 32000-2 12.5.6.14).
	for _, e := range all {
		if e.d == nil {
			continue
		}
		if sub, _ := e.d.Name("Subtype"); sub == "Popup" {
			if par, ok := e.d.Get("Parent").(*Dict); ok && remove[par] {
				remove[e.d] = true
			}
		}
	}
	for _, d := range drawList {
		if pop, ok := d.Get("Popup").(*Dict); ok {
			remove[pop] = true
		}
	}
	if len(remove) == 0 {
		return nil
	}

	var draws strings.Builder
	xobjects := NewDict()
	flagsOK := func(flags int) bool {
		if flags&annotHidden != 0 {
			return false
		}
		if cfg.mode == AnnotationsPrint {
			return flags&annotPrint != 0
		}
		return flags&annotNoView == 0
	}
	for _, d := range drawList {
		flags := int(d.IntOr("F", 0))
		if !flagsOK(flags) || (d.Has("OC") && !in.ocVisible(d.Raw("OC"))) {
			continue
		}
		rect, ok := rectOfArray(d.Array("Rect"))
		if !ok {
			continue
		}
		sub, _ := d.Name("Subtype")
		app := in.normalAppearance(d)
		if app != nil && sub == "Widget" && cfg.generate && f.NeedAppearances() {
			if ft, _ := in.fieldAttr(d, "FT").(Name); ft == "Tx" || ft == "Ch" {
				app = nil
			}
		}
		var ref Ref
		if app == nil {
			if !cfg.generate {
				continue
			}
			gen, grect, _ := in.generateAppearance(p, d, string(sub), rect)
			if gen == nil {
				continue
			}
			rect = grect
			r, err := f.formfillStore(gen, fonts)
			if err != nil {
				return err
			}
			ref = r
			app, _ = f.doc.resolveAt(ref, f.doc.newest).(*Stream)
		} else {
			ref = app.Ref()
			if ref.IsZero() {
				r, err := f.doc.AddObject(app)
				if err != nil {
					return err
				}
				ref = r
				app, _ = f.doc.resolveAt(ref, f.doc.newest).(*Stream)
			}
			if t, _ := app.Dict().Name("Subtype"); t != "Form" {
				if err := app.Dict().Set("Subtype", Name("Form")); err != nil {
					return err
				}
			}
		}
		if app == nil {
			continue
		}
		ad := app.Dict()
		bbox, hasBox := rectOfArray(ad.Array("BBox"))
		if !hasBox {
			continue
		}
		m := formfillPlacement(bbox, matrixOf(ad.Array("Matrix")), rect)
		if flags&annotNoRotate != 0 && p.Rotate() != 0 {
			m = formfillUpright(m, rect, p.Rotate())
		}
		name := ""
		for k := 0; ; k++ {
			name = "FlatAnnot" + itoa(res.Drawn+k)
			if !xobjects.Has(name) && !f.formfillPageHasXObject(p, name) {
				break
			}
		}
		xobjects.set(name, ref)
		draws.WriteString("q " + canonNumber(m.A) + " " + canonNumber(m.B) + " " + canonNumber(m.C) + " " + canonNumber(m.D) + " " + canonNumber(m.E) + " " + canonNumber(m.F) + " cm /" + name + " Do Q\n")
		res.Drawn++
	}

	if draws.Len() > 0 {
		if err := f.formfillAppendContent(p, xobjects, draws.String()); err != nil {
			return err
		}
	}
	kept := NewArray()
	for _, e := range all {
		if e.d != nil && remove[e.d] {
			res.Removed++
			continue
		}
		if e.raw != nil {
			kept.Append(e.raw)
		}
	}
	if kept.Len() == 0 {
		return p.dict.Delete("Annots")
	}
	return p.dict.Set("Annots", kept)
}

func (f *AcroForm) formfillPageHasXObject(p *Page, name string) bool {
	return p.Resources().Dict("XObject").Has(name)
}

// formfillPlacement is ISO 32000-2 12.5.5 algorithm 8.1: the matrix that fits the transformed appearance box to the rectangle.
func formfillPlacement(bbox device.Rect, am device.Matrix, rect device.Rect) device.Matrix {
	tb := bbox.Transform(am)
	sx, sy := 1.0, 1.0
	if tb.Width() > 0 {
		sx = rect.Width() / tb.Width()
	}
	if tb.Height() > 0 {
		sy = rect.Height() / tb.Height()
	}
	return device.Matrix{A: sx, D: sy, E: rect.X0 - float64(tb.X0*sx), F: rect.Y0 - float64(tb.Y0*sy)}
}

// formfillUpright turns the placement by the page's /Rotate about the rectangle's upper left corner, so a
// NoRotate annotation (ISO 32000-2 12.5.3) keeps its orientation on a rotated page.
func formfillUpright(m device.Matrix, rect device.Rect, rotate int) device.Matrix {
	rad := float64(rotate) * math.Pi / 180
	c, s := math.Cos(rad), math.Sin(rad)
	if rotate%90 == 0 {
		c, s = float64(int(math.Round(c))), float64(int(math.Round(s)))
	}
	px, py := rect.X0, rect.Y1
	rot := device.Matrix{A: c, B: s, C: -s, D: c, E: px - float64(px*c) + float64(py*s), F: py - float64(px*s) - float64(py*c)}
	return m.Mul(rot)
}

// formfillAppendContent wraps the page's content in q ... Q, adds the drawing after it and registers
// the XObjects in a page-owned copy of the resources, so pages that shared one dictionary stay as they were.
func (f *AcroForm) formfillAppendContent(p *Page, xobjects *Dict, draws string) error {
	d := f.doc
	var res *Dict
	if r := p.Resources(); r != nil {
		c, err := editClone(r)
		if err != nil {
			return err
		}
		res = c.(*Dict)
	} else {
		res = NewDict()
	}
	xo := NewDict()
	if old := res.Raw("XObject"); old != nil {
		if od, ok := d.resolveAt(old, d.newest).(*Dict); ok {
			xo = formfillCopyDict(od)
		}
	}
	for _, k := range xobjects.Keys() {
		xo.set(k, xobjects.Raw(k))
	}
	res.set("XObject", xo)
	if err := p.dict.Set("Resources", res); err != nil {
		return err
	}
	var parts []Object
	switch c := p.dict.Raw("Contents").(type) {
	case Ref:
		if arr, ok := d.resolveAt(c, d.newest).(*Array); ok {
			for i := 0; i < arr.Len(); i++ {
				parts = append(parts, arr.Raw(i))
			}
		} else {
			parts = append(parts, c)
		}
	case *Array:
		for i := 0; i < c.Len(); i++ {
			parts = append(parts, c.Raw(i))
		}
	}
	out := NewArray()
	if len(parts) > 0 {
		open, err := d.AddObject(NewStream(NewDict(), []byte("q\n")))
		if err != nil {
			return err
		}
		out.Append(open)
		for _, x := range parts {
			out.Append(x)
		}
		draws = "Q\nq\n" + draws + "Q\n"
	}
	tail, err := d.AddObject(NewStream(NewDict(), []byte(draws)))
	if err != nil {
		return err
	}
	out.Append(tail)
	return p.dict.Set("Contents", out)
}

// formfillPruneFields takes flattened leaves out of the tree, then parents left empty, and drops the form when nothing is left.
func (f *AcroForm) formfillPruneFields(selected, signed map[*Field]bool, res *FlattenResult) error {
	gone := map[*Field]bool{}
	// Children before parents: all is parents-first, so walk it backwards.
	for i := len(f.all) - 1; i >= 0; i-- {
		fl := f.all[i]
		if !selected[fl] && len(fl.children) == 0 {
			continue
		}
		if signed[fl] {
			res.SignedKept++
			continue
		}
		if len(fl.children) == 0 {
			gone[fl] = true
			res.FieldsRemoved++
			continue
		}
		all := true
		for _, c := range fl.children {
			if !gone[c] {
				all = false
			}
		}
		if all {
			gone[fl] = true
		}
	}
	remainingTop := 0
	for _, fl := range f.all {
		if gone[fl] {
			continue
		}
		if fl.parent == nil {
			remainingTop++
		}
	}
	// A kept signed field keeps its ancestors (they are not in gone only if some child stays).
	for _, fl := range f.all {
		if !gone[fl] {
			continue
		}
		if fl.parent != nil && gone[fl.parent] {
			continue
		}
		arr := f.dict.Array("Fields")
		if fl.parent != nil {
			arr = fl.parent.dict.Array("Kids")
		}
		if err := formfillDropFrom(arr, fl.dict); err != nil {
			return err
		}
	}
	if co := f.dict.Array("CO"); co != nil {
		for fl := range gone {
			if err := formfillDropFrom(co, fl.dict); err != nil {
				return err
			}
		}
	}
	if remainingTop == 0 {
		res.FormRemoved = true
		return f.doc.Catalog().Delete("AcroForm")
	}
	return nil
}

func formfillDropFrom(arr *Array, d *Dict) error {
	if arr == nil {
		return nil
	}
	for i := 0; i < arr.Len(); i++ {
		if x, ok := arr.Get(i).(*Dict); ok && x == d {
			return arr.RemoveAt(i)
		}
	}
	return nil
}
