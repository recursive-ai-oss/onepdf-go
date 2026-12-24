package sign

import "recursiveai.org/go/onepdf"

// A viewer that draws a field itself takes what it draws with from the form's
// default resources, by rules that differ from viewer to viewer. So where the
// signed file has such a field, no addition to the resources is known to be
// harmless.

// addsResources reports whether newDR has anything that oldDR did not: itself,
// a category or a name in a category.
func (st *stepper) addsResources(oldDR, newDR onepdf.Object) bool {
	if oldDR == nil {
		return newDR != nil
	}
	od, _ := oldDR.(*onepdf.Dict)
	nd, _ := newDR.(*onepdf.Dict)
	if !st.spend(keyCost(nd)) {
		return true
	}
	for _, category := range nd.Keys() {
		if !od.Has(category) {
			return true
		}
		names, had := nd.Dict(category), od.Dict(category)
		if !st.spend(1 + keyCost(names)) {
			return true
		}
		for _, name := range names.Keys() {
			if !had.Has(name) {
				return true
			}
		}
	}
	return false
}

// viewerDrawsFields reports that the signed revision has a field that a viewer
// may draw itself.
func (st *stepper) viewerDrawsFields() bool {
	if st.drawn == nil {
		drawn := st.readDrawnFields()
		st.drawn = &drawn
	}
	return *st.drawn
}

// readDrawnFields looks for a widget of a field other than a signature that has
// somewhere to draw and either no appearance for what it shows or a form that
// asks for all appearances to be made anew. Widgets that stand on a page
// without being listed in the form count too.
func (st *stepper) readDrawnFields() bool {
	doc := st.signed.doc
	form := doc.Catalog().Dict("AcroForm")
	var anew bool
	if v := form.Get("NeedAppearances"); v != nil {
		anew = v != onepdf.Bool(false)
	}
	exposed := func(d *onepdf.Dict) bool { return hasArea(d) && (anew || lacksAppearance(d)) }

	// signature reports that d, and everything it names as a parent, gives no
	// other type than a signature's, and whether any of them gives that one.
	signature := func(d *onepdf.Dict) (only, typed bool) {
		for i := 0; d != nil; i++ {
			if i == maxFieldParents || !st.spend(1) {
				return false, false
			}
			if d.Has("FT") {
				if t, _ := d.Name("FT"); t != "Sig" {
					return false, false
				}
				typed = true
			}
			d = d.Dict("Parent")
		}
		return true, typed
	}

	// The form's tree, where a field's type passes down to its kids. A widget
	// that names a parent has to find its type that way too.
	type node struct {
		d     *onepdf.Dict
		above bool // a field above it in the tree says it is a signature
	}
	var stack []node
	for _, f := range st.rawList(st.signed, form, "Fields") {
		stack = append(stack, node{d: dictOf(doc.Resolve(f))})
	}
	listed := map[int]bool{}
	for len(stack) > 0 {
		n := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if !st.spend(1) {
			return true
		}
		if n.d == nil {
			continue
		}
		if num := n.d.Ref().Number; num != 0 {
			if listed[num] {
				continue
			}
			listed[num] = true
		}
		only, typed := signature(n.d)
		sig := only && (typed || n.above && !n.d.Has("Parent"))
		if (n.d.Has("Subtype") || n.d.Has("Rect")) && !sig && exposed(n.d) {
			return true
		}
		for _, k := range st.rawList(st.signed, n.d, "Kids") {
			stack = append(stack, node{d: dictOf(doc.Resolve(k)), above: sig})
		}
	}

	// The pages' widgets, where it comes by way of /Parent.
	_, leaves := st.pages(st.signed)
	seen := map[int]bool{}
	for _, p := range leaves {
		for _, a := range st.rawList(st.signed, p, "Annots") {
			if !st.spend(1) {
				return true
			}
			d := dictOf(doc.Resolve(a))
			if t, _ := d.Name("Subtype"); t != "Widget" {
				continue
			}
			if num := d.Ref().Number; num != 0 {
				if seen[num] {
					continue
				}
				seen[num] = true
			}
			only, typed := signature(d)
			// Where it has no parent and no type, the tree has judged it.
			if only && !typed && !d.Has("Parent") && listed[d.Ref().Number] {
				continue
			}
			if !(only && typed) && exposed(d) {
				return true
			}
		}
	}
	return st.ranOut()
}

// lacksAppearance reports that a widget has nothing stored for a viewer to
// show: no normal appearance, or none for the state it is in. The state Off is
// commonly left out, and a viewer then shows nothing for it.
func lacksAppearance(d *onepdf.Dict) bool {
	switch n := d.Dict("AP").Get("N").(type) {
	case *onepdf.Stream:
		return false
	case *onepdf.Dict:
		state, ok := d.Name("AS")
		if !ok || n.Len() == 0 {
			return true
		}
		if state == "Off" {
			return false
		}
		_, stored := n.Get(string(state)).(*onepdf.Stream)
		return !stored
	}
	return true
}
