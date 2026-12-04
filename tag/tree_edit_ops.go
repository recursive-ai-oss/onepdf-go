package tag

import (
	"sort"

	"recursiveai.org/go/onepdf"
	"recursiveai.org/go/onepdf/internal/hook"
)

// Edits to the shape of the structure tree: move, unwrap or remove, wrap, insert.
// Each edit changes the dictionaries at once and keeps /K, /P, /Pg and the
// parent tree in step (ISO 32000-2 14.7.2 and 14.7.4.4).

// Removal says what happens to the content of a removed element.
type Removal int

const (
	// Unwrap removes the element and puts its children in its place.
	Unwrap Removal = iota
	// ToArtifacts removes the element with everything below it. Its marked
	// content becomes /Artifact in the content streams and its annotations lose
	// their /StructParent, so nothing is left untagged by accident.
	ToArtifacts
)

// structDeadCap bounds the walks over a subtree.
const structWalkCap = 1 << 22

// Index is the position of the entry among its parent's children, or -1 when it was removed.
func (c Node) Index() int {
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
func (c Node) Parent() *Elem {
	if c.it == nil {
		return nil
	}
	return c.it.parent
}

// IsRemoved reports whether Remove took the entry out of the tree.
func (c Node) IsRemoved() bool { return c.it != nil && c.it.removed }

// MoveTo moves the entry under parent (nil is the root) at index, counted after the
// entry has left its old place; -1 appends. An element cannot go below itself.
func (c Node) MoveTo(parent *Elem, index int) error {
	if c.it == nil {
		return argErr("the entry was not read from a structure tree")
	}
	return c.it.tree.move(c.it, parent, index)
}

// Remove takes the entry out of the tree. For an element, mode says what happens to
// what is below it; marked content and object references are only dropped.
func (c Node) Remove(mode Removal) error {
	if c.it == nil {
		return argErr("the entry was not read from a structure tree")
	}
	return c.it.tree.remove(c.it, mode)
}

// Item returns the element as an entry of its parent's list, for MoveTo, Remove and Index.
func (e *Elem) Item() Node { return e.it.child() }

// MoveTo moves the element; see Node.MoveTo.
func (e *Elem) MoveTo(parent *Elem, index int) error {
	return e.Item().MoveTo(parent, index)
}

// Remove removes the element; see Node.Remove.
func (e *Elem) Remove(mode Removal) error { return e.Item().Remove(mode) }

// IsRemoved reports whether the element was removed from the tree.
func (e *Elem) IsRemoved() bool { return e.it != nil && e.it.removed }

// listOf returns the entries of parent's /K (the root's for nil).
func (t *Tree) listOf(parent *Elem) []Node {
	if parent == nil {
		return t.Children
	}
	return parent.Children
}

func (t *Tree) setList(parent *Elem, l []Node) {
	if parent == nil {
		t.Children = l
	} else {
		parent.Children = l
	}
}

func (t *Tree) kdict(parent *Elem) *onepdf.Dict {
	if parent == nil {
		return t.Root
	}
	return parent.Dict
}

// writeK rebuilds /K of parent from its entries.
func (t *Tree) writeK(parent *Elem) error {
	list := t.listOf(parent)
	d := t.kdict(parent)
	val := func(it *item) onepdf.Object {
		switch it.kind {
		case NodeElement:
			if r := it.elem.Dict.Ref(); !r.IsZero() {
				return r
			}
			return it.elem.Dict
		case NodeContent:
			if it.raw == nil {
				return onepdf.Int(it.mcid)
			}
		}
		if r := it.raw.Ref(); !r.IsZero() {
			return r
		}
		return it.raw
	}
	switch len(list) {
	case 0:
		return d.Delete("K")
	case 1:
		return d.Set("K", val(list[0].it))
	}
	arr := onepdf.NewArray()
	for _, c := range list {
		arr.Append(val(c.it))
	}
	return d.Set("K", arr)
}

// effPage is the page the integer content entries of parent are on.
func effPage(parent *Elem) int {
	if parent == nil {
		return -1
	}
	return parent.Page
}

func (t *Tree) pageRef(i int) (onepdf.Ref, bool) {
	if i < 0 || i >= t.doc.PageCount() {
		return onepdf.Ref{}, false
	}
	p, err := t.doc.Page(i)
	if err != nil {
		return onepdf.Ref{}, false
	}
	r := p.Dict().Ref()
	return r, !r.IsZero()
}

// place makes the entry fit under its new parent: /P of an element, the page of
// marked content (an integer MCID names its page only through the parent's /Pg),
// and the parent tree.
func (t *Tree) place(it *item) error {
	parent := it.parent
	switch it.kind {
	case NodeElement:
		e := it.elem
		e.Parent = parent
		if err := e.Dict.Set("P", t.refOf(parent)); err != nil {
			return err
		}
		// An element with no /Pg of its own reads the page of whatever it sits under; fix it first.
		if !e.Dict.Has("Pg") && e.Page >= 0 {
			if r, ok := t.pageRef(e.Page); ok {
				if err := e.Dict.Set("Pg", r); err != nil {
					return err
				}
			}
		}
		return nil
	case NodeContent:
		if it.raw == nil && effPage(parent) != it.page {
			r, ok := t.pageRef(it.page)
			if !ok {
				return nil
			}
			m := onepdf.NewDict()
			m.Set("Type", onepdf.Name("MCR"))
			m.Set("Pg", r)
			m.Set("MCID", onepdf.Int(it.mcid))
			it.raw = m
		}
	}
	return t.ptOwn(it, t.refOf(parent))
}

func (t *Tree) indexOf(parent *Elem, it *item) int {
	for i, c := range t.listOf(parent) {
		if c.it == it {
			return i
		}
	}
	return -1
}

func (t *Tree) insertAt(parent *Elem, index int, its ...*item) {
	l := t.listOf(parent)
	if index < 0 || index > len(l) {
		index = len(l)
	}
	cs := make([]Node, 0, len(l)+len(its))
	cs = append(cs, l[:index]...)
	for _, it := range its {
		cs = append(cs, it.child())
	}
	cs = append(cs, l[index:]...)
	t.setList(parent, cs)
}

func (t *Tree) detach(it *item) {
	l := t.listOf(it.parent)
	i := t.indexOf(it.parent, it)
	if i < 0 {
		return
	}
	cs := make([]Node, 0, len(l)-1)
	cs = append(cs, l[:i]...)
	cs = append(cs, l[i+1:]...)
	t.setList(it.parent, cs)
}

func (t *Tree) move(it *item, parent *Elem, index int) error {
	if err := t.editReady(); err != nil {
		return err
	}
	if it.removed {
		return editErr("the entry was removed from the tree")
	}
	if parent != nil && (parent.it == nil || parent.it.tree != t || parent.it.removed) {
		return argErr("the new parent is not an element of this tree")
	}
	if it.kind == NodeElement {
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

func (t *Tree) remove(it *item, mode Removal) error {
	if err := t.editReady(); err != nil {
		return err
	}
	if it.removed {
		return nil
	}
	parent := it.parent
	switch {
	case mode == ToArtifacts:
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
	case it.kind == NodeElement:
		// Unwrap: the children take the element's place.
		idx := t.indexOf(parent, it)
		kids := it.elem.Children
		t.detach(it)
		its := make([]*item, 0, len(kids))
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
	default:
		t.detach(it)
		it.removed = true
		if err := t.ptOwn(it, nil); err != nil {
			return err
		}
	}
	return t.writeK(parent)
}

// subtree lists the entry and everything below it, in document order.
func (t *Tree) subtree(it *item) ([]*item, error) {
	out := []*item{it}
	for i := 0; i < len(out); i++ {
		if len(out) > structWalkCap {
			return nil, limitErr("structure elements", structWalkCap)
		}
		if out[i].kind == NodeElement {
			for _, c := range out[i].elem.Children {
				out = append(out, c.it)
			}
		}
	}
	return out, nil
}

// artifactize turns the marked content of the entries into /Artifact sequences and
// frees their annotations and parent-tree entries.
func (t *Tree) artifactize(its []*item) error {
	pageMC := map[int]map[int]bool{}
	streamMC := map[*onepdf.Stream]map[int]bool{}
	for _, it := range its {
		switch it.kind {
		case NodeContent:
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
		case NodeObject:
			if err := t.ptOwn(it, nil); err != nil {
				return err
			}
			if it.obj != nil {
				if err := it.obj.Delete("StructParent"); err != nil {
					return err
				}
			}
		}
	}
	pages := make([]int, 0, len(pageMC))
	for pi := range pageMC {
		pages = append(pages, pi)
	}
	sort.Ints(pages)
	for _, pi := range pages {
		if err := hook.ArtifactizeContent(t.doc, pi, nil, pageMC[pi]); err != nil {
			return err
		}
	}
	for stm, set := range streamMC {
		if err := hook.ArtifactizeContent(t.doc, -1, stm, set); err != nil {
			return err
		}
	}
	return nil
}

// WrapChildren wraps count of the root's entries, from first, in a new element of
// the given type, and returns it.
func (t *Tree) WrapChildren(typ string, first, count int) (*Elem, error) {
	return t.wrap(nil, typ, first, count)
}

// WrapChildren wraps count of the element's entries, from first, in a new element
// of the given type and returns it. The new element takes the parent's /Pg.
func (e *Elem) WrapChildren(typ string, first, count int) (*Elem, error) {
	t := e.tree()
	if t == nil {
		return nil, argErr("the element belongs to no structure tree")
	}
	return t.wrap(e, typ, first, count)
}

func (t *Tree) wrap(parent *Elem, typ string, first, count int) (*Elem, error) {
	if err := t.editReady(); err != nil {
		return nil, err
	}
	l := t.listOf(parent)
	if typ == "" || first < 0 || count < 0 || first+count > len(l) {
		return nil, argErr("the range is outside the children, or the type is empty")
	}
	d := t.doc
	nd := onepdf.NewDict()
	nd.Set("Type", onepdf.Name("StructElem"))
	nd.Set("S", onepdf.Name(typ))
	nd.Set("P", t.refOf(parent))
	page := -1
	if parent != nil && parent.Dict.Has("Pg") {
		page = parent.Page
	} else {
		for _, c := range l[first : first+count] {
			if c.it.kind == NodeContent && c.it.raw == nil && c.it.page >= 0 {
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
	w := d.Resolve(ref)
	wd, _ := w.(*onepdf.Dict)
	if wd == nil {
		return nil, editErr("the new element could not be stored")
	}
	e := &Elem{Dict: wd, Parent: parent, Type: typ, Page: page}
	e.StandardType = t.standardType(typ)
	e.it = &item{tree: t, parent: parent, kind: NodeElement, elem: e, page: page}
	kids := make([]*item, 0, count)
	for _, c := range l[first : first+count] {
		kids = append(kids, c.it)
	}
	cs := make([]Node, 0, len(l)-count+1)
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
func (t *Tree) InsertChild(typ string, index int) (*Elem, error) {
	return t.insertChild(nil, typ, index)
}

// InsertChild inserts a new empty element of the given type at index (-1 appends): its
// /P is set, it takes the element's /Pg, and it has no /K. Move content into it later.
// A TH made this way has no scope; set one.
func (e *Elem) InsertChild(typ string, index int) (*Elem, error) {
	t := e.tree()
	if t == nil {
		return nil, argErr("the element belongs to no structure tree")
	}
	return t.insertChild(e, typ, index)
}

func (t *Tree) insertChild(parent *Elem, typ string, index int) (*Elem, error) {
	if err := t.editReady(); err != nil {
		return nil, err
	}
	if typ == "" || index < -1 || index > len(t.listOf(parent)) {
		return nil, argErr("the index is outside the children, or the type is empty")
	}
	nd := onepdf.NewDict()
	nd.Set("Type", onepdf.Name("StructElem"))
	nd.Set("S", onepdf.Name(typ))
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
	wd, _ := d.Resolve(ref).(*onepdf.Dict)
	if wd == nil {
		return nil, editErr("the new element could not be stored")
	}
	e := &Elem{Dict: wd, Parent: parent, Type: typ, Page: page}
	e.StandardType = t.standardType(typ)
	e.it = &item{tree: t, parent: parent, kind: NodeElement, elem: e, page: page}
	t.insertAt(parent, index, e.it)
	if err := t.writeK(parent); err != nil {
		return nil, err
	}
	t.nelems++
	return e, nil
}
