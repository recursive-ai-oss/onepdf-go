package layout

import "math"

// LineBreaking selects how a paragraph is broken into lines.
type LineBreaking uint8

// Line breaking modes.
const (
	// BreakGreedy fills each line as far as it goes (first fit). It is the
	// default.
	BreakGreedy LineBreaking = iota
	// BreakKnuthPlass chooses the breaks of a whole '\n'-separated line of
	// text together, after Knuth and Plass, "Breaking Paragraphs into Lines"
	// (Software: Practice and Experience 11, 1981).
	BreakKnuthPlass
)

// KnuthPlassOptions tune [BreakKnuthPlass]. The zero value is not the
// default: every field means what it says, so start from
// [DefaultKnuthPlass].
//
// The paragraph is set as the paper models it: boxes are shaped clusters,
// glue is the stretchable spaces (stretching by half and shrinking by a third
// of their width), penalties are the break opportunities. A line's adjustment
// ratio is the change its spaces must make over the change they can make;
// badness is 100·|r|³ up to 10000; demerits are (LinePenalty+badness)² plus
// the square of a break's penalty and the extra demerits below. In text that
// is not justified lines cannot shrink and slack is judged against a quarter
// of the line width. The last line of a paragraph is free to be short.
//
// Passes run until one finds a set of lines: pass 1 has no hyphenation points
// and accepts badness up to PreTolerance (skipped when the paragraph has no
// hyphenation points or PreTolerance is negative), pass 2 adds them with
// Tolerance, pass 3 adds EmergencyStretch, and pass 4 accepts any line that
// is not too full and puts a piece wider than the line on a line of its own.
// Ties go to the earlier break.
type KnuthPlassOptions struct {
	Tolerance, PreTolerance int
	LinePenalty             int
	// HyphenPenalty is the cost of a break at a soft hyphen or hyphenation
	// point; ExplicitHyphenPenalty that of a break after a hyphen in the
	// text.
	HyphenPenalty, ExplicitHyphenPenalty int
	// ConsecutiveHyphenDemerits applies to two hyphenated lines in a row,
	// FinalHyphenDemerits to a last line that follows one and
	// AdjacentFitnessDemerits to neighbouring lines whose looseness classes
	// differ by more than one.
	ConsecutiveHyphenDemerits, FinalHyphenDemerits, AdjacentFitnessDemerits int
	// Looseness asks for that many lines more or fewer than the optimum
	// when the paragraph can be set so.
	Looseness int
	// EmergencyStretch is extra stretch for every line in pass 3, as a
	// fraction of the line width.
	EmergencyStretch float64
}

// DefaultKnuthPlass returns TeX's plain values: Tolerance 200, PreTolerance
// 100, LinePenalty 10, HyphenPenalty and ExplicitHyphenPenalty 50,
// ConsecutiveHyphenDemerits 10000, FinalHyphenDemerits 5000,
// AdjacentFitnessDemerits 10000, Looseness 0, EmergencyStretch 0.1.
func DefaultKnuthPlass() KnuthPlassOptions {
	return KnuthPlassOptions{
		Tolerance: 200, PreTolerance: 100, LinePenalty: 10,
		HyphenPenalty: 50, ExplicitHyphenPenalty: 50,
		ConsecutiveHyphenDemerits: 10000, FinalHyphenDemerits: 5000, AdjacentFitnessDemerits: 10000,
		EmergencyStretch: 0.1,
	}
}

const (
	kpMaxItems  = 500000
	kpMaxActive = 4096
	kpInfBad    = 10000
)

type kpNode struct {
	opp     int // opportunity index of the break; -1 for the start
	item    int // item the line after the break starts with
	prev    int // index into the node arena
	lines   int
	class   int8
	hyph    bool
	dem     float64
	first   bool
	retired bool
}

// kpBreak returns the opportunity indices where hard line h breaks, starting
// at item a, or nil when the search is not possible (the caller breaks
// greedily and notes it).
func (sp *Shaped) kpBreak(h, a int, first bool, width float64) []int {
	hl := &sp.hls[h]
	o := sp.p.KnuthPlass
	var opt KnuthPlassOptions
	if o == nil {
		opt = DefaultKnuthPlass()
	} else {
		opt = *o
	}
	if hl.i1-a > kpMaxItems || isInf(width) || sp.clusters(a, hl.i1) > kpMaxItems {
		return nil
	}
	// Prefix sums of stretch and shrink over the items of this hard line.
	n := hl.i1 - hl.i0
	ss := make([]float64, n+1)
	sk := make([]float64, n+1)
	hasHyph := false
	for i := 0; i < n; i++ {
		it := &sp.items[hl.i0+i]
		ss[i+1], sk[i+1] = ss[i], sk[i]
		if it.flags&itemStretch != 0 {
			ss[i+1] += float64(it.adv / 2)
			sk[i+1] += float64(it.adv / 3)
		}
	}
	for k := hl.o0; k < hl.o1; k++ {
		if sp.opps[k].hyph {
			hasHyph = true
		}
	}
	justify := sp.align == AlignJustify
	type passCfg struct {
		hyph      bool
		tol       int
		emergency float64
		last      bool
	}
	var passes []passCfg
	if hasHyph && opt.PreTolerance >= 0 {
		passes = append(passes, passCfg{false, opt.PreTolerance, 0, false})
	}
	passes = append(passes,
		passCfg{true, opt.Tolerance, 0, false},
		passCfg{true, opt.Tolerance, opt.EmergencyStretch, false},
		passCfg{true, kpInfBad, 0, true})
	for _, ps := range passes {
		if r, ok, tooBig := sp.kpPass(h, a, first, width, &opt, ss, sk, justify, ps.hyph, ps.tol, ps.emergency, ps.last); ok {
			return r
		} else if tooBig {
			return nil
		}
	}
	return nil
}

func (sp *Shaped) kpPass(h, a int, first bool, width float64, opt *KnuthPlassOptions, ss, sk []float64, justify, hyphens bool, tol int, emergency float64, last bool) (plan []int, ok, tooBig bool) {
	hl := &sp.hls[h]
	arena := []kpNode{{opp: -1, item: a, prev: -1, class: 1, first: first}}
	active := []int{0}
	keyed := opt.Looseness != 0
	for k := hl.o0; k < hl.o1; k++ {
		op := sp.opps[k]
		b := int(op.item)
		if b <= a {
			continue
		}
		if op.hyph && !hyphens {
			continue
		}
		final := b == hl.i1
		pen := 0
		if op.hyph {
			pen = opt.HyphenPenalty
		} else if !final && sp.isExplicitHyphenBreak(b) {
			pen = opt.ExplicitHyphenPenalty
		}
		if pen >= kpInfBad {
			continue
		}
		type cand struct {
			dem   float64
			from  int
			class int8
			lines int
		}
		var best []cand
		find := func(cl int8, lines int) int {
			for i := range best {
				if best[i].class == cl && (!keyed || best[i].lines == lines) {
					return i
				}
			}
			return -1
		}
		var next []int
		for _, ai := range active {
			nd := &arena[ai]
			avail := width
			if nd.first {
				avail -= sp.indent
			}
			w := sp.contentWidth(h, nd.item, b, op.hyph)
			t := b
			if !op.hyph {
				t = max(nd.item, int(sp.trim[b+h]))
			}
			stretch := ss[t-hl.i0] - ss[nd.item-hl.i0]
			shrink := sk[t-hl.i0] - sk[nd.item-hl.i0]
			if !justify {
				stretch, shrink = avail/4, 0
				if sp.align == AlignCenter {
					stretch = avail / 4
				}
			}
			stretch += float64(emergency * width)
			var r float64
			bad := 0.0
			slack := avail - w
			if slack < 0 && slack > -fitEps {
				slack = 0
			}
			tooTight := false
			switch {
			case final && slack >= 0, slack == 0:
				r, bad = 0, 0
			case slack >= 0:
				if stretch <= 0 {
					r, bad = math.Inf(1), float64(kpInfBad)
				} else {
					r = slack / stretch
					bad = kpBadness(r)
				}
			default:
				if shrink <= 0 || -slack > shrink+1e-9 {
					tooTight = true
				} else {
					r = slack / shrink
					bad = kpBadness(r)
				}
			}
			if tooTight {
				// No later break can make this line shorter again.
				if !(last && len(active) == 1 && len(next) == 0 && nd == &arena[active[0]]) {
					nd.retired = true
					continue
				}
				// Last resort: set the overfull piece alone.
				bad = float64(kpInfBad)
				r = -1
				nd.retired = true
			}
			next = append(next, ai)
			if bad > float64(tol) && !(tooTight && last) {
				continue
			}
			cl := int8(1)
			switch {
			case r < 0:
				if bad > 12 {
					cl = 0
				}
			case bad > 99:
				cl = 3
			case bad > 12:
				cl = 2
			}
			d := float64(opt.LinePenalty) + bad
			d = float64(d * d)
			if pen > 0 {
				d += float64(float64(pen) * float64(pen))
			}
			if op.hyph && nd.hyph {
				d += float64(opt.ConsecutiveHyphenDemerits)
			}
			if final && nd.hyph {
				d += float64(opt.FinalHyphenDemerits)
			}
			if nd.opp >= 0 && absInt(int(cl)-int(nd.class)) > 1 {
				d += float64(opt.AdjacentFitnessDemerits)
			}
			d += nd.dem
			lines := nd.lines + 1
			if i := find(cl, lines); i >= 0 {
				if d < best[i].dem {
					best[i] = cand{d, ai, cl, lines}
				}
			} else {
				best = append(best, cand{d, ai, cl, lines})
			}
		}
		// Drop retired nodes from the active list.
		active = active[:0]
		for _, ai := range next {
			if !arena[ai].retired {
				active = append(active, ai)
			}
		}
		for _, c := range best {
			arena = append(arena, kpNode{opp: k, item: b, prev: c.from, lines: c.lines, class: c.class, hyph: op.hyph, dem: c.dem})
			if !final {
				active = append(active, len(arena)-1)
			}
		}
		if len(active) > kpMaxActive || len(arena) > 8*kpMaxItems {
			return nil, false, true
		}
		if final {
			break
		}
		if len(active) == 0 {
			return nil, false, false
		}
	}
	// The best node ending at the paragraph's end.
	bestI := -1
	for i := range arena {
		if arena[i].opp >= 0 && arena[i].item == hl.i1 {
			if bestI < 0 || arena[i].dem < arena[bestI].dem {
				bestI = i
			}
		}
	}
	if bestI < 0 {
		return nil, false, false
	}
	if opt.Looseness != 0 {
		target := arena[bestI].lines + opt.Looseness
		pick, gap := bestI, 1<<30
		for i := range arena {
			if arena[i].opp >= 0 && arena[i].item == hl.i1 {
				g := absInt(arena[i].lines - target)
				if opt.Looseness > 0 && arena[i].lines < arena[bestI].lines || opt.Looseness < 0 && arena[i].lines > arena[bestI].lines {
					continue
				}
				if g < gap || g == gap && arena[i].dem < arena[pick].dem {
					pick, gap = i, g
				}
			}
		}
		bestI = pick
	}
	for i := bestI; i > 0; i = arena[i].prev {
		plan = append(plan, arena[i].opp)
	}
	for i, j := 0, len(plan)-1; i < j; i, j = i+1, j-1 {
		plan[i], plan[j] = plan[j], plan[i]
	}
	return plan, true, false
}

// isExplicitHyphenBreak reports whether a break before item b follows a
// hyphen written in the text.
func (sp *Shaped) isExplicitHyphenBreak(b int) bool {
	if b <= 0 {
		return false
	}
	e := int(sp.items[b-1].end)
	if e <= 0 || e > len(sp.text) {
		return false
	}
	c := sp.text[e-1]
	return c == '-' || (e >= 3 && sp.text[e-3:e] == "\u2010")
}

// kpBadness is 100|r|^3 capped at 10000, in plain double arithmetic.
func kpBadness(r float64) float64 {
	a := math.Abs(r)
	if a > 10 {
		return kpInfBad
	}
	return min(float64(100*kpCube(a)), kpInfBad)
}

// twoProduct returns x*y as a rounded product and its exact rounding error
// (Dekker's splitting, so no fused multiply-add is involved).
func twoProduct(x, y float64) (p, e float64) {
	const split = 134217729 // 2^27 + 1
	p = float64(x * y)
	cx := float64(split * x)
	xh := cx - (cx - x)
	xl := x - xh
	cy := float64(split * y)
	yh := cy - (cy - y)
	yl := y - yh
	e = float64(float64(xh*yh)-p) + float64(xh*yl) + float64(xl*yh) + float64(xl*yl)
	return p, e
}

// kpCube is a*a*a rounded once, so the result does not depend on how a
// platform evaluates the two products.
func kpCube(a float64) float64 {
	p, pe := twoProduct(a, a)
	h, he := twoProduct(p, a)
	return h + (he + float64(pe*a))
}

func absInt(a int) int {
	if a < 0 {
		return -a
	}
	return a
}

// clusters counts the clusters in items [a, b). An item holds a word's worth of them, but
// the limit on what the optimal breaker takes on is stated in characters.
func (sp *Shaped) clusters(a, b int) int {
	if a >= b {
		return 0
	}
	n := 0
	for _, g := range sp.glyphs[sp.items[a].g0:sp.items[b-1].g1] {
		if g.clen > 0 {
			n++
		}
	}
	return n
}
