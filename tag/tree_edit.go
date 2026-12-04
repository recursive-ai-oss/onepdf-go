package tag

import (
	"sort"

	"recursiveai.org/go/onepdf"
	"recursiveai.org/go/onepdf/internal/hook"
)

// Reading and editing the properties of structure elements (ISO 32000-2 14.7.2
// Table 355 for the entries, 14.8.5 for the attribute objects).

// attrOwnerTable and attrOwnerList name the attribute owners that hold the
// properties the typed accessors read (Table 342 and Table 346).
const (
	attrOwnerTable = "Table"
	attrOwnerList  = "List"
)

// attrDicts returns the attribute dictionaries of d's /A entry: one dictionary,
// or the dictionaries of an array (revision numbers between them are skipped).
func structAttrDicts(v onepdf.Object) []*onepdf.Dict {
	var out []*onepdf.Dict
	add := func(o onepdf.Object) {
		switch x := o.(type) {
		case *onepdf.Dict:
			out = append(out, x)
		case *onepdf.Stream:
			out = append(out, x.Dict())
		}
	}
	if a, ok := v.(*onepdf.Array); ok {
		for i := 0; i < a.Len() && i < 1<<10; i++ {
			add(a.Get(i))
		}
	} else {
		add(v)
	}
	return out
}

// Attributes returns the element's own attribute dictionaries (/A) in order.
func (e *Elem) Attributes() []*onepdf.Dict { return structAttrDicts(e.Dict.Get("A")) }

// classAttrs returns the attribute dictionaries of the classes the element names in /C.
func (e *Elem) classAttrs() []*onepdf.Dict {
	t := e.tree()
	if t == nil || t.Root == nil {
		return nil
	}
	cm := t.Root.Dict("ClassMap")
	if cm == nil {
		return nil
	}
	var names []string
	switch c := e.Dict.Get("C").(type) {
	case onepdf.Name:
		names = []string{string(c)}
	case *onepdf.Array:
		for i := 0; i < c.Len() && i < 64; i++ {
			if n, ok := c.Get(i).(onepdf.Name); ok {
				names = append(names, string(n))
			}
		}
	}
	var out []*onepdf.Dict
	for _, n := range names {
		out = append(out, structAttrDicts(cm.Get(n))...)
	}
	return out
}

func (e *Elem) tree() *Tree {
	if e.it == nil {
		return nil
	}
	return e.it.tree
}

// Attribute returns the value of key in the attribute object of the given
// owner, looked up in the element's own attributes and then in its classes; nil
// when absent everywhere.
func (e *Elem) Attribute(owner, key string) onepdf.Object {
	for _, group := range [][]*onepdf.Dict{e.Attributes(), e.classAttrs()} {
		for _, a := range group {
			if o, _ := a.Name("O"); string(o) == owner && a.Has(key) {
				return a.Get(key)
			}
		}
	}
	return nil
}

// Scope is the /Scope of a table header cell ("Row", "Column" or "Both"), "" when absent.
func (e *Elem) Scope() string {
	n, _ := e.Attribute(attrOwnerTable, "Scope").(onepdf.Name)
	return string(n)
}

// ColSpan is /ColSpan, and whether the element has one.
func (e *Elem) ColSpan() (int, bool) { return structSpan(e.Attribute(attrOwnerTable, "ColSpan")) }

// RowSpan is /RowSpan, and whether the element has one.
func (e *Elem) RowSpan() (int, bool) { return structSpan(e.Attribute(attrOwnerTable, "RowSpan")) }

func structSpan(v onepdf.Object) (int, bool) {
	switch n := v.(type) {
	case onepdf.Int:
		return int(n), true
	case onepdf.Real:
		return int(toInt(n, 0)), true
	}
	return 0, false
}

// ListNumbering is /ListNumbering of a list, "" when absent.
func (e *Elem) ListNumbering() string {
	n, _ := e.Attribute(attrOwnerList, "ListNumbering").(onepdf.Name)
	return string(n)
}

// Headers is /Headers of a table cell: the identifiers of its header cells.
func (e *Elem) Headers() []string {
	a, _ := e.Attribute(attrOwnerTable, "Headers").(*onepdf.Array)
	if a == nil {
		return nil
	}
	var out []string
	for i := 0; i < a.Len() && i < 1<<12; i++ {
		if s, ok := textOf(a.Get(i)); ok {
			out = append(out, s)
		}
	}
	return out
}

// editReady checks that the tree is current and its document editable.
func (t *Tree) editReady() error {
	if t == nil || t.IsStale() {
		return staleError{}
	}
	if !t.doc.Editable() {
		return editErr("the document was not opened with WithEditing")
	}
	// The root's own reading and every other reader of the tree must see the edit that follows.
	hook.StructInvalidate(t.doc)
	t.epoch = hook.StructEpoch(t.doc)
	return nil
}

func (e *Elem) editReady() error {
	t := e.tree()
	if t == nil {
		return argErr("the element belongs to no structure tree")
	}
	return t.editReady()
}

// SetType changes /S. The standard type follows the role map.
func (e *Elem) SetType(typ string) error {
	if err := e.editReady(); err != nil {
		return err
	}
	if typ == "" {
		return argErr("a structure type is not empty")
	}
	if err := e.Dict.Set("S", onepdf.Name(typ)); err != nil {
		return err
	}
	e.Type = typ
	e.StandardType = e.tree().standardType(typ)
	return nil
}

func (e *Elem) setText(key, value string, field *string) error {
	if err := e.editReady(); err != nil {
		return err
	}
	if value == "" {
		if err := e.Dict.Delete(key); err != nil {
			return err
		}
	} else if err := e.Dict.Set(key, onepdf.TextString(value)); err != nil {
		return err
	}
	*field = value
	return nil
}

// SetAlt sets /Alt; "" removes it.
func (e *Elem) SetAlt(v string) error { return e.setText("Alt", v, &e.Alt) }

// SetActualText sets /ActualText; "" removes it.
func (e *Elem) SetActualText(v string) error { return e.setText("ActualText", v, &e.ActualText) }

// SetLang sets /Lang; "" removes it.
func (e *Elem) SetLang(v string) error { return e.setText("Lang", v, &e.Lang) }

// SetTitle sets /T; "" removes it.
func (e *Elem) SetTitle(v string) error { return e.setText("T", v, &e.Title) }

// SetExpansion sets /E; "" removes it.
func (e *Elem) SetExpansion(v string) error { return e.setText("E", v, &e.Expansion) }

// ownAttr returns the element's own attribute dictionary of owner. With create
// it makes one when there is none.
func (e *Elem) ownAttr(owner string, create bool) (*onepdf.Dict, error) {
	cur := e.Dict.Get("A")
	for _, a := range structAttrDicts(cur) {
		if o, _ := a.Name("O"); string(o) == owner {
			return a, nil
		}
	}
	if !create {
		return nil, nil
	}
	nd := onepdf.NewDict()
	nd.Set("O", onepdf.Name(owner))
	switch c := cur.(type) {
	case nil:
		if err := e.Dict.Set("A", nd); err != nil {
			return nil, err
		}
	case *onepdf.Array:
		if err := c.Append(nd); err != nil {
			return nil, err
		}
	default:
		arr := onepdf.NewArray()
		arr.Append(e.Dict.Raw("A"))
		arr.Append(nd)
		if err := e.Dict.Set("A", arr); err != nil {
			return nil, err
		}
	}
	// Set stored the dictionary itself (a new direct value joins the document); read it back to be sure.
	for _, a := range structAttrDicts(e.Dict.Get("A")) {
		if a == nd {
			return nd, nil
		}
	}
	for _, a := range structAttrDicts(e.Dict.Get("A")) {
		if o, _ := a.Name("O"); string(o) == owner {
			return a, nil
		}
	}
	return nd, nil
}

// SetAttribute sets key in the element's own attribute object of owner, making
// the object when the element has none. A nil value removes the key.
func (e *Elem) SetAttribute(owner, key string, value onepdf.Object) error {
	if err := e.editReady(); err != nil {
		return err
	}
	if owner == "" || key == "" {
		return argErr("an attribute needs an owner and a key")
	}
	a, err := e.ownAttr(owner, value != nil)
	if err != nil || a == nil {
		return err
	}
	return a.Set(key, value)
}

// SetScope sets /Scope of a table cell ("Row", "Column" or "Both"); "" removes it.
func (e *Elem) SetScope(v string) error {
	if v == "" {
		return e.SetAttribute(attrOwnerTable, "Scope", nil)
	}
	if v != "Row" && v != "Column" && v != "Both" {
		return argErr("a scope is Row, Column or Both")
	}
	return e.SetAttribute(attrOwnerTable, "Scope", onepdf.Name(v))
}

// SetColSpan sets /ColSpan; a value below 1 removes it.
func (e *Elem) SetColSpan(n int) error { return e.setSpan("ColSpan", n) }

// SetRowSpan sets /RowSpan; a value below 1 removes it.
func (e *Elem) SetRowSpan(n int) error { return e.setSpan("RowSpan", n) }

func (e *Elem) setSpan(key string, n int) error {
	if n < 1 {
		return e.SetAttribute(attrOwnerTable, key, nil)
	}
	return e.SetAttribute(attrOwnerTable, key, onepdf.Int(n))
}

// SetListNumbering sets /ListNumbering of a list; "" removes it.
func (e *Elem) SetListNumbering(v string) error {
	if v == "" {
		return e.SetAttribute(attrOwnerList, "ListNumbering", nil)
	}
	return e.SetAttribute(attrOwnerList, "ListNumbering", onepdf.Name(v))
}

// MapRole maps a custom structure type to a standard one in /RoleMap
// (ISO 32000-2 14.7.4.2) and updates the standard type of every element.
func (t *Tree) MapRole(custom, standard string) error {
	if err := t.editReady(); err != nil {
		return err
	}
	if custom == "" || standard == "" {
		return argErr("a role mapping needs both names")
	}
	rm := t.Root.Dict("RoleMap")
	if rm == nil {
		if err := t.Root.Set("RoleMap", onepdf.NewDict()); err != nil {
			return err
		}
		rm = t.Root.Dict("RoleMap")
	}
	if err := rm.Set(custom, onepdf.Name(standard)); err != nil {
		return err
	}
	t.RoleMap[custom] = standard
	for e := range t.Elements() {
		e.StandardType = t.standardType(e.Type)
	}
	return nil
}

// ---- the parent tree (ISO 32000-2 14.7.4.4) -------------------------------------------------------

// ptFlatten rewrites the parent tree as one /Nums leaf, once. It does nothing for a tree that
// is already one leaf or a file without a parent tree.
func (t *Tree) ptFlatten() error {
	pt := t.Root.Dict("ParentTree")
	if pt == nil {
		return nil
	}
	if pt.Has("Nums") && !pt.Has("Kids") {
		return nil
	}
	type ent struct {
		key int64
		val onepdf.Object
	}
	var ents []ent
	seen := map[int64]bool{}
	for k, v := range numberTree(pt) {
		if seen[k] {
			continue
		}
		seen[k] = true
		ents = append(ents, ent{k, v})
	}
	sort.SliceStable(ents, func(i, j int) bool { return ents[i].key < ents[j].key })
	nums := onepdf.NewArray()
	for _, e := range ents {
		nums.Append(onepdf.Int(e.key))
		nums.Append(e.val)
	}
	if err := pt.Delete("Kids"); err != nil {
		return err
	}
	if err := pt.Delete("Limits"); err != nil {
		return err
	}
	return pt.Set("Nums", nums)
}

// ptSet makes the parent tree say that the element ref owns marked content mcid of the entry key
// (an array indexed by MCID), or, when mcid is negative, that it owns the single object at key.
// A nil ref clears the entry.
func (t *Tree) ptSet(key int, mcid int, ref onepdf.Object) error {
	pt := t.Root.Dict("ParentTree")
	if pt == nil {
		return nil
	}
	if err := t.ptFlatten(); err != nil {
		return err
	}
	nums := pt.Array("Nums")
	if nums == nil {
		return nil
	}
	for i := 0; i+1 < nums.Len(); i += 2 {
		if nums.Int(i, -1) != int64(key) {
			continue
		}
		if mcid < 0 {
			return nums.SetAt(i+1, ref)
		}
		arr, ok := nums.Get(i + 1).(*onepdf.Array)
		if !ok {
			return nil
		}
		for arr.Len() <= mcid {
			if mcid >= 1<<22 {
				return nil
			}
			if err := arr.Append(nil); err != nil {
				return err
			}
		}
		return arr.SetAt(mcid, ref)
	}
	return nil
}

// ptKeyOf returns the parent-tree key of the page's marked content, or of the stream's.
func (t *Tree) ptKeyOf(it *item) (int, bool) {
	d := t.doc
	switch {
	case it.kind == NodeContent && it.stream != nil:
		if v := it.stream.Dict().Get("StructParents"); v != nil {
			return int(toInt(v, -1)), true
		}
	case it.kind == NodeContent:
		if it.page >= 0 && it.page < d.PageCount() {
			if p, err := d.Page(it.page); err == nil {
				if v := p.Dict().Get("StructParents"); v != nil {
					return int(toInt(v, -1)), true
				}
			}
		}
	case it.kind == NodeObject && it.obj != nil:
		if v := it.obj.Get("StructParent"); v != nil {
			return int(toInt(v, -1)), true
		}
	}
	return 0, false
}

// ptOwn records that parentRef (an element or the root) now lists item it.
func (t *Tree) ptOwn(it *item, parentRef onepdf.Object) error {
	if it.kind == NodeElement {
		return nil
	}
	key, ok := t.ptKeyOf(it)
	if !ok || key < 0 {
		return nil
	}
	if it.kind == NodeObject {
		return t.ptSet(key, -1, parentRef)
	}
	if it.mcid < 0 {
		return nil
	}
	return t.ptSet(key, it.mcid, parentRef)
}

// refOf returns the reference an element is stored under in /K, /P and the parent
// tree: its own, or the root's for a nil element.
func (t *Tree) refOf(e *Elem) onepdf.Object {
	if e == nil {
		return t.Root.Ref()
	}
	if r := e.Dict.Ref(); !r.IsZero() {
		return r
	}
	return nil
}
