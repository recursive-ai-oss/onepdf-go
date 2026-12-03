package sign

import (
	"bytes"
	"sort"

	"recursiveai.org/go/onepdf"
)

// Bounds on the comparison of revisions.
const (
	maxRevisionsCompared = 256
	maxObjectsCompared   = 1 << 20
	maxWalk              = 1 << 16
)

// markup subtypes that an approval signature lets through (see analyzeChanges).
var markupSubtypes = map[onepdf.Name]bool{
	"Highlight": true, "StrikeOut": true, "Underline": true, "Squiggly": true, "Caret": true,
}

// fieldInfo is what the form tree says about one field or widget object.
type fieldInfo struct {
	name string
	sig  bool
}

// pageScan is what the page tree says about one revision.
type pageScan struct {
	pages     map[int]bool
	annots    map[int]bool // annotation dictionaries
	annotsArr map[int]bool // indirect /Annots arrays
	contents  map[int]bool // content streams and resource dictionaries
}

// stepper compares one revision with the one before it.
type stepper struct {
	v   *verifier
	s   *Signature
	out *Verification

	level     int  // permission in force, 1 to 3
	markupOK  bool // approval signature: text markup may be added
	locks     []*FieldLock
	a, b      onepdf.Revision
	newObj    map[int]bool
	claimed   map[int]bool
	isDTS     bool
	fieldsB   map[int]*fieldInfo
	fieldsA   map[int]*fieldInfo
	pagesA    *pageScan
	pagesB    *pageScan
	fieldsArr map[int]bool // indirect AcroForm /Fields arrays
	budget    int
}

func (st *stepper) add(num int, cat ChangeCategory, allowed bool, desc string) {
	if len(st.out.Changes) < st.v.cfg.maxChanges {
		st.out.Changes = append(st.out.Changes, Change{Object: num, Category: cat, Allowed: allowed, Description: desc})
	}
}

// permits says whether a change of the given shape may pass at the permission in force.
// A signature-shaped change (a new signature field, its flags) also passes at any level
// in an update that adds a document time-stamp (ISO 32000-2 Table 257).
func (st *stepper) permits(sigShaped bool) bool {
	return st.level >= 2 || (sigShaped && st.isDTS)
}

func (st *stepper) locked(name string) bool {
	for _, l := range st.locks {
		switch l.Action {
		case LockAll:
			return true
		case LockInclude:
			if lockNames(l, name) {
				return true
			}
		case LockExclude:
			if !lockNames(l, name) {
				return true
			}
		}
	}
	return false
}

// lockNames reports whether the lock lists name, or one of its ancestors.
func lockNames(l *FieldLock, name string) bool {
	for _, f := range l.Fields {
		if f == name || (len(name) > len(f) && name[:len(f)] == f && name[len(f)] == '.') {
			return true
		}
	}
	return false
}

// analyzeChanges compares every later revision with the one before it and
// sets Coverage and Changes. The rules are those of ISO 32000-2 12.8.2.2
// (Table 257) and 12.7.5.5 (field locks), applied advisorily: a viewer may be stricter.
func (v *verifier) analyzeChanges(s *Signature, out *Verification) {
	out.Changes = []Change{}
	if !s.geometry || s.covered < 0 {
		out.Coverage = CoverageUnknown
		return
	}
	if !s.later {
		out.Coverage = CoverageWholeDocument
		return
	}
	if !v.cfg.analyze {
		out.Coverage = CoverageAllowedChanges
		return
	}
	st := &stepper{v: v, s: s, out: out, level: 2, budget: v.cfg.maxCompares}
	if out.DocMDP > 0 {
		st.level = out.DocMDP
	}
	markup := out.DocMDP == 0
	// Field locks come from this signature and every signature made before it.
	for _, o := range v.sigs {
		if o.covered < 0 || o.covered > s.covered {
			continue
		}
		if l := o.FieldLock(); l != nil {
			st.locks = append(st.locks, l)
			if l.Permission > 0 {
				markup = false
				if l.Permission < st.level {
					st.level = l.Permission
				}
			}
		}
	}
	st.markupOK = markup
	last := len(v.doc.Revisions()) - 1
	for k := s.covered + 1; k <= last; k++ {
		if k-s.covered > maxRevisionsCompared {
			st.add(0, ChangeOther, false, "too many later revisions to compare")
			break
		}
		if v.cfg.ctx.Err() != nil {
			break
		}
		st.step(k)
	}
	if s.trailer {
		st.add(0, ChangeOther, false, "data follows the last revision and is not covered by any signature")
	}
	out.Coverage = CoverageAllowedChanges
	for _, c := range out.Changes {
		if !c.Allowed {
			out.Coverage = CoverageDisallowedChanges
			break
		}
	}
}

func entryEqual(a, b onepdf.XRefEntry) bool {
	return a.Kind == b.Kind && a.Generation == b.Generation && a.Offset == b.Offset && a.Container == b.Container && a.Index == b.Index
}

// objectsOf returns the numbers of a revision's objects in increasing order.
func objectsOf(r onepdf.Revision) []int {
	var out []int
	for n := range r.Objects() {
		out = append(out, n)
		if len(out) >= maxObjectsCompared {
			break
		}
	}
	return out
}

type objDiff struct {
	num      int
	old, new onepdf.Object
	had, has bool
}

func (st *stepper) step(k int) {
	st.a, st.b = st.v.doc.Revisions()[k-1], st.v.doc.Revisions()[k]
	st.newObj, st.claimed = map[int]bool{}, map[int]bool{}
	st.isDTS = false
	// The union of both revisions' object numbers, then those whose content differs.
	na, nb := objectsOf(st.a), objectsOf(st.b)
	nums := mergeSorted(na, nb)
	var diffs []objDiff
	for _, n := range nums {
		ea, oka := st.a.Lookup(n)
		eb, okb := st.b.Lookup(n)
		had := oka && ea.Kind != onepdf.EntryFree
		has := okb && eb.Kind != onepdf.EntryFree
		if !had && !has {
			continue
		}
		if had && has && entryEqual(ea, eb) {
			continue
		}
		d := objDiff{num: n, had: had, has: has}
		if had {
			d.old, _ = st.a.Object(n)
		}
		if has {
			d.new, _ = st.b.Object(n)
		}
		if isStructural(d.old) || isStructural(d.new) {
			continue
		}
		if had && has && st.equal(d.old, d.new) {
			continue
		}
		if !had {
			st.newObj[n] = true
		}
		diffs = append(diffs, d)
	}
	for _, d := range diffs {
		if dd := dictOf(d.new); dd != nil {
			if t, _ := dd.Name("Type"); t == "DocTimeStamp" {
				st.isDTS = true
			}
		}
	}
	st.fieldsA, st.fieldsB = st.walkFields(st.a), st.walkFields(st.b)
	st.pagesA, st.pagesB = st.scanPages(st.a), st.scanPages(st.b)
	st.fieldsArr = map[int]bool{}
	if arr, ok := st.b.Catalog().Dict("AcroForm").Raw("Fields").(onepdf.Ref); ok {
		st.fieldsArr[arr.Number] = true
	}

	rootA, _ := st.a.Trailer().Raw("Root").(onepdf.Ref)
	rootB, _ := st.b.Trailer().Raw("Root").(onepdf.Ref)
	if rootA.Number != rootB.Number {
		st.add(rootB.Number, ChangeOther, false, "the document catalog was replaced")
		st.claimed[rootB.Number] = true
	}
	infoA, _ := st.a.Trailer().Raw("Info").(onepdf.Ref)
	infoB, _ := st.b.Trailer().Raw("Info").(onepdf.Ref)
	if infoA.Number != infoB.Number && infoB.Number != 0 {
		st.add(infoB.Number, ChangeOther, true, "the document information dictionary was replaced")
		st.claimed[infoB.Number] = true
	}
	dss := st.reach(st.b.Catalog().Raw("DSS"))
	var meta int
	if r, ok := st.b.Catalog().Raw("Metadata").(onepdf.Ref); ok {
		meta = r.Number
	}
	acroB, _ := st.b.Catalog().Raw("AcroForm").(onepdf.Ref)

	byNum := map[int]objDiff{}
	for _, d := range diffs {
		byNum[d.num] = d
	}
	if d, ok := byNum[rootB.Number]; ok && rootA.Number == rootB.Number && d.had && d.has {
		st.catalogRule(d.num, dictOf(d.old), dictOf(d.new))
		st.claimed[d.num] = true
	}
	for _, d := range diffs {
		if st.claimed[d.num] {
			continue
		}
		n := d.num
		switch {
		case d.had && d.has:
			st.existing(d, infoB.Number, meta, acroB.Number, dss)
		case d.had && !d.has:
			st.deleted(d)
		}
		st.claimed[n] = true
	}
	for _, d := range diffs {
		if st.claimed[d.num] || !d.has || d.had {
			continue
		}
		if dss[d.num] {
			st.add(d.num, ChangeValidationData, true, "validation data added")
		} else {
			st.add(d.num, ChangeOther, true, "a new object that no checked object refers to")
		}
	}
}

func mergeSorted(a, b []int) []int {
	out := make([]int, 0, len(a)+len(b))
	i, j := 0, 0
	for i < len(a) || j < len(b) {
		switch {
		case j >= len(b) || (i < len(a) && a[i] < b[j]):
			out = append(out, a[i])
			i++
		case i >= len(a) || b[j] < a[i]:
			out = append(out, b[j])
			j++
		default:
			out = append(out, a[i])
			i++
			j++
		}
	}
	return out
}

// isStructural reports a cross-reference or object stream: written by every update, never a document change.
func isStructural(o onepdf.Object) bool {
	s, ok := o.(*onepdf.Stream)
	if !ok {
		return false
	}
	t, _ := s.Dict().Name("Type")
	return t == "XRef" || t == "ObjStm"
}

func dictOf(o onepdf.Object) *onepdf.Dict {
	switch v := o.(type) {
	case *onepdf.Dict:
		return v
	case *onepdf.Stream:
		return v.Dict()
	}
	return nil
}

// existing classifies an object that was in the signed revision and was changed.
func (st *stepper) existing(d objDiff, info, meta, acro int, dss map[int]bool) {
	n := d.num
	switch {
	case n == info:
		st.add(n, ChangeOther, true, "the document information dictionary changed")
	case n == meta:
		st.add(n, ChangeOther, true, "the document metadata changed")
	case dss[n]:
		st.add(n, ChangeValidationData, true, "validation data changed")
	case n == acro:
		st.formRule(n, dictOf(d.old), dictOf(d.new))
	case st.fieldsArr[n]:
		st.fieldsRule(n, listItems(d.old), listItems(d.new))
	case st.fieldsB[n] != nil || st.fieldsA[n] != nil:
		fi := st.fieldsB[n]
		if fi == nil {
			fi = st.fieldsA[n]
		}
		st.fieldRule(n, dictOf(d.old), dictOf(d.new), fi)
	case st.pagesB.pages[n] || st.pagesA.pages[n]:
		st.pageRule(n, dictOf(d.old), dictOf(d.new))
	case st.pagesB.annotsArr[n] || st.pagesA.annotsArr[n]:
		st.annotsRule(n, listItems(d.old), listItems(d.new))
	case st.pagesB.annots[n] || st.pagesA.annots[n]:
		st.add(n, ChangeAnnotation, st.level == 3, "an existing annotation changed")
		st.claimReach(d.new)
	case st.pagesA.contents[n] || st.pagesB.contents[n]:
		st.add(n, ChangePageContent, false, "page content or resources changed")
		st.claimReach(d.new)
	default:
		st.add(n, ChangeOther, false, "an object of the signed revision changed")
		st.claimReach(d.new)
	}
}

func (st *stepper) deleted(d objDiff) {
	if st.pagesA.annots[d.num] || st.pagesA.annotsArr[d.num] {
		st.add(d.num, ChangeAnnotation, st.level == 3, "an annotation was deleted")
		return
	}
	st.add(d.num, ChangeOther, false, "an object of the signed revision was deleted")
}

// equal compares two objects structurally: references by number and generation,
// dictionaries without regard to key order, streams by dictionary and stored bytes.
func (st *stepper) equal(x, y onepdf.Object) bool {
	type pair struct{ x, y onepdf.Object }
	stack := []pair{{x, y}}
	for len(stack) > 0 {
		p := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if st.budget--; st.budget < 0 {
			return false
		}
		switch a := p.x.(type) {
		case nil:
			if p.y != nil {
				return false
			}
		case onepdf.Bool, onepdf.Int, onepdf.Real, onepdf.String, onepdf.Name, onepdf.Ref:
			if p.x != p.y {
				return false
			}
		case *onepdf.Array:
			b, ok := p.y.(*onepdf.Array)
			if !ok || a.Len() != b.Len() {
				return false
			}
			for i := 0; i < a.Len(); i++ {
				stack = append(stack, pair{a.Raw(i), b.Raw(i)})
			}
		case *onepdf.Dict:
			b, ok := p.y.(*onepdf.Dict)
			if !ok || !dictEqual(a, b, func(x, y onepdf.Object) { stack = append(stack, pair{x, y}) }) {
				return false
			}
		case *onepdf.Stream:
			b, ok := p.y.(*onepdf.Stream)
			if !ok || a.StoredLength() != b.StoredLength() {
				return false
			}
			if !dictEqual(a.Dict(), b.Dict(), func(x, y onepdf.Object) { stack = append(stack, pair{x, y}) }) {
				return false
			}
			ra, e1 := a.Raw()
			rb, e2 := b.Raw()
			if e1 != nil || e2 != nil || !bytes.Equal(ra, rb) {
				return false
			}
		default:
			return false
		}
	}
	return true
}

// dictEqual checks that two dictionaries have the same keys and queues each pair of values for comparison.
func dictEqual(a, b *onepdf.Dict, push func(x, y onepdf.Object)) bool {
	if a.Len() != b.Len() {
		return false
	}
	for k, av := range a.All() {
		if !b.Has(k) {
			return false
		}
		push(av, b.Raw(k))
	}
	return true
}

// equalRaw compares two values as stored: references by number, direct values by content.
func (st *stepper) equalRaw(x, y onepdf.Object) bool { return st.equal(x, y) }

// listItems returns the elements of an array object as stored.
func listItems(o onepdf.Object) []onepdf.Object {
	a, ok := o.(*onepdf.Array)
	if !ok {
		return nil
	}
	var out []onepdf.Object
	for _, v := range a.All() {
		out = append(out, v)
		if len(out) >= maxWalk {
			break
		}
	}
	return out
}

// rawList reads a list-valued entry that may be absent, direct or an indirect array, in revision rev.
func rawList(rev onepdf.Revision, d *onepdf.Dict, key string) []onepdf.Object {
	if d == nil {
		return nil
	}
	return listItems(rev.Resolve(d.Raw(key)))
}

// claimReach marks every new object reachable from o as accounted for.
func (st *stepper) claimReach(o onepdf.Object) {
	for n := range st.reachNew(o) {
		st.claimed[n] = true
	}
}

// reachNew returns the new objects reachable from o in the newer revision.
func (st *stepper) reachNew(o onepdf.Object) map[int]bool {
	out := map[int]bool{}
	for n := range st.reach(o) {
		if st.newObj[n] {
			out[n] = true
		}
	}
	return out
}

// reach returns the numbers of every object reachable from o in the newer revision (o itself, if a reference, included).
func (st *stepper) reach(o onepdf.Object) map[int]bool {
	out := map[int]bool{}
	if st.b.Index() < 0 {
		return out
	}
	stack := []onepdf.Object{o}
	visits := 0
	for len(stack) > 0 && visits < maxWalk {
		cur := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		visits++
		switch v := cur.(type) {
		case onepdf.Ref:
			if out[v.Number] {
				continue
			}
			out[v.Number] = true
			if r, err := st.b.Object(v.Number); err == nil {
				stack = append(stack, r)
			}
		case *onepdf.Array:
			for _, e := range v.All() {
				stack = append(stack, e)
			}
		case *onepdf.Dict:
			for _, e := range v.All() {
				stack = append(stack, e)
			}
		case *onepdf.Stream:
			for _, e := range v.Dict().All() {
				stack = append(stack, e)
			}
		}
	}
	return out
}

// walkFields maps the object number of every field and widget in the revision's form.
func (st *stepper) walkFields(rev onepdf.Revision) map[int]*fieldInfo {
	out := map[int]*fieldInfo{}
	form := rev.Catalog().Dict("AcroForm")
	items := rawList(rev, form, "Fields")
	type node struct {
		d    *onepdf.Dict
		name string
		ft   onepdf.Name
	}
	var stack []node
	for i := len(items) - 1; i >= 0; i-- {
		if d, ok := rev.Resolve(items[i]).(*onepdf.Dict); ok {
			stack = append(stack, node{d: d})
		}
	}
	seen := map[int]bool{}
	for visits := 0; len(stack) > 0 && visits < maxWalk; visits++ {
		n := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		num := n.d.Ref().Number
		if num != 0 {
			if seen[num] {
				continue
			}
			seen[num] = true
		}
		name := n.name
		if t, ok := n.d.Text("T"); ok {
			if name != "" {
				name += "."
			}
			name += t.Text()
		}
		ft := n.ft
		if v, ok := n.d.Name("FT"); ok {
			ft = v
		}
		if num != 0 {
			out[num] = &fieldInfo{name: name, sig: ft == "Sig"}
		}
		kids := rawList(rev, n.d, "Kids")
		for i := len(kids) - 1; i >= 0; i-- {
			if k, ok := rev.Resolve(kids[i]).(*onepdf.Dict); ok {
				stack = append(stack, node{d: k, name: name, ft: ft})
			}
		}
	}
	return out
}

// scanPages walks the page tree of a revision.
func (st *stepper) scanPages(rev onepdf.Revision) *pageScan {
	ps := &pageScan{pages: map[int]bool{}, annots: map[int]bool{}, annotsArr: map[int]bool{}, contents: map[int]bool{}}
	root := rev.Resolve(rev.Catalog().Raw("Pages"))
	top, ok := root.(*onepdf.Dict)
	if !ok {
		return ps
	}
	stack := []*onepdf.Dict{top}
	seen := map[int]bool{}
	for visits := 0; len(stack) > 0 && visits < maxWalk; visits++ {
		n := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		num := n.Ref().Number
		if num != 0 {
			if seen[num] {
				continue
			}
			seen[num] = true
		}
		if kids := rawList(rev, n, "Kids"); n.Has("Kids") {
			for i := len(kids) - 1; i >= 0; i-- {
				if k, ok := rev.Resolve(kids[i]).(*onepdf.Dict); ok {
					stack = append(stack, k)
				}
			}
			continue
		}
		if num != 0 {
			ps.pages[num] = true
		}
		if r, ok := n.Raw("Annots").(onepdf.Ref); ok {
			ps.annotsArr[r.Number] = true
		}
		for _, it := range rawList(rev, n, "Annots") {
			if r, ok := it.(onepdf.Ref); ok {
				ps.annots[r.Number] = true
			}
		}
		switch c := n.Raw("Contents").(type) {
		case onepdf.Ref:
			ps.contents[c.Number] = true
			for _, it := range listItems(rev.Resolve(c)) {
				if r, ok := it.(onepdf.Ref); ok {
					ps.contents[r.Number] = true
				}
			}
		case *onepdf.Array:
			for _, it := range listItems(c) {
				if r, ok := it.(onepdf.Ref); ok {
					ps.contents[r.Number] = true
				}
			}
		}
		if r, ok := n.Raw("Resources").(onepdf.Ref); ok {
			ps.contents[r.Number] = true
		}
	}
	return ps
}

// catalogRule judges a changed catalog key by key.
func (st *stepper) catalogRule(num int, oldD, newD *onepdf.Dict) {
	for _, k := range unionKeys(oldD, newD) {
		if st.equalRaw(oldD.Raw(k), newD.Raw(k)) {
			continue
		}
		switch k {
		case "AcroForm":
			form := st.b.Resolve(newD.Raw(k))
			var of *onepdf.Dict
			if oldD.Has(k) {
				of, _ = st.a.Resolve(oldD.Raw(k)).(*onepdf.Dict)
			}
			fd, _ := form.(*onepdf.Dict)
			if fd == nil {
				st.add(num, ChangeOther, false, "the catalog's /AcroForm was replaced by something that is not a form")
				continue
			}
			if r, ok := newD.Raw(k).(onepdf.Ref); ok {
				st.claimed[r.Number] = true
			}
			st.formRule(num, of, fd)
		case "DSS":
			st.add(num, ChangeValidationData, true, "validation data (/DSS) was added or changed")
			st.claimReach(newD.Raw(k))
		case "Metadata":
			st.add(num, ChangeOther, true, "the document metadata changed")
			st.claimReach(newD.Raw(k))
		default:
			st.add(num, ChangeOther, false, "the catalog entry /"+k+" changed")
			st.claimReach(newD.Raw(k))
		}
	}
}

func unionKeys(a, b *onepdf.Dict) []string {
	seen := map[string]bool{}
	var out []string
	for _, d := range []*onepdf.Dict{a, b} {
		for _, k := range d.Keys() {
			if !seen[k] {
				seen[k] = true
				out = append(out, k)
			}
		}
	}
	sort.Strings(out)
	return out
}

// formRule judges a change to the AcroForm dictionary (oldD may be nil when the update created the form).
func (st *stepper) formRule(num int, oldD, newD *onepdf.Dict) {
	for _, k := range unionKeys(oldD, newD) {
		if st.equalRaw(oldD.Raw(k), newD.Raw(k)) {
			continue
		}
		switch k {
		case "Fields":
			var ol []onepdf.Object
			if oldD != nil {
				ol = rawList(st.a, oldD, k)
			}
			if r, ok := newD.Raw(k).(onepdf.Ref); ok {
				st.claimed[r.Number] = true
			}
			st.fieldsRule(num, ol, rawList(st.b, newD, k))
		case "SigFlags":
			o, n := oldD.IntOr(k, 0), newD.IntOr(k, 0)
			ok := n&o == o && st.permits(true)
			st.add(num, ChangeNewSignature, ok, "the form's signature flags changed")
		case "DR":
			ok := st.gainsOnly(oldD.Get(k), newD.Get(k)) && st.permits(true)
			st.add(num, ChangeOther, ok, "the form's default resources changed")
			st.claimReach(newD.Raw(k))
		default:
			st.add(num, ChangeOther, false, "the form entry /"+k+" changed")
			st.claimReach(newD.Raw(k))
		}
	}
}

// gainsOnly reports whether new holds everything old does, unchanged, and perhaps more (a resource dictionary that only gained entries).
func (st *stepper) gainsOnly(oldO, newO onepdf.Object) bool {
	od, ok1 := oldO.(*onepdf.Dict)
	nd, ok2 := newO.(*onepdf.Dict)
	if oldO == nil {
		return ok2
	}
	if !ok1 || !ok2 {
		return false
	}
	for k, ov := range od.All() {
		nv := nd.Raw(k)
		if st.equalRaw(ov, nv) {
			continue
		}
		// A sub-dictionary (the font resources, say) may itself have gained entries.
		if !st.gainsOnly(st.a.Resolve(ov), st.b.Resolve(nv)) {
			return false
		}
		if _, ok := st.a.Resolve(ov).(*onepdf.Dict); !ok {
			return false
		}
	}
	return true
}

// fieldsRule judges the /Fields list of the form (or a /Kids list): appended
// new fields are form fill, anything else is a change to the form's structure.
func (st *stepper) fieldsRule(num int, oldL, newL []onepdf.Object) {
	if !st.prefix(oldL, newL) {
		st.add(num, ChangeFormFieldValue, false, "a field was removed, replaced or reordered in the form's field list")
		for _, it := range newL {
			st.claimReach(it)
		}
		return
	}
	for _, it := range newL[len(oldL):] {
		r, isRef := it.(onepdf.Ref)
		fi := st.fieldsB[r.Number]
		switch {
		case !isRef || !st.newObj[r.Number]:
			st.add(num, ChangeFormFieldValue, false, "an existing object was added to the form's field list")
		case fi != nil && fi.sig:
			st.add(r.Number, ChangeNewSignature, st.permits(true), "a signature field was added")
		default:
			st.add(r.Number, ChangeFormFieldValue, st.permits(false), "a form field was added")
		}
		st.claimReach(it)
	}
}

func (st *stepper) prefix(oldL, newL []onepdf.Object) bool {
	if len(oldL) > len(newL) {
		return false
	}
	for i := range oldL {
		if !st.equalRaw(oldL[i], newL[i]) {
			return false
		}
	}
	return true
}

// fieldRule judges a changed field or widget dictionary: its value, appearance
// and state may change at level 2 and above unless a lock covers it.
func (st *stepper) fieldRule(num int, oldD, newD *onepdf.Dict, fi *fieldInfo) {
	if newD == nil {
		st.add(num, ChangeFormFieldValue, false, "a field was replaced by something that is not a dictionary")
		return
	}
	var other []string
	gainedV := false
	for _, k := range unionKeys(oldD, newD) {
		if st.equalRaw(oldD.Raw(k), newD.Raw(k)) {
			continue
		}
		switch k {
		case "V":
			if fi.sig && !oldD.Has("V") {
				gainedV = true
			}
		case "AP", "AS", "I":
		case "Lock":
			if !(fi.sig && !oldD.Has("Lock")) {
				other = append(other, k)
			}
		case "Kids":
			ol, nl := rawList(st.a, oldD, k), rawList(st.b, newD, k)
			if !st.prefix(ol, nl) {
				other = append(other, k)
			}
		default:
			other = append(other, k)
		}
	}
	cat := ChangeFormFieldValue
	if fi.sig {
		cat = ChangeNewSignature
	}
	switch {
	case len(other) > 0:
		st.add(num, cat, false, "the field's /"+other[0]+" entry changed")
	case st.locked(fi.name):
		st.add(num, cat, false, "the field "+fi.name+" is locked by a signature")
	case fi.sig && !gainedV && oldD.Has("V"):
		st.add(num, cat, false, "a signed signature field changed")
	default:
		st.add(num, cat, st.permits(fi.sig && gainedV), "the value or appearance of field "+fi.name+" changed")
	}
	st.claimReach(newD)
}

// pageRule judges a changed page dictionary: only /Annots may differ.
func (st *stepper) pageRule(num int, oldD, newD *onepdf.Dict) {
	if newD == nil {
		st.add(num, ChangePageContent, false, "a page was replaced by something that is not a dictionary")
		return
	}
	for _, k := range unionKeys(oldD, newD) {
		if st.equalRaw(oldD.Raw(k), newD.Raw(k)) {
			continue
		}
		if k == "Annots" {
			st.annotsRule(num, rawList(st.a, oldD, k), rawList(st.b, newD, k))
			continue
		}
		cat := ChangeOther
		if k == "Contents" || k == "Resources" {
			cat = ChangePageContent
		}
		st.add(num, cat, false, "the page entry /"+k+" changed")
		st.claimReach(newD.Raw(k))
	}
}

// annotsRule judges an /Annots list: new entries may be appended; anything else is an annotation change.
func (st *stepper) annotsRule(num int, oldL, newL []onepdf.Object) {
	if !st.prefix(oldL, newL) {
		st.add(num, ChangeAnnotation, st.level == 3, "an annotation was removed, replaced or reordered")
		for _, it := range newL {
			st.claimReach(it)
		}
		return
	}
	added := newL[len(oldL):]
	// Popups are judged with their parents, so find the markup annotations first.
	markupNew := map[int]bool{}
	for _, it := range added {
		if r, ok := it.(onepdf.Ref); ok && st.newObj[r.Number] {
			if d, _ := st.b.Resolve(it).(*onepdf.Dict); d != nil {
				if t, _ := d.Name("Subtype"); markupSubtypes[t] {
					markupNew[r.Number] = true
				}
			}
		}
	}
	for _, it := range added {
		r, isRef := it.(onepdf.Ref)
		d, _ := st.b.Resolve(it).(*onepdf.Dict)
		obj := num
		if isRef {
			obj = r.Number
		}
		switch {
		case d == nil:
			st.add(obj, ChangeAnnotation, false, "an annotation entry is not a dictionary")
		case isRef && !st.newObj[r.Number]:
			st.add(obj, ChangeAnnotation, st.level == 3, "an existing object was appended to the annotations")
		default:
			t, _ := d.Name("Subtype")
			switch {
			case t == "Widget":
				fi := st.fieldsB[obj]
				sig := fi != nil && fi.sig
				if fi == nil {
					ft, _ := d.Name("FT")
					sig = ft == "Sig"
				}
				cat := ChangeFormFieldValue
				if sig {
					cat = ChangeNewSignature
				}
				st.add(obj, cat, st.permits(sig), "a form widget was added")
			case markupSubtypes[t]:
				st.add(obj, ChangeAnnotation, st.level == 3 || st.markupOK, "a text markup annotation was added")
			case t == "Popup":
				parent, _ := d.Raw("Parent").(onepdf.Ref)
				st.add(obj, ChangeAnnotation, st.level == 3 || (st.markupOK && markupNew[parent.Number]), "a pop-up was added")
			default:
				st.add(obj, ChangeAnnotation, st.level == 3, "an annotation was added")
			}
		}
		st.claimReach(it)
	}
}
