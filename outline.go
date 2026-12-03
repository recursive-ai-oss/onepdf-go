package onepdf

import "iter"

// OutlineItem is one entry of the document outline, the bookmarks tree
// (ISO 32000-2 12.3.3).
type OutlineItem struct {
	// Title is the item's text; "" when it has none.
	Title string
	// Open reports that a viewer shows the item's children expanded. An item
	// with no children is never open.
	Open bool
	// Bold and Italic are the item's style flags.
	Bold, Italic bool
	// Color is the title colour as red, green and blue in 0..1; HasColor says whether the item sets one.
	Color    [3]float64
	HasColor bool
	// Destination is the item's /Dest, resolved; nil when the item has none.
	// An item led by an action keeps the action in Action instead.
	Destination *Destination
	// Action is the item's /A action; nil when it has none.
	Action *Action
	// Children are the item's sub-items in order.
	Children []*OutlineItem
	// Dict is the outline item dictionary.
	Dict *Dict
}

// Outline returns the top-level items of the document outline; nil when the
// catalog has no /Outlines. Each item holds its children, so the result is
// the whole tree.
//
// The tree is read with an explicit stack, so depth never exhausts the Go
// stack. A /Next or /First that loops back, or an item reached through two
// parents, is read once, under its first parent (the document gets a
// diagnostic). At most Limits.MaxObjects items are read.
func (d *Document) Outline() []*OutlineItem {
	root := d.Catalog().Dict("Outlines")
	if root == nil {
		return nil
	}
	type frame struct {
		parent *OutlineItem // nil for the top level
		next   *Dict
	}
	var top []*OutlineItem
	visited := map[any]bool{nodeID(root): true}
	first := func(parent *Dict) *Dict { return parent.Dict("First") }
	stack := []frame{{nil, first(root)}}
	limit := d.limits.MaxObjects
	if limit <= 0 {
		limit = 1 << 30
	}
	count := 0
	for len(stack) > 0 {
		f := &stack[len(stack)-1]
		if f.next == nil {
			stack = stack[:len(stack)-1]
			continue
		}
		cur := f.next
		f.next = cur.Dict("Next")
		if visited[nodeID(cur)] {
			d.note(DiagWarning, cur.Ref().Number, -1, "outline item reached twice; read once")
			f.next = nil // a loop in the sibling chain ends it
			continue
		}
		if count++; count > limit {
			d.note(DiagError, -1, -1, "outline has more items than MaxObjects; the rest is ignored")
			return top
		}
		visited[nodeID(cur)] = true
		item := d.newOutlineItem(cur)
		if f.parent == nil {
			top = append(top, item)
		} else {
			f.parent.Children = append(f.parent.Children, item)
		}
		if c := first(cur); c != nil {
			stack = append(stack, frame{item, c})
		}
	}
	return top
}

func (d *Document) newOutlineItem(e *Dict) *OutlineItem {
	it := &OutlineItem{Dict: e}
	if s, ok := e.String("Title"); ok {
		it.Title = s.Text()
	}
	f := e.Int("F", 0)
	it.Italic, it.Bold = f&1 != 0, f&2 != 0
	if c := e.Array("C"); c != nil && c.Len() == 3 {
		it.Color = [3]float64{c.Real(0, 0), c.Real(1, 0), c.Real(2, 0)}
		it.HasColor = true
	}
	it.Open = e.Int("Count", 0) > 0 && e.Has("First")
	if e.Has("Dest") {
		it.Destination = d.destFrom(e.Raw("Dest"), false)
	}
	if a := e.Dict("A"); a != nil {
		it.Action = d.ReadAction(a)
	}
	return it
}

// OutlineItems iterates over every outline item depth first, parents before
// their children, with its depth (0 for the top level).
func (d *Document) OutlineItems() iter.Seq2[int, *OutlineItem] {
	return func(yield func(int, *OutlineItem) bool) {
		type frame struct {
			items []*OutlineItem
			depth int
		}
		stack := []frame{{d.Outline(), 0}}
		for len(stack) > 0 {
			f := &stack[len(stack)-1]
			if len(f.items) == 0 {
				stack = stack[:len(stack)-1]
				continue
			}
			it := f.items[0]
			f.items = f.items[1:]
			depth := f.depth
			if !yield(depth, it) {
				return
			}
			if len(it.Children) > 0 {
				stack = append(stack, frame{it.Children, depth + 1})
			}
		}
	}
}
