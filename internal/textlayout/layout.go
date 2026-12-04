package textlayout

import (
	"math"
	"slices"
	"sort"
	"unicode"
)

// Layout parameters, in em of the glyphs concerned unless stated.
const (
	lineBaselineTol   = 0.3  // baseline distance that joins a line, times the smaller size
	scriptSizeRatio   = 0.85 // a script is at most this much of the glyph it sits by
	scriptBaselineTol = 0.7  // baseline distance of a script from its glyph
	scriptGapTol      = 0.4  // horizontal distance of a script from its glyph
	fragmentGap       = 1.25 // gap that cuts a line into fragments
	spaceHole         = 0.1  // hole allowed between space glyphs that bridge a wide gap
	wordGap           = 0.15 // gap that starts a new word
	wordGapCJK        = 0.6  // the same next to ideographs, kana and hangul
	columnGutter      = 1.25 // empty stripe that cuts columns
	bandGap           = 0.5  // empty band that cuts rows of blocks
	tableMinRows      = 3
	tableRowShare     = 0.6
	tableMaxCellEm    = 10.0
	skewNearAxisDeg   = 12.0
	skewMinDeg        = 0.25
	skewSpreadDeg     = 1.5
	stepSideEm        = 0.35
	stepMinEm         = 0.4
	stepMaxEm         = 2.0
	minStackedSteps   = 2
	treeCoverage      = 0.9
)

// item is a glyph measured in a reading frame: x runs along the text, y
// towards the next line.
type item struct {
	g              int // index into the page's glyphs
	x0, x1, y0, y1 float64
	base           float64
	size           float64
	space          bool       // only white space
	ctl            bool       // only joining controls: a point at a junction
	bounds         [4]float64 // the glyph box in page space, as Glyph.Bounds gives it
}

type frame struct{ ux, uy, vx, vy float64 }

// cluster is a run of items that share a baseline.
type cluster struct {
	items   []int // by x0
	base    float64
	size    float64
	maxSize float64 // the largest glyph that is not white space
}

type lineT struct {
	items  []int // by x0 (joining controls first at a tie)
	base   float64
	y0, y1 float64
}

type frag struct {
	items          []int // items of the fragment, white space between its glyphs included
	x0, x1, y0, y1 float64
	size           float64
	line           int
	ltr, rtl       int
}

// layoutClass holds the working data of one reading direction.
type layoutClass struct {
	gs      []Glyph
	items   []item
	lines   []lineT
	frags   []frag
	frame   frame
	stacked []bool // by glyph: an ideograph stacked into a column by a horizontal producer

	sc *Scratch

	// lineMark stamps the lines a region touches with lineGen, to count them.
	lineMark []int32
	lineGen  int32

	// The last coverage sweep, see sweepCoverage.
	sweepFor  *int
	sweepLen  int
	sweepSegs []glyphSegment
	sweepPeak int

	glArena   []int     // the glyph lists of the words, back to back
	wordArena []visWord // the words of the fragments, back to back
	cs        *classScratch
}

// lineSpan is a run of the sorted item order.
type lineSpan struct{ lo, hi int }

// useScratch makes c work in the slot of direction class k.
func (c *layoutClass) useScratch(k int) {
	c.cs = &c.sc.cls[k]
	c.wordArena = c.cs.words[:0]
	c.frags, c.lines = c.cs.frags[:0], c.cs.lines[:0]
}

// releaseScratch gives the slot its words array back, emptied so that it holds
// no strings, once the words have been copied into the result.
func (c *layoutClass) releaseScratch() {
	clear(c.wordArena)
	c.cs.words = c.wordArena[:0]
	c.cs.frags, c.cs.lines = c.frags[:0], c.lines[:0]
}

func isCJKRune(r rune) bool {
	if r < 0x1100 {
		return false // below the first Hangul block
	}
	return unicode.Is(unicode.Han, r) || unicode.Is(unicode.Hiragana, r) || unicode.Is(unicode.Katakana, r) ||
		unicode.Is(unicode.Hangul, r)
}

func firstRune(s string) rune {
	for _, r := range s {
		return r
	}
	return 0
}

func lastRune(s string) rune {
	var l rune
	for _, r := range s {
		l = r
	}
	return l
}

// isJoiningControlText reports whether s is non-empty and made only of ZWJ and ZWNJ.
func isJoiningControlText(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r != 0x200C && r != 0x200D {
			return false
		}
	}
	return true
}

func hasRune(s string, set ...rune) bool {
	for _, r := range s {
		for _, t := range set {
			if r == t {
				return true
			}
		}
	}
	return false
}

// splitByClass lists the glyph indices of each direction class.
func splitByClass(cls []int8, sc *Scratch) (by [4][]int) {
	var n [4]int
	for _, k := range cls {
		n[k]++
	}
	for k := range by {
		if n[k] > 0 {
			by[k] = grow(&sc.cls[k].idx, n[k])[:0]
		}
	}
	for i, k := range cls {
		by[k] = append(by[k], i)
	}
	return by
}

// classify assigns each glyph a reading direction class (0 right, 1 up, 2
// left, 3 down). Ideographs that a horizontal producer stacked into columns
// read downward.
func classify(gs []Glyph) []int8 {
	cls := make([]int8, len(gs))
	for i := range gs {
		x, y := glyphDirection(&gs[i])
		cls[i] = int8(directionClass(x, y))
	}
	// Downward and across steps between successive ideographs in content order.
	n := len(gs)
	var down, across []bool // made when the first pair of ideographs turns up
	steps := 0
	for i := 0; i+1 < n; i++ {
		a, b := &gs[i], &gs[i+1]
		if a.Vertical || b.Vertical || cls[i] != 0 || cls[i+1] != 0 {
			continue
		}
		if !isCJKRune(firstRune(a.Text)) || !isCJKRune(firstRune(b.Text)) {
			continue
		}
		s := a.Size()
		if s <= 0 {
			continue
		}
		if down == nil {
			down, across = make([]bool, n), make([]bool, n)
		}
		dx := (b.M[4] - a.M[4]) / s
		dy := (b.M[5] - a.M[5]) / s
		if abs(dx) <= stepSideEm && dy <= -stepMinEm && dy >= -stepMaxEm {
			down[i], down[i+1] = true, true
			steps++
		} else if abs(dy) <= stepSideEm && abs(dx) >= stepMinEm && abs(dx) <= stepMaxEm {
			across[i], across[i+1] = true, true
		}
	}
	if steps >= minStackedSteps && down != nil {
		for i := range gs {
			if down[i] && !across[i] {
				cls[i] = 3
			}
		}
	}
	return cls
}

// classFrame chooses the frame for a direction class: the axis frame, or one
// turned by the median glyph angle when the class is skewed.
func classFrame(gs []Glyph, idx []int, k int, sc *Scratch) frame {
	var ux, uy float64
	switch k {
	case 0:
		ux, uy = 1, 0
	case 1:
		ux, uy = 0, 1
	case 2:
		ux, uy = -1, 0
	default:
		ux, uy = 0, -1
	}
	axis := frame{ux, uy, uy, -ux}
	devs := grow(&sc.floats, len(idx))[:0]
	turned := false // some glyph is at least skewMinDeg off the axis
	for _, i := range idx {
		g := &gs[i]
		if g.Vertical {
			continue
		}
		x, y := glyphDirection(g)
		if x == 0 && y == 0 {
			continue
		}
		// Angle from the axis in degrees, in (-180, 180].
		cross := float64(uy*x)*-1 + float64(ux*y)
		dot := float64(ux*x) + float64(uy*y)
		var d float64
		if cross == 0 && dot > 0 {
			d = math.Copysign(0, cross) // exactly on the axis, which atan2 returns as zero too
		} else {
			d = math.Atan2(cross, dot) * 180 / math.Pi
		}
		if d > -skewNearAxisDeg && d < skewNearAxisDeg {
			devs = append(devs, d)
			if abs(d) >= skewMinDeg {
				turned = true
			}
		}
	}
	// Without a glyph turned by skewMinDeg none counts as good below, and the
	// plain axis frame is the answer.
	if len(devs) == 0 || !turned {
		return axis
	}
	sorted := append([]float64(nil), devs...)
	sort.Float64s(sorted)
	med := sorted[len(sorted)/2]
	if len(sorted)%2 == 0 {
		med = (sorted[len(sorted)/2-1] + sorted[len(sorted)/2]) / 2
	}
	good := 0
	for _, d := range devs {
		if abs(d) >= skewMinDeg && abs(d-med) <= skewSpreadDeg {
			good++
		}
	}
	if good*4 < len(devs)*3 || abs(med) < skewMinDeg {
		return axis
	}
	// Turn the axis by med (counter-clockwise positive, as atan2 measures).
	rad := med * math.Pi / 180
	c, s := math.Cos(rad), math.Sin(rad)
	tx := float64(ux*c) - float64(uy*s)
	ty := float64(ux*s) + float64(uy*c)
	return frame{tx, ty, ty, -tx}
}

// buildItems measures the class's glyphs in the frame.
func (c *layoutClass) buildItems(idx []int, stacked []bool) {
	c.items = grow(&c.sc.items, len(idx))[:0]
	f := c.frame
	for _, gi := range idx {
		g := &c.gs[gi]
		q := g.Quad()
		var it item
		it.g = gi
		it.x0, it.y0 = math.Inf(1), math.Inf(1)
		it.x1, it.y1 = math.Inf(-1), math.Inf(-1)
		var cx, cy float64
		for k := 0; k < 4; k++ {
			px, py := q[2*k], q[2*k+1]
			cx += px
			cy += py
			fx := float64(px*f.ux) + float64(py*f.uy)
			fy := float64(px*f.vx) + float64(py*f.vy)
			if fx < it.x0 {
				it.x0 = fx
			}
			if fx > it.x1 {
				it.x1 = fx
			}
			if fy < it.y0 {
				it.y0 = fy
			}
			if fy > it.y1 {
				it.y1 = fy
			}
		}
		cx, cy = cx/4, cy/4
		it.bounds = [4]float64{
			min(min(q[0], q[2]), min(q[4], q[6])),
			min(min(q[1], q[3]), min(q[5], q[7])),
			max(max(q[0], q[2]), max(q[4], q[6])),
			max(max(q[1], q[3]), max(q[5], q[7])),
		}
		it.size = g.Size()
		if g.Vertical || stacked[gi] {
			it.base = float64(cx*f.vx) + float64(cy*f.vy)
		} else {
			dx, dy := glyphDirection(g)
			var l float64
			if dy == 0 {
				l = abs(dx) // Hypot(x, 0) is |x|; upright text is the common case
			} else {
				l = math.Hypot(dx, dy)
			}
			if l == 0 {
				it.base = float64(g.M[4]*f.vx) + float64(g.M[5]*f.vy)
			} else {
				dx, dy = dx/l, dy/l
				// Across the glyph's own direction, so lines whose angles
				// differ by a few tenths of a degree stay whole.
				it.base = float64(g.M[4]*dy) - float64(g.M[5]*dx)
			}
		}
		it.space = isSpaceText(g.Text)
		it.ctl = isJoiningControlText(g.Text)
		c.items = append(c.items, it)
	}
}

// buildLines groups items into lines by baseline.
func (c *layoutClass) buildLines() {
	n := len(c.items)
	order := grow(&c.cs.order, n)
	for i := range order {
		order[i] = i
	}
	slices.SortFunc(order, func(a, b int) int {
		ia, ib := &c.items[a], &c.items[b]
		switch {
		case ia.base < ib.base:
			return -1
		case ia.base > ib.base:
			return 1
		case ia.x0 < ib.x0:
			return -1
		case ia.x0 > ib.x0:
			return 1
		}
		return a - b
	})
	// Clusters are runs of the sorted order, so each is a slice of it, and
	// sorting a cluster by x sorts that part of the order in place.
	spans, cl := c.cs.spans[:0], c.cs.cl[:0]
	var sum, sizeSum float64
	var cnt int
	for pos, ix := range order {
		it := &c.items[ix]
		if len(cl) > 0 {
			mean := sum / float64(cnt)
			sz := sizeSum / float64(cnt)
			if abs(it.base-mean) <= lineBaselineTol*min(it.size, sz) {
				spans[len(spans)-1].hi = pos + 1
				sum += it.base
				sizeSum += it.size
				cnt++
				continue
			}
		}
		spans = append(spans, lineSpan{pos, pos + 1})
		cl = append(cl, cluster{})
		sum, sizeSum, cnt = it.base, it.size, 1
	}
	c.cs.spans, c.cs.cl = spans, cl
	// Aggregates per cluster.
	for i := range cl {
		sp := spans[i]
		cl[i].items = order[sp.lo:sp.hi:sp.hi]
		var s, z float64
		for _, ix := range cl[i].items {
			s += c.items[ix].base
			z += c.items[ix].size
		}
		for _, ix := range cl[i].items {
			if it := &c.items[ix]; !it.space && it.size > cl[i].maxSize {
				cl[i].maxSize = it.size
			}
		}
		cl[i].base = s / float64(len(cl[i].items))
		cl[i].size = z / float64(len(cl[i].items))
		c.sortByX(cl[i].items)
	}
	// Scripts join a neighbouring line.
	merged := make([]int, len(cl)) // cluster -> representative
	for i := range merged {
		merged[i] = i
	}
	find := func(i int) int {
		for merged[i] != i {
			merged[i] = merged[merged[i]]
			i = merged[i]
		}
		return i
	}
	for i := range cl {
		for _, nb := range [2]int{i - 1, i + 1} {
			if nb < 0 || nb >= len(cl) {
				continue
			}
			if find(i) == find(nb) {
				continue
			}
			if c.isScriptOf(&cl[i], &cl[nb]) {
				// The line absorbs the script: keep the earlier representative.
				a, b := find(i), find(nb)
				if a < b {
					merged[b] = a
				} else {
					merged[a] = b
				}
				break
			}
		}
	}
	// Only neighbouring clusters merge and the earlier one represents the
	// group, so a group is a run of clusters, and its items a run of the order.
	for first := 0; first < len(cl); {
		last := first
		for last+1 < len(cl) && find(last+1) == first {
			last++
		}
		its := order[spans[first].lo:spans[last].hi:spans[last].hi]
		if last > first {
			c.sortByX(its)
		}
		first = last + 1
		ln := lineT{items: its}
		// Baseline: the larger glyphs decide.
		maxSize := 0.0
		for _, ix := range its {
			if !c.items[ix].space && c.items[ix].size > maxSize {
				maxSize = c.items[ix].size
			}
		}
		var s float64
		var k int
		ln.y0, ln.y1 = math.Inf(1), math.Inf(-1)
		for _, ix := range its {
			it := &c.items[ix]
			if it.space {
				continue
			}
			if it.y0 < ln.y0 {
				ln.y0 = it.y0
			}
			if it.y1 > ln.y1 {
				ln.y1 = it.y1
			}
			if it.size >= scriptSizeRatio*maxSize {
				s += it.base
				k++
			}
		}
		if k == 0 {
			// Only white space: the line holds no text.
			continue
		}
		ln.base = s / float64(k)
		c.lines = append(c.lines, ln)
	}
	slices.SortStableFunc(c.lines, func(a, b lineT) int {
		switch {
		case a.base < b.base:
			return -1
		case a.base > b.base:
			return 1
		}
		return 0
	})
}

func (c *layoutClass) sortByX(ix []int) {
	slices.SortFunc(ix, func(a, b int) int {
		ia, ib := &c.items[a], &c.items[b]
		switch {
		case ia.x0 < ib.x0:
			return -1
		case ia.x0 > ib.x0:
			return 1
		case ia.ctl != ib.ctl:
			if ia.ctl {
				return -1
			}
			return 1
		}
		return a - b
	})
}

// isScriptOf reports whether some glyph of run is a script of a glyph of
// line: smaller, on a nearby baseline and close horizontally. White space
// never decides.
func (c *layoutClass) isScriptOf(run, line *cluster) bool {
	const maxCandidates = 64
	for _, ai := range run.items {
		a := &c.items[ai]
		if a.space {
			continue
		}
		if a.size > scriptSizeRatio*line.maxSize {
			continue // not smaller than any glyph of the line, so no glyph's script
		}
		// First glyph of the line that starts after a's reach.
		reach := a.x1 + float64(scriptGapTol*a.size)
		p := sort.Search(len(line.items), func(k int) bool { return c.items[line.items[k]].x0 > reach })
		seen := 0
		for k := p - 1; k >= 0 && seen < maxCandidates; k-- {
			b := &c.items[line.items[k]]
			seen++
			if b.space {
				continue
			}
			if a.size > scriptSizeRatio*b.size {
				continue
			}
			if abs(a.base-b.base) > scriptBaselineTol*max(a.size, b.size) {
				continue
			}
			gap := max(b.x0-a.x1, a.x0-b.x1)
			if gap <= scriptGapTol*a.size {
				return true
			}
		}
	}
	return false
}

// buildFragments cuts each line where two successive glyphs are further
// apart than fragmentGap em, unless white space spans the gap.
func (c *layoutClass) buildFragments() {
	for li := range c.lines {
		its := c.lines[li].items
		start := -1 // position in its of the fragment's first glyph
		lastNon := -1
		end := -1 // last position the fragment keeps: lastNon, or a span follower after it
		flush := func() {
			if start < 0 {
				return
			}
			c.addFrag(li, its[start:end+1])
			start = -1
		}
		for pos, ix := range its {
			it := &c.items[ix]
			if it.space {
				continue
			}
			// A later glyph of an /ActualText span has no extent: it stays with
			// its fragment and never opens or closes a gap.
			if lastNon >= 0 && isSpanFollower(&c.gs[it.g]) {
				end = pos
				continue
			}
			if lastNon < 0 {
				start = pos
				lastNon = pos
				end = pos
				continue
			}
			p := &c.items[its[lastNon]]
			gap := it.x0 - p.x1
			em := (p.size + it.size) / 2
			if gap > fragmentGap*em && !c.spaceBridge(its[lastNon+1:pos], p.x1, it.x0, em) {
				flush()
				start = pos
			}
			lastNon = pos
			end = pos
		}
		if lastNon >= 0 {
			flush()
		}
	}
}

// spaceBridge reports whether the white-space glyphs between two glyphs span
// the gap end to end, with holes of at most spaceHole em.
func (c *layoutClass) spaceBridge(between []int, from, to, em float64) bool {
	cur := from
	tol := spaceHole * em
	for _, ix := range between {
		it := &c.items[ix]
		if !it.space {
			continue
		}
		if it.x0-cur > tol {
			return false
		}
		if it.x1 > cur {
			cur = it.x1
		}
	}
	return to-cur <= tol
}

func (c *layoutClass) addFrag(li int, its []int) {
	f := frag{items: its, line: li}
	f.x0, f.y0 = math.Inf(1), math.Inf(1)
	f.x1, f.y1 = math.Inf(-1), math.Inf(-1)
	var sz float64
	var n int
	for _, ix := range its {
		it := &c.items[ix]
		if it.space {
			continue
		}
		f.x0 = min(f.x0, it.x0)
		f.x1 = max(f.x1, it.x1)
		f.y0 = min(f.y0, it.y0)
		f.y1 = max(f.y1, it.y1)
		sz += it.size
		n++
		for _, r := range c.gs[it.g].Text {
			switch bidiClassOf(r) {
			case bcL:
				f.ltr++
			case bcR, bcAL:
				f.rtl++
			}
		}
	}
	if n > 0 {
		f.size = sz / float64(n)
	}
	c.frags = append(c.frags, f)
}

func median(v []float64) float64 {
	if len(v) == 0 {
		return 0
	}
	s := append([]float64(nil), v...)
	sort.Float64s(s)
	return s[len(s)/2]
}
