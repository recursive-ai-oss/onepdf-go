package textlayout

import (
	"math"
	"sort"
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
	return [4]float64{math.Min(a[0], b[0]), math.Min(a[1], b[1]), math.Max(a[2], b[2]), math.Max(a[3], b[3])}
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
	var words []visWord
	cur := visWord{bounds: emptyRect}
	var sb strings.Builder
	var prev *item
	flush := func() {
		if len(cur.gl) == 0 {
			cur = visWord{bounds: emptyRect}
			sb.Reset()
			return
		}
		cur.text = sb.String()
		cur.ltr, cur.rtl = countStrong(cur.text)
		words = append(words, cur)
		cur = visWord{bounds: emptyRect}
		sb.Reset()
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
		if prev != nil && len(cur.gl) > 0 {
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
		if len(cur.gl) == 0 {
			cur.x0 = it.x0
		}
		cur.gl = append(cur.gl, it.g)
		cur.bounds = unionRect(cur.bounds, g.Bounds())
		if !g.Invisible {
			cur.visible = true
		}
		sb.WriteString(g.Text)
		prev = it
	}
	flush()
	return words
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
	byLine := map[int][]int{}
	var lineIDs []int
	for _, f := range b.frags {
		l := c.frags[f].line
		if _, ok := byLine[l]; !ok {
			lineIDs = append(lineIDs, l)
		}
		byLine[l] = append(byLine[l], f)
	}
	sort.Ints(lineIDs)
	vb := visBlock{table: b.table}
	for _, l := range lineIDs {
		fs := byLine[l]
		sortFragsByX(c, fs)
		var vl visLine
		spaced := false
		for _, f := range fs {
			if c.lineArabicSpaced(&c.frags[f]) {
				spaced = true
				break
			}
		}
		for i, f := range fs {
			ws := c.fragWords(&c.frags[f], spaced)
			if len(ws) == 0 {
				continue
			}
			if i > 0 || len(vl.words) > 0 {
				ws[0].newCell = true
			}
			vl.words = append(vl.words, ws...)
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

func sortFragsByX(c *layoutClass, fs []int) {
	sort.Slice(fs, func(i, j int) bool {
		fa, fb := &c.frags[fs[i]], &c.frags[fs[j]]
		if fa.x0 != fb.x0 {
			return fa.x0 < fb.x0
		}
		return fs[i] < fs[j]
	})
}
