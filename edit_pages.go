package onepdf

import "math"

// pageSlot says where the page at an index sits in the page tree.
type pageSlot struct {
	ancestors []*Dict // the interior nodes from the root down to the page's parent
	kids      *Array  // the parent's /Kids
	at        int     // the page's position in kids
}

// editFindPage locates the page at index (counting leaves, as PageCount does) with an explicit stack.
func (d *Document) editFindPage(index int) (pageSlot, bool) {
	cat := d.Catalog()
	if cat == nil {
		return pageSlot{}, false
	}
	root, _ := cat.Get("Pages").(*Dict)
	if root == nil {
		return pageSlot{}, false
	}
	type frame struct {
		node *Dict
		kids *Array
		i    int
	}
	seen := map[*Dict]bool{root: true}
	stack := []frame{{node: root, kids: root.Array("Kids")}}
	count := 0
	for len(stack) > 0 {
		f := &stack[len(stack)-1]
		if f.kids == nil || f.i >= f.kids.Len() {
			stack = stack[:len(stack)-1]
			continue
		}
		at := f.i
		f.i++
		kid, _ := f.kids.Get(at).(*Dict)
		if kid == nil || seen[kid] {
			continue
		}
		seen[kid] = true
		if k := kid.Array("Kids"); k != nil || kid.Has("Kids") {
			stack = append(stack, frame{node: kid, kids: k})
			continue
		}
		if t, _ := kid.Name("Type"); t == "Pages" {
			continue
		}
		if count == index {
			slot := pageSlot{kids: f.kids, at: at}
			for _, fr := range stack {
				slot.ancestors = append(slot.ancestors, fr.node)
			}
			return slot, true
		}
		count++
	}
	return pageSlot{}, false
}

func numObject(v float64) Object {
	if v == math.Trunc(v) && math.Abs(v) < 1e9 {
		return Int(v)
	}
	return Real(v)
}

func (slot pageSlot) addCount(delta int) error {
	for _, n := range slot.ancestors {
		c := n.Int("Count", 0) + int64(delta)
		if c < 0 {
			c = 0
		}
		if err := n.Put("Count", Int(c)); err != nil {
			return err
		}
	}
	return nil
}

// InsertBlankPage inserts a new page with no content at index, which counts
// from 0 and may equal the page count to append. The page is width by height
// points (its MediaBox) and has empty resources. The page tree's /Count entries are updated.
//
// An index out of range, or a width or height that is not a positive finite number, is ErrArgument.
// It needs a document opened with WithEditing.
func (d *Document) InsertBlankPage(index int, width, height float64) error {
	if err := d.editCheck(d.newest); err != nil {
		return err
	}
	count := d.PageCount()
	if index < 0 || index > count {
		return argErr("page index %d out of range 0..%d", index, count)
	}
	if !(width > 0) || !(height > 0) || math.IsInf(width, 0) || math.IsInf(height, 0) {
		return argErr("a page needs a positive width and height")
	}
	var slot pageSlot
	switch {
	case count == 0:
		cat := d.Catalog()
		root, _ := cat.Get("Pages").(*Dict)
		if root == nil {
			return editErr("the document has no page tree")
		}
		kids := root.Array("Kids")
		if kids == nil {
			if err := root.Put("Kids", NewArray()); err != nil {
				return err
			}
			kids = root.Array("Kids")
		}
		slot = pageSlot{ancestors: []*Dict{root}, kids: kids, at: 0}
	case index == count:
		s, ok := d.editFindPage(count - 1)
		if !ok {
			return editErr("the page tree cannot be walked")
		}
		slot = s
		slot.at++
	default:
		s, ok := d.editFindPage(index)
		if !ok {
			return editErr("the page tree cannot be walked")
		}
		slot = s
	}
	parent := slot.ancestors[len(slot.ancestors)-1]
	if parent.ref.IsZero() {
		return editErr("the page tree's node is not an indirect object")
	}
	page := NewDict()
	page.Set("Type", Name("Page"))
	page.Set("Parent", parent.ref)
	page.Set("MediaBox", NewArray(Int(0), Int(0), numObject(width), numObject(height)))
	page.Set("Resources", NewDict())
	ref, err := d.AddObject(page)
	if err != nil {
		return err
	}
	if err := slot.kids.Insert(slot.at, ref); err != nil {
		return err
	}
	return slot.addCount(1)
}

// RemovePage removes the page at index from the page tree and updates the
// /Count entries. The page's objects stay in the document until a full save
// leaves out what nothing refers to. An index out of range is ErrArgument. It
// needs a document opened with WithEditing.
func (d *Document) RemovePage(index int) error {
	if err := d.editCheck(d.newest); err != nil {
		return err
	}
	count := d.PageCount()
	if index < 0 || index >= count {
		return argErr("page index %d out of range 0..%d", index, count-1)
	}
	slot, ok := d.editFindPage(index)
	if !ok {
		return editErr("the page tree cannot be walked")
	}
	if err := slot.kids.RemoveAt(slot.at); err != nil {
		return err
	}
	if err := slot.addCount(-1); err != nil {
		return err
	}
	return d.breakPageTreeCycles()
}

// breakPageTreeCycles removes every /Kids entry that leads back to a node on
// the way down from the root, a node that is its own kid included, so the
// page tree is a tree again (ISO 32000-2 7.7.3.2: a page tree node is the
// child of one parent). Such an entry holds no page the reader counts, so the
// pages and their order do not change. A node reached twice without a cycle
// is left alone. The walk uses an explicit stack.
func (d *Document) breakPageTreeCycles() error {
	cat := d.Catalog()
	if cat == nil {
		return nil
	}
	root, _ := cat.Get("Pages").(*Dict)
	if root == nil {
		return nil
	}
	type frame struct {
		node *Dict
		kids *Array
		i    int
	}
	onPath := map[*Dict]bool{root: true}
	done := map[*Dict]bool{}
	stack := []frame{{node: root, kids: root.Array("Kids")}}
	for len(stack) > 0 {
		f := &stack[len(stack)-1]
		if f.kids == nil || f.i >= f.kids.Len() {
			onPath[f.node] = false
			done[f.node] = true
			stack = stack[:len(stack)-1]
			continue
		}
		kid, _ := f.kids.Get(f.i).(*Dict)
		switch {
		case kid != nil && onPath[kid]:
			if err := f.kids.RemoveAt(f.i); err != nil {
				return err
			}
		case kid != nil && !done[kid] && (kid.Has("Kids")):
			f.i++
			onPath[kid] = true
			stack = append(stack, frame{node: kid, kids: kid.Array("Kids")})
		default:
			f.i++
		}
	}
	return nil
}
