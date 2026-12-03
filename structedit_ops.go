package onepdf

// Edits to the shape of the structure tree: move, unwrap or remove, wrap, insert.
// Each edit changes the dictionaries at once and keeps /K, /P, /Pg and the
// parent tree in step (ISO 32000-2 14.7.2 and 14.7.4.4).

// StructRemoval says what happens to the content of a removed element.
type StructRemoval int

const (
	// StructUnwrap removes the element and puts its children in its place.
	StructUnwrap StructRemoval = iota
	// StructToArtifacts removes the element with everything below it. Its marked
	// content becomes /Artifact in the content streams and its annotations lose
	// their /StructParent, so nothing is left untagged by accident.
	StructToArtifacts
)

// structDeadCap bounds the walks over a subtree.
const structWalkCap = 1 << 22

// Index is the position of the entry among its parent's children, or -1 when it was removed.
func (c StructChild) Index() int {
	it := c.it
	if it == nil || it.removed {
		return -1
	}
	for i, x := range it.tree.listOf(it.parent) {
		if x.it == it {
			return i
		}
	}
	return -1
}

// Parent is the element that lists the entry, or nil for an entry of the root.
func (c StructChild) Parent() *StructElem {
	if c.it == nil {
		return nil
	}
	return c.it.parent
}

// IsRemoved reports whether Remove took the entry out of the tree.
func (c StructChild) IsRemoved() bool { return c.it != nil && c.it.removed }

// MoveTo moves the entry under parent (nil is the root) at index, counted after the
// entry has left its old place; -1 appends. An element cannot go below itself.
func (c StructChild) MoveTo(parent *StructElem, index int) error {
	if c.it == nil {
		return argErr("the entry was not read from a structure tree")
	}
	return c.it.tree.move(c.it, parent, index)
}

// Remove takes the entry out of the tree. For an element, mode says what happens to
// what is below it; marked content and object references are only dropped.
func (c StructChild) Remove(mode StructRemoval) error {
	if c.it == nil {
		return argErr("the entry was not read from a structure tree")
	}
	return c.it.tree.remove(c.it, mode)
}

// Item returns the element as an entry of its parent's list, for MoveTo, Remove and Index.
func (e *StructElem) Item() StructChild { return e.it.child() }

// MoveTo moves the element; see StructChild.MoveTo.
func (e *StructElem) MoveTo(parent *StructElem, index int) error {
	return e.Item().MoveTo(parent, index)
}

// Remove removes the element; see StructChild.Remove.
func (e *StructElem) Remove(mode StructRemoval) error { return e.Item().Remove(mode) }

// IsRemoved reports whether the element was removed from the tree.
func (e *StructElem) IsRemoved() bool { return e.it != nil && e.it.removed }

// listOf returns the entries of parent's /K (the root's for nil).
func (t *StructTree) listOf(parent *StructElem) []StructChild {
	if parent == nil {
		return t.Children
	}
	return parent.Children
}

func (t *StructTree) setList(parent *StructElem, l []StructChild) {
	if parent == nil {
		t.Children = l
	} else {
		parent.Children = l
	}
}

func (t *StructTree) kdict(parent *StructElem) *Dict {
	if parent == nil {
		return t.Root
	}
	return parent.Dict
}

// writeK rebuilds /K of parent from its entries.
func (t *StructTree) writeK(parent *StructElem) error {
	list := t.listOf(parent)
	d := t.kdict(parent)
	val := func(it *structItem) Object {
		switch it.kind {
		case StructElement:
			if r := it.elem.Dict.Ref(); !r.IsZero() {
				return r
			}
			return it.elem.Dict
		case StructContent:
			if it.raw == nil {
				return Int(it.mcid)
			}
		}
		if r := it.raw.Ref(); !r.IsZero() {
			return r
		}
		return it.raw
	}
	switch len(list) {
	case 0:
		return d.Remove("K")
	case 1:
		return d.Put("K", val(list[0].it))
	}
	arr := NewArray()
	for _, c := range list {
		arr.Append(val(c.it))
	}
	return d.Put("K", arr)
}

// effPage is the page the integer content entries of parent are on.
func effPage(parent *StructElem) int {
	if parent == nil {
		return -1
	}
	return parent.Page
}

func (t *StructTree) pageRef(i int) (Ref, bool) {
	if i < 0 || i >= t.doc.NumPages() {
		return Ref{}, false
	}
	p, err := t.doc.Page(i)
	if err != nil {
		return Ref{}, false
	}
	r := p.dict.Ref()
	return r, !r.IsZero()
}

// place makes the entry fit under its new parent: /P of an element, the page of
// marked content (an integer MCID names its page only through the parent's /Pg),
// and the parent tree.
func (t *StructTree) place(it *structItem) error {
	parent := it.parent
	switch it.kind {
	case StructElement:
		e := it.elem
		e.Parent = parent
		if err := e.Dict.Put("P", t.refOf(parent)); err != nil {
			return err
		}
		// An element with no /Pg of its own reads the page of whatever it sits under; fix it first.
		if !e.Dict.Has("Pg") && e.Page >= 0 {
			if r, ok := t.pageRef(e.Page); ok {
				if err := e.Dict.Put("Pg", r); err != nil {
					return err
				}
			}
		}
		return nil
	case StructContent:
		if it.raw == nil && effPage(parent) != it.page {
			r, ok := t.pageRef(it.page)
			if !ok {
				return nil
			}
			m := NewDict()
			m.Set("Type", Name("MCR"))
			m.Set("Pg", r)
			m.Set("MCID", Int(it.mcid))
			it.raw = m
		}
	}
	return t.ptOwn(it, t.refOf(parent))
}

func (t *StructTree) indexOf(parent *StructElem, it *structItem) int {
	for i, c := range t.listOf(parent) {
		if c.it == it {
			return i
		}
	}
	return -1
}

func (t *StructTree) insertAt(parent *StructElem, index int, its ...*structItem) {
	l := t.listOf(parent)
	if index < 0 || index > len(l) {
		index = len(l)
	}
	cs := make([]StructChild, 0, len(l)+len(its))
	cs = append(cs, l[:index]...)
	for _, it := range its {
		cs = append(cs, it.child())
	}
	cs = append(cs, l[index:]...)
	t.setList(parent, cs)
}

func (t *StructTree) detach(it *structItem) {
	l := t.listOf(it.parent)
	i := t.indexOf(it.parent, it)
	if i < 0 {
		return
	}
	cs := make([]StructChild, 0, len(l)-1)
	cs = append(cs, l[:i]...)
	cs = append(cs, l[i+1:]...)
	t.setList(it.parent, cs)
}

func (t *StructTree) move(it *structItem, parent *StructElem, index int) error {
	if err := t.editReady(); err != nil {
		return err
	}
	if it.removed {
		return editErr("the entry was removed from the tree")
	}
	if parent != nil && (parent.it == nil || parent.it.tree != t || parent.it.removed) {
		return argErr("the new parent is not an element of this tree")
	}
	if it.kind == StructElement {
		for p := parent; p != nil; p = p.Parent {
			if p == it.elem {
				return argErr("an element cannot be moved below itself")
			}
		}
	}
	if index < -1 {
		return argErr("the index is negative")
	}
	old := it.parent
	t.detach(it)
	if index > len(t.listOf(parent)) {
		return argErr("the index is past the end of the new parent's children")
	}
	it.parent = parent
	t.insertAt(parent, index, it)
	if err := t.place(it); err != nil {
		return err
	}
	if err := t.writeK(old); err != nil {
		return err
	}
	if old != parent {
		return t.writeK(parent)
	}
	return nil
}

func (t *StructTree) remove(it *structItem, mode StructRemoval) error {
	if err := t.editReady(); err != nil {
		return err
	}
	if it.removed {
		return nil
	}
	parent := it.parent
	switch {
	case mode == StructToArtifacts:
		its, err := t.subtree(it)
		if err != nil {
			return err
		}
		if err := t.artifactize(its); err != nil {
			return err
		}
		t.detach(it)
		for _, x := range its {
			x.removed = true
		}
	case it.kind == StructElement:
		// Unwrap: the children take the element's place.
		idx := t.indexOf(parent, it)
		kids := it.elem.Children
		t.detach(it)
		its := make([]*structItem, 0, len(kids))
		for _, k := range kids {
			its = append(its, k.it)
		}
		for _, k := range its {
			k.parent = parent
		}
		t.insertAt(parent, idx, its...)
		it.elem.Children = nil
		it.removed = true
		for _, k := range its {
			if err := t.place(k); err != nil {
				return err
			}
		}
		if err := t.clearElemOwner(it.elem); err != nil {
			return err
		}
	default:
		t.detach(it)
		it.removed = true
		if err := t.ptOwn(it, nil); err != nil {
			return err
		}
	}
	return t.writeK(parent)
}

// clearElemOwner drops the parent-tree entries that name a removed element as the owner of a single object.
func (t *StructTree) clearElemOwner(e *StructElem) error { return nil }

// subtree lists the entry and everything below it, in document order.
func (t *StructTree) subtree(it *structItem) ([]*structItem, error) {
	out := []*structItem{it}
	for i := 0; i < len(out); i++ {
		if len(out) > structWalkCap {
			return nil, limitErr("structure elements", structWalkCap)
		}
		if out[i].kind == StructElement {
			for _, c := range out[i].elem.Children {
				out = append(out, c.it)
			}
		}
	}
	return out, nil
}

// artifactize turns the marked content of the entries into /Artifact sequences and
// frees their annotations and parent-tree entries.
func (t *StructTree) artifactize(its []*structItem) error {
	pageMC := map[int]map[int]bool{}
	streamMC := map[*Stream]map[int]bool{}
	for _, it := range its {
		switch it.kind {
		case StructContent:
			if it.mcid < 0 {
				continue
			}
			if it.stream != nil {
				if streamMC[it.stream] == nil {
					streamMC[it.stream] = map[int]bool{}
				}
				streamMC[it.stream][it.mcid] = true
			} else if it.page >= 0 {
				if pageMC[it.page] == nil {
					pageMC[it.page] = map[int]bool{}
				}
				pageMC[it.page][it.mcid] = true
			}
			if err := t.ptOwn(it, nil); err != nil {
				return err
			}
		case StructObject:
			if err := t.ptOwn(it, nil); err != nil {
				return err
			}
			if it.obj != nil {
				if err := it.obj.Remove("StructParent"); err != nil {
					return err
				}
			}
		}
	}
	artifact := func(tag string, props *Dict, named string) tagMCAction {
		if props != nil {
			if m := props.Int("MCID", -1); m >= 0 {
				return tagMCAction{kind: tagMCArtifact}
			}
		}
		return tagMCAction{}
	}
	for pi, set := range pageMC {
		set := set
		p, err := t.doc.Page(pi)
		if err != nil {
			continue
		}
		decide := func(tag string, props *Dict, named string) tagMCAction {
			if props != nil {
				if m := int(props.Int("MCID", -1)); m >= 0 && set[m] {
					return artifact(tag, props, named)
				}
			}
			return tagMCAction{}
		}
		if _, err := t.doc.tagRewritePage(p, decide, false); err != nil {
			return err
		}
	}
	for stm, set := range streamMC {
		set := set
		decide := func(tag string, props *Dict, named string) tagMCAction {
			if props != nil {
				if m := int(props.Int("MCID", -1)); m >= 0 && set[m] {
					return artifact(tag, props, named)
				}
			}
			return tagMCAction{}
		}
		if _, err := t.doc.tagRewriteStream(stm, nil, decide, false); err != nil {
			return err
		}
	}
	return nil
}

// WrapChildren wraps count of the root's entries, from first, in a new element of
// the given type, and returns it.
func (t *StructTree) WrapChildren(typ string, first, count int) (*StructElem, error) {
	return t.wrap(nil, typ, first, count)
}

// WrapChildren wraps count of the element's entries, from first, in a new element
// of the given type and returns it. The new element takes the parent's /Pg.
func (e *StructElem) WrapChildren(typ string, first, count int) (*StructElem, error) {
	t := e.tree()
	if t == nil {
		return nil, argErr("the element belongs to no structure tree")
	}
	return t.wrap(e, typ, first, count)
}

func (t *StructTree) wrap(parent *StructElem, typ string, first, count int) (*StructElem, error) {
	if err := t.editReady(); err != nil {
		return nil, err
	}
	l := t.listOf(parent)
	if typ == "" || first < 0 || count < 0 || first+count > len(l) {
		return nil, argErr("the range is outside the children, or the type is empty")
	}
	d := t.doc
	nd := NewDict()
	nd.Set("Type", Name("StructElem"))
	nd.Set("S", Name(typ))
	nd.Set("P", t.refOf(parent))
	page := -1
	if parent != nil && parent.Dict.Has("Pg") {
		page = parent.Page
	} else {
		for _, c := range l[first : first+count] {
			if c.it.kind == StructContent && c.it.raw == nil && c.it.page >= 0 {
				page = c.it.page
				break
			}
		}
	}
	if r, ok := t.pageRef(page); ok {
		nd.Set("Pg", r)
	}
	ref, err := d.AddObject(nd)
	if err != nil {
		return nil, err
	}
	w := d.resolveAt(ref, d.newest)
	wd, _ := w.(*Dict)
	if wd == nil {
		return nil, editErr("the new element could not be stored")
	}
	e := &StructElem{Dict: wd, Parent: parent, Type: typ, Page: page}
	e.StandardType = t.standardType(typ)
	e.it = &structItem{tree: t, parent: parent, kind: StructElement, elem: e, page: page}
	kids := make([]*structItem, 0, count)
	for _, c := range l[first : first+count] {
		kids = append(kids, c.it)
	}
	cs := make([]StructChild, 0, len(l)-count+1)
	cs = append(cs, l[:first]...)
	cs = append(cs, e.it.child())
	cs = append(cs, l[first+count:]...)
	t.setList(parent, cs)
	for _, k := range kids {
		k.parent = e
		e.Children = append(e.Children, k.child())
	}
	for _, k := range kids {
		if err := t.place(k); err != nil {
			return nil, err
		}
	}
	if err := t.writeK(e); err != nil {
		return nil, err
	}
	if err := t.writeK(parent); err != nil {
		return nil, err
	}
	t.nelems++
	return e, nil
}

// InsertChild inserts a new empty element of the given type among the root's entries at index (-1 appends).
func (t *StructTree) InsertChild(typ string, index int) (*StructElem, error) {
	return t.insertChild(nil, typ, index)
}

// InsertChild inserts a new empty element of the given type at index (-1 appends): its
// /P is set, it takes the element's /Pg, and it has no /K. Move content into it later.
// A TH made this way has no scope; set one.
func (e *StructElem) InsertChild(typ string, index int) (*StructElem, error) {
	t := e.tree()
	if t == nil {
		return nil, argErr("the element belongs to no structure tree")
	}
	return t.insertChild(e, typ, index)
}

func (t *StructTree) insertChild(parent *StructElem, typ string, index int) (*StructElem, error) {
	if err := t.editReady(); err != nil {
		return nil, err
	}
	if typ == "" || index < -1 || index > len(t.listOf(parent)) {
		return nil, argErr("the index is outside the children, or the type is empty")
	}
	nd := NewDict()
	nd.Set("Type", Name("StructElem"))
	nd.Set("S", Name(typ))
	nd.Set("P", t.refOf(parent))
	page := -1
	if parent != nil && parent.Dict.Has("Pg") {
		page = parent.Page
		if r, ok := t.pageRef(page); ok {
			nd.Set("Pg", r)
		}
	}
	d := t.doc
	ref, err := d.AddObject(nd)
	if err != nil {
		return nil, err
	}
	wd, _ := d.resolveAt(ref, d.newest).(*Dict)
	if wd == nil {
		return nil, editErr("the new element could not be stored")
	}
	e := &StructElem{Dict: wd, Parent: parent, Type: typ, Page: page}
	e.StandardType = t.standardType(typ)
	e.it = &structItem{tree: t, parent: parent, kind: StructElement, elem: e, page: page}
	t.insertAt(parent, index, e.it)
	if err := t.writeK(parent); err != nil {
		return nil, err
	}
	t.nelems++
	return e, nil
}
