package sign

// A field takes what it lacks from the field above it (ISO 32000-2 12.7.4.1).
// Which field that is can be read two ways: down the form's /Fields and /Kids,
// or up the /Parent entries, which is what viewers do. A widget that has no
// name of its own is no field to some viewers, which then read the value and
// the flags above it in place of its own. Where readings differ, or the
// parents cannot be followed to an end, every reading counts and the strictest
// answer stands: each value along the way is one, and a field is read-only or a
// push button if it or anything above it says so.

import (
	"slices"

	"recursiveai.org/go/onepdf"
	"recursiveai.org/go/onepdf/internal/hook"
)

// maxReadings bounds the ways one field is read besides the first.
const maxReadings = 4

// reading returns way i of reading the field besides the first, or the first.
func (fi *fieldInfo) reading(i int) *fieldInfo {
	if fi == nil || i >= len(fi.also) {
		return fi
	}
	return fi.also[i]
}

// plainSignature reports a signature field that every reading takes for one,
// with the same value.
func (fi *fieldInfo) plainSignature() bool {
	return fi != nil && fi.sig && !slices.ContainsFunc(fi.also, func(o *fieldInfo) bool {
		return !o.sig || o.value != fi.value || o.unfollowed
	})
}

func (fi *fieldInfo) lost() bool {
	return fi != nil && slices.ContainsFunc(fi.also, func(o *fieldInfo) bool { return o.unfollowed })
}

// note adds another reading of the field, if it says something new. Names
// are the same where they are one value.
func (st *stepper) note(fi *fieldInfo, o fieldInfo) {
	same := func(x *fieldInfo) bool {
		// Long strings of one length are read through to be told apart.
		if a, ok := x.value.(onepdf.String); ok {
			if b, ok := o.value.(onepdf.String); ok && len(a) == len(b) && !st.spend(len(a)>>10) {
				return false
			}
		}
		return x.name == o.name && x.ft == o.ft && x.ff == o.ff && x.value == o.value && x.unfollowed == o.unfollowed
	}
	if same(fi) || slices.ContainsFunc(fi.also, same) {
		return
	}
	if len(fi.also) == maxReadings {
		fi.also[0].unfollowed = true
		return
	}
	o.also = nil
	o.sig = o.ft == "Sig"
	fi.also = append(fi.also, &o)
}

// upward reads a field's name, type, flags and value along its /Parent
// entries. What they do not give is taken from down, the reading of the tree,
// but for the type of a field that has a /Parent: where no type is found that
// way, a viewer sees none. Types that differ from the nearest one are returned
// too. Parents that cannot be followed to an end leave the reading marked, and
// read-only if any of those seen is.
func (st *stepper) upward(v *view, d *onepdf.Dict, down fieldInfo) (fieldInfo, []onepdf.Name, []onepdf.Object) {
	out := fieldInfo{}
	var others []onepdf.Name
	var values []onepdf.Object // those above the nearest
	linked := d.Has("Parent")
	var named [maxFieldParents]*onepdf.Dict // those with a /T, from d up
	parts := 0
	var seen [maxFieldParents]int
	var hasFT, hasFf bool
	var strictest int64
	for i := 0; d != nil; i++ {
		if i == maxFieldParents || !st.spend(1) {
			out.unfollowed = true
			break
		}
		if n := d.Ref().Number; n != 0 {
			if slices.Contains(seen[:i], n) {
				out.unfollowed = true
				break
			}
			seen[i] = n
		}
		if d.Get("T") != nil {
			named[parts] = d
			parts++
		}
		if x, ok := d.Name("FT"); ok {
			switch {
			case !hasFT:
				out.ft, hasFT = x, true
			case x != out.ft && !slices.Contains(others, x):
				others = append(others, x)
			}
		}
		if x, ok := d.Int("Ff"); ok {
			strictest |= x & fieldStrict
			if !hasFf {
				out.ff, hasFf = x, true
			}
		}
		if d.Has("V") {
			if x := d.Raw("V"); out.value == nil {
				out.value = x
			} else if x != out.value {
				values = addValue(values, x, &out.unfollowed)
			}
		}
		d = d.Dict("Parent")
	}
	for i := parts - 1; i >= 0; i-- {
		out.name = v.named(out.name, named[i])
	}
	if parts == 0 {
		out.name = down.name
	}
	if !hasFT && !linked {
		out.ft = down.ft
	}
	if !hasFf {
		out.ff = down.ff
	}
	if out.value == nil {
		out.value = down.value
	} else if down.value != nil && down.value != out.value {
		values = addValue(values, down.value, &out.unfollowed)
	}
	out.ff |= strictest | down.ff&fieldStrict
	out.sig = out.ft == "Sig"
	return out, others, values
}

// addValue adds x to the values unless it is among them. More than can be read
// side by side mark the field as one that cannot be followed.
func addValue(values []onepdf.Object, x onepdf.Object, tooMany *bool) []onepdf.Object {
	switch {
	case slices.Contains(values, x):
	case len(values) == maxReadings:
		*tooMany = true
	default:
		values = append(values, x)
	}
	return values
}

// noteValues adds the reading of each of the other values the tree gives.
func (st *stepper) noteValues(fi *fieldInfo, down fieldInfo, values []onepdf.Object) {
	for _, x := range values {
		o := down
		o.value = x
		st.note(fi, o)
	}
}

// noteParents adds what a field's /Parent entries, and a type above it that is
// not its own, say besides what the tree says. above is the type the field
// would take from the tree.
func (st *stepper) noteParents(v *view, fi *fieldInfo, d *onepdf.Dict, above onepdf.Name) {
	if above != "" && above != fi.ft {
		o := *fi
		o.ft = above
		st.note(fi, o)
	}
	if !d.Has("Parent") {
		return
	}
	up, others, values := st.upward(v, d, *fi)
	st.note(fi, up)
	for _, x := range values {
		o := up
		o.value = x
		st.note(fi, o)
	}
	for _, t := range others {
		o := up
		o.ft = t
		st.note(fi, o)
	}
}

// parentIndex is what names what as its /Parent among the fields and widgets of
// a revision: those of the form's tree, those on the pages, and all above them.
type parentIndex struct {
	under map[int][]*onepdf.Dict
}

func (st *stepper) parentsOf(v *view) *parentIndex {
	if v.parents != nil {
		return v.parents
	}
	x := &parentIndex{under: map[int][]*onepdf.Dict{}}
	seen := map[int]bool{}
	climb := func(d *onepdf.Dict) {
		for i := 0; d != nil && i < maxFieldParents && st.spend(1); i++ {
			if n := d.Ref().Number; n != 0 {
				if seen[n] {
					return
				}
				seen[n] = true
			}
			p := d.Dict("Parent")
			if p != nil && p.Ref().Number != 0 {
				x.under[p.Ref().Number] = append(x.under[p.Ref().Number], d)
			}
			d = p
		}
	}
	fields := st.walkFields(v)
	if !st.spend(len(fields) >> 2) {
		return x
	}
	nums := make([]int, 0, len(fields))
	for n := range fields {
		nums = append(nums, n)
	}
	slices.Sort(nums)
	for _, n := range nums {
		o, _ := v.doc.Object(n)
		climb(dictOf(o))
	}
	_, leaves := st.pages(v)
	// Pages may share their lists: each is gone through once.
	listed := map[onepdf.Ref]bool{}
	for _, p := range leaves {
		if !st.spend(1) {
			return x
		}
		if r, ok := p.Raw("Annots").(onepdf.Ref); ok {
			if listed[r] {
				continue
			}
			listed[r] = true
		}
		for _, a := range st.rawList(v, p, "Annots") {
			if !st.spend(1) {
				return x
			}
			d := dictOf(v.doc.Resolve(a))
			if t, _ := d.Name("Subtype"); t == "Widget" {
				climb(d)
			}
		}
	}
	if !st.ranOut() {
		v.parents = x // kept only when complete
	}
	return x
}

// below returns the fields and widgets directly under d: its /Kids, and those
// that name it as their /Parent whether it lists them or not.
func (st *stepper) below(v *view, d *onepdf.Dict) []*onepdf.Dict {
	var out []*onepdf.Dict
	for _, it := range st.rawList(v, d, "Kids") {
		if !st.spend(1) {
			return out
		}
		if k := dictOf(v.doc.Resolve(it)); k != nil {
			out = append(out, k)
		}
	}
	if n := d.Ref().Number; n != 0 {
		named := st.parentsOf(v).under[n]
		if st.spend(len(named)) {
			out = append(out, named...)
		}
	}
	return out
}

// widgetLocks adds the field locks of signatures that are found only from a
// page, or by following /Parent.
func (st *stepper) widgetLocks(listed []*Signature) []*FieldLock {
	done := map[int]bool{}
	st.spend(len(listed) >> 2)
	for _, s := range listed {
		if s.field != nil {
			done[s.field.Ref().Number] = true
		}
	}
	var out []*FieldLock
	// Many widgets may share what states a lock, and many locks the strings
	// they name: each is read once.
	read := map[*onepdf.Dict]bool{}
	texts := map[onepdf.Ref]string{}
	text := func(a *onepdf.Array, i int) (string, bool) {
		r, shared := a.Raw(i).(onepdf.Ref)
		if t, ok := texts[r]; ok && shared {
			return t, true
		}
		v, ok := a.Get(i).(onepdf.String)
		if !ok || !st.spend(len(v)>>6) {
			return "", false
		}
		t := v.Text()
		if shared {
			texts[r] = t
		}
		return t, true
	}
	for _, d := range st.lockCandidates(done) {
		if !st.spend(1) {
			break
		}
		if n := d.Ref().Number; n != 0 && done[n] || !signatureField(d) {
			continue
		}
		var value, holder *onepdf.Dict
		for x, i := d, 0; x != nil && i < maxFieldParents; x, i = x.Dict("Parent"), i+1 {
			if value == nil {
				value = x.Dict("V")
			}
			if holder == nil && x.Get("Lock") != nil {
				holder = x
			}
		}
		if value == nil {
			continue
		}
		if !read[value] {
			st.noteDeclared(value.Ref().Number, st.referenceEntry(value))
		}
		st.noteDeclared(holder.Ref().Number, lockEntry(holder))
		source, withP := holder.Dict("Lock"), true
		if source == nil {
			if read[value] {
				continue
			}
			read[value] = true
			if !st.spend(value.Array("Reference").Len() >> 2) {
				break
			}
			tps := (&Signature{dict: value}).transforms("FieldMDP")
			if len(tps) == 0 {
				continue
			}
			source, withP = tps[0], false
		} else if read[source] {
			continue
		}
		read[source] = true
		if !st.spend(1 + source.Array("Fields").Len()>>2) {
			break
		}
		out = append(out, lockOf(source, withP, text))
	}
	return out
}

// lockCandidates returns the fields and widgets of the signed revision, and all
// above them, that may hold a lock not yet read: those of the form's tree and
// those on the pages. done are the signature fields already read, which are
// not loaded again unless something stands above them.
func (st *stepper) lockCandidates(done map[int]bool) []*onepdf.Dict {
	v := st.signed
	fields := st.walkFields(v)
	if !st.spend(len(fields) >> 2) {
		return nil
	}
	var nums []int
	for n, fi := range fields {
		if !done[n] || fi.parented {
			nums = append(nums, n)
		}
	}
	slices.Sort(nums)
	var out []*onepdf.Dict
	seen := map[int]bool{}
	climb := func(d *onepdf.Dict) {
		for i := 0; d != nil && i < maxFieldParents && st.spend(1); i++ {
			if n := d.Ref().Number; n != 0 {
				if seen[n] {
					return
				}
				seen[n] = true
			}
			out = append(out, d)
			d = d.Dict("Parent")
		}
	}
	for _, n := range nums {
		o, _ := v.doc.Object(n)
		climb(dictOf(o))
	}
	_, leaves := st.pages(v)
	listed := map[onepdf.Ref]bool{}
	for _, p := range leaves {
		if !st.spend(1) {
			break
		}
		if r, ok := p.Raw("Annots").(onepdf.Ref); ok {
			if listed[r] {
				continue
			}
			listed[r] = true
		}
		annots, _ := v.doc.Resolve(p.Raw("Annots")).(*onepdf.Array)
		if annots == nil || !st.spend(annots.Len()>>2) {
			continue
		}
		for i := range annots.Len() {
			a := annots.Raw(i)
			// One the tree holds has been dealt with above.
			if r, ok := a.(onepdf.Ref); ok && (fields[r.Number] != nil || done[r.Number]) {
				continue
			}
			if !st.spend(1) {
				return out
			}
			d := dictOf(v.doc.Resolve(a))
			if t, _ := d.Name("Subtype"); t == "Widget" {
				climb(d)
			}
		}
	}
	return out
}

// mentioned reports that something in the signed revision refers to object
// number n, under any generation. Everything the trailer reaches is noted in
// referenced; what it does not reach is read the first time this is asked.
func (st *stepper) mentioned(n int) bool {
	if st.loose != nil {
		return st.loose[n]
	}
	st.loose = map[int]bool{}
	var stack []onepdf.Object
	note := func() {
		for len(stack) > 0 && st.spend(1) {
			o := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			if r, ok := o.(onepdf.Ref); ok {
				st.loose[r.Number] = true
				continue
			}
			// Only what is or may hold a reference is of interest.
			st.children(o, func(x onepdf.Object) {
				switch x.(type) {
				case onepdf.Ref, *onepdf.Array, *onepdf.Dict, *onepdf.Stream:
					stack = append(stack, x)
				}
			})
		}
	}
	revs := st.signed.doc.Revisions()
	st.spend(len(revs) >> 2)
	for _, r := range revs {
		for _, x := range r.Trailer().All() {
			// A trailer holds a few references and /ID, whose strings are of no
			// interest: these cost less than going through them as objects.
			switch x := x.(type) {
			case onepdf.Ref:
				st.loose[x.Number] = true
			case *onepdf.Array:
				if !st.spend(x.Len() >> 2) {
					return false
				}
				for i := range x.Len() {
					switch y := x.Raw(i).(type) {
					case onepdf.Ref, *onepdf.Array, *onepdf.Dict:
						stack = append(stack, y)
					}
				}
			case *onepdf.Dict:
				stack = append(stack, x)
			}
		}
		note()
	}
	if !st.spend(len(st.inS) >> 2) {
		return false
	}
	nums := make([]int, 0, len(st.inS))
	for num := range st.inS {
		if !st.referenced[num] {
			nums = append(nums, num)
		}
	}
	slices.Sort(nums)
	for _, num := range nums {
		if !st.spend(1) {
			break
		}
		// Once something needed a repair the changes cannot be judged, whatever
		// the rest holds. Reading on could go through the same bytes of an
		// object stream once for each of its members.
		if _, why := hook.Unclean(st.signed.doc); why != "" {
			break
		}
		// An object that cannot be read refers to nothing for any reader.
		if o, err := st.signed.doc.Object(num); err == nil {
			stack = append(stack, o)
			note()
		}
	}
	return st.loose[n]
}
