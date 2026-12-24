package sign

// Fields with the same full name are one field (ISO 32000-2 12.7.4.2): a
// viewer shows the value of one in the widgets of all. So a value that an
// update sets, changes or removes is judged for every field and widget of the
// name, as for those below the field itself, and a lock of a name covers them
// all. Names are only compared once a value changes.

import (
	"slices"
	"strings"

	"recursiveai.org/go/onepdf"
)

// nameNode is a full name as it is compared: its parts, decoded, split at
// every period, with the empty ones left out. Equal names are one node. The
// nil node is the empty name.
type nameNode struct {
	up    *nameNode
	depth int
}

type nameEdge struct {
	up  *nameNode
	seg string
}

// extend returns the name that the part s adds to n.
func (st *stepper) extend(n *nameNode, s string) *nameNode {
	// A name of one part costs what the caller pays for its field; a step
	// is charged for each few parts beyond that.
	for parts := 1; len(s) > 0 && (parts&3 != 0 || st.spend(1)); parts++ {
		seg, rest, _ := strings.Cut(s, ".")
		if s = rest; seg == "" {
			continue
		}
		e := nameEdge{n, seg}
		next := st.v.names[e]
		if next == nil {
			next = &nameNode{up: n, depth: 1}
			if n != nil {
				next.depth += n.depth
			}
			if st.v.names == nil {
				st.v.names = map[nameEdge]*nameNode{}
			}
			st.v.names[e] = next
		}
		n = next
	}
	return n
}

// canon returns the full name n as it is compared. Each part is decoded once.
func (st *stepper) canon(n *fieldName) *nameNode {
	// One that cannot be compared is no particular name.
	if n != nil && n.unread {
		return nil
	}
	var todo []*fieldName
	// Each part is paid for as it is read.
	for x := n; x != nil && !x.compared; x = x.up {
		todo = append(todo, x)
	}
	for _, x := range slices.Backward(todo) {
		var c *nameNode
		if x.up != nil {
			c = x.up.canon
		}
		if !st.spend(len(x.part) >> 6) {
			return nil
		}
		x.canon = st.extend(c, x.part.Text())
		x.compared = !st.ranOut()
	}
	if n == nil {
		return nil
	}
	return n.canon
}

// lockName returns a name that a lock lists as it is compared.
func (st *stepper) lockName(s string) *nameNode {
	if n, ok := st.v.lockNames[s]; ok {
		return n
	}
	n := st.extend(nil, s)
	if st.ranOut() {
		return n
	}
	if st.v.lockNames == nil {
		st.v.lockNames = map[string]*nameNode{}
	}
	st.v.lockNames[s] = n
	return n
}

// dictKey tells the fields and widgets apart: by number, or, for one written
// inline, by the dictionary itself.
type dictKey struct {
	num int
	d   *onepdf.Dict
}

func keyOf(d *onepdf.Dict) dictKey {
	if n := d.Ref().Number; n != 0 {
		return dictKey{num: n}
	}
	return dictKey{d: d}
}

// member is a field or widget under one of its names, with the type and the
// flags that the /Kids above it give, if it was reached that way.
type member struct {
	v    *view
	d    *onepdf.Dict
	name *fieldName
	ft   onepdf.Name
	ff   int64
}

// nameIndex holds the fields and widgets of a revision by full name: those
// reachable from the form's /Fields or a page's /Annots, and all above them. A
// name follows /Parent. For one listed in /Kids the name by that list counts
// too, where it says something else.
type nameIndex struct {
	groups map[*nameNode][]member
	of     map[dictKey][]*nameNode
	// Those whose name has no end or cannot be read, or that have more names
	// than are compared: they count as having every name.
	any   []member
	every map[dictKey]bool
	bad   badEntry // the first entry found that is not of its type
}

// addAny notes that d counts as having every name.
func (x *nameIndex) addAny(k dictKey, m member) {
	if !x.every[k] {
		x.every[k] = true
		x.any = append(x.any, m)
	}
}

func (x *nameIndex) add(k dictKey, c *nameNode, m member) bool {
	if m.name != nil && m.name.unread {
		x.addAny(k, m)
		return false
	}
	if c == nil || slices.Contains(x.of[k], c) {
		return false
	}
	if len(x.of[k]) > maxReadings {
		if len(x.of[k]) == maxReadings+1 {
			x.of[k] = append(x.of[k], c)
			x.addAny(k, m)
		}
		return false
	}
	x.of[k] = append(x.of[k], c)
	x.groups[c] = append(x.groups[c], m)
	return true
}

// parentName is a field's name by its /Parent entries. endless is set when
// they lead back to where they started.
type parentName struct {
	name    *fieldName
	endless bool
}

// byParents returns the name of d along its /Parent entries. What is found is
// noted in known, for every dictionary passed; fresh, if set, is called for
// each of them.
func (st *stepper) byParents(v *view, known map[dictKey]parentName, d *onepdf.Dict, fresh func(*onepdf.Dict, parentName)) parentName {
	var chain []*onepdf.Dict
	var above parentName
	passed := map[dictKey]bool{}
	for x := d; x != nil; x = x.Dict("Parent") {
		k := keyOf(x)
		if p, ok := known[k]; ok {
			above = p
			break
		}
		if !st.spend(1) {
			break
		}
		if passed[k] {
			above.endless = true
			break
		}
		passed[k] = true
		chain = append(chain, x)
	}
	for _, x := range slices.Backward(chain) {
		if !above.endless {
			above.name = v.named(above.name, x)
		}
		known[keyOf(x)] = above
		if fresh != nil {
			fresh(x, above)
		}
	}
	return above
}

func (st *stepper) sameNamed(v *view) *nameIndex {
	if v.same != nil {
		return v.same
	}
	x := &nameIndex{groups: map[*nameNode][]member{}, of: map[dictKey][]*nameNode{}, every: map[dictKey]bool{}}
	known := map[dictKey]parentName{}
	seen := map[dictKey]bool{}
	// Under its name by /Parent.
	fresh := func(d *onepdf.Dict, p parentName) {
		m := member{v: v, d: d, name: p.name}
		m.ft, _ = d.Name("FT")
		m.ff, _ = d.Int("Ff")
		x.flag(d.Ref().Number, st.fieldEntry(v, d))
		if p.endless {
			x.addAny(keyOf(d), m)
			return
		}
		x.add(keyOf(d), st.canon(p.name), m)
	}
	// The form's tree, for the names that its /Kids give.
	stack := []member{}
	form := v.doc.Catalog().Dict("AcroForm")
	x.flag(0, st.formEntry(v.doc.Catalog()))
	top := st.rawList(v, form, "Fields")
	listed := map[dictKey]bool{} // the /Fields entries gone through
	for _, it := range top {
		d := dictOf(v.doc.Resolve(it))
		if d == nil || st.ranOut() || listed[keyOf(d)] {
			continue
		}
		listed[keyOf(d)] = true
		p := st.byParents(v, known, d, fresh)
		m := member{v: v, d: d, name: p.name}
		m.ft, _ = d.Name("FT")
		m.ff, _ = d.Int("Ff")
		stack = append(stack, m)
	}
	for len(stack) > 0 && !st.ranOut() {
		up := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		for _, it := range st.rawList(v, up.d, "Kids") {
			d := dictOf(v.doc.Resolve(it))
			if d == nil || !st.spend(1) {
				continue
			}
			k := keyOf(d)
			st.byParents(v, known, d, fresh)
			m := member{v: v, d: d, name: v.named(up.name, d), ft: up.ft, ff: up.ff}
			if f, ok := d.Int("Ff"); ok {
				m.ff = f | up.ff&fieldStrict
			}
			if f, ok := d.Name("FT"); ok {
				m.ft = f
			}
			// What is below is gone through once, and again for each
			// further name, of which there are few.
			added := x.add(k, st.canon(m.name), m)
			if added || !seen[k] {
				seen[k] = true
				stack = append(stack, m)
			}
		}
	}
	_, leaves := st.pages(v)
	// Pages may share their lists: each is gone through once.
	lists := map[onepdf.Ref]bool{}
	for _, p := range leaves {
		if !st.spend(1) {
			break
		}
		if !is[*onepdf.Array](p.Get("Annots")) {
			x.flag(p.Ref().Number, "Annots")
		}
		if r, ok := p.Raw("Annots").(onepdf.Ref); ok {
			if lists[r] {
				continue
			}
			lists[r] = true
		}
		for _, a := range st.rawList(v, p, "Annots") {
			// One that the form holds is noted already, and the list is paid
			// for as it was read.
			if r, ok := a.(onepdf.Ref); ok {
				if _, ok := known[dictKey{num: r.Number}]; ok {
					continue
				}
			}
			if !st.spend(1) {
				break
			}
			o := v.doc.Resolve(a)
			if !is[*onepdf.Dict](o) {
				x.flag(p.Ref().Number, "Annots")
			}
			d := dictOf(o)
			// What is no name may be read as the widget's.
			if !is[onepdf.Name](d.Get("Subtype")) {
				x.flag(d.Ref().Number, "Subtype")
			}
			if t, _ := d.Name("Subtype"); t == "Widget" {
				st.byParents(v, known, d, fresh)
			}
		}
	}
	if !st.ranOut() {
		v.same = x // kept only when complete
	}
	return x
}

// filling is the field that an update gives a value, and what that value is.
type filling struct {
	num   int
	cat   ChangeCategory
	ft    onepdf.Name
	value onepdf.Object
	// A signature given to a signature field is no value for the widgets
	// below, nor for other signature fields that were empty.
	sig bool
	// The update adds the field that brings the value: what comes with it is
	// judged as added, and only the others of its name here.
	added bool
}

// taker is a field or widget that shows the value being filled in: one below
// the field, or one of the same full name.
type taker struct {
	member
	named bool // reached by name
}

// takerKey is what the judgement of a taker depends on, so that each is judged
// once however many fields of one update it takes a value from.
type takerKey struct {
	v            *view
	d            dictKey
	name         *fieldName
	ft           onepdf.Name
	ff           int64
	named        bool
	button, sig  bool
	added        bool
	tx, ch, list bool // the types the value fits
}

// takers judges the fields and widgets that take the new value of d: each must
// be one that may be filled in. Those below it count with a /V of their own or
// without (ISO 32000-2 12.7.4.1): a widget that has no name of its own is no
// field to some viewers, which show the value above it. Whether those below
// showed nothing when signed is asked with the field itself; those of the same
// name are asked one by one.
func (st *stepper) takers(f filling, d *onepdf.Dict, name *fieldName, ft onepdf.Name, ff int64) {
	params := takerKey{button: f.ft == "Btn", sig: f.sig, added: f.added,
		tx: st.valueOfType("Tx", f.value), ch: st.valueOfType("Ch", f.value), list: st.valueOfType("Btn", f.value)}
	now := st.sameNamed(st.b)
	before := st.sameNamed(st.signed)
	start := keyOf(d)
	// Where nothing below takes the value and no other shares a name, there
	// is nothing to ask.
	if (f.sig || f.added) && alone(start, st.canon(name), now, before) {
		return
	}
	stack := []taker{{member: member{st.b, d, name, ft, ff}}}
	done := map[*nameNode]bool{}
	all := false
	// The field itself and those above it are one with what is filled.
	own := map[dictKey]bool{start: true}
	for x, i := d.Dict("Parent"), 0; x != nil && i < maxFieldParents && st.spend(1); x, i = x.Dict("Parent"), i+1 {
		own[keyOf(x)] = true
	}
	// Each is gone to once from above, so that a circle ends.
	type kidKey struct {
		d     dictKey
		named bool
	}
	below := map[kidKey]bool{{start, false}: true}
	// byName adds those that share the name c.
	byName := func(c *nameNode) {
		if c == nil || done[c] || st.filled[groupKey{c, params}] {
			return
		}
		done[c] = true
		st.filled[groupKey{c, params}] = true
		for _, x := range []*nameIndex{now, before} {
			if !st.spend(len(x.groups[c]) >> 2) {
				return
			}
			for _, m := range x.groups[c] {
				stack = append(stack, taker{m, true})
			}
		}
	}
	for first := true; len(stack) > 0; first = false {
		n := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if !st.spend(1) {
			return
		}
		k := keyOf(n.d)
		if !first {
			key := params
			key.v, key.d, key.name, key.ft, key.ff, key.named = n.v, k, n.name, n.ft, n.ff, n.named
			if st.judged[key] {
				continue
			}
			st.judged[key] = true
			if !st.judgeTaker(f, n, own[k] || f.added && st.brought[k]) {
				return
			}
		}
		// Below a signature field there is nothing that takes a signature.
		if !(f.sig || f.added) || n.named && n.ft != "Sig" {
			for _, kid := range st.below(n.v, n.d) {
				if !st.spend(1) {
					return
				}
				if key := (kidKey{keyOf(kid), n.named}); below[key] {
					continue
				} else {
					below[key] = true
				}
				m := member{v: n.v, d: kid, name: n.name, ft: n.ft, ff: n.ff}
				m.name = n.v.named(m.name, kid)
				if x, ok := kid.Int("Ff"); ok {
					m.ff = x | n.ff&fieldStrict
				}
				if x, ok := kid.Name("FT"); ok {
					m.ft = x
				}
				stack = append(stack, taker{m, n.named})
			}
		}
		byName(st.canon(n.name))
		for _, x := range []*nameIndex{now, before} {
			for _, c := range x.of[k] {
				byName(c)
			}
			if !all && len(x.any) > 0 && st.spend(len(x.any)>>2) {
				for _, m := range x.any {
					stack = append(stack, taker{m, true})
				}
			}
		}
		all = true
	}
}

// alone reports that no other field or widget has a name of k, or own.
func alone(k dictKey, own *nameNode, in ...*nameIndex) bool {
	shared := func(c *nameNode) bool {
		for _, x := range in {
			for _, m := range x.groups[c] {
				if keyOf(m.d) != k {
					return true
				}
			}
		}
		return false
	}
	for _, x := range in {
		if len(x.any) > 0 || slices.ContainsFunc(x.of[k], shared) {
			return false
		}
	}
	return own == nil || !shared(own)
}

// judgeTaker judges one taker and reports whether to go on. own marks the
// field that is filled itself, under another of its names: only the locks are
// asked about here.
func (st *stepper) judgeTaker(f filling, n taker, own bool) bool {
	k := n.d
	up, types, _ := st.upward(n.v, k, fieldInfo{name: n.name, ft: n.ft, ff: n.ff})
	ft := n.ft
	if ft == "" {
		ft = up.ft
	}
	types = append(types, up.ft, ft)
	// One reached by name may be given no type at all: it takes what it shows
	// from the field.
	if n.named {
		types = slices.DeleteFunc(types, func(t onepdf.Name) bool { return t == "" })
	}
	button := slices.Contains(types, "Btn")
	if up.unfollowed && !own {
		st.unchecked(f.num, f.cat, unfollowedParents)
	}
	if st.locked(n.name) || up.name != n.name && st.locked(up.name) || up.unfollowed && !own && len(st.locks) > 0 {
		st.add(f.num, f.cat, false, "the field "+st.title(n.name)+", which takes the value, is locked by a signature")
		return false
	}
	if own {
		return true
	}
	// Another signature field takes nothing from a signature, unless it had one.
	if f.sig && !slices.ContainsFunc(types, func(t onepdf.Name) bool { return t != "Sig" }) {
		if st.filledWhenSigned(k) {
			st.unchecked(f.num, f.cat, "signature field "+st.title(n.name)+", which shares the name, was signed before")
		}
		return true
	}
	switch {
	case (n.ff|up.ff)&fieldReadOnly != 0:
		st.add(f.num, f.cat, false, "the read-only field "+st.title(n.name)+" takes the value")
		return false
	// The widgets of a check box or radio field are judged as the field is; a
	// button under anything else is never filled.
	case slices.Contains(types, "Sig") || button && (f.ft != "Btn" || (n.ff|up.ff)&fieldPushButton != 0):
		st.add(f.num, f.cat, false, "the button or signature field "+st.title(n.name)+" takes the value")
		return false
	case slices.ContainsFunc(types, func(t onepdf.Name) bool { return !st.valueOfType(t, f.value) }):
		st.unchecked(f.num, f.cat, "field "+st.title(n.name)+" takes a value of another type")
	case st.filledWhenSigned(k):
		st.unchecked(f.num, f.cat, "field "+st.title(n.name)+", which takes the value, was filled in when signed")
	case n.named && st.showedIn(k):
		st.unchecked(f.num, f.cat, "field "+st.title(n.name)+", which takes the value, showed something when signed")
	}
	return true
}

// showedIn reports that the field or widget showed something when signed.
func (st *stepper) showedIn(d *onepdf.Dict) bool {
	if n := d.Ref().Number; n != 0 {
		return st.inS[n] && st.showed(n)
	}
	return d.Array("I").Len() > 0 || !st.appearances(d, paintsNothing)
}

type groupKey struct {
	name   *nameNode
	params takerKey
}

// bringsValue judges a field or widget that an update adds, with all that is
// added with it, above and below: a value among them is shown by every field of its name.
func (st *stepper) bringsValue(num int, cat ChangeCategory, d *onepdf.Dict) {
	var found []*onepdf.Dict
	stack := []*onepdf.Dict{d}
	// The first has been paid for by whoever found it listed, and each other
	// is as it is found.
	for len(stack) > 0 && !st.ranOut() {
		d := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		k := keyOf(d)
		if st.brought[k] || k.num != 0 && !st.newObj[k.num] {
			continue
		}
		st.brought[k] = true
		// What is added below is listed there: a new field or widget that
		// only names its parent is judged where a page or the form lists it.
		// Looking for others would go through every field of the form.
		if d.Has("Kids") {
			for _, it := range st.rawList(st.b, d, "Kids") {
				if kid := dictOf(st.b.doc.Resolve(it)); kid != nil && st.spend(1) {
					stack = append(stack, kid)
				}
			}
		}
		// So is what it takes its value from, where that is new too.
		if p := d.Dict("Parent"); p != nil && st.spend(1) {
			stack = append(stack, p)
		}
		if d.Has("V") {
			found = append(found, d)
		}
	}
	for _, d := range found {
		if st.ranOut() {
			return
		}
		// Without a /Parent, what the field is stands in it.
		var up fieldInfo
		if d.Has("Parent") {
			up, _, _ = st.upward(st.b, d, fieldInfo{})
		} else {
			up.ft, _ = d.Name("FT")
			up.ff, _ = d.Int("Ff")
			up.name = st.b.named(nil, d)
		}
		name := up.name
		if fi := st.fieldsB[d.Ref().Number]; fi != nil {
			name = fi.name
		}
		value := st.b.doc.Resolve(d.Raw("V"))
		f := filling{num: num, cat: cat, ft: up.ft, value: value, sig: up.ft == "Sig" && st.isSignature(value), added: true}
		st.takers(f, d, name, up.ft, up.ff)
	}
}
