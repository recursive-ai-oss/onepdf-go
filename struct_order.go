package onepdf

import "recursiveai.org/go/onepdf/internal/textlayout"

// inlineStructTypes are the structure types that share the group of the
// element around them, so that a style change or a link does not cut a line
// out of its paragraph; NonStruct and Private only group.
var inlineStructTypes = map[string]bool{
	"Span": true, "Link": true, "Quote": true, "Code": true, "Em": true, "Strong": true, "Sub": true,
	"Note": true, "Reference": true, "Lbl": true, "Ruby": true, "RB": true, "RT": true, "RP": true,
	"Warichu": true, "WT": true, "WP": true, "NonStruct": true, "Private": true, "Annot": true,
}

// structReadingOrder walks the tree once, depth first with an explicit stack, and
// ranks the marked-content ids of each page in tree order. The ids under one
// element form a group; inline-level elements share the group of the element
// around them. The walk visits each element once (the reader already broke
// cycles) and is bounded by the tree's size.
func structReadingOrder(t *structTree, pages int) map[int]*textlayout.TreeInfo {
	if t == nil || pages <= 0 {
		return nil
	}
	type frame struct {
		kids  []structChild
		i     int
		owner *structElem // the group the content here belongs to
	}
	out := map[int]*textlayout.TreeInfo{}
	rank := map[*structElem]int{}
	nextRank := 0
	groupOf := func(owner *structElem) int {
		r, ok := rank[owner]
		if !ok {
			r = nextRank
			nextRank++
			rank[owner] = r
		}
		return r
	}
	stack := []frame{{kids: t.Children}}
	for len(stack) > 0 {
		f := &stack[len(stack)-1]
		if f.i >= len(f.kids) {
			stack = stack[:len(stack)-1]
			continue
		}
		c := f.kids[f.i]
		f.i++
		switch c.Kind {
		case structKindElement:
			if c.Elem == nil {
				continue
			}
			owner := f.owner
			typ := c.Elem.StandardType
			if typ == "" {
				typ = c.Elem.Type
			}
			if owner == nil || !inlineStructTypes[typ] {
				owner = c.Elem
			}
			stack = append(stack, frame{kids: c.Elem.Children, owner: owner})
		case structKindContent:
			// Content of a form XObject carries ids of its own stream.
			if c.Stream != nil || c.Page < 0 || c.Page >= pages {
				continue
			}
			ti := out[c.Page]
			if ti == nil {
				ti = &textlayout.TreeInfo{Group: map[int]int{}}
				out[c.Page] = ti
			}
			if _, dup := ti.Group[c.MCID]; dup {
				continue
			}
			owner := f.owner
			if owner == nil {
				// Content directly under the root: a group of its own per entry.
				owner = &structElem{}
			}
			ti.Group[c.MCID] = groupOf(owner)
		}
	}
	return out
}
