package onepdf

import "math"

// PageInfo is what the page tree says about one page: its dictionary and the
// attributes it inherits from the tree (ISO 32000-2 7.7.3.3, 7.7.3.4).
// Boxes are [llx lly urx ury] in default user space units.
type PageInfo struct {
	// Dict is the page dictionary.
	Dict *Dict
	// MediaBox is the page's media box: its own, else the nearest ancestor's,
	// else US Letter (0 0 612 792).
	MediaBox [4]float64
	// CropBox is the crop box clipped to the media box; it is the media box
	// when the page has no usable crop box.
	CropBox [4]float64
	// Rotate is the page's rotation in degrees clockwise: 0, 90, 180 or 270.
	// A value that is not a multiple of 90 reads as 0.
	Rotate int
}

// LostPageReason says why a page-tree entry did not lead to a page.
type LostPageReason int

// Reasons a page-tree entry is lost.
const (
	// LostNull is a direct null in /Kids.
	LostNull LostPageReason = iota
	// LostMissingObject is a reference to an object the file does not hold.
	LostMissingObject
	// LostNotADictionary is a number, name, array or other non-dictionary.
	LostNotADictionary
	// LostNotAPage is a dictionary that is neither a page nor a page-tree node.
	LostNotAPage
	// LostRepeated is a node already visited: a page listed twice, or a cycle.
	LostRepeated
	// LostTooDeep is a node nested deeper than Limits.MaxNesting.
	LostTooDeep
)

// String returns the reason as a lowercase hyphenated phrase, such as "missing-object".
func (r LostPageReason) String() string {
	switch r {
	case LostNull:
		return "null"
	case LostMissingObject:
		return "missing-object"
	case LostNotADictionary:
		return "not-a-dictionary"
	case LostNotAPage:
		return "not-a-page"
	case LostRepeated:
		return "repeated"
	case LostTooDeep:
		return "too-deep"
	}
	return "unknown"
}

// LostPage is a page-tree entry that did not lead to a page. A repaired file
// can declare pages it no longer holds; the tree still lists them.
type LostPage struct {
	// Index is the position the entry would have had if every entry were a
	// page. The pages after a lost entry are numbered without it.
	Index int
	// Reason says why the entry is lost.
	Reason LostPageReason
	// Object is the number of the object the entry points at, or 0 for a direct value.
	Object int
	// Parent is the number of the page-tree node that lists the entry, or 0 when that node is direct.
	Parent int
}

type pageTree struct {
	pages []PageInfo
	lost  []LostPage
	err   error
}

// PageInfos returns the pages of the newest revision in order, found by
// walking /Pages iteratively (the walk neither recurses nor follows a cycle).
// /Count is not trusted: the pages are the leaves reached. Entries that do
// not lead to a page are dropped with a warning and listed by LostPages. The
// error is set only in strict mode (WithStrict) when the tree is damaged, or
// when a limit stops the walk.
func (d *Document) PageInfos() ([]PageInfo, error) {
	t := d.pageTree()
	return t.pages, t.err
}

// LostPages lists the page-tree entries that did not lead to a page, in the
// order the tree declares them.
func (d *Document) LostPages() []LostPage { return d.pageTree().lost }

func (d *Document) pageTree() *pageTree {
	d.rep.ptOnce.Do(func() { d.rep.pt = d.walkPages() })
	return d.rep.pt
}

type pageFrame struct {
	node   *Dict
	num    int
	kids   *Array
	i      int
	parent int
}

const (
	letterW = 612
	letterH = 792
)

func (d *Document) walkPages() *pageTree {
	t := &pageTree{}
	cat := d.Catalog()
	if cat == nil {
		return t
	}
	rootRef, _ := cat.Raw("Pages").(Ref)
	root, _ := cat.Get("Pages").(*Dict)
	if root == nil {
		return t
	}
	maxDepth := int(bound(int64(d.limits.MaxNesting)))
	maxPages := int(bound(int64(d.limits.MaxObjects)))
	visited := map[int]bool{}
	if rootRef.Number > 0 {
		visited[rootRef.Number] = true
	}
	stack := []pageFrame{}
	kidsOf := func(n *Dict) *Array {
		if k, ok := n.Get("Kids").(*Array); ok {
			return k
		}
		return nil
	}
	index := 0
	lose := func(reason LostPageReason, obj, parent int) bool {
		t.lost = append(t.lost, LostPage{Index: index, Reason: reason, Object: obj, Parent: parent})
		index++
		if err := d.warn(obj, -1, "a page tree entry does not lead to a page (%s)", reason); err != nil && t.err == nil {
			t.err = err
		}
		return t.err == nil
	}
	if k := kidsOf(root); k != nil {
		stack = append(stack, pageFrame{node: root, num: rootRef.Number, kids: k})
	} else if ty, _ := root.Name("Type"); ty != "Pages" {
		// A /Pages entry that is itself a page: a one-page document.
		t.addPage(d, root, nil)
		return t
	}
	for len(stack) > 0 {
		f := &stack[len(stack)-1]
		if f.i >= f.kids.Len() {
			stack = stack[:len(stack)-1]
			continue
		}
		raw := f.kids.Raw(f.i)
		f.i++
		parent := f.num
		var obj Object
		num := 0
		if r, ok := raw.(Ref); ok {
			num = r.Number
			if visited[num] {
				if !lose(LostRepeated, num, parent) {
					return t
				}
				continue
			}
			visited[num] = true
			obj = d.Resolve(raw)
			if obj == nil {
				if !lose(LostMissingObject, num, parent) {
					return t
				}
				continue
			}
		} else {
			obj = raw
			if obj == nil {
				if !lose(LostNull, 0, parent) {
					return t
				}
				continue
			}
		}
		n, ok := obj.(*Dict)
		if !ok {
			if !lose(LostNotADictionary, num, parent) {
				return t
			}
			continue
		}
		if k := kidsOf(n); k != nil {
			if maxDepth > 0 && len(stack) >= maxDepth {
				if !lose(LostTooDeep, num, parent) {
					return t
				}
				continue
			}
			stack = append(stack, pageFrame{node: n, num: num, kids: k, parent: parent})
			continue
		}
		ty, hasType := n.Name("Type")
		switch {
		case ty == "Pages":
			continue // an interior node with no kids holds no page
		case ty == "Page", !hasType && (n.Has("Contents") || n.Has("MediaBox") || n.Has("Resources") || n.Has("Parent")):
			if maxPages > 0 && len(t.pages) >= maxPages {
				t.err = limitErr("MaxObjects", int64(maxPages))
				return t
			}
			ancestors := make([]*Dict, 0, len(stack))
			for i := len(stack) - 1; i >= 0; i-- {
				ancestors = append(ancestors, stack[i].node)
			}
			if err := t.addPage(d, n, ancestors); err != nil {
				t.err = err
				return t
			}
			index++
		default:
			if !lose(LostNotAPage, num, parent) {
				return t
			}
		}
	}
	return t
}

// inherited returns key as the page has it or the nearest ancestor does.
func inherited(page *Dict, ancestors []*Dict, key string) Object {
	if v := page.Get(key); v != nil {
		return v
	}
	for _, a := range ancestors {
		if v := a.Get(key); v != nil {
			return v
		}
	}
	return nil
}

// addPage reads the page's inherited attributes. ancestors runs from the parent up to the root.
func (t *pageTree) addPage(d *Document, n *Dict, ancestors []*Dict) error {
	num := n.Ref().Number
	p := PageInfo{Dict: n}
	if box, ok := rectOf(inherited(n, ancestors, "MediaBox")); ok {
		p.MediaBox = box
	} else {
		// ISO 32000-2 Table 31: /MediaBox is required; without a usable one the page is US Letter.
		p.MediaBox = [4]float64{0, 0, letterW, letterH}
		if err := d.warn(num, -1, "the page has no usable /MediaBox; US Letter is used"); err != nil {
			return err
		}
	}
	p.CropBox = p.MediaBox
	if box, ok := rectOf(inherited(n, ancestors, "CropBox")); ok {
		clip := [4]float64{math.Max(box[0], p.MediaBox[0]), math.Max(box[1], p.MediaBox[1]), math.Min(box[2], p.MediaBox[2]), math.Min(box[3], p.MediaBox[3])}
		if clip[0] < clip[2] && clip[1] < clip[3] {
			p.CropBox = clip
		}
	}
	switch v := inherited(n, ancestors, "Rotate").(type) {
	case nil:
	case Int:
		p.Rotate = rotation(float64(v))
	case Real:
		p.Rotate = rotation(float64(v))
	default:
		if err := d.warn(num, -1, "the page's /Rotate is not a number; 0 is used"); err != nil {
			return err
		}
	}
	if r := inherited(n, ancestors, "Rotate"); r != nil {
		if f, ok := numberOf(r); ok && (f != math.Trunc(f) || math.Mod(f, 90) != 0) {
			if err := d.warn(num, -1, "the page's /Rotate (%v) is not a multiple of 90; 0 is used", f); err != nil {
				return err
			}
		}
	}
	t.pages = append(t.pages, p)
	return nil
}

func numberOf(o Object) (float64, bool) {
	switch v := o.(type) {
	case Int:
		return float64(v), true
	case Real:
		return float64(v), !math.IsNaN(float64(v)) && !math.IsInf(float64(v), 0)
	}
	return 0, false
}

// rotation maps a /Rotate value to 0, 90, 180 or 270; anything else is 0.
func rotation(f float64) int {
	if f != math.Trunc(f) || math.Mod(f, 90) != 0 || math.Abs(f) > 1e9 {
		return 0
	}
	r := int(f) % 360
	if r < 0 {
		r += 360
	}
	return r
}

// rectOf reads a rectangle array of four numbers, normalised so that the lower left comes first.
func rectOf(o Object) ([4]float64, bool) {
	a, ok := o.(*Array)
	if !ok || a.Len() < 4 {
		return [4]float64{}, false
	}
	var r [4]float64
	for i := 0; i < 4; i++ {
		f, ok := numberOf(a.Get(i))
		if !ok {
			return [4]float64{}, false
		}
		r[i] = f
	}
	if r[0] > r[2] {
		r[0], r[2] = r[2], r[0]
	}
	if r[1] > r[3] {
		r[1], r[3] = r[3], r[1]
	}
	if r[0] == r[2] || r[1] == r[3] {
		return [4]float64{}, false
	}
	return r, true
}
