package onepdf

import (
	"math"
	"sort"

	"recursiveai.org/go/onepdf/device"
)

// interpObserver watches an interpreter run: where each operator sits in the
// stream it came from and which streams are entered. Redaction reads the
// device calls an operator caused through its own device and decides, from
// the two together, what to rewrite.
type interpObserver interface {
	// beginStream is called when a content stream starts. src says what it is
	// (the zero value is page content).
	beginStream(s *stream, src streamSrc, data []byte)
	// endStream is called when the stream is finished; s.lastEnd is where its
	// last operator ended.
	endStream(s *stream)
	// beginOp is called before an operator runs: start is where its first
	// operand starts, kwEnd where the keyword ends.
	beginOp(s *stream, op string, start, kwEnd int)
	// endOp is called after the operator ran: end is where it ended, after
	// the data of an inline image.
	endOp(s *stream, end int)
	// problem reports something the observer cannot treat as readable.
	problem(msg string)
}

// What a content stream is, for an observer.
const (
	srcPage uint8 = iota
	srcForm
	srcType3
	srcPattern
	srcMask
)

// streamSrc says where the stream about to run came from.
type streamSrc struct {
	kind  uint8
	stm   *Stream // the form, glyph procedure, pattern cell or mask group
	group bool    // the form is a transparency group
}

// Geometry for the redaction tests, in default user space.

// redOverlapEps is how far a box may reach into an area without counting
// (points).
const redOverlapEps = 0.01

// redArea is one rectangle to clear, in default user space.
type redArea struct{ r device.Rect }

func redAxis(a0, a1, b0, b1 float64) bool {
	lo, hi := math.Max(a0, b0), math.Min(a1, b1)
	if hi-lo > redOverlapEps {
		return true
	}
	// A box with no extent on this axis (a hairline) counts when it lies inside the area's span.
	return a1-a0 <= redOverlapEps && a0 > b0 && a1 < b1
}

// meets reports whether b reaches into the area by more than the tolerance on both axes.
func (a redArea) meets(b device.Rect) bool {
	if b.X0 > b.X1 || b.Y0 > b.Y1 {
		return false
	}
	return redAxis(b.X0, b.X1, a.r.X0, a.r.X1) && redAxis(b.Y0, b.Y1, a.r.Y0, a.r.Y1)
}

// holds reports whether b lies wholly inside the area.
func (a redArea) holds(b device.Rect) bool {
	const e = 1e-6
	return b.X0 >= a.r.X0-e && b.X1 <= a.r.X1+e && b.Y0 >= a.r.Y0-e && b.Y1 <= a.r.Y1+e
}

// redBounds is the bounding box of the control points of p.
func redBounds(p *device.Path) device.Rect {
	r := device.EmptyRect
	first := true
	for _, pt := range p.Points {
		if math.IsNaN(pt.X) || math.IsNaN(pt.Y) {
			continue
		}
		if first {
			r = device.Rect{X0: pt.X, Y0: pt.Y, X1: pt.X, Y1: pt.Y}
			first = false
			continue
		}
		r.X0, r.X1 = math.Min(r.X0, pt.X), math.Max(r.X1, pt.X)
		r.Y0, r.Y1 = math.Min(r.Y0, pt.Y), math.Max(r.Y1, pt.Y)
	}
	return r
}

// redBox is a rectangle that may be empty, kept apart from device.Rect's
// empty convention so that a hairline still has a place.
func redUnion(a device.Rect, b device.Rect, haveA bool) device.Rect {
	if !haveA {
		return b
	}
	return device.Rect{X0: math.Min(a.X0, b.X0), Y0: math.Min(a.Y0, b.Y0), X1: math.Max(a.X1, b.X1), Y1: math.Max(a.Y1, b.Y1)}
}

// redTransform is Rect.Transform without the empty-rectangle rule.
func redTransform(r device.Rect, m device.Matrix) device.Rect {
	x0, y0 := m.Apply(r.X0, r.Y0)
	x1, y1 := m.Apply(r.X1, r.Y0)
	x2, y2 := m.Apply(r.X1, r.Y1)
	x3, y3 := m.Apply(r.X0, r.Y1)
	out := device.Rect{
		X0: math.Min(math.Min(x0, x1), math.Min(x2, x3)), Y0: math.Min(math.Min(y0, y1), math.Min(y2, y3)),
		X1: math.Max(math.Max(x0, x1), math.Max(x2, x3)), Y1: math.Max(math.Max(y0, y1), math.Max(y2, y3)),
	}
	if !out.IsFinite() {
		return device.InfiniteRect
	}
	return out
}

// redGlyphBox is the box of glyph i of run in default user space: the
// advance wide, from 0.2 em below the baseline to 0.9 em above, united with
// the control bounds of its outline (a vertical glyph also with its vertical
// advance).
func redGlyphBox(run *device.GlyphRun, i int, ctm device.Matrix) device.Rect {
	g := &run.Glyphs[i]
	w := g.Width
	x0, x1 := math.Min(0, w), math.Max(0, w)
	y0, y1 := -0.2, 0.9
	if run.Vertical {
		y0 = math.Min(y0, g.VY+g.W1)
		y1 = math.Max(y1, g.VY)
	}
	box := device.Rect{X0: x0, Y0: y0, X1: x1, Y1: y1}
	if g.Outline != nil && len(g.Outline.Points) > 0 {
		o := redBounds(g.Outline)
		box = redUnion(box, o, true)
	}
	return redTransform(box, run.GlyphMatrix(i, ctm))
}

// redAreaSet is the areas of one page ordered by left edge, with the running maximum of the right edges, so
// that a test against thousands of areas looks only at the ones near the box.
type redAreaSet struct {
	a     []redArea
	maxX1 []float64
}

func newRedAreaSet(list []redArea) *redAreaSet {
	a := append([]redArea(nil), list...)
	sort.SliceStable(a, func(i, j int) bool { return a[i].r.X0 < a[j].r.X0 })
	s := &redAreaSet{a: a, maxX1: make([]float64, len(a))}
	m := math.Inf(-1)
	for i := range a {
		m = math.Max(m, a[i].r.X1)
		s.maxX1[i] = m
	}
	return s
}

// each calls fn for the areas that b reaches into (as redArea.meets); fn returns false to stop.
func (s *redAreaSet) each(b device.Rect, fn func(redArea) bool) {
	hi := sort.Search(len(s.a), func(i int) bool { return s.a[i].r.X0 > b.X1 })
	for i := hi - 1; i >= 0; i-- {
		if s.maxX1[i] < b.X0-redOverlapEps {
			break
		}
		if s.a[i].meets(b) && !fn(s.a[i]) {
			return
		}
	}
}

// meets reports whether any area is reached into by b.
func (s *redAreaSet) meets(b device.Rect) bool {
	found := false
	s.each(b, func(redArea) bool { found = true; return false })
	return found
}

// holdsAny reports whether b lies wholly inside some area.
func (s *redAreaSet) holdsAny(b device.Rect) bool {
	const e = 1e-6
	hi := sort.Search(len(s.a), func(i int) bool { return s.a[i].r.X0 > b.X0+e })
	for i := hi - 1; i >= 0; i-- {
		if s.maxX1[i] < b.X1-e {
			break
		}
		if s.a[i].holds(b) {
			return true
		}
	}
	return false
}
