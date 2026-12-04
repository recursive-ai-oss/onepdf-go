package text

import (
	"recursiveai.org/go/onepdf"
	"recursiveai.org/go/onepdf/internal/textlayout"
)

// inlineStructTypes are the structure types that share the group of the
// element around them, so that a style change or a link does not cut a line
// out of its paragraph; NonStruct and Private only group.
var inlineStructTypes = map[string]bool{
	"Span": true, "Link": true, "Quote": true, "Code": true, "Em": true, "Strong": true, "Sub": true,
	"Note": true, "Reference": true, "Lbl": true, "Ruby": true, "RB": true, "RT": true, "RP": true,
	"Warichu": true, "WT": true, "WP": true, "NonStruct": true, "Private": true, "Annot": true,
}

// treeFor returns the reading order of one page from the structure tree.
func treeFor(t *onepdf.StructTree, page int) *textlayout.TreeInfo {
	if t == nil {
		return nil
	}
	return treesByPage(t, page+1)[page]
}

// treesByPage walks the tree once, depth first with an explicit stack, and
// ranks the marked-content ids of each page in tree order. The ids under one
// element form a group; inline-level elements share the group of the element
// around them. The walk visits each element once (the reader already broke
// cycles) and is bounded by the tree's size.
func treesByPage(t *onepdf.StructTree, pages int) map[int]*textlayout.TreeInfo {
	if t == nil || pages <= 0 {
		return nil
	}
	type frame struct {
		kids  []onepdf.StructChild
		i     int
		owner *onepdf.StructElem // the group the content here belongs to
	}
	out := map[int]*textlayout.TreeInfo{}
	rank := map[*onepdf.StructElem]int{}
	nextRank := 0
	groupOf := func(owner *onepdf.StructElem) int {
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
		case onepdf.StructElement:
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
		case onepdf.StructContent:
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
				owner = &onepdf.StructElem{}
			}
			ti.Group[c.MCID] = groupOf(owner)
		}
	}
	return out
}
