package textlayout

import (
	"sort"
)

// Analyze cleans the page's glyphs and lays them out in words, lines and
// blocks in reading order, and produces the other two plain-text forms.
func Analyze(in Input, o Options) *Page {
	p := AnalyzeBlocks(in, o)
	p.Content = contentText(p.Glyphs, &o)
	p.Layout = layoutText(p.Glyphs, &o, scratchOf(in))
	return p
}

// ContentText is the plain text in the order the producer drew the glyphs; gs
// are the glyphs of a page as [Clean] or [Page.Glyphs] return them.
func ContentText(gs []Glyph, o *Options) string { return contentText(gs, o) }

// LayoutText is the monospace spatial plain text of a page's glyphs.
func LayoutText(gs []Glyph, o *Options) string { return layoutText(gs, o, new(Scratch)) }

// Clean returns the glyphs that take part in the layout: unusable, clipped,
// off-page and duplicate glyphs removed, text cleaned. It is the first step of
// [AnalyzeBlocks]. With in.Consume the result reuses in.Glyphs' storage.
func Clean(in Input, o Options) []Glyph {
	return clean(in.Glyphs, in.Side, in.Width, in.Height, &o, in.Consume, scratchOf(in))
}

func scratchOf(in Input) *Scratch {
	if in.Scratch != nil {
		return in.Scratch
	}
	return new(Scratch)
}

// AnalyzeBlocks is [Analyze] without the two other plain-text forms, which
// [ContentText] and [LayoutText] make from the page's glyphs on request.
func AnalyzeBlocks(in Input, o Options) *Page {
	p := &Page{Index: in.Index, Width: in.Width, Height: in.Height}
	sc := scratchOf(in)
	sc.woff = 0 // the page's words start a fresh slab
	gs := clean(in.Glyphs, in.Side, in.Width, in.Height, &o, in.Consume, sc)
	p.Glyphs, p.Side = gs, in.Side
	pageRTL := rtlShare(gs)

	groups := [][]int(nil)
	var tail [][]int // glyphs the tree does not list, placed above or below
	if o.UseStructureTree && in.Tree != nil {
		var diag string
		groups, tail, diag = treeGroups(gs, in.Tree, in.Height)
		if groups != nil {
			p.UsedTree = true
		} else if diag != "" {
			p.Diagnostics = append(p.Diagnostics, diag)
		}
	}
	if p.UsedTree {
		// Unlisted glyphs (running heads and the like) go above the content
		// when their centre is in the top 24% of the page, otherwise below.
		var above, below []int
		if len(tail) == 2 {
			above, below = tail[0], tail[1]
		}
		var parts [][]int
		if len(above) > 0 {
			parts = append(parts, above)
		}
		parts = append(parts, groups...)
		if len(below) > 0 {
			parts = append(parts, below)
		}
		for _, idx := range parts {
			p.Blocks = append(p.Blocks, layoutGlyphs(gs, idx, pageRTL, &o, sc)...)
		}
	} else {
		p.Blocks = layoutGlyphs(gs, nil, pageRTL, &o, sc)
	}
	return p
}

// rtlShare reports whether at least 85% of the page's letters are right to left.
func rtlShare(gs []Glyph) bool {
	var l, r int
	for i := range gs {
		a, b := countStrong(gs[i].Text)
		l += a
		r += b
	}
	return r > 0 && float64(r) >= 0.85*float64(l+r)
}

// treeGroups groups glyphs by the structure tree's order. It returns nil
// groups and a diagnostic when the tree covers too little of the page.
func treeGroups(gs []Glyph, t *TreeInfo, pageH float64) (groups [][]int, tail [][]int, diag string) {
	if t == nil || len(t.Group) == 0 {
		return nil, nil, "structure tree lists no marked content on this page"
	}
	total, listed := 0, 0
	for i := range gs {
		g := &gs[i]
		if g.Invisible || g.Text == "" || isSpaceText(g.Text) {
			continue
		}
		total++
		if _, ok := t.Group[int(g.MCID)]; ok && g.MCID >= 0 {
			listed++
		}
	}
	if total > 0 && float64(listed) < treeCoverage*float64(total) {
		return nil, nil, "structure tree covers too little of the page's text; reading order from geometry"
	}
	byRank := map[int][]int{}
	var above, below []int
	for i := range gs {
		g := &gs[i]
		if r, ok := t.Group[int(g.MCID)]; ok && g.MCID >= 0 {
			byRank[r] = append(byRank[r], i)
			continue
		}
		b := g.Bounds()
		cy := (b[1] + b[3]) / 2
		if pageH > 0 && cy >= pageH*(1-0.24) {
			above = append(above, i)
		} else {
			below = append(below, i)
		}
	}
	ranks := make([]int, 0, len(byRank))
	for r := range byRank {
		ranks = append(ranks, r)
	}
	sort.Ints(ranks)
	for _, r := range ranks {
		groups = append(groups, byRank[r])
	}
	if groups == nil {
		groups = [][]int{}
	}
	return groups, [][]int{above, below}, ""
}

// layoutGlyphs lays out a subset of the page's glyphs (all of them, or one
// tree group) and returns the blocks in reading order. A nil idx means all of
// them, which needs no copy and no mapping back.
func layoutGlyphs(gs []Glyph, idx []int, pageRTL bool, o *Options, sc *Scratch) []Block {
	sub := gs
	if idx != nil {
		sub = make([]Glyph, len(idx))
		for k, i := range idx {
			sub[k] = gs[i]
		}
	}
	if len(sub) == 0 {
		return nil
	}
	cls := classify(sub)
	stacked := make([]bool, len(sub))
	for i := range sub {
		x, y := glyphDirection(&sub[i])
		if !sub[i].Vertical && cls[i] == 3 && directionClass(x, y) != 3 {
			stacked[i] = true
		}
	}
	byClass := splitByClass(cls, sc)
	order := []int{0, 1, 2, 3}
	sort.SliceStable(order, func(a, b int) bool { return len(byClass[order[a]]) > len(byClass[order[b]]) })
	var vbs []visBlock
	var used [4]*layoutClass
	for _, k := range order {
		ix := byClass[k]
		if len(ix) == 0 {
			continue
		}
		c := &layoutClass{gs: sub, stacked: stacked, sc: sc}
		c.useScratch(k)
		used[k] = c
		c.frame = classFrame(sub, ix, k, sc)
		c.buildItems(ix, stacked)
		c.buildLines()
		c.buildFragments()
		for _, b := range c.xyCut() {
			vbs = append(vbs, c.blockLines(b))
		}
	}
	blocks := finishBlocks(vbs, sub, pageRTL, o, sc)
	for _, c := range used {
		if c != nil {
			c.releaseScratch()
		}
	}
	// Word glyph indices are relative to sub; map them back to the page's list.
	if idx == nil {
		return blocks
	}
	for bi := range blocks {
		for li := range blocks[bi].Lines {
			ws := blocks[bi].Lines[li].Words
			for wi := range ws {
				for k, g := range ws[wi].Glyphs {
					ws[wi].Glyphs[k] = idx[g]
				}
			}
		}
	}
	return blocks
}
