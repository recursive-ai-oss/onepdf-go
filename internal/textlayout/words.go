package textlayout

import (
	"math"
	"slices"
	"strings"
	"unicode"
)

// visWord is a word in visual order, before the bidi step.
type visWord struct {
	gl       []int
	text     string
	bounds   [4]float64
	x0       float64 // start along the line, in the reading frame
	visible  bool
	newCell  bool
	ltr, rtl int
}

type visLine struct {
	words    []visWord
	vertical bool
}

type visBlock struct {
	lines []visLine
	table bool
}

func unionRect(a, b [4]float64) [4]float64 {
	return [4]float64{min(a[0], b[0]), min(a[1], b[1]), max(a[2], b[2]), max(a[3], b[3])}
}

var emptyRect = [4]float64{math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)}

func countStrong(s string) (ltr, rtl int) {
	for _, r := range s {
		switch bidiClassOf(r) {
		case bcL:
			ltr++
		case bcR, bcAL:
			rtl++
		}
	}
	return
}

// fragWords cuts one fragment into words: at a white-space glyph, or where the
// gap to the previous glyph exceeds wordGap em (wordGapCJK beside ideographs,
// kana and hangul, which are written without spaces).
func (c *layoutClass) fragWords(f *frag, arabicSpaced bool) []visWord {
	if c.glArena == nil {
		c.glArena = make([]int, 0, len(c.items))
		if cap(c.wordArena) == 0 {
			c.wordArena = make([]visWord, 0, len(c.items)/4+16)
		}
	}
	wordsFrom := len(c.wordArena)
	cur := visWord{bounds: emptyRect}
	// One builder holds the whole fragment's text: a word's text is a piece
	// of it, and earlier pieces stay valid when the builder grows.
	var sb strings.Builder
	start := 0
	glFrom := len(c.glArena) // the current word's glyphs are c.glArena[glFrom:]
	var prev *item
	flush := func() {
		if len(c.glArena) == glFrom {
			cur = visWord{bounds: emptyRect}
			start = sb.Len()
			return
		}
		cur.gl = c.glArena[glFrom:len(c.glArena):len(c.glArena)]
		cur.text = sb.String()[start:]
		cur.ltr, cur.rtl = countStrong(cur.text)
		c.wordArena = append(c.wordArena, cur)
		cur = visWord{bounds: emptyRect}
		start = sb.Len()
		glFrom = len(c.glArena)
	}
	for _, ix := range f.items {
		it := &c.items[ix]
		g := &c.gs[it.g]
		if it.space {
			// A space drawn over the glyph before it (some producers park the
			// trailing space of a line at its start) neither ends the word nor adds text.
			if prev != nil && prev.x1-it.x0 > 0.5*(it.x1-it.x0) {
				continue
			}
			flush()
			prev = nil
			continue
		}
		// A later glyph of an /ActualText span has no extent: it joins the word
		// without moving the end the next gap is measured from.
		if isSpanFollower(g) {
			c.glArena = append(c.glArena, it.g)
			cur.bounds = unionRect(cur.bounds, it.bounds)
			continue
		}
		if prev != nil && len(c.glArena) > glFrom {
			pg := &c.gs[prev.g]
			gap := it.x0 - prev.x1
			em := (prev.size + it.size) / 2
			lim := wordGap
			if isCJKRune(lastRune(pg.Text)) || isCJKRune(firstRune(g.Text)) {
				lim = wordGapCJK
			}
			if gap > lim*em && !c.bridgesWord(pg, g, gap, em, arabicSpaced) {
				flush()
			}
		}
		if len(c.glArena) == glFrom {
			cur.x0 = it.x0
		}
		c.glArena = append(c.glArena, it.g)
		cur.bounds = unionRect(cur.bounds, it.bounds)
		if !g.Invisible {
			cur.visible = true
		}
		sb.WriteString(g.Text)
		prev = it
	}
	flush()
	end := len(c.wordArena)
	return c.wordArena[wordsFrom:end:end]
}

// bridgesWord reports whether a gap too wide for one word still does not end
// it: a joiner or tatweel on either side, or a connecting-letter kashida on a
// line that writes every word space as a glyph.
func (c *layoutClass) bridgesWord(a, b *Glyph, gap, em float64, arabicSpaced bool) bool {
	if hasRune(a.Text, 0x200C, 0x200D, 0x0640) || hasRune(b.Text, 0x200C, 0x200D, 0x0640) {
		return true
	}
	if arabicSpaced && gap <= em && arabicJoinsForward(lastRune(a.Text)) && arabicJoinsBack(firstRune(b.Text)) {
		return true
	}
	return false
}

// arabicDualJoining marks letters that connect on both sides; the others in
// the Arabic block connect to the previous letter only. A simple range test:
// ISO-independent shaping data is not needed for the kashida rule.
func arabicJoinsForward(r rune) bool {
	if r < 0x0620 || r > 0x06D3 {
		return false
	}
	switch r {
	case 0x0621, 0x0622, 0x0623, 0x0624, 0x0625, 0x0627, 0x0629, 0x062F, 0x0630, 0x0631, 0x0632, 0x0648,
		0x0671, 0x0672, 0x0673, 0x0675, 0x0676, 0x0677, 0x0688, 0x0689, 0x068A, 0x068B, 0x068C, 0x068D, 0x068E,
		0x068F, 0x0690, 0x0691, 0x0692, 0x0693, 0x0694, 0x0695, 0x0696, 0x0697, 0x0698, 0x0699, 0x06C0, 0x06C3,
		0x06D2, 0x06D3:
		return false
	}
	return unicode.Is(unicode.Arabic, r) && unicode.IsLetter(r)
}

func arabicJoinsBack(r rune) bool {
	if r < 0x0620 || r > 0x06D3 || !unicode.IsLetter(r) {
		return false
	}
	// A hamza on its own does not connect.
	return r != 0x0621
}

// lineArabicSpaced reports whether the line writes every word-sized gap as a
// space glyph: at least one word-sized gap holds one and none is bare unless
// it could itself be a kashida or joiner gap.
func (c *layoutClass) lineArabicSpaced(f *frag) bool {
	holds, bare := false, false
	var prev *item
	spaceSeen := false
	for _, ix := range f.items {
		it := &c.items[ix]
		if it.space {
			spaceSeen = true
			continue
		}
		if isSpanFollower(&c.gs[it.g]) {
			continue
		}
		if prev != nil {
			gap := it.x0 - prev.x1
			em := (prev.size + it.size) / 2
			if gap > wordGap*em {
				pg, g := &c.gs[prev.g], &c.gs[it.g]
				if spaceSeen {
					holds = true
				} else if !(hasRune(pg.Text, 0x200C, 0x200D, 0x0640) || hasRune(g.Text, 0x200C, 0x200D, 0x0640) ||
					(arabicJoinsForward(lastRune(pg.Text)) && arabicJoinsBack(firstRune(g.Text)))) {
					bare = true
				}
			}
		}
		spaceSeen = false
		prev = it
	}
	return holds && !bare
}

// blockLines turns a block's fragments into visual lines.
func (c *layoutClass) blockLines(b outBlock) visBlock {
	// Fragments by line, and by position along it within a line; the order is
	// total, so how the fragments came is of no matter.
	fs := slices.Clone(b.frags)
	slices.SortFunc(fs, func(i, j int) int {
		fa, fb := &c.frags[i], &c.frags[j]
		switch {
		case fa.line < fb.line:
			return -1
		case fa.line > fb.line:
			return 1
		case fa.x0 < fb.x0:
			return -1
		case fa.x0 > fb.x0:
			return 1
		}
		return i - j
	})
	vb := visBlock{table: b.table}
	for from := 0; from < len(fs); {
		to := from + 1
		for to < len(fs) && c.frags[fs[to]].line == c.frags[fs[from]].line {
			to++
		}
		group := fs[from:to]
		from = to
		var vl visLine
		spaced := false
		for _, f := range group {
			if c.lineArabicSpaced(&c.frags[f]) {
				spaced = true
				break
			}
		}
		for i, f := range group {
			ws := c.fragWords(&c.frags[f], spaced)
			if len(ws) == 0 {
				continue
			}
			if i > 0 || len(vl.words) > 0 {
				ws[0].newCell = true
			}
			if len(vl.words) == 0 {
				vl.words = ws // capacity is capped, so a later append copies
			} else {
				vl.words = append(vl.words, ws...)
			}
		}
		if len(vl.words) == 0 {
			continue
		}
		for _, w := range vl.words {
			for _, g := range w.gl {
				if c.gs[g].Vertical || c.stacked[g] {
					vl.vertical = true
				}
			}
		}
		vb.lines = append(vb.lines, vl)
	}
	return vb
}

// isSpanFollower reports whether g is a glyph of a replaced /ActualText span
// after the first: it has no text and no advance, so it takes no room.
func isSpanFollower(g *Glyph) bool {
	return g.Span != 0 && g.Actual == 0 && g.Text == "" && g.Advance == 0
}
