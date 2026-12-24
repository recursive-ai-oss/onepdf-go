package sign

// An entry of a field, a widget or the form that is there but is not of its
// type is read in one way here and may be read in another by a viewer: one
// takes a /T written as a name for the field's name, another does not. So once
// an update may have changed what a field shows, every field and widget of the
// signed and of the newest revision must have entries of the right types, or
// the changes cannot be judged. A missing entry is ordinary, and so is one
// that refers to nothing, which is the same (ISO 32000-2 7.3.10); supplying
// such an object later is judged as any change to the signed revision is.

import "recursiveai.org/go/onepdf"

// objectAt is one object as a revision has it: the revisions are all read from
// the same bytes, so what stands at one place is the same in each of them.
type objectAt struct {
	num       int
	at, inner onepdf.XRefEntry
}

// signatureValue reports that d holds a signature dictionary, or nothing,
// where it takes a signature. Each object is read once, however many revisions
// hold it: a signature dictionary can be long.
func (st *stepper) signatureValue(v *view, d *onepdf.Dict) bool {
	r, indirect := d.Raw("V").(onepdf.Ref)
	if !indirect {
		return is[*onepdf.Dict](d.Get("V"))
	}
	key := objectAt{num: r.Number}
	key.at, _ = v.doc.XRef(r.Number)
	if key.at.Kind == onepdf.EntryCompressed {
		key.inner, _ = v.doc.XRef(key.at.Container)
	}
	if ok, known := st.v.sigValues[key]; known {
		return ok
	}
	ok := is[*onepdf.Dict](d.Get("V"))
	if st.v.sigValues == nil {
		st.v.sigValues = map[objectAt]bool{}
	}
	st.v.sigValues[key] = ok
	return ok
}

// badEntry names an entry of a revision that is not of its type.
type badEntry struct {
	num int
	key string // empty where there is none
}

func (x *nameIndex) flag(num int, key string) {
	if key != "" && x.bad.key == "" {
		x.bad = badEntry{max(num, 0), key}
	}
}

// checkEntries reports the changes as not accounted for where a field, a
// widget or the form of one of the revisions has an entry that cannot be read.
func (st *stepper) checkEntries(views ...*view) {
	for _, v := range views {
		if x := st.sameNamed(v); x.bad.key != "" {
			st.unaccounted(x.bad.num, "the /"+x.bad.key+" entry of the form or of a field is not of its type")
			return
		}
	}
}

// is reports that o is nothing or passes ok.
func is[T onepdf.Object](o onepdf.Object) bool {
	_, ok := o.(T)
	return ok || o == nil
}

// each reports that o is nothing, or an array whose members pass ok.
func (st *stepper) each(o onepdf.Object, ok func(onepdf.Object) bool) bool {
	a, isArray := o.(*onepdf.Array)
	if !isArray {
		return o == nil
	}
	// Many dictionaries may share one array.
	if !st.spend(a.Len() >> 4) {
		return true // unfinished, which is reported as such
	}
	for i := range a.Len() {
		if !ok(a.Get(i)) {
			return false
		}
	}
	return true
}

func isNumber(o onepdf.Object) bool {
	switch o.(type) {
	case onepdf.Int, onepdf.Real:
		return true
	}
	return false
}

// fieldEntry returns the first entry of a field or widget that is not of its
// type, or "".
func (st *stepper) fieldEntry(v *view, d *onepdf.Dict) string {
	for _, key := range [...]string{"T", "DA", "FT", "AS", "Subtype", "Ff", "MaxLen", "Q", "F",
		"Parent", "MK", "Kids", "I", "Opt", "Rect", "RV", "AP", "Lock"} {
		o := d.Get(key)
		if o == nil {
			continue
		}
		var ok bool
		switch key {
		case "T", "DA":
			ok = is[onepdf.String](o)
		case "FT", "AS", "Subtype":
			ok = is[onepdf.Name](o)
		case "Ff", "MaxLen", "Q", "F":
			ok = is[onepdf.Int](o)
		case "Parent", "MK":
			ok = is[*onepdf.Dict](o)
		case "Kids":
			ok = st.each(o, is[*onepdf.Dict])
		case "I":
			ok = st.each(o, is[onepdf.Int])
		case "Opt":
			// Each option is a string, or a value and the text shown for it.
			ok = st.each(o, func(x onepdf.Object) bool {
				if a, pair := x.(*onepdf.Array); pair {
					return a.Len() == 2 && is[onepdf.String](a.Get(0)) && is[onepdf.String](a.Get(1))
				}
				return is[onepdf.String](x)
			})
		case "Rect":
			a, isArray := o.(*onepdf.Array)
			ok = isArray && a.Len() == 4 && st.each(o, isNumber)
		case "RV":
			ok = isText(o)
		case "AP":
			ok = appearanceEntry(o)
		case "Lock":
			l, isDict := o.(*onepdf.Dict)
			ok = isDict && is[onepdf.Name](l.Get("Action")) && is[onepdf.Int](l.Get("P")) &&
				st.each(l.Get("Fields"), is[onepdf.String])
		}
		if !ok {
			return key
		}
	}
	if d.Raw("V") != nil && !st.valueEntry(v, d) {
		return "V"
	}
	return ""
}

func isText(o onepdf.Object) bool {
	switch o.(type) {
	case onepdf.String, *onepdf.Stream:
		return true
	}
	return false
}

// appearanceEntry reports an /AP dictionary whose appearances are not written
// as something else than a stream or a dictionary of states. One that is an
// object of its own is judged where appearances are read: loading each for
// every revision would cost more than all the rest.
func appearanceEntry(o onepdf.Object) bool {
	ap, ok := o.(*onepdf.Dict)
	if !ok {
		return false
	}
	for _, k := range [...]string{"N", "R", "D"} {
		switch ap.Raw(k).(type) {
		case nil, onepdf.Ref, *onepdf.Dict:
		default:
			return false
		}
	}
	return true
}

// valueEntry reports a value of a type that d's kind of field takes. The kind
// is d's /FT or the nearest above it.
func (st *stepper) valueEntry(v *view, d *onepdf.Dict) bool {
	field := d
	var ft onepdf.Name
	for i := 0; d != nil && i < maxFieldParents && st.spend(1); i++ {
		if n, ok := d.Name("FT"); ok {
			ft = n
			break
		}
		d = d.Dict("Parent")
	}
	if ft == "Sig" {
		return st.signatureValue(v, field)
	}
	o := field.Get("V")
	if o == nil {
		return true
	}
	strings := func() bool { return is[*onepdf.Array](o) && st.each(o, is[onepdf.String]) }
	switch ft {
	case "Tx":
		return isText(o)
	case "Ch":
		return is[onepdf.String](o) || strings()
	case "Btn":
		return is[onepdf.Name](o)
	}
	switch o.(type) {
	case onepdf.Name, *onepdf.Dict:
		return true
	}
	return isText(o) || strings()
}

// formEntry returns the first entry of the form that is not of its type, or "".
func (st *stepper) formEntry(catalog *onepdf.Dict) string {
	form, ok := catalog.Get("AcroForm").(*onepdf.Dict)
	if !ok {
		if catalog.Get("AcroForm") != nil {
			return "AcroForm"
		}
		return ""
	}
	switch {
	case !is[onepdf.String](form.Get("DA")):
		return "DA"
	case !is[onepdf.Int](form.Get("Q")):
		return "Q"
	case !is[*onepdf.Dict](form.Get("DR")):
		return "DR"
	case !is[onepdf.Bool](form.Get("NeedAppearances")):
		return "NeedAppearances"
	case !st.each(form.Get("Fields"), is[*onepdf.Dict]):
		return "Fields"
	}
	return ""
}

// noteDeclared keeps the first entry that is not of its type among those by
// which a signature of the signed revision says what may change later. One
// read as missing would drop a certification or a lock.
func (st *stepper) noteDeclared(num int, key string) {
	if key != "" && st.signed.declared.key == "" {
		st.signed.declared = badEntry{max(num, 0), key}
	}
}

// permsEntry returns the entry of the catalog's permissions that is not of its
// type, or "".
func permsEntry(catalog *onepdf.Dict) string {
	switch perms := catalog.Get("Perms"); {
	case !is[*onepdf.Dict](perms):
		return "Perms"
	case !is[*onepdf.Dict](catalog.Dict("Perms").Get("DocMDP")):
		return "DocMDP"
	}
	return ""
}

// referenceEntry returns the first entry of a signature's /Reference that is
// not of its type, or "".
func (st *stepper) referenceEntry(sig *onepdf.Dict) string {
	o := sig.Get("Reference")
	refs, ok := o.(*onepdf.Array)
	if !ok {
		if o != nil {
			return "Reference"
		}
		return ""
	}
	if !st.spend(refs.Len() >> 4) {
		return "" // unfinished, which is reported as such
	}
	for i := range refs.Len() {
		o := refs.Get(i)
		ref, ok := o.(*onepdf.Dict)
		if !ok {
			if o != nil {
				return "Reference"
			}
			continue
		}
		method := ref.Get("TransformMethod")
		params := ref.Get("TransformParams")
		switch {
		case !is[onepdf.Name](method):
			return "TransformMethod"
		case !is[*onepdf.Dict](params):
			return "TransformParams"
		}
		// Other methods give these keys other types: /P of usage rights is a
		// boolean.
		if method != onepdf.Name("DocMDP") && method != onepdf.Name("FieldMDP") {
			continue
		}
		p := ref.Dict("TransformParams")
		switch {
		case !is[onepdf.Int](p.Get("P")),
			method == onepdf.Name("DocMDP") && !permissionLevel(p.Get("P")):
			return "P"
		case !is[onepdf.Name](p.Get("Action")):
			return "Action"
		case !st.each(p.Get("Fields"), is[onepdf.String]):
			return "Fields"
		}
	}
	return ""
}

// permissionLevel reports that o is absent or one of the levels 1 to 3.
func permissionLevel(o onepdf.Object) bool {
	p, ok := o.(onepdf.Int)
	return o == nil || ok && p >= 1 && p <= 3
}

// lockEntry returns what of a signature field's /Lock does not say what it
// limits (ISO 32000-2 12.7.5.5), or "". A level outside 1 to 3 would be read as
// no limit.
func lockEntry(field *onepdf.Dict) string {
	o := field.Get("Lock")
	lock, ok := o.(*onepdf.Dict)
	switch {
	case o == nil:
		return ""
	case !ok:
		return "Lock"
	case !permissionLevel(lock.Get("P")):
		return "P"
	}
	return ""
}
