package textlayout

import "math"

// Column rules for regions the plain gutter rule leaves whole.
//
// The plain rule cuts at an empty stripe of at least columnGutter em between
// fragments. Fragments join across gaps under that width, so two columns set
// close together form one wide fragment per line and no stripe shows. These
// rules look at glyphs instead of fragments.
const (
	narrowGutterEm      = 0.5  // the least empty stripe at glyph level
	narrowGutterLines   = 10   // lines the stripe must run through
	narrowColumnLines   = 5    // lines every column must have
	narrowColumnWideEm  = 12.0 // median fragment width every column must have
	narrowMaxColumns    = 8
	crossedMinLines     = 30  // regions at least this tall are searched for crossed gutters
	crossedCoverage     = 0.1 // of the peak coverage that may cross the stripe
	crossedSideCoverage = 0.25
	crossedSideEm       = 3.0
	crossedWidthRatio   = 1.6
	continueGapEm       = 3.0 // how close under the band above a column continuation starts
	continueMinLines    = 3
	continueWideFrags   = 2
)

// glyphSegment is a stretch of the sweep with constant coverage.
type glyphSegment struct {
	lo, hi float64
	cover  int
}

type sweepEvent struct {
	x float64
	d int
}

// sweepCoverage counts, along the line, how many glyph boxes of the region's
// fragments cover each stretch. Spaces are left out. The two column rules that
// need it look at the same region one after the other, so the last answer is
// kept.
func (c *layoutClass) sweepCoverage(r []int) (segs []glyphSegment, peak int) {
	if len(r) > 0 && c.sweepFor == &r[0] && c.sweepLen == len(r) {
		return c.sweepSegs, c.sweepPeak
	}
	evs := c.sc.evs[:0]
	for _, f := range r {
		for _, ix := range c.frags[f].items {
			it := &c.items[ix]
			if it.space || it.x1 <= it.x0 {
				continue
			}
			evs = append(evs, sweepEvent{it.x0, 1}, sweepEvent{it.x1, -1})
		}
	}
	c.sc.evs = evs
	bucketSort(c.sc, evs, grow(&c.sc.evTmp, len(evs)), func(e *sweepEvent) float64 { return e.x }, func(a, b sweepEvent) int {
		switch {
		case a.x < b.x:
			return -1
		case a.x > b.x:
			return 1
		}
		return a.d - b.d
	})
	segs = c.sc.segs[:0]
	cur := 0
	for i := 0; i < len(evs); i++ {
		cur += evs[i].d
		if cur > peak {
			peak = cur
		}
		if i+1 < len(evs) && evs[i+1].x > evs[i].x {
			segs = append(segs, glyphSegment{evs[i].x, evs[i+1].x, cur})
		}
	}
	c.sc.segs = segs
	if len(r) > 0 {
		c.sweepFor, c.sweepLen, c.sweepSegs, c.sweepPeak = &r[0], len(r), segs, peak
	}
	return segs, peak
}

// lowStripes merges neighbouring segments with coverage at most limit into
// stripes of at least minWidth, leaving out the ends of the text.
func lowStripes(segs []glyphSegment, limit int, minWidth float64) []stripe {
	var out []stripe
	i := 0
	for i < len(segs) {
		if segs[i].cover > limit {
			i++
			continue
		}
		j := i
		for j+1 < len(segs) && segs[j+1].cover <= limit && segs[j+1].lo == segs[j].hi {
			j++
		}
		if i > 0 && j+1 < len(segs) && segs[j].hi-segs[i].lo >= minWidth-1e-9 {
			out = append(out, stripe{segs[i].lo, segs[j].hi})
		}
		i = j + 1
	}
	return out
}

// meanCoverage is the average coverage over [lo, hi].
func meanCoverage(segs []glyphSegment, lo, hi float64) float64 {
	if hi <= lo {
		return 0
	}
	var sum float64
	for _, s := range segs {
		a, b := math.Max(s.lo, lo), math.Min(s.hi, hi)
		if b > a {
			sum += float64(float64(s.cover) * (b - a))
		}
	}
	return sum / (hi - lo)
}

// splitColumns divides the region at the stripes. A fragment that crosses a
// stripe is cut in two; a glyph that starts inside a stripe stays with the
// text before it on its line.
func (c *layoutClass) splitColumns(r []int, st []stripe) [][]int {
	cols := make([][]int, len(st)+1)
	colOf := func(x float64) int {
		k := 0
		for k < len(st) && x >= st[k].hi {
			k++
		}
		return k
	}
	for _, f := range r {
		its := c.frags[f].items
		line := c.frags[f].line
		var parts [][]int
		var partCol []int
		for _, ix := range its {
			k := colOf(c.items[ix].x0)
			if n := len(parts); n > 0 && partCol[n-1] == k {
				parts[n-1] = append(parts[n-1], ix)
			} else {
				parts = append(parts, []int{ix})
				partCol = append(partCol, k)
			}
		}
		if len(parts) == 1 {
			cols[partCol[0]] = append(cols[partCol[0]], f)
			continue
		}
		for pi, p := range parts {
			hasText := false
			for _, ix := range p {
				if !c.items[ix].space {
					hasText = true
					break
				}
			}
			if !hasText {
				continue
			}
			c.addFrag(line, p)
			cols[partCol[pi]] = append(cols[partCol[pi]], len(c.frags)-1)
		}
	}
	out := cols[:0]
	for _, col := range cols {
		if len(col) > 0 {
			out = append(out, col)
		}
	}
	return out
}

func (c *layoutClass) medianWidthEm(r []int, unit float64) float64 {
	w := make([]float64, len(r))
	for i, f := range r {
		w[i] = c.frags[f].x1 - c.frags[f].x0
	}
	if unit <= 0 {
		return 0
	}
	return median(w) / unit
}

// narrowColumns cuts a region at empty glyph-level stripes at least half an
// em wide that run through at least ten lines. The cut stands only when every
// column has at least five lines and a median fragment at least twelve em
// wide, with at most eight columns.
func (c *layoutClass) narrowColumns(r []int, unit float64) [][]int {
	if c.lineCount(r) < narrowGutterLines {
		return nil
	}
	segs, _ := c.sweepCoverage(r)
	cand := lowStripes(segs, 0, narrowGutterEm*unit)
	if len(cand) == 0 {
		return nil
	}
	cand = c.stripesThroughLines(r, cand, narrowGutterLines)
	if len(cand) == 0 || len(cand)+1 > narrowMaxColumns {
		return nil
	}
	// Cut, judge, and take the new fragments back if the division is refused.
	mark := len(c.frags)
	cols := c.splitColumns(r, cand)
	if len(cols) < 2 {
		c.frags = c.frags[:mark]
		return nil
	}
	for _, col := range cols {
		if c.lineCount(col) < narrowColumnLines || c.medianWidthEm(col, unit) < narrowColumnWideEm {
			c.frags = c.frags[:mark]
			return nil
		}
	}
	return cols
}

// stripesThroughLines keeps the stripes that at least n lines pass through:
// lines with a glyph left of the stripe and another right of it.
func (c *layoutClass) stripesThroughLines(r []int, st []stripe, n int) []stripe {
	var out []stripe
	for _, s := range st {
		lines := map[int]uint8{}
		for _, f := range r {
			for _, ix := range c.frags[f].items {
				it := &c.items[ix]
				if it.space {
					continue
				}
				if it.x1 <= s.lo {
					lines[c.frags[f].line] |= 1
				} else if it.x0 >= s.hi {
					lines[c.frags[f].line] |= 2
				}
			}
		}
		k := 0
		for _, m := range lines {
			if m == 3 {
				k++
			}
		}
		if k >= n {
			out = append(out, s)
		}
	}
	return out
}

// crossedColumns finds gutters that a few glyphs cross (a stray page number,
// a run-on word). Regions of at least thirty lines are swept: a stripe at
// least half an em wide, with at most a tenth of the peak coverage across it
// and text up to it on both sides (a quarter of the peak over three em each
// way), becomes a cut. The columns must be running text and within 1.6 times
// of each other in width; otherwise the worst stripe is dropped and the rest
// tried again.
func (c *layoutClass) crossedColumns(r []int, unit float64) [][]int {
	if c.lineCount(r) < crossedMinLines {
		return nil
	}
	segs, peak := c.sweepCoverage(r)
	if peak < 2 {
		return nil
	}
	limit := int(math.Floor(crossedCoverage * float64(peak)))
	cand := lowStripes(segs, limit, narrowGutterEm*unit)
	var ok []stripe
	for _, s := range cand {
		l := meanCoverage(segs, s.lo-float64(crossedSideEm*unit), s.lo)
		rr := meanCoverage(segs, s.hi, s.hi+float64(crossedSideEm*unit))
		if l >= crossedSideCoverage*float64(peak) && rr >= crossedSideCoverage*float64(peak) {
			ok = append(ok, s)
		}
	}
	for len(ok) > 0 && len(ok)+1 <= narrowMaxColumns {
		mark := len(c.frags)
		cols := c.splitColumns(r, ok)
		good := len(cols) == len(ok)+1
		minW, maxW := math.Inf(1), 0.0
		for _, col := range cols {
			if c.medianWidthEm(col, unit) < narrowColumnWideEm {
				good = false
			}
			x0, x1 := math.Inf(1), math.Inf(-1)
			for _, f := range col {
				x0 = math.Min(x0, c.frags[f].x0)
				x1 = math.Max(x1, c.frags[f].x1)
			}
			w := x1 - x0
			minW = math.Min(minW, w)
			maxW = math.Max(maxW, w)
		}
		if good && maxW <= crossedWidthRatio*minW {
			return cols
		}
		c.frags = c.frags[:mark]
		// Drop the stripe with the most crossings (the worst one).
		worst, worstCover := 0, -1
		for i, s := range ok {
			cv := 0
			for _, sg := range segs {
				if sg.lo >= s.lo && sg.hi <= s.hi && sg.cover > cv {
					cv = sg.cover
				}
			}
			if cv > worstCover {
				worst, worstCover = i, cv
			}
		}
		ok = append(ok[:worst:worst], ok[worst+1:]...)
	}
	return nil
}
