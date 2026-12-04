package textlayout

import (
	"math"
	"slices"
	"sort"
)

type outBlock struct {
	frags []int
	table bool
}

// regionSize is the median fragment size of a region: the unit of its gaps.
func (c *layoutClass) regionSize(r []int) float64 {
	s := make([]float64, len(r))
	for i, f := range r {
		s[i] = c.frags[f].size
	}
	return median(s)
}

func (c *layoutClass) sortedBy(r []int, key func(f *frag) (float64, float64)) []int {
	s := append([]int(nil), r...)
	slices.SortFunc(s, func(a, b int) int {
		ka, _ := key(&c.frags[a])
		kb, _ := key(&c.frags[b])
		switch {
		case ka < kb:
			return -1
		case ka > kb:
			return 1
		}
		return a - b
	})
	return s
}

func fragAlong(f *frag) (float64, float64)  { return f.x0, f.x1 }
func fragAcross(f *frag) (float64, float64) { return f.y0, f.y1 }

// stripe is an empty interval between groups of fragments.
type stripe struct{ lo, hi float64 }

// cutAxis splits a region at every empty stripe of at least minGap along the
// axis the key picks. The groups come in increasing order.
func (c *layoutClass) cutAxis(r []int, minGap float64, key func(f *frag) (float64, float64)) (groups [][]int, stripes []stripe) {
	s := c.sortedBy(r, key)
	lo, hi := key(&c.frags[s[0]])
	_ = lo
	end := hi
	cur := []int{s[0]}
	for _, f := range s[1:] {
		a, b := key(&c.frags[f])
		if a-end >= minGap-1e-9 {
			groups = append(groups, cur)
			stripes = append(stripes, stripe{end, a})
			cur = nil
		}
		cur = append(cur, f)
		if b > end {
			end = b
		}
	}
	groups = append(groups, cur)
	return groups, stripes
}

func (c *layoutClass) lineCount(r []int) int {
	if c.lineMark == nil {
		c.lineMark = make([]int32, len(c.lines))
	}
	c.lineGen++
	n := 0
	for _, f := range r {
		if l := c.frags[f].line; c.lineMark[l] != c.lineGen {
			c.lineMark[l] = c.lineGen
			n++
		}
	}
	return n
}

// rtlDominates reports whether more right-to-left than left-to-right letters
// occupy the region.
func (c *layoutClass) rtlDominates(r []int) bool {
	var l, rr int
	for _, f := range r {
		l += c.frags[f].ltr
		rr += c.frags[f].rtl
	}
	return rr > l
}

// looksLikeTable applies the table test to a region already cut into columns.
func (c *layoutClass) looksLikeTable(r []int, cols [][]int, unit float64) bool {
	colOf := make(map[int]int, len(r))
	for ci, g := range cols {
		for _, f := range g {
			colOf[f] = ci
		}
	}
	rows := map[int]map[int]struct{}{}
	for _, f := range r {
		ln := c.frags[f].line
		m := rows[ln]
		if m == nil {
			m = map[int]struct{}{}
			rows[ln] = m
		}
		m[colOf[f]] = struct{}{}
	}
	if len(rows) < tableMinRows {
		return false
	}
	multi := 0
	for _, m := range rows {
		if len(m) > 1 {
			multi++
		}
	}
	if float64(multi) < tableRowShare*float64(len(rows)) {
		return false
	}
	w := make([]float64, len(r))
	for i, f := range r {
		w[i] = c.frags[f].x1 - c.frags[f].x0
	}
	return median(w) <= tableMaxCellEm*unit
}

// bandInfo describes one band for the column-band join.
type bandInfo struct {
	stripes []stripe
	ok      bool
}

func (c *layoutClass) analyseBand(r []int) bandInfo {
	unit := c.regionSize(r)
	cols, st := c.cutAxis(r, columnGutter*unit, fragAlong)
	if len(st) == 0 {
		return bandInfo{}
	}
	multi := false
	for _, g := range cols {
		if c.lineCount(g) >= 2 {
			multi = true
			break
		}
	}
	return bandInfo{stripes: st, ok: multi}
}

func stripesOverlap(a, b []stripe, minOverlap float64) bool {
	for _, x := range a {
		for _, y := range b {
			lo := math.Max(x.lo, y.lo)
			hi := math.Min(x.hi, y.hi)
			if hi-lo >= minOverlap-1e-9 {
				return true
			}
		}
	}
	return false
}

// xyCut segments the class's fragments into blocks in reading order. It runs
// on an explicit stack; every cut strictly splits its region, so it ends.
func (c *layoutClass) xyCut() []outBlock {
	all := make([]int, len(c.frags))
	for i := range all {
		all[i] = i
	}
	if len(all) == 0 {
		return nil
	}
	var out []outBlock
	stack := [][]int{all}
	push := func(parts [][]int) {
		for i := len(parts) - 1; i >= 0; i-- {
			stack = append(stack, parts[i])
		}
	}
	for len(stack) > 0 {
		r := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if len(r) == 1 || c.lineCount(r) == 1 {
			out = append(out, outBlock{frags: r})
			continue
		}
		unit := c.regionSize(r)
		// Vertical cut: columns.
		cols, st := c.cutAxis(r, columnGutter*unit, fragAlong)
		if len(st) > 0 {
			if c.looksLikeTable(r, cols, unit) {
				out = append(out, outBlock{frags: r, table: true})
				continue
			}
			push(c.orderColumns(r, cols))
			continue
		}
		// Horizontal cut: bands.
		bands, bst := c.cutAxis(r, bandGap*unit, fragAcross)
		if len(bst) > 0 {
			pieces := c.joinBands(bands, unit)
			if len(pieces) > 1 {
				push(pieces)
				continue
			}
		}
		// Narrow gutters and gutters crossed by a few glyphs, found at glyph level.
		if cols := c.narrowColumns(r, unit); cols != nil {
			push(c.orderColumns(r, cols))
			continue
		}
		if cols := c.crossedColumns(r, unit); cols != nil {
			push(c.orderColumns(r, cols))
			continue
		}
		// Mixed cut: lines with a gutter alternate with single-fragment lines.
		if parts := c.mixedCut(r); len(parts) > 1 {
			push(parts)
			continue
		}
		out = append(out, outBlock{frags: r})
	}
	return out
}

// joinBands joins successive bands that are made of columns, at least one of
// them multi-line, whose gutters overlap: something spanning both columns
// would otherwise have the columns read band by band.
func (c *layoutClass) joinBands(bands [][]int, unit float64) [][]int {
	info := make([]bandInfo, len(bands))
	for i, b := range bands {
		info[i] = c.analyseBand(b)
	}
	var pieces [][]int
	i := 0
	for i < len(bands) {
		j := i
		if info[i].ok {
			for j+1 < len(bands) && info[j+1].ok && stripesOverlap(info[j].stripes, info[j+1].stripes, columnGutter*unit) {
				j++
			}
		}
		if j > i {
			j = c.continueGroup(bands, info, i, j, unit)
		}
		var piece []int
		for k := i; k <= j; k++ {
			piece = append(piece, bands[k]...)
		}
		pieces = append(pieces, piece)
		i = j + 1
	}
	return pieces
}

// mixedCut splits where lines with several fragments change to lines with
// one (a heading set tight above two columns), or back.
func (c *layoutClass) mixedCut(r []int) [][]int {
	perLine := map[int]int{}
	for _, f := range r {
		perLine[c.frags[f].line]++
	}
	lines := make([]int, 0, len(perLine))
	for l := range perLine {
		lines = append(lines, l)
	}
	sort.Ints(lines)
	multiOf := func(l int) bool { return perLine[l] > 1 }
	groupOf := map[int]int{}
	g := 0
	for i, l := range lines {
		if i > 0 && multiOf(l) != multiOf(lines[i-1]) {
			g++
		}
		groupOf[l] = g
	}
	if g == 0 {
		return nil
	}
	parts := make([][]int, g+1)
	for _, f := range r {
		k := groupOf[c.frags[f].line]
		parts[k] = append(parts[k], f)
	}
	return parts
}

// orderColumns puts columns left to right, or right to left when more
// right-to-left than left-to-right letters occupy the region.
func (c *layoutClass) orderColumns(r []int, cols [][]int) [][]int {
	if c.rtlDominates(r) {
		for i, j := 0, len(cols)-1; i < j; i, j = i+1, j-1 {
			cols[i], cols[j] = cols[j], cols[i]
		}
	}
	return cols
}

// continueGroup extends a group of joined bands i..j downward over bands that
// continue one of its columns. The group's first column often goes on after
// the second ended: that band has no gutter of its own and would otherwise be
// read after both columns. It stays with the group when the group has exactly
// one shared gutter, at least 1.25 times its largest text wide, with at least
// two wide fragments on each side, and the band keeps clear of the gutter,
// has at least three lines of running text and starts within three text
// heights of the band above. It returns the last band of the group.
func (c *layoutClass) continueGroup(bands [][]int, info []bandInfo, i, j int, unit float64) int {
	gut := info[i].stripes
	for k := i + 1; k <= j; k++ {
		var next []stripe
		for _, a := range gut {
			for _, b := range info[k].stripes {
				lo, hi := math.Max(a.lo, b.lo), math.Min(a.hi, b.hi)
				if hi > lo {
					next = append(next, stripe{lo, hi})
				}
			}
		}
		gut = next
	}
	if len(gut) != 1 {
		return j
	}
	g := gut[0]
	var largest float64
	var group []int
	for k := i; k <= j; k++ {
		group = append(group, bands[k]...)
	}
	for _, f := range group {
		if c.frags[f].size > largest {
			largest = c.frags[f].size
		}
	}
	if g.hi-g.lo < float64(columnGutter*largest)-1e-9 {
		return j
	}
	wideL, wideR := 0, 0
	for _, f := range group {
		fr := &c.frags[f]
		if fr.x1-fr.x0 < narrowColumnWideEm*unit {
			continue
		}
		if fr.x1 <= g.lo+1e-9 {
			wideL++
		} else if fr.x0 >= g.hi-1e-9 {
			wideR++
		}
	}
	if wideL < continueWideFrags || wideR < continueWideFrags {
		return j
	}
	bottom := math.Inf(-1)
	for _, f := range bands[j] {
		bottom = math.Max(bottom, c.frags[f].y1)
	}
	for j+1 < len(bands) && len(info[j+1].stripes) == 0 {
		b := bands[j+1]
		top := math.Inf(1)
		clear := true
		for _, f := range b {
			fr := &c.frags[f]
			top = math.Min(top, fr.y0)
			if fr.x1 > g.lo+1e-9 && fr.x0 < g.hi-1e-9 {
				clear = false
			}
		}
		if !clear || c.lineCount(b) < continueMinLines || top-bottom > continueGapEm*unit {
			break
		}
		j++
		bottom = math.Inf(-1)
		for _, f := range b {
			bottom = math.Max(bottom, c.frags[f].y1)
		}
	}
	return j
}
