package textlayout

import (
	"math"
	"math/bits"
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
func clean(in []Glyph, w, h float64, o *Options, consume bool, sc *Scratch) []Glyph {
	var out []Glyph
	if consume {
		out = in[:0] // the write position never passes the read position
	} else {
		out = make([]Glyph, 0, len(in))
	}
	for i := range in {
		g := &in[i]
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
		if consume && len(out) == i {
			out = out[:i+1] // nothing before it was dropped: the glyph is already in place
		} else {
			out = append(out, *g)
		}
	}
	// /ActualText: the first glyph of a span carries the string, the rest
	// keep their geometry and lose their text.
	var carrier map[int]bool
	for i := range out {
		if out[i].Span > 0 && out[i].HasActualText {
			if carrier == nil {
				carrier = map[int]bool{}
			}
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
		out = collapseDuplicates(out, sc)
	}
	return out
}

// dupEntry is what the duplicate search needs of a glyph, kept apart from the
// glyph so that the neighbours it compares sit next to each other in memory.
type dupEntry struct {
	x, y, size float64
	text       string
	idx        int32
	dir        int8
}

// duplicatePossible reports whether two glyphs of gs could be duplicates of each
// other: the same text with origins within a tenth of the larger size on both
// axes. It looks them up in a grid of cells that wide, in time linear in the
// glyphs, so the page without such a pair, which is nearly every page, skips
// the neighbour search. When the glyphs cannot be gridded it says yes.
func duplicatePossible(gs []Glyph, sc *Scratch) bool {
	n := len(gs)
	var extent float64
	for i := range gs {
		m := &gs[i].M
		// |M2|+|M3| is at least the size, so cells of a tenth of it are wide enough.
		if e := abs(m[2]) + abs(m[3]); e > extent {
			extent = e
		}
	}
	cell := 0.1 * extent
	if !(cell > 0) || math.IsInf(cell, 0) {
		return true
	}
	cx, cy, next := grow(&sc.cellX, n), grow(&sc.cellY, n), grow(&sc.cellNext, n)
	size := 2
	for size < 2*n {
		size <<= 1
	}
	head := grow(&sc.cellHead, size)
	for i := range head {
		head[i] = -1
	}
	shift := uint(64 - bits.TrailingZeros(uint(size)))
	slot := func(x, y int32) uint64 {
		h := uint64(uint32(x))*0x9E3779B185EBCA87 + uint64(uint32(y))*0xC2B2AE3D27D4EB4F
		h ^= h >> 32
		return (h * 0x9E3779B97F4A7C15) >> shift
	}
	const lim = 1 << 30
	for i := range gs {
		fx, fy := math.Floor(gs[i].M[4]/cell), math.Floor(gs[i].M[5]/cell)
		if !(abs(fx) < lim && abs(fy) < lim) {
			return true
		}
		cx[i], cy[i] = int32(fx), int32(fy)
	}
	// The table is chained by cell: head holds the newest glyph of a slot, and
	// glyphs sharing a slot (a cell or a collision) are linked through next.
	for i := 0; i < n; i++ {
		s := slot(cx[i], cy[i])
		next[i] = head[s]
		head[s] = int32(i)
	}
	// Compare each glyph with the glyphs of its own and the next cells in a
	// half-plane, so that every pair of neighbouring cells is looked at once.
	probe := [5][2]int32{{0, 0}, {1, -1}, {1, 0}, {1, 1}, {0, 1}}
	for i := 0; i < n; i++ {
		for k, d := range probe {
			x, y := cx[i]+d[0], cy[i]+d[1]
			for j := head[slot(x, y)]; j >= 0; j = next[j] {
				if k == 0 && int(j) <= i {
					continue // the same cell: each pair once
				}
				if cx[j] != x || cy[j] != y || gs[j].Text != gs[i].Text {
					continue
				}
				if k == 0 || abs(gs[j].M[4]-gs[i].M[4]) <= cell && abs(gs[j].M[5]-gs[i].M[5]) <= cell {
					return true
				}
			}
		}
	}
	return false
}

// collapseDuplicates drops a glyph that repeats an earlier one: same text,
// direction and size (within 5%) with its origin within 0.1 em on both axes
// (fake bold, drop shadows). Neighbours are found by x and at most 32 are
// compared, so the cost is bounded. It compacts gs in place.
func collapseDuplicates(gs []Glyph, sc *Scratch) []Glyph {
	if len(gs) < 2 || !duplicatePossible(gs, sc) {
		return gs
	}
	return collapseDuplicatesExact(gs, sc)
}

// collapseDuplicatesExact is collapseDuplicates without the quick test for a
// page that has no duplicates.
func collapseDuplicatesExact(gs []Glyph, sc *Scratch) []Glyph {
	n := len(gs)
	ents := grow(&sc.dup, n)
	tmp := grow(&sc.dupTmp, n)
	for i := range gs {
		g := &gs[i]
		x, y := glyphDirection(g)
		ents[i] = dupEntry{x: g.M[4], y: g.M[5], size: g.Size(), text: g.Text, idx: int32(i), dir: int8(directionClass(x, y))}
	}
	bucketSort(sc, ents, tmp, func(e *dupEntry) float64 { return e.x }, func(a, b dupEntry) int {
		switch {
		case a.x < b.x:
			return -1
		case a.x > b.x:
			return 1
		}
		return int(a.idx) - int(b.idx)
	})
	pos := make([]int32, n)
	// The scan below reads x and y of many neighbours and the rest of a few,
	// so those two sit in arrays of their own.
	xy := grow(&sc.xy, 2*n)
	xs, ys := xy[:n], xy[n:]
	for p := range ents {
		pos[ents[p].idx] = int32(p)
		xs[p], ys[p] = ents[p].x, ents[p].y
	}
	dropped := make([]bool, n) // by sorted position
	any := false
	for i := 0; i < n; i++ {
		p0 := int(pos[i])
		ei := &ents[p0]
		si := ei.size
		tol := 0.1 * si
		x0, y0 := xs[p0], ys[p0]
		cmp := 0
		dup := false
		for _, step := range [2]int{-1, 1} {
			for p := p0 + step; p >= 0 && p < n && cmp < 32; p += step {
				if xs[p]-x0 > tol || x0-xs[p] > tol {
					break
				}
				cmp++
				// The neighbours on other lines fail the vertical test; it is
				// the cheapest, so it goes first (the tests are all required).
				if abs(ys[p]-y0) > tol || abs(xs[p]-x0) > tol {
					continue
				}
				ej := &ents[p]
				if int(ej.idx) > i || dropped[p] {
					continue
				}
				if ej.dir != ei.dir || ej.text != ei.text {
					continue
				}
				sj := ej.size
				if si > sj*1.05 || sj > si*1.05 {
					continue
				}
				dup = true
				break
			}
			if dup {
				break
			}
		}
		if dup {
			dropped[p0] = true
			any = true
		}
	}
	if !any {
		return gs
	}
	out := gs[:0]
	for i := range gs {
		if !dropped[pos[i]] {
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
