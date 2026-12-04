package onepdf

import (
	"context"
	"sort"

	"recursiveai.org/go/onepdf/device"
	"recursiveai.org/go/onepdf/internal/hook"
)

func init() {
	hook.TagApply = func(ctx context.Context, doc any, plan *hook.TagPlan) (*hook.TagResult, error) {
		d, ok := doc.(*Document)
		if !ok || d == nil {
			return nil, argErr("tagging needs an open document")
		}
		return d.tagApply(ctx, plan)
	}
}

// tagApply writes a validated plan into the editable document: marked content in the page streams,
// a structure tree, a parent tree and the catalog entries a tagged file needs. Every page is read
// before anything is changed, so a refusal or a cancelled call leaves the document as it was.
func (d *Document) tagApply(ctx context.Context, plan *hook.TagPlan) (*hook.TagResult, error) {
	if err := d.editCheck(d.newest); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := d.tagCheckUntagged(); err != nil {
		return nil, err
	}
	claims, roles, err := d.tagResolve(plan)
	if err != nil {
		return nil, err
	}
	// Phase one: read every page. Nothing changes until all of them have been read.
	n := d.numPages()
	units := make([]*tagUnit, n)
	for i := 0; i < n; i++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		p, err := d.Page(i)
		if err != nil {
			return nil, tagErr(hook.TagContentUnreadable, i, "the page could not be read")
		}
		pc := claims[i]
		if pc == nil {
			pc = &tagPageClaims{slotsN: -1, slots: map[int]tagClaim{}}
		}
		pc.roles = roles
		u, err := d.tagPlanPage(ctx, p, pc)
		if err != nil {
			return nil, err
		}
		if u.changed {
			if err := d.tagCheckOps(u); err != nil {
				return nil, err
			}
		}
		units[i] = u
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	res := &hook.TagResult{}
	if err := d.tagWrite(plan, claims, units, res); err != nil {
		return nil, err
	}
	res.Warnings = append(append([]string(nil), plan.Warnings...), res.Warnings...)
	return res, nil
}

// tagCheckOps refuses a rewritten page, or form copy, that has more operators than Limits.MaxOperators.
func (d *Document) tagCheckOps(u *tagUnit) error {
	lim := d.limits.MaxOperators
	if lim <= 0 {
		return nil
	}
	n := 0
	tagScan(d, u.data, func(*tagOp) bool { n++; return n <= lim })
	if n > lim {
		return limitErr("MaxOperators", int64(lim))
	}
	return nil
}

// tagCheckUntagged refuses a document that has tags or marked content with identifiers.
func (d *Document) tagCheckUntagged() error {
	cat := d.Catalog()
	if cat != nil && (cat.Has("StructTreeRoot") || cat.Dict("MarkInfo").BoolOr("Marked", false)) {
		return tagErr(hook.TagAlreadyTagged, -1, "the document is tagged already; RemoveTags first")
	}
	for i := 0; i < d.numPages(); i++ {
		p, err := d.Page(i)
		if err != nil {
			continue
		}
		data, err := d.tagPageData(p)
		if err != nil {
			continue
		}
		found := false
		res := p.Resources()
		tagScan(d, data, func(op *tagOp) bool {
			if op.name == "BDC" {
				if _, props, _ := tagMarkProps(op, res); props != nil && props.Has("MCID") {
					found = true
					return false
				}
			}
			return true
		})
		if found {
			return tagErr(hook.TagAlreadyTagged, i, "the page has marked content with an /MCID")
		}
	}
	return nil
}

// tagResolve turns the plan's content references into claims on glyph slots, areas and
// annotations, per page. roles maps an element id to its structure type.
func (d *Document) tagResolve(plan *hook.TagPlan) (map[int]*tagPageClaims, []string, error) {
	claims := map[int]*tagPageClaims{}
	roles := []string{""}
	pageClaims := func(i int) *tagPageClaims {
		pc := claims[i]
		if pc == nil {
			pc = &tagPageClaims{slots: map[int]tagClaim{}, annots: map[*Dict]int{}, slotsN: -1}
			claims[i] = pc
		}
		return pc
	}
	claim := func(c hook.TagContent, cl tagClaim) error {
		page := c.Page
		if c.HasText {
			if c.Owner != any(d) || !c.Retained {
				return tagErr(hook.TagForeignContent, page, "the extraction is from another document or kept no glyphs")
			}
		}
		if page < 0 || page >= d.numPages() {
			return tagErr(hook.TagForeignContent, page, "the page does not exist")
		}
		pc := pageClaims(page)
		switch c.Kind {
		case hook.TagKGraphics:
			r := device.Rect{X0: c.Rect.X0 - 1, Y0: c.Rect.Y0 - 1, X1: c.Rect.X1 + 1, Y1: c.Rect.Y1 + 1}
			pc.areas = append(pc.areas, tagArea{r: r, c: cl})
		case hook.TagKAnnot:
			an, _ := c.Annot.(*Annotation)
			if an == nil || an.Page == nil || an.Page.doc != d {
				return tagErr(hook.TagForeignContent, page, "the annotation is from another document")
			}
			if cl.owner < 1 {
				return nil
			}
			if _, dup := pc.annots[an.Dict]; dup {
				return tagErr(hook.TagDuplicateContent, page, "the annotation is held by two elements")
			}
			pc.annots[an.Dict] = cl.owner
		default:
			pc.slotsN = c.SlotsN
			for _, slot := range c.Slots {
				old, held := pc.slots[slot]
				switch {
				case !held:
					pc.slots[slot] = cl
				case old.weak && !cl.weak:
					pc.slots[slot] = cl
				case cl.weak:
				default:
					return tagErr(hook.TagDuplicateContent, page, "a glyph is referenced twice")
				}
			}
		}
		return nil
	}
	var stack []*hook.TagElement
	for i := len(plan.Top) - 1; i >= 0; i-- {
		stack = append(stack, plan.Top[i])
	}
	for len(stack) > 0 {
		e := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		for len(roles) <= e.ID {
			roles = append(roles, "")
		}
		roles[e.ID] = string(e.Role)
		for i := len(e.Children) - 1; i >= 0; i-- {
			if e.Children[i].Elem != nil {
				stack = append(stack, e.Children[i].Elem)
			}
		}
		for ci, c := range e.Children {
			if c.Elem != nil {
				continue
			}
			if err := claim(c.Cont, tagClaim{owner: e.ID, cref: ci}); err != nil {
				return nil, nil, err
			}
		}
	}
	for _, a := range plan.Artifacts {
		if err := claim(a.Cont, tagClaim{owner: tagArtOwner(a.Kind), cref: -1, weak: a.Weak}); err != nil {
			return nil, nil, err
		}
	}
	return claims, roles, nil
}

// ---- writing --------------------------------------------------------------------------------------

type tagOut struct {
	d      *Document
	plan   *hook.TagPlan
	claims map[int]*tagPageClaims
	res    *hook.TagResult
	// seqs by owner, in page and stream order
	byOwner  map[int][]tagSeqRef
	keys     int
	parents  map[int]Object // parent tree entries by key
	refs     map[int]Ref    // element id to its object
	root     Ref
	annotKey map[*Dict]int
}

type tagSeqRef struct {
	seq  tagSeq
	page int
	unit *tagUnit
	form Ref // the copy's object, for a seq in a copied form
}

func (d *Document) tagWrite(plan *hook.TagPlan, claims map[int]*tagPageClaims, units []*tagUnit, res *hook.TagResult) error {
	w := &tagOut{d: d, plan: plan, claims: claims, res: res, byOwner: map[int][]tagSeqRef{}, parents: map[int]Object{}, refs: map[int]Ref{}, annotKey: map[*Dict]int{}}
	if d.redactHasSignatures() {
		res.Warnings = append(res.Warnings, "the document has signatures; saving the tagged document with a full save invalidates them")
	}
	// Element objects first, so that parent-tree entries and /P can name them.
	rootRef, err := d.AddObject(NewDict())
	if err != nil {
		return err
	}
	w.root = rootRef
	var docRef Ref
	if len(plan.Top) > 0 {
		docRef, err = d.AddObject(NewDict())
		if err != nil {
			return err
		}
		res.ElementsWritten++
	}
	var all []*hook.TagElement
	var stack []*hook.TagElement
	for i := len(plan.Top) - 1; i >= 0; i-- {
		stack = append(stack, plan.Top[i])
	}
	for len(stack) > 0 {
		e := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		all = append(all, e)
		for i := len(e.Children) - 1; i >= 0; i-- {
			if e.Children[i].Elem != nil {
				stack = append(stack, e.Children[i].Elem)
			}
		}
	}
	for _, e := range all {
		r, err := d.AddObject(NewDict())
		if err != nil {
			return err
		}
		w.refs[e.ID] = r
		res.ElementsWritten++
	}
	// Pages.
	for i, u := range units {
		p, err := d.Page(i)
		if err != nil {
			return err
		}
		if err := w.page(p, u); err != nil {
			return err
		}
	}
	// Elements.
	for _, e := range all {
		if err := w.element(e, docRef); err != nil {
			return err
		}
	}
	if len(plan.Top) > 0 {
		nd := NewDict()
		nd.set("Type", Name("StructElem"))
		nd.set("S", Name("Document"))
		nd.set("P", rootRef)
		k := NewArray()
		for _, t := range plan.Top {
			k.push(w.refs[t.ID])
		}
		nd.set("K", singleOrArray(k))
		if err := d.SetObject(docRef.Number, nd); err != nil {
			return err
		}
	}
	return w.finish(docRef)
}

func singleOrArray(a *Array) Object {
	if a.Len() == 1 {
		return a.Raw(0)
	}
	return a
}

// page writes the rewritten content of a page and its form copies.
func (w *tagOut) page(p *Page, u *tagUnit) error {
	d := w.d
	if !u.changed {
		return nil
	}
	hasContent := false
	for _, s := range u.seqs {
		if s.mcid >= 0 {
			hasContent = true
		}
	}
	res, err := w.resources(u, p.Resources(), p.index)
	if err != nil {
		return err
	}
	if err := d.tagSetPageContent(p, u.data); err != nil {
		return err
	}
	if res != nil {
		if err := p.dict.Set("Resources", res); err != nil {
			return err
		}
	}
	w.note(u, p.index, Ref{})
	if hasContent {
		key := w.nextKey()
		if err := p.dict.Set("StructParents", Int(key)); err != nil {
			return err
		}
		w.parents[key] = w.mcidArray(u)
	}
	w.res.PagesChanged++
	return nil
}

func (w *tagOut) nextKey() int {
	k := w.keys
	w.keys++
	return k
}

// mcidArray is the parent-tree entry of a stream: the owner of each marked-content identifier.
func (w *tagOut) mcidArray(u *tagUnit) Object {
	arr := NewArray()
	for range u.nextID {
		arr.push(nil)
	}
	for _, s := range u.seqs {
		if s.mcid >= 0 && s.owner >= 1 {
			arr.items[s.mcid] = w.refs[s.owner]
		}
	}
	return arr
}

// note records the sequences of a unit for the elements that own them.
func (w *tagOut) note(u *tagUnit, page int, form Ref) {
	for _, s := range u.seqs {
		if s.owner >= 1 && s.mcid >= 0 {
			w.byOwner[s.owner] = append(w.byOwner[s.owner], tagSeqRef{seq: s, page: page, unit: u, form: form})
			w.res.ContentSequences++
		} else {
			w.res.ArtifactSequences++
		}
	}
}

// resources builds the resource dictionary of a rewritten stream: a copy of what it ran with, plus the form copies it draws.
func (w *tagOut) resources(u *tagUnit, base *Dict, page int) (*Dict, error) {
	if len(u.newX) == 0 {
		return nil, nil
	}
	if base == nil {
		base = u.res
	}
	nd := NewDict()
	if base != nil {
		for _, k := range base.Keys() {
			if k == "XObject" {
				continue
			}
			nd.set(k, redCopyRaw(base.Raw(k)))
		}
	}
	xd := NewDict()
	if base != nil {
		if old := base.Dict("XObject"); old != nil {
			for _, k := range old.Keys() {
				xd.set(k, redCopyRaw(old.Raw(k)))
			}
		}
	}
	for _, x := range u.newX {
		ref, err := w.formCopy(x.unit, page)
		if err != nil {
			return nil, err
		}
		xd.set(x.name, ref)
	}
	nd.set("XObject", xd)
	return nd, nil
}

// formCopy writes the rewritten form u as a new object.
func (w *tagOut) formCopy(u *tagUnit, page int) (Ref, error) {
	src := u.form.Dict()
	nd := NewDict()
	for _, k := range src.Keys() {
		switch k {
		case "Length", "Filter", "DecodeParms", "Resources", "StructParents", "Metadata", "PieceInfo":
			continue
		}
		nd.set(k, redCopyRaw(src.Raw(k)))
	}
	res, err := w.resources(u, src.Dict("Resources"), page)
	if err != nil {
		return Ref{}, err
	}
	if res == nil {
		if r := src.Raw("Resources"); r != nil {
			nd.set("Resources", redCopyRaw(r))
		}
	} else {
		nd.set("Resources", res)
	}
	hasContent := false
	for _, s := range u.seqs {
		if s.mcid >= 0 {
			hasContent = true
		}
	}
	key := -1
	if hasContent {
		key = w.nextKey()
		nd.set("StructParents", Int(key))
	}
	st := NewStream(nd, nil)
	if err := st.SetData(u.data, true); err != nil {
		return Ref{}, err
	}
	ref, err := w.d.AddObject(st)
	if err != nil {
		return Ref{}, err
	}
	w.res.FormsCopied++
	w.note(u, page, ref)
	if key >= 0 {
		w.parents[key] = w.mcidArray(u)
	}
	return ref, nil
}

// element fills in the dictionary of one planned element.
func (w *tagOut) element(e *hook.TagElement, docRef Ref) error {
	d := w.d
	// A fresh dictionary: SetObject attaches its nested arrays and dictionaries to the document.
	nd := NewDict()
	nd.set("Type", Name("StructElem"))
	nd.set("S", Name(string(e.Role)))
	if e.Parent != nil {
		nd.set("P", w.refs[e.Parent.ID])
	} else {
		nd.set("P", docRef)
	}
	if e.Alt != "" {
		nd.set("Alt", TextString(e.Alt))
	}
	if e.ActualText != "" {
		nd.set("ActualText", TextString(e.ActualText))
	}
	if e.Lang != "" {
		nd.set("Lang", TextString(e.Lang))
	}
	if e.Scope != "" || e.RowSpan > 1 || e.ColSpan > 1 {
		a := NewDict()
		a.set("O", Name("Table"))
		if e.Scope != "" {
			a.set("Scope", Name(string(e.Scope)))
		}
		// A span of 1 is the default (ISO 32000-2 14.8.5.7), so it is not written.
		if e.RowSpan > 1 {
			a.set("RowSpan", Int(e.RowSpan))
		}
		if e.ColSpan > 1 {
			a.set("ColSpan", Int(e.ColSpan))
		}
		nd.set("A", a)
	}
	// The element's page: that of its first sequence, else of its first annotation.
	seqs := w.byOwner[e.ID]
	pg := -1
	if len(seqs) > 0 {
		pg = seqs[0].page
	}
	for _, c := range e.Children {
		if pg < 0 && c.Elem == nil && c.Cont.Kind == hook.TagKAnnot {
			pg = c.Cont.Page
		}
	}
	pageRef := func(i int) Ref {
		p, err := d.Page(i)
		if err != nil {
			return Ref{}
		}
		return p.dict.Ref()
	}
	if pg >= 0 {
		nd.set("Pg", pageRef(pg))
	}
	k := NewArray()
	for ci, c := range e.Children {
		if c.Elem != nil {
			k.push(w.refs[c.Elem.ID])
			continue
		}
		if c.Cont.Kind == hook.TagKAnnot {
			ent, err := w.objr(e, c.Cont, pageRef(c.Cont.Page))
			if err != nil {
				return err
			}
			if ent != nil {
				k.push(ent)
			}
			continue
		}
		for _, sr := range seqs {
			if sr.seq.cref != ci {
				continue
			}
			if sr.form.IsZero() && sr.page == pg {
				k.push(Int(sr.seq.mcid))
				continue
			}
			m := NewDict()
			m.set("Type", Name("MCR"))
			m.set("Pg", pageRef(sr.page))
			m.set("MCID", Int(sr.seq.mcid))
			if !sr.form.IsZero() {
				m.set("Stm", sr.form)
			}
			k.push(m)
		}
	}
	switch k.Len() {
	case 0:
		w.res.Warnings = append(w.res.Warnings, "element "+string(e.Role)+" has no content")
	default:
		nd.set("K", singleOrArray(k))
	}
	return d.SetObject(w.refs[e.ID].Number, nd)
}

// objr writes the object reference of an annotation held by e and ties the annotation to the parent tree.
func (w *tagOut) objr(e *hook.TagElement, c hook.TagContent, pg Ref) (Object, error) {
	d := w.d
	an, _ := c.Annot.(*Annotation)
	if an == nil {
		return nil, argErr("the object reference names no annotation")
	}
	a := an.Dict
	ref := a.Ref()
	if ref.IsZero() {
		r, err := d.AddObject(a)
		if err != nil {
			return nil, err
		}
		ref = r
		arr := an.Page.dict.Array("Annots")
		for i := 0; arr != nil && i < arr.Len(); i++ {
			if x, ok := arr.Get(i).(*Dict); ok && x == a {
				if err := arr.SetAt(i, ref); err != nil {
					return nil, err
				}
			}
		}
		w.res.AnnotationsMadeIndirect++
	}
	if live, ok := d.resolveAt(ref, d.newest).(*Dict); ok {
		a = live
	}
	if _, seen := w.annotKey[a]; !seen {
		key := w.nextKey()
		w.annotKey[a] = key
		if err := a.Set("StructParent", Int(key)); err != nil {
			return nil, err
		}
		w.parents[key] = w.refs[e.ID]
		w.res.AnnotationsTagged++
	}
	if !a.Has("Contents") {
		text := e.Alt
		if text == "" {
			for _, ch := range e.Children {
				if ch.Elem == nil && ch.Cont.Kind != hook.TagKAnnot {
					if t := ch.Cont.Text; t != "" {
						if text != "" {
							text += " "
						}
						text += t
					}
				}
			}
		}
		if text != "" {
			if err := a.Set("Contents", TextString(text)); err != nil {
				return nil, err
			}
		}
	}
	m := NewDict()
	m.set("Type", Name("OBJR"))
	m.set("Obj", ref)
	m.set("Pg", pg)
	return m, nil
}

// finish writes the structure tree root, the parent tree and the catalog entries.
func (w *tagOut) finish(docRef Ref) error {
	d := w.d
	root := NewDict()
	root.set("Type", Name("StructTreeRoot"))
	if !docRef.IsZero() {
		root.set("K", docRef)
	}
	keys := make([]int, 0, len(w.parents))
	for k := range w.parents {
		keys = append(keys, k)
	}
	sort.Ints(keys)
	nums := NewArray()
	for _, k := range keys {
		nums.push(Int(k))
		nums.push(w.parents[k])
	}
	pt := NewDict()
	pt.set("Nums", nums)
	root.set("ParentTree", pt)
	root.set("ParentTreeNextKey", Int(w.keys))
	if err := d.SetObject(w.root.Number, root); err != nil {
		return err
	}
	cat := d.Catalog()
	if err := cat.Set("StructTreeRoot", w.root); err != nil {
		return err
	}
	mi := NewDict()
	mi.set("Marked", Bool(true))
	if err := cat.Set("MarkInfo", mi); err != nil {
		return err
	}
	if w.plan.Language != "" {
		if err := cat.Set("Lang", TextString(w.plan.Language)); err != nil {
			return err
		}
	}
	if w.plan.Title != "" {
		if err := d.SetInfo("Title", w.plan.Title); err != nil {
			return err
		}
	}
	d.structInvalidate()
	return nil
}
