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
func clean(in []Glyph, side *Side, w, h float64, o *Options, consume bool, sc *Scratch) []Glyph {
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
	// /ActualText: the first glyph of a span carries the string and the
	// span's box, the rest lose their text and their advance.
	var carrier map[int32]bool
	for i := range out {
		if out[i].Span > 0 && out[i].Actual != 0 {
			if carrier == nil {
				carrier = map[int32]bool{}
			}
			carrier[out[i].Span] = true
		}
	}
	if len(carrier) > 0 {
		// The span's first glyph in stream order carries the string and the span's box.
		first := make(map[int32]int, len(carrier))
		for i := range out {
			if s := out[i].Span; s > 0 && carrier[s] {
				if _, ok := first[s]; !ok {
					first[s] = i
				}
			}
		}
		spanGeometry(out, first)
		for i := range out {
			g := &out[i]
			if g.Span > 0 && carrier[g.Span] {
				if a, ok := side.ActualText(g); ok {
					g.Text = a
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
	span       int32
	dir        int8
}

// duplicatePossible reports whether two glyphs of gs could be duplicates of each
// other: the same text with origins within a tenth of the larger size on both
// axes. It looks them up in a grid, in time linear in the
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
	// Two glyphs are close when both coordinates differ by at most near. The
	// grid cells are four near wide (a little more, for rounding), so a glyph
	// has a close neighbour in an adjacent cell only when it lies in the outer
	// quarter of its own cell on that side.
	near := 0.1 * extent * 1.001
	if !(near > 0) || math.IsInf(near, 0) {
		return true
	}
	inv := 1 / (4.1 * near)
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
	// One multiplication mixes both coordinates into the top bits; a bad
	// spread only lengthens a chain, because every hit is checked exactly.
	slot := func(x, y int32) uint64 {
		return (uint64(uint32(x))<<32 | uint64(uint32(y))) * 0x9E3779B97F4A7C15 >> shift
	}
	const lim = 1 << 30
	for i := range gs {
		fx, fy := math.Floor(gs[i].M[4]*inv), math.Floor(gs[i].M[5]*inv)
		if !(abs(fx) < lim && abs(fy) < lim) {
			return true
		}
		cx[i], cy[i] = int32(fx), int32(fy)
	}
	// The table is chained by cell: head holds the newest glyph of a slot, and
	// glyphs sharing a slot (a cell or a collision) are linked through next.
	// Each glyph is compared with the earlier ones before it is added, so every
	// pair is looked at once, from its later glyph.
	look := func(i int, x, y int32) bool {
		for j := head[slot(x, y)]; j >= 0; j = next[j] {
			if cx[j] != x || cy[j] != y || gs[j].Text != gs[i].Text {
				continue
			}
			if abs(gs[j].M[4]-gs[i].M[4]) <= near && abs(gs[j].M[5]-gs[i].M[5]) <= near {
				return true
			}
		}
		return false
	}
	for i := 0; i < n; i++ {
		x, y := cx[i], cy[i]
		if look(i, x, y) {
			return true
		}
		// Which neighbouring column and row could hold a close glyph, if any.
		var dx, dy int32
		switch fr := float64(gs[i].M[4]*inv) - float64(x); {
		case fr < 0.25:
			dx = -1
		case fr > 0.75:
			dx = 1
		}
		switch fr := float64(gs[i].M[5]*inv) - float64(y); {
		case fr < 0.25:
			dy = -1
		case fr > 0.75:
			dy = 1
		}
		if (dx != 0 && look(i, x+dx, y)) || (dy != 0 && look(i, x, y+dy)) || (dx != 0 && dy != 0 && look(i, x+dx, y+dy)) {
			return true
		}
		sl := slot(x, y)
		next[i] = head[sl]
		head[sl] = int32(i)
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
		ents[i] = dupEntry{x: g.M[4], y: g.M[5], size: g.Size(), text: g.Text, idx: int32(i), span: g.Span, dir: int8(directionClass(x, y))}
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
				// The glyphs of a replaced /ActualText span share one origin on purpose: they are not fake bold.
				if ej.span != 0 || ei.span != 0 {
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
