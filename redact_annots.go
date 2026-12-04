package onepdf

import (
	"context"
	"recursiveai.org/go/onepdf/internal/hook"

	"recursiveai.org/go/onepdf/device"
)

// Annotations, form fields and the structure tree under a redaction.

// redAnnotAP is an appearance stream of a kept annotation that was rewritten.
type redAnnotAP struct {
	annot *Dict
	state string // the key in a state dictionary, "" when /N is the stream
	unit  *redUnit
}

// redAnnotPlan is what happens to the annotations of one page.
type redAnnotPlan struct {
	remove  map[*Dict]bool // dropped from /Annots
	order   []*Dict
	clear   []*Dict // kept, contents cleared
	aps     []redAnnotAP
	fields  []*Dict // fields whose value is cleared
	applied map[*Dict]bool
	widgets []*Dict // removed widgets, to leave the field tree
}

func (pl *redAnnotPlan) drop(a *Dict) {
	if pl.remove == nil {
		pl.remove = map[*Dict]bool{}
	}
	if !pl.remove[a] {
		pl.remove[a] = true
		pl.order = append(pl.order, a)
	}
}

// redFieldChain returns a form field's dictionary and its ancestors, nearest first.
func redFieldChain(a *Dict) []*Dict {
	var out []*Dict
	for cur, n := a, 0; cur != nil && n < 32; n++ {
		out = append(out, cur)
		next := cur.Dict("Parent")
		if next == cur {
			break
		}
		cur = next
	}
	return out
}

// redactAnnotsNeedPage reports an annotation whose appearance has no resources of its own: it might use
// the page's, so the page's resources are not pruned.
func (d *Document) redactAnnotsNeedPage(p *Page) bool {
	for _, a := range d.pageAnnotDicts(p) {
		ap := a.Dict("AP")
		if ap == nil {
			continue
		}
		n := ap.Get("N")
		var streams []*Stream
		switch v := n.(type) {
		case *Stream:
			streams = append(streams, v)
		case *Dict:
			for _, k := range v.Keys() {
				if s, ok := v.Get(k).(*Stream); ok {
					streams = append(streams, s)
				}
			}
		}
		for _, s := range streams {
			if s.Dict().Dict("Resources") == nil {
				return true
			}
		}
	}
	return false
}

// redactPlanAnnots decides what happens to the annotations of p, and reads the appearances that stay.
func (d *Document) redactPlanAnnots(p *Page, areas *redAreaSet, redactAnnots []*Dict, cfg *redCfg) (redAnnotPlan, error) {
	var pl redAnnotPlan
	pl.applied = map[*Dict]bool{}
	for _, a := range redactAnnots {
		pl.applied[a] = true
	}
	dicts := d.pageAnnotDicts(p)
	popupsOf := map[*Dict][]*Dict{}
	for _, b := range dicts {
		if st, _ := b.Name("Subtype"); st == "Popup" {
			if par := b.Dict("Parent"); par != nil {
				popupsOf[par] = append(popupsOf[par], b)
			}
		}
	}
	removeWithPopups := func(a *Dict) {
		pl.drop(a)
		if pop := a.Dict("Popup"); pop != nil {
			pl.drop(pop)
		}
		for _, b := range popupsOf[a] {
			pl.drop(b)
		}
	}
	seenFields := map[*Dict]bool{}
	for _, a := range dicts {
		if pl.applied[a] {
			removeWithPopups(a)
			continue
		}
		rect, ok := rectFrom(a.Array("Rect"))
		if !ok {
			continue
		}
		dr := device.Rect(rect)
		if !areas.meets(dr) {
			continue
		}
		sub, _ := a.Name("Subtype")
		if sub == "Widget" {
			for _, f := range redFieldChain(a) {
				if (f.Has("V") || f.Has("DV")) && !seenFields[f] {
					seenFields[f] = true
					pl.fields = append(pl.fields, f)
				}
			}
		}
		if cfg.keepAnnots && sub != "Popup" {
			pl.clear = append(pl.clear, a)
			if pop := a.Dict("Popup"); pop != nil {
				pl.clear = append(pl.clear, pop)
			}
			aps, err := d.redactPlanAP(p, a, rect, areas, cfg)
			if err != nil {
				return pl, err
			}
			pl.aps = append(pl.aps, aps...)
			continue
		}
		if sub == "Popup" {
			continue // goes with its parent
		}
		removeWithPopups(a)
		if sub == "Widget" {
			pl.widgets = append(pl.widgets, a)
		}
	}
	return pl, nil
}

// redactPlanAP reads the normal appearance streams of a kept annotation as forms drawn at the annotation's
// place, and plans their rewrite.
func (d *Document) redactPlanAP(p *Page, a *Dict, rect Rect, areas *redAreaSet, cfg *redCfg) ([]redAnnotAP, error) {
	ap := a.Dict("AP")
	if ap == nil {
		return nil, nil
	}
	type cand struct {
		state string
		s     *Stream
	}
	var cands []cand
	switch v := ap.Get("N").(type) {
	case *Stream:
		cands = append(cands, cand{"", v})
	case *Dict:
		for _, k := range v.Keys() {
			if s, ok := v.Get(k).(*Stream); ok {
				cands = append(cands, cand{k, s})
			}
		}
	}
	var out []redAnnotAP
	for _, c := range cands {
		if _, err := c.s.Decode(); err != nil {
			return nil, &hook.RedactError{Page: p.index, Reason: hook.RedactAppearanceUnreadable, Message: "an annotation appearance could not be decoded"}
		}
		u, err := d.redactPlanForm(c.s, rect, areas, cfg)
		if err != nil {
			return nil, err
		}
		if u != nil && u.changed {
			out = append(out, redAnnotAP{annot: a, state: c.state, unit: u})
		}
	}
	return out, nil
}

// redactPlanForm interprets a form as an annotation appearance fitted to rect (ISO 32000-2 12.5.5,
// algorithm 8.1) and returns its rewrite.
func (d *Document) redactPlanForm(app *Stream, rect Rect, areas *redAreaSet, cfg *redCfg) (*redUnit, error) {
	ad := app.Dict()
	bbox, ok := rectOfArray(ad.Array("BBox"))
	if !ok {
		return nil, nil
	}
	tb := bbox.Transform(matrixOf(ad.Array("Matrix")))
	sx, sy := 1.0, 1.0
	if tb.Width() > 0 {
		sx = rect.Width() / tb.Width()
	}
	if tb.Height() > 0 {
		sy = rect.Height() / tb.Height()
	}
	m := device.Matrix{A: sx, D: sy, E: rect.X0 - float64(tb.X0*sx), F: rect.Y0 - float64(tb.Y0*sy)}
	ro := &redObserver{cfg: cfg, areas: areas}
	icfg := &interpConfig{box: device.MediaBox, scale: 1, annots: AnnotationsNone, outlines: true, rawBase: true,
		ocOverride: func(*Dict) (bool, bool) { return true, true }}
	in := newInterp(d, context.Background(), ro, icfg)
	in.obs, ro.in = ro, in
	in.initOC()
	in.initialState(device.Identity)
	in.gs.st.CTM = m
	func() {
		defer func() {
			if r := recover(); r != nil {
				ro.problem("an annotation appearance could not be interpreted")
			}
		}()
		in.drawForm(&stream{res: NewDict()}, app)
	}()
	if ro.problems != "" || in.err != nil {
		why := ro.problems
		if why == "" {
			why = "an annotation appearance could not be read completely"
		}
		return nil, &hook.RedactError{Page: -1, Reason: hook.RedactAppearanceUnreadable, Message: why}
	}
	return ro.root, nil
}

// redactApplyAnnots changes the annotations of one page as planned.
func (d *Document) redactApplyAnnots(pl *redPagePlan, cfg *redCfg, res *hook.RedactResult, ap *redApplier) error {
	a := &pl.annots
	for _, x := range a.aps {
		ref, err := ap.formCopy(x.unit, NewDict())
		if err != nil {
			return err
		}
		apd := x.annot.Dict("AP")
		if x.state == "" {
			if err := apd.Set("N", ref); err != nil {
				return err
			}
		} else if nd := apd.Dict("N"); nd != nil {
			if err := nd.Set(x.state, ref); err != nil {
				return err
			}
		}
	}
	// Rollover and down appearances are not read: they go.
	for _, x := range a.aps {
		if apd := x.annot.Dict("AP"); apd != nil {
			apd.Delete("R")
			apd.Delete("D")
		}
	}
	for _, c := range a.clear {
		c.Delete("Contents")
		c.Delete("RC")
	}
	for _, f := range a.fields {
		f.Delete("V")
		f.Delete("DV")
		f.Delete("RV")
		res.FieldsCleared++
	}
	if len(a.remove) > 0 {
		if arr := pl.page.dict.Array("Annots"); arr != nil {
			for i := arr.Len() - 1; i >= 0; i-- {
				if x, ok := arr.Get(i).(*Dict); ok && a.remove[x] {
					if err := arr.RemoveAt(i); err != nil {
						return err
					}
				}
			}
		}
		for _, x := range a.order {
			if !a.applied[x] {
				res.AnnotationsRemoved++
			}
		}
	}
	if len(a.widgets) > 0 {
		d.redactRemoveFields(a.widgets)
	}
	return nil
}

// redactRemoveFields takes widgets out of the field tree, so that their dictionaries and everything they
// point at (the value, the appearance) are no longer reachable.
func (d *Document) redactRemoveFields(widgets []*Dict) {
	cat := d.Catalog()
	if cat == nil {
		return
	}
	gone := map[*Dict]bool{}
	for _, w := range widgets {
		gone[w] = true
	}
	prune := func(arr *Array) {
		for i := arr.Len() - 1; i >= 0; i-- {
			if x, ok := arr.Get(i).(*Dict); ok && gone[x] {
				arr.RemoveAt(i)
			}
		}
	}
	if af := cat.Dict("AcroForm"); af != nil {
		seen := map[*Dict]bool{}
		var stack []*Array
		if f := af.Array("Fields"); f != nil {
			prune(f)
			stack = append(stack, f)
		}
		for len(stack) > 0 && len(seen) < 1<<20 {
			arr := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			for i := 0; i < arr.Len(); i++ {
				x, ok := arr.Get(i).(*Dict)
				if !ok || seen[x] {
					continue
				}
				seen[x] = true
				if k := x.Array("Kids"); k != nil {
					prune(k)
					stack = append(stack, k)
				}
			}
		}
	}
	// A widget that is a kid of a field that is not in the tree (or the tree is missing) still goes.
	for _, w := range widgets {
		if p := w.Dict("Parent"); p != nil {
			if k := p.Array("Kids"); k != nil {
				prune(k)
			}
		}
	}
}

// redactStructure drops the text that stands in for removed content from the structure elements
// that point at it (ISO 32000-2 14.7.2).
func (d *Document) redactStructure(plans []*redPagePlan, res *hook.RedactResult) {
	removed := map[*Dict]map[int]bool{}
	for _, pl := range plans {
		if len(pl.mcids) > 0 {
			removed[pl.page.dict] = pl.mcids
		}
	}
	root := d.StructTreeRoot()
	if len(removed) == 0 || root == nil {
		return
	}
	type item struct {
		node *Dict
		pg   *Dict
	}
	seen := map[*Dict]bool{root: true}
	stack := []item{{root, nil}}
	visit := 0
	for len(stack) > 0 && visit < 1<<22 {
		it := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		visit++
		pg := it.pg
		if p := it.node.Dict("Pg"); p != nil {
			pg = p
		}
		hit := false
		consider := func(o Object, parentPg *Dict) {
			switch v := o.(type) {
			case Int:
				if removed[parentPg][int(v)] {
					hit = true
				}
			case *Dict:
				if t, _ := v.Name("Type"); t == "MCR" {
					p := parentPg
					if q := v.Dict("Pg"); q != nil {
						p = q
					}
					if removed[p][int(v.IntOr("MCID", -1))] {
						hit = true
					}
					return
				}
				if t, _ := v.Name("Type"); t == "OBJR" {
					return
				}
				if !seen[v] {
					seen[v] = true
					stack = append(stack, item{v, pg})
				}
			}
		}
		switch k := it.node.Get("K").(type) {
		case *Array:
			for i := 0; i < k.Len() && i < 1<<20; i++ {
				consider(k.Get(i), pg)
			}
		default:
			consider(k, pg)
		}
		if hit {
			n := 0
			for _, key := range redAltKeys {
				if it.node.Has(key) {
					it.node.Delete(key)
					n++
				}
			}
			if n > 0 {
				res.AlternateTextsRemoved++
			}
		}
	}
}

// redactHasSignatures reports a signed document: a signature field with a value, or a certification.
func (d *Document) redactHasSignatures() bool {
	cat := d.Catalog()
	if cat == nil {
		return false
	}
	if p := cat.Dict("Perms"); p != nil && p.Has("DocMDP") {
		return true
	}
	signed := func(f *Dict) bool {
		for _, x := range redFieldChain(f) {
			if ft, ok := x.Name("FT"); ok {
				return ft == "Sig" && f.Has("V") || ft == "Sig" && x.Has("V")
			}
		}
		return false
	}
	if af := cat.Dict("AcroForm"); af != nil {
		seen := map[*Dict]bool{}
		var stack []*Array
		if f := af.Array("Fields"); f != nil {
			stack = append(stack, f)
		}
		for len(stack) > 0 && len(seen) < 1<<20 {
			arr := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			for i := 0; i < arr.Len(); i++ {
				x, ok := arr.Get(i).(*Dict)
				if !ok || seen[x] {
					continue
				}
				seen[x] = true
				if signed(x) {
					return true
				}
				if k := x.Array("Kids"); k != nil {
					stack = append(stack, k)
				}
			}
		}
	}
	for pi := 0; pi < d.numPages() && pi < 1<<16; pi++ {
		p, err := d.Page(pi)
		if err != nil {
			continue
		}
		for _, a := range d.pageAnnotDicts(p) {
			if st, _ := a.Name("Subtype"); st == "Widget" && signed(a) {
				return true
			}
		}
	}
	return false
}
