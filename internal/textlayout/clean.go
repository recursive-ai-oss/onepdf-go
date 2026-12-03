package textlayout

import (
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"
)

type foldEntry struct {
	cp         uint32
	start, end int
}

// foldRune returns the text a presentation or compatibility form stands for.
func foldRune(r rune) (string, bool) {
	c := uint32(r)
	// Only the listed blocks fold; the quick range test keeps the common case cheap.
	if c < 0x2E80 {
		return "", false
	}
	i := sort.Search(len(foldTable), func(i int) bool { return foldTable[i].cp >= c })
	if i < len(foldTable) && foldTable[i].cp == c {
		return foldText[foldTable[i].start:foldTable[i].end], true
	}
	return "", false
}

var ligatures = [...]string{"ff", "fi", "fl", "ffi", "ffl", "\u017Ft", "st"} // U+FB00 to U+FB06

// cleanText applies ligature decomposition and compatibility folding, and
// makes the text valid UTF-8 (an unpaired surrogate becomes U+FFFD).
func cleanText(s string, ligs, fold bool) string {
	if s == "" {
		return s
	}
	plain := true
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			plain = false
			break
		}
	}
	if plain {
		return s
	}
	if !utf8.ValidString(s) {
		s = strings.ToValidUTF8(s, "\uFFFD")
	}
	var b strings.Builder
	changed := false
	for i, r := range s {
		switch {
		case ligs && r >= 0xFB00 && r <= 0xFB06:
			if !changed {
				b.WriteString(s[:i])
				changed = true
			}
			b.WriteString(ligatures[r-0xFB00])
		case fold:
			if f, ok := foldRune(r); ok {
				if !changed {
					b.WriteString(s[:i])
					changed = true
				}
				b.WriteString(f)
				continue
			}
			if changed {
				b.WriteRune(r)
			}
		default:
			if changed {
				b.WriteRune(r)
			}
		}
	}
	if !changed {
		return s
	}
	return b.String()
}

// directionClass snaps a direction vector to the nearest axis:
// 0 right, 1 up, 2 left, 3 down.
func directionClass(x, y float64) int {
	ax, ay := x, y
	if ax < 0 {
		ax = -ax
	}
	if ay < 0 {
		ay = -ay
	}
	if ax >= ay {
		if x >= 0 {
			return 0
		}
		return 2
	}
	if y >= 0 {
		return 1
	}
	return 3
}

// glyphDirection is the reading direction of g in page space: the baseline
// direction, or the downward glyph axis in vertical writing.
func glyphDirection(g *Glyph) (x, y float64) {
	if g.Vertical {
		return -g.M[2], -g.M[3]
	}
	return g.M[0], g.M[1]
}

// clean drops and rewrites glyphs before layout (clean-up steps 1 to 6).
// The returned glyphs are copies; stream order is kept.
func clean(in []Glyph, w, h float64, o *Options) []Glyph {
	out := make([]Glyph, 0, len(in))
	for i := range in {
		g := in[i]
		if !finite(g.Advance) || !finite(g.Ascent) || !finite(g.Descent) {
			continue
		}
		bad := false
		for _, v := range g.M {
			if !finite(v) {
				bad = true
				break
			}
		}
		if bad {
			continue
		}
		if !o.IncludeClippedAndOffPage {
			if g.Clipped {
				continue
			}
			// A glyph whose centre lies more than a point outside the page is not on it.
			x0, x1, y0, y1 := g.boxEm()
			cx, cy := (x0+x1)/2, (y0+y1)/2
			px := float64(g.M[0]*cx) + float64(g.M[2]*cy) + g.M[4]
			py := float64(g.M[1]*cx) + float64(g.M[3]*cy) + g.M[5]
			if w > 0 && h > 0 && (px < -1 || py < -1 || px > w+1 || py > h+1) {
				continue
			}
		}
		out = append(out, g)
	}
	// /ActualText: the first glyph of a span carries the string, the rest
	// keep their geometry and lose their text.
	carrier := map[int]bool{}
	for i := range out {
		if out[i].Span > 0 && out[i].HasActualText {
			carrier[out[i].Span] = true
		}
	}
	if len(carrier) > 0 {
		for i := range out {
			g := &out[i]
			if g.Span > 0 && carrier[g.Span] {
				if g.HasActualText {
					g.Text = g.ActualText
				} else {
					g.Text = ""
				}
			}
		}
	}
	for i := range out {
		out[i].Text = cleanText(out[i].Text, o.DecomposeLigatures, o.FoldCompatibilityForms)
	}
	if o.CollapseDuplicates {
		out = collapseDuplicates(out)
	}
	return out
}

// collapseDuplicates drops a glyph that repeats an earlier one: same text,
// direction and size (within 5%) with its origin within 0.1 em on both axes
// (fake bold, drop shadows). Neighbours are found by x and at most 32 are
// compared, so the cost is bounded.
func collapseDuplicates(gs []Glyph) []Glyph {
	n := len(gs)
	if n < 2 {
		return gs
	}
	order := make([]int, n)
	for i := range order {
		order[i] = i
	}
	sort.Slice(order, func(a, b int) bool {
		xa, xb := gs[order[a]].M[4], gs[order[b]].M[4]
		if xa != xb {
			return xa < xb
		}
		return order[a] < order[b]
	})
	pos := make([]int, n)
	for p, i := range order {
		pos[i] = p
	}
	dropped := make([]bool, n)
	dir := make([]int8, n)
	for i := range gs {
		x, y := glyphDirection(&gs[i])
		dir[i] = int8(directionClass(x, y))
	}
	any := false
	for i := 0; i < n; i++ {
		gi := &gs[i]
		si := gi.Size()
		tol := 0.1 * si
		cmp := 0
		dup := false
		for _, step := range [2]int{-1, 1} {
			for p := pos[i] + step; p >= 0 && p < n && cmp < 32; p += step {
				j := order[p]
				gj := &gs[j]
				if gj.M[4]-gi.M[4] > tol || gi.M[4]-gj.M[4] > tol {
					break
				}
				cmp++
				if j > i || dropped[j] {
					continue
				}
				if dir[j] != dir[i] || gj.Text != gi.Text {
					continue
				}
				sj := gj.Size()
				if si > sj*1.05 || sj > si*1.05 {
					continue
				}
				if abs(gj.M[5]-gi.M[5]) <= tol && abs(gj.M[4]-gi.M[4]) <= tol {
					dup = true
					break
				}
			}
			if dup {
				break
			}
		}
		if dup {
			dropped[i] = true
			any = true
		}
	}
	if !any {
		return gs
	}
	out := gs[:0:0]
	for i := range gs {
		if !dropped[i] {
			out = append(out, gs[i])
		}
	}
	return out
}

func abs(v float64) float64 {
	if v < 0 {
		return -v
	}
	return v
}

// isSpaceText reports whether s is non-empty and only white space.
func isSpaceText(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if !unicode.IsSpace(r) {
			return false
		}
	}
	return true
}
