package onepdf

import (
	"context"
	"sort"

	"recursiveai.org/go/onepdf/device"
)

// ApplyTags writes the plan into the document: marked content in the page streams,
// a structure tree, a parent tree and the catalog entries a tagged file needs. See
// ApplyTagsContext.
func (d *Document) ApplyTags(plan *TagPlan) (*TagResult, error) {
	return d.ApplyTagsContext(context.Background(), plan)
}

// ApplyTagsContext is ApplyTags with cancellation, checked between pages. Every page is
// read before anything is changed, so a refusal or a cancelled call leaves the document
// as it was.
//
// The document needs WithEditing and must be untagged: no /StructTreeRoot, no /MarkInfo
// /Marked true, no marked content with an /MCID (RemoveTags clears those). A plan can be
// applied once, and only to the document it was made for. It changes the editable view;
// nothing is written until Save or SaveIncremental.
//
// Content is rewritten as follows. A text-showing operator whose glyphs belong to
// different owners is split at glyph boundaries, with the same positions. A form XObject
// whose content belongs to one owner is wrapped whole at its Do; a form with several
// owners is copied for that use, the copy carrying its own marked content, and the
// original is left alone. Everything painted that no element holds becomes an artifact,
// and /Artifact sequences the file had are rebuilt from the plan. Other marked content
// (optional content, spans) is kept.
//
// Refusals are *TagError values (matching ErrTagging) with a reason, ErrLimit when the
// tree or a tagged page would pass a limit, ErrNotEditable for a read-only document or a
// plan applied before, and ErrArgument for a plan made for another document.
func (d *Document) ApplyTagsContext(ctx context.Context, plan *TagPlan) (*TagResult, error) {
	if err := d.editCheck(d.newest); err != nil {
		return nil, err
	}
	if plan == nil {
		return nil, argErr("no plan")
	}
	if plan.doc != d {
		return nil, argErr("the plan was made for another document")
	}
	if plan.applied {
		return nil, editErr("the plan was applied already")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := d.tagCheckUntagged(); err != nil {
		return nil, err
	}
	if err := plan.validate(); err != nil {
		return nil, err
	}
	claims, roles, err := d.tagResolve(plan)
	if err != nil {
		return nil, err
	}
	// Phase one: read every page. Nothing changes until all of them have been read.
	n := d.NumPages()
	units := make([]*tagUnit, n)
	for i := 0; i < n; i++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		p, err := d.Page(i)
		if err != nil {
			return nil, tagErr(TagContentUnreadable, i, "the page could not be read")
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
	res := &TagResult{}
	if err := d.tagWrite(plan, claims, units, res); err != nil {
		return nil, err
	}
	plan.applied = true
	res.Warnings = append(append([]string(nil), plan.Warnings...), res.Warnings...)
	return res, nil
}

// tagCheckOps refuses a rewritten page, or form copy, that has more operators than Limits.MaxOperators.
func (d *Document) tagCheckOps(u *tagUnit) error {
	lim := d.limits.MaxOperators
	if lim <= 0 {
		return nil
	}
	count := 0
	var walk func(u *tagUnit) bool
	walk = func(u *tagUnit) bool {
		n := 0
		tagScan(d, u.data, func(*tagOp) bool { n++; return n <= lim })
		count += n
		return count <= lim
	}
	if !walk(u) {
		return limitErr("MaxOperators", int64(lim))
	}
	return nil
}

// tagCheckUntagged refuses a document that has tags or marked content with identifiers.
func (d *Document) tagCheckUntagged() error {
	cat := d.Catalog()
	if cat != nil && (cat.Has("StructTreeRoot") || cat.Dict("MarkInfo").Bool("Marked", false)) {
		return tagErr(TagAlreadyTagged, -1, "the document is tagged already; RemoveTags first")
	}
	for i := 0; i < d.NumPages(); i++ {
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
			return tagErr(TagAlreadyTagged, i, "the page has marked content with an /MCID")
		}
	}
	return nil
}

// tagResolve turns the plan's content references into claims on glyph slots, areas and
// annotations, per page. roles maps an element id to its structure type.
func (d *Document) tagResolve(plan *TagPlan) (map[int]*tagPageClaims, []string, error) {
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
	claim := func(c TagContent, cl tagClaim) error {
		page := c.page
		if c.pt != nil {
			page = c.pt.Index
			if c.pt.doc != d || !c.pt.retained {
				return tagErr(TagForeignContent, page, "the extraction is from another document or kept no glyphs")
			}
		}
		if page < 0 || page >= d.NumPages() {
			return tagErr(TagForeignContent, page, "the page does not exist")
		}
		pc := pageClaims(page)
		switch c.kind {
		case tagKGraphics:
			r := device.Rect{X0: c.rect.Left - 1, Y0: c.rect.Bottom - 1, X1: c.rect.Right + 1, Y1: c.rect.Top + 1}
			pc.areas = append(pc.areas, tagArea{r: r, c: cl})
		case tagKAnnot:
			if c.annot.Page.doc != d {
				return tagErr(TagForeignContent, page, "the annotation is from another document")
			}
			if cl.owner < 1 {
				return nil
			}
			if _, dup := pc.annots[c.annot.Dict]; dup {
				return tagErr(TagDuplicateContent, page, "the annotation is held by two elements")
			}
			pc.annots[c.annot.Dict] = cl.owner
		default:
			pc.slotsN = c.pt.slots
			for _, gi := range c.glyphIndices() {
				if gi < 0 || gi >= len(c.pt.glyphs) {
					return tagErr(TagForeignContent, page, "the extraction does not match its own glyphs")
				}
				slot := c.pt.glyphs[gi].SourceIndex
				old, held := pc.slots[slot]
				switch {
				case !held:
					pc.slots[slot] = cl
				case old.weak && !cl.weak:
					pc.slots[slot] = cl
				case cl.weak:
				default:
					return tagErr(TagDuplicateContent, page, "a glyph is referenced twice")
				}
			}
		}
		return nil
	}
	var stack []*TagElement
	for i := len(plan.top) - 1; i >= 0; i-- {
		stack = append(stack, plan.top[i])
	}
	for len(stack) > 0 {
		e := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		for len(roles) <= e.id {
			roles = append(roles, "")
		}
		roles[e.id] = string(e.Role)
		for i := len(e.children) - 1; i >= 0; i-- {
			if e.children[i].elem != nil {
				stack = append(stack, e.children[i].elem)
			}
		}
		for ci, c := range e.children {
			if c.elem != nil {
				continue
			}
			if err := claim(c.cont, tagClaim{owner: e.id, cref: ci}); err != nil {
				return nil, nil, err
			}
		}
	}
	for _, a := range plan.artifacts {
		if err := claim(a.cont, tagClaim{owner: tagArtOwner(a.kind), cref: -1, weak: a.weak}); err != nil {
			return nil, nil, err
		}
	}
	return claims, roles, nil
}

// glyphIndices returns the page glyph indices a text reference names.
func (c TagContent) glyphIndices() []int {
	pt := c.pt
	var out []int
	words := func(ws []TextWord) {
		for _, w := range ws {
			out = append(out, w.Glyphs...)
		}
	}
	switch c.kind {
	case tagKBlock:
		for _, l := range pt.Blocks[c.block].Lines {
			words(l.Words)
		}
	case tagKLines:
		for _, l := range pt.Blocks[c.block].Lines[c.first : c.first+c.count] {
			words(l.Words)
		}
	case tagKWords:
		words(pt.Blocks[c.block].Lines[c.line].Words[c.first : c.first+c.count])
	case tagKCell:
		l := &pt.Blocks[c.block].Lines[c.line]
		from, to := l.CellStarts[c.cell], len(l.Words)
		if c.cell+1 < len(l.CellStarts) {
			to = l.CellStarts[c.cell+1]
		}
		if from < 0 {
			from = 0
		}
		if to > len(l.Words) {
			to = len(l.Words)
		}
		if from < to {
			words(l.Words[from:to])
		}
	}
	return out
}

// text is the words' text of a text reference, joined by spaces.
func (c TagContent) text() string {
	pt := c.pt
	if pt == nil {
		return ""
	}
	var ws []TextWord
	switch c.kind {
	case tagKBlock:
		for _, l := range pt.Blocks[c.block].Lines {
			ws = append(ws, l.Words...)
		}
	case tagKLines:
		for _, l := range pt.Blocks[c.block].Lines[c.first : c.first+c.count] {
			ws = append(ws, l.Words...)
		}
	case tagKWords:
		ws = pt.Blocks[c.block].Lines[c.line].Words[c.first : c.first+c.count]
	case tagKCell:
		l := &pt.Blocks[c.block].Lines[c.line]
		from, to := l.CellStarts[c.cell], len(l.Words)
		if c.cell+1 < len(l.CellStarts) {
			to = l.CellStarts[c.cell+1]
		}
		if from >= 0 && from < to && to <= len(l.Words) {
			ws = l.Words[from:to]
		}
	}
	s := ""
	for i, w := range ws {
		if i > 0 {
			s += " "
		}
		s += w.Text
	}
	return s
}

// ---- writing --------------------------------------------------------------------------------------

type tagOut struct {
	d      *Document
	plan   *TagPlan
	claims map[int]*tagPageClaims
	res    *TagResult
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

func (d *Document) tagWrite(plan *TagPlan, claims map[int]*tagPageClaims, units []*tagUnit, res *TagResult) error {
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
	if len(plan.top) > 0 {
		docRef, err = d.AddObject(NewDict())
		if err != nil {
			return err
		}
		res.ElementsWritten++
	}
	var all []*TagElement
	var stack []*TagElement
	for i := len(plan.top) - 1; i >= 0; i-- {
		stack = append(stack, plan.top[i])
	}
	for len(stack) > 0 {
		e := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		all = append(all, e)
		for i := len(e.children) - 1; i >= 0; i-- {
			if e.children[i].elem != nil {
				stack = append(stack, e.children[i].elem)
			}
		}
	}
	for _, e := range all {
		r, err := d.AddObject(NewDict())
		if err != nil {
			return err
		}
		w.refs[e.id] = r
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
	if len(plan.top) > 0 {
		nd, _ := d.resolveAt(docRef, d.newest).(*Dict)
		nd.Set("Type", Name("StructElem"))
		nd.Set("S", Name("Document"))
		nd.Set("P", rootRef)
		k := NewArray()
		for _, t := range plan.top {
			k.Append(w.refs[t.id])
		}
		nd.Set("K", singleOrArray(k))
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
		if err := p.dict.Put("Resources", res); err != nil {
			return err
		}
	}
	w.note(u, p.index, Ref{})
	if hasContent {
		key := w.nextKey()
		if err := p.dict.Put("StructParents", Int(key)); err != nil {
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
		arr.Append(nil)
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
			nd.Set(k, redCopyRaw(base.Raw(k)))
		}
	}
	xd := NewDict()
	if base != nil {
		if old := base.Dict("XObject"); old != nil {
			for _, k := range old.Keys() {
				xd.Set(k, redCopyRaw(old.Raw(k)))
			}
		}
	}
	for _, x := range u.newX {
		ref, err := w.formCopy(x.unit, page)
		if err != nil {
			return nil, err
		}
		xd.Set(x.name, ref)
	}
	nd.Set("XObject", xd)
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
		nd.Set(k, redCopyRaw(src.Raw(k)))
	}
	res, err := w.resources(u, src.Dict("Resources"), page)
	if err != nil {
		return Ref{}, err
	}
	if res == nil {
		if r := src.Raw("Resources"); r != nil {
			nd.Set("Resources", redCopyRaw(r))
		}
	} else {
		nd.Set("Resources", res)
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
		nd.Set("StructParents", Int(key))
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
func (w *tagOut) element(e *TagElement, docRef Ref) error {
	d := w.d
	nd, _ := d.resolveAt(w.refs[e.id], d.newest).(*Dict)
	if nd == nil {
		return editErr("a structure element could not be stored")
	}
	nd.Set("Type", Name("StructElem"))
	nd.Set("S", Name(string(e.Role)))
	if e.parent != nil {
		nd.Set("P", w.refs[e.parent.id])
	} else {
		nd.Set("P", docRef)
	}
	if e.Alt != "" {
		nd.Set("Alt", TextString(e.Alt))
	}
	if e.ActualText != "" {
		nd.Set("ActualText", TextString(e.ActualText))
	}
	if e.Lang != "" {
		nd.Set("Lang", TextString(e.Lang))
	}
	if e.Scope != TagScopeNone || e.RowSpan > 1 || e.ColSpan > 1 {
		a := NewDict()
		a.Set("O", Name("Table"))
		if e.Scope != TagScopeNone {
			a.Set("Scope", Name(string(e.Scope)))
		}
		// A span of 1 is the default (ISO 32000-2 14.8.5.7), so it is not written.
		if e.RowSpan > 1 {
			a.Set("RowSpan", Int(e.RowSpan))
		}
		if e.ColSpan > 1 {
			a.Set("ColSpan", Int(e.ColSpan))
		}
		nd.Set("A", a)
	}
	// The element's page: that of its first sequence, else of its first annotation.
	seqs := w.byOwner[e.id]
	pg := -1
	if len(seqs) > 0 {
		pg = seqs[0].page
	}
	for _, c := range e.children {
		if pg < 0 && c.elem == nil && c.cont.kind == tagKAnnot {
			pg = c.cont.page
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
		nd.Set("Pg", pageRef(pg))
	}
	k := NewArray()
	for ci, c := range e.children {
		if c.elem != nil {
			k.Append(w.refs[c.elem.id])
			continue
		}
		if c.cont.kind == tagKAnnot {
			ent, err := w.objr(e, c.cont, pageRef(c.cont.page))
			if err != nil {
				return err
			}
			if ent != nil {
				k.Append(ent)
			}
			continue
		}
		for _, sr := range seqs {
			if sr.seq.cref != ci {
				continue
			}
			if sr.form.IsZero() && sr.page == pg {
				k.Append(Int(sr.seq.mcid))
				continue
			}
			m := NewDict()
			m.Set("Type", Name("MCR"))
			m.Set("Pg", pageRef(sr.page))
			m.Set("MCID", Int(sr.seq.mcid))
			if !sr.form.IsZero() {
				m.Set("Stm", sr.form)
			}
			k.Append(m)
		}
	}
	switch k.Len() {
	case 0:
		w.res.Warnings = append(w.res.Warnings, "element "+string(e.Role)+" has no content")
	default:
		nd.Set("K", singleOrArray(k))
	}
	return d.SetObject(w.refs[e.id].Number, nd)
}

// objr writes the object reference of an annotation held by e and ties the annotation to the parent tree.
func (w *tagOut) objr(e *TagElement, c TagContent, pg Ref) (Object, error) {
	d := w.d
	a := c.annot.Dict
	ref := a.Ref()
	if ref.IsZero() {
		r, err := d.AddObject(a)
		if err != nil {
			return nil, err
		}
		ref = r
		arr := c.annot.Page.dict.Array("Annots")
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
	key, seen := w.annotKey[a]
	if !seen {
		key = w.nextKey()
		w.annotKey[a] = key
		if err := a.Put("StructParent", Int(key)); err != nil {
			return nil, err
		}
		w.parents[key] = w.refs[e.id]
		w.res.AnnotationsTagged++
	}
	if !a.Has("Contents") {
		text := e.Alt
		if text == "" {
			for _, ch := range e.children {
				if ch.elem == nil && ch.cont.kind != tagKAnnot {
					if t := ch.cont.text(); t != "" {
						if text != "" {
							text += " "
						}
						text += t
					}
				}
			}
		}
		if text != "" {
			if err := a.Put("Contents", TextString(text)); err != nil {
				return nil, err
			}
		}
	}
	m := NewDict()
	m.Set("Type", Name("OBJR"))
	m.Set("Obj", ref)
	m.Set("Pg", pg)
	return m, nil
}

// finish writes the structure tree root, the parent tree and the catalog entries.
func (w *tagOut) finish(docRef Ref) error {
	d := w.d
	root := NewDict()
	root.Set("Type", Name("StructTreeRoot"))
	if !docRef.IsZero() {
		root.Set("K", docRef)
	}
	keys := make([]int, 0, len(w.parents))
	for k := range w.parents {
		keys = append(keys, k)
	}
	sort.Ints(keys)
	nums := NewArray()
	for _, k := range keys {
		nums.Append(Int(k))
		nums.Append(w.parents[k])
	}
	pt := NewDict()
	pt.Set("Nums", nums)
	root.Set("ParentTree", pt)
	root.Set("ParentTreeNextKey", Int(w.keys))
	if err := d.SetObject(w.root.Number, root); err != nil {
		return err
	}
	cat := d.Catalog()
	if err := cat.Put("StructTreeRoot", w.root); err != nil {
		return err
	}
	mi := NewDict()
	mi.Set("Marked", Bool(true))
	if err := cat.Put("MarkInfo", mi); err != nil {
		return err
	}
	if w.plan.Language != "" {
		if err := cat.Put("Lang", TextString(w.plan.Language)); err != nil {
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
