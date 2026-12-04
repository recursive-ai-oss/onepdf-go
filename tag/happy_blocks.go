package tag

import (
	"context"
	"strings"

	"recursiveai.org/go/onepdf"
	"recursiveai.org/go/onepdf/device"
	"recursiveai.org/go/onepdf/text"
)

// block turns one block into elements, by the role the caller gave it.
func (pg *tagPager) block(pt *text.PageText, bi int, tb *BlockInfo, role BlockRole) error {
	blk := tb.Block
	switch role.kind {
	case blockArtifact:
		pg.noteLinksOver(pt, bi, "an artifact")
		return nil
	case blockHeading:
		pg.curList, pg.table = nil, nil
		if role.level < 1 || role.level > 6 {
			return argErr("a heading level is 1 to 6")
		}
		e, err := pg.add(nil, H1+Role(role.level-1), tb)
		if err != nil {
			return err
		}
		return pg.fill(e, pt, bi, tb, pg.lineSegs(blk, 0, len(blk.Lines)))
	case blockParagraph:
		pg.curList, pg.table = nil, nil
		e, err := pg.add(nil, P, tb)
		if err != nil {
			return err
		}
		return pg.fill(e, pt, bi, tb, pg.lineSegs(blk, 0, len(blk.Lines)))
	case blockFigure:
		pg.curList, pg.table = nil, nil
		e, err := pg.add(nil, Figure, tb)
		if err != nil {
			return err
		}
		e.Alt = role.alt
		return pg.fill(e, pt, bi, tb, pg.lineSegs(blk, 0, len(blk.Lines)))
	case blockListItem:
		pg.table = nil
		return pg.listBlock(pt, bi, tb)
	case blockTable, blockTableContinued:
		pg.curList = nil
		return pg.tableBlock(pt, bi, tb, role.kind == blockTableContinued)
	}
	return argErr("an unknown block role")
}

// tagSeg is the words [w0, w1) of one line of the block.
type tagSeg struct{ line, w0, w1 int }

func (pg *tagPager) lineSegs(blk *text.Block, from, to int) []tagSeg {
	var out []tagSeg
	for li := from; li < to; li++ {
		out = append(out, tagSeg{li, 0, len(blk.Lines[li].Words)})
	}
	return out
}

// fill gives e the content of segs, with the links that sit in them as Link elements.
func (pg *tagPager) fill(e *Element, pt *text.PageText, bi int, tb *BlockInfo, segs []tagSeg) error {
	for _, s := range segs {
		if s.w1 <= s.w0 {
			continue
		}
		p := s.w0
		for _, lk := range pg.links[pt.Index] {
			if lk.block != bi {
				continue
			}
			for _, sp := range lk.spans {
				if sp.line != s.line || sp.w1 <= p || sp.w0 >= s.w1 {
					continue
				}
				a := sp.w0
				if a < p {
					a = p
				}
				if a > p {
					if err := e.AddContent(Words(pt, bi, s.line, p, a-p)); err != nil {
						return err
					}
				}
				if !lk.made {
					lk.made = true
					if err := pg.linkElem(e, pt, bi, tb, lk); err != nil {
						return err
					}
				}
				p = sp.w1
				if p > s.w1 {
					p = s.w1
				}
			}
		}
		if p < s.w1 {
			if err := e.AddContent(Words(pt, bi, s.line, p, s.w1-p)); err != nil {
				return err
			}
		}
	}
	return nil
}

func (pg *tagPager) linkElem(parent *Element, pt *text.PageText, bi int, tb *BlockInfo, lk *tagLink) error {
	var content []Content
	for _, sp := range lk.spans {
		content = append(content, Words(pt, bi, sp.line, sp.w0, sp.w1-sp.w0))
	}
	content = append(content, Annotation(lk.annot))
	_, err := pg.add(parent, Link, tb, content...)
	return err
}

// ---- links ---------------------------------------------------------------------------------------

// findLinks lists the link annotations of the page and the words each covers.
func (pg *tagPager) findLinks(pt *text.PageText) {
	if !pg.cfg.links {
		return
	}
	p, err := pg.d.Page(pt.Index)
	if err != nil {
		return
	}
	seen := map[*onepdf.Dict]bool{}
	repeats := 0
	for _, a := range p.Annotations() {
		if a.Subtype != "Link" {
			continue
		}
		if seen[a.Dict] {
			repeats++
			continue
		}
		seen[a.Dict] = true
		r := a.Rect
		counts := map[int]int{}
		type wref struct{ b, l, w int }
		var hits []wref
		for bi := range pt.Blocks {
			for li := range pt.Blocks[bi].Lines {
				for wi, w := range pt.Blocks[bi].Lines[li].Words {
					cx, cy := (w.Bounds.X0+w.Bounds.X1)/2, (w.Bounds.Y0+w.Bounds.Y1)/2
					if cx >= r.X0 && cx <= r.X1 && cy >= r.Y0 && cy <= r.Y1 {
						counts[bi]++
						hits = append(hits, wref{bi, li, wi})
					}
				}
			}
		}
		if len(hits) == 0 {
			pg.plan.Warnings = append(pg.plan.Warnings, "a link on page "+itoa(pt.Index)+" covers no text and is left untagged")
			continue
		}
		best, bn := -1, 0
		for bi := range pt.Blocks {
			if counts[bi] > bn {
				best, bn = bi, counts[bi]
			}
		}
		lk := &tagLink{annot: a, block: best}
		for _, h := range hits {
			if h.b != best {
				continue
			}
			if n := len(lk.spans); n > 0 && lk.spans[n-1].line == h.l && lk.spans[n-1].w1 == h.w {
				lk.spans[n-1].w1++
			} else {
				lk.spans = append(lk.spans, tagLinkSpan{h.l, h.w, h.w + 1})
			}
		}
		pg.links[pt.Index] = append(pg.links[pt.Index], lk)
	}
	if repeats > 0 {
		pg.plan.Warnings = append(pg.plan.Warnings, "page "+itoa(pt.Index)+" lists an annotation "+itoa(repeats)+" more times; it is tagged once")
	}
}

// noteLinksOver warns about the links whose words are in block bi, which no element holds.
func (pg *tagPager) noteLinksOver(pt *text.PageText, bi int, what string) {
	for _, lk := range pg.links[pt.Index] {
		if lk.block == bi && !lk.made {
			lk.made = true
			pg.plan.Warnings = append(pg.plan.Warnings, "a link on page "+itoa(pt.Index)+" is over "+what+" and is left untagged")
		}
	}
}

// ---- lists ---------------------------------------------------------------------------------------

func (pg *tagPager) listBlock(pt *text.PageText, bi int, tb *BlockInfo) error {
	blk := tb.Block
	if pg.curList == nil {
		l, err := pg.add(nil, L, tb)
		if err != nil {
			return err
		}
		pg.curList = l
	}
	// Cut the block into items.
	type item struct{ first, end int }
	var items []item
	labelAt := func(li int) bool {
		ws := blk.Lines[li].Words
		return len(ws) > 0 && pg.cfg.isLabel(ws[0].Text)
	}
	if pg.cfg.splitBlocks {
		start := 0
		for li := range blk.Lines {
			if li > 0 && labelAt(li) {
				items = append(items, item{start, li})
				start = li
			}
		}
		items = append(items, item{start, len(blk.Lines)})
	} else {
		items = []item{{0, len(blk.Lines)}}
	}
	for _, it := range items {
		li, err := pg.add(pg.curList, LI, tb)
		if err != nil {
			return err
		}
		var rest []tagSeg
		first := blk.Lines[it.first]
		if pg.cfg.splitLabels && len(first.Words) > 0 && pg.cfg.isLabel(first.Words[0].Text) {
			lb, err := pg.add(li, Lbl, tb, Words(pt, bi, it.first, 0, 1))
			if err != nil {
				return err
			}
			_ = lb
			rest = append(rest, tagSeg{it.first, 1, len(first.Words)})
			rest = append(rest, pg.lineSegs(blk, it.first+1, it.end)...)
		} else {
			rest = pg.lineSegs(blk, it.first, it.end)
		}
		body, err := pg.add(li, LBody, tb)
		if err != nil {
			return err
		}
		if err := pg.fill(body, pt, bi, tb, rest); err != nil {
			return err
		}
	}
	return nil
}

// ---- tables --------------------------------------------------------------------------------------

func (pg *tagPager) tableBlock(pt *text.PageText, bi int, tb *BlockInfo, continued bool) error {
	blk := tb.Block
	if !continued || pg.table == nil {
		t, err := pg.add(nil, Table, tb)
		if err != nil {
			return err
		}
		pg.table, pg.rows = t, 0
	}
	for li := range blk.Lines {
		tr, err := pg.add(pg.table, TR, tb)
		if err != nil {
			return err
		}
		line := &blk.Lines[li]
		starts := line.CellStarts
		ncell := len(starts)
		if ncell == 0 {
			ncell = 1
		}
		for ci := 0; ci < ncell; ci++ {
			role := TD
			scope := ScopeNone
			switch {
			case pg.rows < pg.cfg.headerRows:
				role, scope = TH, pg.cfg.rowScope
			case ci < pg.cfg.headerCols:
				role, scope = TH, pg.cfg.colScope
			}
			c, err := tr.Add(role)
			if err != nil {
				return err
			}
			c.Scope = scope
			pg.custom(c, tb)
			from, to := 0, len(line.Words)
			if len(starts) > 0 {
				from = starts[ci]
				if ci+1 < len(starts) {
					to = starts[ci+1]
				}
			}
			if err := pg.fill(c, pt, bi, tb, []tagSeg{{li, from, to}}); err != nil {
				return err
			}
		}
		pg.rows++
	}
	return nil
}

// ---- annotations -----------------------------------------------------------------------------------

func (pg *tagPager) annotations(pt *text.PageText) error {
	// Links nobody held (their words were in a list label, say) are noted.
	for _, lk := range pg.links[pt.Index] {
		if !lk.made {
			pg.plan.Warnings = append(pg.plan.Warnings, "a link on page "+itoa(pt.Index)+" is over text no element holds and is left untagged")
		}
	}
	if !pg.cfg.annots {
		return nil
	}
	p, err := pg.d.Page(pt.Index)
	if err != nil {
		return nil
	}
	var texts map[tagAnnotKey]string
	seen := map[*onepdf.Dict]bool{}
	repeats := 0
	for _, a := range p.Annotations() {
		switch a.Subtype {
		case "Link", "Widget", "Popup", "TrapNet", "PrinterMark":
			continue
		}
		if seen[a.Dict] {
			repeats++
			continue
		}
		seen[a.Dict] = true
		e, err := pg.plan.Add(Annot, Annotation(a))
		if err != nil {
			return err
		}
		if a.Contents == "" {
			if texts == nil {
				texts = tagAnnotTexts(pg.d, p)
			}
			e.Alt = texts[tagKeyOf(a.Subtype, a.Rect)]
		}
		pg.custom(e, nil)
	}
	if repeats > 0 {
		pg.plan.Warnings = append(pg.plan.Warnings, "page "+itoa(pt.Index)+" lists an annotation "+itoa(repeats)+" more times; it is tagged once")
	}
	return nil
}

type tagAnnotKey struct {
	sub string
	r   [4]float64
}

func tagKeyOf(sub string, r device.Rect) tagAnnotKey {
	return tagAnnotKey{sub, [4]float64{r.X0, r.Y0, r.X1, r.Y1}}
}

// tagAnnotText collects the text the appearance streams of a page show.
type tagAnnotText struct {
	device.Base
	cur *tagAnnotKey
	out map[tagAnnotKey]string
}

func (t *tagAnnotText) BeginAnnotation(a *device.Annotation) {
	k := tagAnnotKey{a.Subtype, [4]float64{a.Rect.X0, a.Rect.Y0, a.Rect.X1, a.Rect.Y1}}
	t.cur = &k
}

func (t *tagAnnotText) EndAnnotation() { t.cur = nil }

func (t *tagAnnotText) ShowText(run *device.GlyphRun, _ *device.State) {
	if t.cur == nil {
		return
	}
	var sb strings.Builder
	for _, g := range run.Glyphs {
		sb.WriteString(g.Unicode)
	}
	s := strings.TrimSpace(sb.String())
	if s == "" {
		return
	}
	if old := t.out[*t.cur]; old != "" {
		s = old + " " + s
	}
	t.out[*t.cur] = s
}

// tagAnnotTexts reads the text each annotation appearance on the page shows.
func tagAnnotTexts(d *onepdf.Document, p *onepdf.Page) map[tagAnnotKey]string {
	dev := &tagAnnotText{out: map[tagAnnotKey]string{}}
	_ = p.InterpretContext(context.Background(), dev, onepdf.WithBox(device.CropBox), onepdf.WithRotation(false), onepdf.WithUserUnit(false), onepdf.WithScale(1),
		onepdf.WithAnnotations(onepdf.AnnotationsView), onepdf.WithGlyphOutlines(false))
	return dev.out
}
