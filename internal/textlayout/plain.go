package textlayout

import (
	"math"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"
)

// ReadingText is the reading-order plain text of blocks: blocks separated by
// a blank line, lines by a line feed, cells by a tab. With JoinHyphenatedWords
// a line that ends in a hyphen after a letter and is followed by a line that
// starts with a lower-case letter is joined to it without the hyphen. With
// ExcludeHeadersAndFooters flagged blocks are left out.
func ReadingText(blocks []Block, o *Options) string {
	return ReadingTextOf(len(blocks),
		func(b int) Role { return blocks[b].Role },
		func(b int) int { return len(blocks[b].Lines) },
		func(b, l int) string { return blocks[b].Lines[l].Text() }, o)
}

// ReadingTextOf is [ReadingText] over blocks the caller holds in another form:
// n blocks, each with a role, a line count and the text of each line.
func ReadingTextOf(n int, role func(b int) Role, lines func(b int) int, line func(b, l int) string, o *Options) string {
	var sb strings.Builder
	first := true
	for bi := 0; bi < n; bi++ {
		if o.ExcludeHeadersAndFooters && role(bi) != Body {
			continue
		}
		if !first {
			sb.WriteString("\n\n")
		}
		first = false
		nl := lines(bi)
		for li := 0; li < nl; li++ {
			t := line(bi, li)
			if o.JoinHyphenatedWords && li+1 < nl {
				if cut, ok := hyphenCut(t, line(bi, li+1)); ok {
					sb.WriteString(t[:cut])
					continue
				}
			}
			sb.WriteString(t)
			if li+1 < nl {
				sb.WriteByte('\n')
			}
		}
	}
	return sb.String()
}

// hyphenCut reports where to cut line to drop its closing hyphen when next
// continues the word.
func hyphenCut(line, next string) (int, bool) {
	r, sz := utf8.DecodeLastRuneInString(line)
	if r != '-' && r != 0x00AD && r != 0x2010 {
		return 0, false
	}
	rest := line[:len(line)-sz]
	pr, _ := utf8.DecodeLastRuneInString(rest)
	if !unicode.IsLetter(pr) {
		return 0, false
	}
	nr, _ := utf8.DecodeRuneInString(next)
	if !unicode.IsLower(nr) {
		return 0, false
	}
	return len(rest), true
}

// contentText is the text in the order the producer drew it. A new line
// starts when the direction or baseline changes by more than half an em or
// the position jumps back by more than three; a space is inserted for a gap
// over the word-gap threshold.
func contentText(gs []Glyph, o *Options) string {
	var sb strings.Builder
	var prev *Glyph
	var pux, puy, pend float64
	lineStart := true
	trim := func() {
		s := sb.String()
		t := strings.TrimRight(s, " \t")
		if len(t) != len(s) {
			sb.Reset()
			sb.WriteString(t)
		}
	}
	for i := range gs {
		g := &gs[i]
		if g.Text == "" {
			continue
		}
		ux, uy := glyphDirection(g)
		l := math.Hypot(ux, uy)
		if l == 0 {
			continue
		}
		ux, uy = ux/l, uy/l
		size := g.Size()
		sc := math.Hypot(g.M[0], g.M[1])
		if g.Vertical {
			sc = size
		}
		ox, oy := g.M[4], g.M[5]
		if prev != nil {
			sameDir := directionClass(ux, uy) == directionClass(pux, puy)
			// Offsets of this origin from the previous glyph's end, along and across.
			ex := ox - (prev.M[4] + float64(endAlong(prev)*pux))
			ey := oy - (prev.M[5] + float64(endAlong(prev)*puy))
			along := float64(ex*pux) + float64(ey*puy)
			across := float64(ex*puy) - float64(ey*pux)
			_ = pend
			em := math.Max(size, prev.Size())
			switch {
			case !sameDir || abs(across) > 0.5*em || along < -3*em:
				trim()
				sb.WriteByte('\n')
				lineStart = true
			default:
				lim := wordGap
				if isCJKRune(lastRune(prev.Text)) || isCJKRune(firstRune(g.Text)) {
					lim = wordGapCJK
				}
				if along > lim*em && !isSpaceText(g.Text) && !isSpaceText(prev.Text) {
					sb.WriteByte(' ')
				}
			}
		}
		_ = lineStart
		lineStart = false
		sb.WriteString(g.Text)
		prev = g
		pux, puy = ux, uy
		_ = sc
	}
	trim()
	return sb.String()
}

// endAlong is the distance from a glyph's origin to its end along its
// direction, in points.
func endAlong(g *Glyph) float64 {
	if g.Vertical {
		return g.Advance * g.Size()
	}
	return g.Advance * math.Hypot(g.M[0], g.M[1])
}

// layoutText is the monospace spatial form: lines formed over the whole page
// by baseline, words on a grid whose cell is half the median glyph size, a
// gap between baselines over 1.6 line pitches adding up to three blank lines.
func layoutText(gs []Glyph, o *Options, sc *Scratch) string {
	if len(gs) == 0 {
		return ""
	}
	cls := classify(gs)
	stacked := make([]bool, len(gs))
	var byClass [4][]int
	for i, k := range cls {
		byClass[k] = append(byClass[k], i)
	}
	order := []int{0, 1, 2, 3}
	sort.SliceStable(order, func(a, b int) bool { return len(byClass[order[a]]) > len(byClass[order[b]]) })
	var parts []string
	for _, k := range order {
		ix := byClass[k]
		if len(ix) == 0 {
			continue
		}
		c := &layoutClass{gs: gs, stacked: stacked, sc: sc}
		c.frame = classFrame(gs, ix, k, sc)
		c.buildItems(ix, stacked)
		c.buildLines()
		if s := c.gridText(o); s != "" {
			parts = append(parts, s)
		}
	}
	return strings.Join(parts, "\n\n")
}

const maxGridColumns = 400

func (c *layoutClass) gridText(o *Options) string {
	type row struct {
		base  float64
		words []visWord
		x0s   []float64
	}
	var rows []row
	var sizes []float64
	left := math.Inf(1)
	for li := range c.lines {
		ln := &c.lines[li]
		fr := frag{items: ln.items}
		// Words of the whole line, with their start along the line.
		ws := c.fragWords(&fr, false)
		if len(ws) == 0 {
			continue
		}
		r := row{base: ln.base, words: ws}
		for _, w := range ws {
			r.x0s = append(r.x0s, w.x0)
			if w.x0 < left {
				left = w.x0
			}
		}
		rows = append(rows, r)
	}
	for i := range c.items {
		if !c.items[i].space {
			sizes = append(sizes, c.items[i].size)
		}
	}
	if len(rows) == 0 {
		return ""
	}
	cell := 0.5 * median(sizes)
	if cell <= 0 {
		cell = 1
	}
	var gaps []float64
	for i := 1; i < len(rows); i++ {
		gaps = append(gaps, rows[i].base-rows[i-1].base)
	}
	pitch := median(gaps)
	var sb strings.Builder
	for i, r := range rows {
		if i > 0 {
			sb.WriteByte('\n')
			gap := r.base - rows[i-1].base
			if pitch > 0 && gap > 1.6*pitch {
				blanks := int(math.Round(gap/pitch)) - 1
				if blanks > 3 {
					blanks = 3
				}
				for b := 0; b < blanks; b++ {
					sb.WriteByte('\n')
				}
			}
		}
		cursor := 0
		for wi, w := range r.words {
			col := int(math.Round((r.x0s[wi] - left) / cell))
			if col > maxGridColumns {
				col = maxGridColumns
			}
			if wi > 0 && col < cursor+1 {
				col = cursor + 1
			}
			for cursor < col {
				sb.WriteByte(' ')
				cursor++
			}
			sb.WriteString(w.text)
			cursor += utf8.RuneCountInString(w.text)
		}
	}
	return sb.String()
}

// headerBand and footerBand are the shares of the page height, at its top and
// bottom, in which a block may be a running header or footer.
const bandShare = 0.12

func normaliseKey(s string) string {
	var sb strings.Builder
	space := false
	for _, r := range s {
		switch {
		case unicode.IsSpace(r):
			space = true
			continue
		case unicode.IsDigit(r):
			r = '#'
		default:
			r = unicode.ToLower(r)
		}
		if space && sb.Len() > 0 {
			sb.WriteByte(' ')
		}
		space = false
		sb.WriteRune(r)
	}
	return sb.String()
}

// FlagHeadersAndFooters marks a block as header (or footer) when it lies
// entirely in the top (bottom) 12% of its page and the same text (digits
// replaced by #, lower-cased, white space collapsed) appears in that band on
// at least half of the pages and at least two. Flagged blocks keep their place
// in the reading order.
func FlagHeadersAndFooters(pages []*Page) {
	fp := make([]FlagPage, len(pages))
	for i, p := range pages {
		p := p
		fp[i] = FlagPage{
			Height: p.Height, N: len(p.Blocks),
			Bounds: func(b int) [4]float64 { return p.Blocks[b].Bounds },
			Text: func(b int) string {
				bl := &p.Blocks[b]
				parts := make([]string, len(bl.Lines))
				for i := range bl.Lines {
					parts[i] = bl.Lines[i].Text()
				}
				return strings.Join(parts, " ")
			},
			Set: func(b int, r Role) { p.Blocks[b].Role = r },
		}
	}
	FlagPages(fp)
}

// FlagPage describes the blocks of one page to [FlagPages]: how many there
// are, the bounds of block b, its lines' text joined by a space, and a way to
// set its role.
type FlagPage struct {
	Height float64
	N      int
	Bounds func(b int) [4]float64
	Text   func(b int) string
	Set    func(b int, r Role)
}

// FlagPages is [FlagHeadersAndFooters] over blocks the caller holds in another
// form. Only blocks in the top or bottom band are read for their text.
func FlagPages(pages []FlagPage) {
	n := len(pages)
	if n < 2 {
		return
	}
	headers := map[string]int{}
	footers := map[string]int{}
	band := func(p *FlagPage, bb [4]float64) Role {
		if p.Height <= 0 {
			return Body
		}
		if bb[1] >= p.Height*(1-bandShare) {
			return Header
		}
		if bb[3] <= p.Height*bandShare {
			return Footer
		}
		return Body
	}
	for pi := range pages {
		p := &pages[pi]
		var seenH, seenF map[string]bool
		for i := 0; i < p.N; i++ {
			r := band(p, p.Bounds(i))
			if r == Body {
				continue
			}
			k := normaliseKey(p.Text(i))
			if k == "" {
				continue
			}
			switch r {
			case Header:
				if seenH == nil {
					seenH = map[string]bool{}
				}
				if !seenH[k] {
					seenH[k] = true
					headers[k]++
				}
			case Footer:
				if seenF == nil {
					seenF = map[string]bool{}
				}
				if !seenF[k] {
					seenF[k] = true
					footers[k]++
				}
			}
		}
	}
	ok := func(c int) bool { return c >= 2 && 2*c >= n }
	for pi := range pages {
		p := &pages[pi]
		for i := 0; i < p.N; i++ {
			switch band(p, p.Bounds(i)) {
			case Header:
				if ok(headers[normaliseKey(p.Text(i))]) {
					p.Set(i, Header)
				}
			case Footer:
				if ok(footers[normaliseKey(p.Text(i))]) {
					p.Set(i, Footer)
				}
			}
		}
	}
}
