package layout

import (
	"fmt"
	"math"
	"recursiveai.org/go/onepdf/device"
)

// ShowOnce shows its child the first time it is laid out in a place that
// repeats and hides it on every repeat. Layout is stateless: "first" is the
// first page of a section for a header, footer, background or foreground,
// and the piece that starts the table for a table's header and footer rows.
// Anywhere else nothing repeats and the child is shown.
//
// Hidden content takes no space (a column adds no spacing around it), draws
// nothing and writes no structure.
type ShowOnce struct{ Child Element }

// SkipOnce is the opposite of [ShowOnce]: the child is hidden the first time
// and shown on every repeat. Where nothing repeats it is hidden.
type SkipOnce struct{ Child Element }

// ShowIf shows its child when Cond returns true for the page the child
// starts on. A paragraph or other element that splits is one showing: the
// condition is asked once, where the element starts. A nil Cond shows the
// child.
type ShowIf struct {
	Cond  func(PageInfo) bool
	Child Element
}

func hidden() Result { return Result{Status: Complete, skip: true} }

// Layout implements [Element].
func (s ShowOnce) Layout(ctx *Context, c Constraint) Result {
	if ctx.repeat {
		return hidden()
	}
	return ctx.Layout("ShowOnce", -1, s.Child, c)
}

// MinMax implements [MinMaxer].
func (s ShowOnce) MinMax(ctx *Context) (float64, float64) {
	if ctx.repeat {
		return 0, 0
	}
	return ctx.minMax("ShowOnce", -1, s.Child)
}

// Layout implements [Element].
func (s SkipOnce) Layout(ctx *Context, c Constraint) Result {
	if !ctx.repeat {
		return hidden()
	}
	return ctx.Layout("SkipOnce", -1, s.Child, c)
}

// MinMax implements [MinMaxer].
func (s SkipOnce) MinMax(ctx *Context) (float64, float64) {
	if !ctx.repeat {
		return 0, 0
	}
	return ctx.minMax("SkipOnce", -1, s.Child)
}

func (s ShowIf) shown(ctx *Context) bool { return s.Cond == nil || s.Cond(ctx.page) }

// Layout implements [Element].
func (s ShowIf) Layout(ctx *Context, c Constraint) Result {
	if !s.shown(ctx) {
		return hidden()
	}
	return ctx.Layout("ShowIf", -1, s.Child, c)
}

// MinMax implements [MinMaxer].
func (s ShowIf) MinMax(ctx *Context) (float64, float64) {
	if !s.shown(ctx) {
		return 0, 0
	}
	return ctx.minMax("ShowIf", -1, s.Child)
}

// Shrink makes its box no larger than its child: the child is laid out in at
// most its widest unbroken width (or the room offered, if less), so a border
// and padding around short text hug it. A child that splits keeps that width
// on every page. Put Shrink outside the decoration that should hug the
// content.
type Shrink struct {
	Child Element

	w float64 // width fixed by the first piece
}

// Layout implements [Element].
func (s Shrink) Layout(ctx *Context, c Constraint) Result {
	w := s.w
	if w == 0 {
		_, mx := ctx.minMax("Shrink", -1, s.Child)
		w = mx
		if finite(c.W) {
			w = min(w, c.W)
		}
		if !finite(w) {
			w = c.W
		}
	}
	r := ctx.Layout("Shrink", -1, s.Child, Constraint{W: w, H: c.H, AtTop: c.AtTop})
	if r.Next != nil {
		r.Next = Shrink{Child: r.Next, w: w}
	}
	if r.Status != NoFit {
		r.W = min(r.W, w)
	}
	return r
}

// MinMax implements [MinMaxer].
func (s Shrink) MinMax(ctx *Context) (float64, float64) { return ctx.minMax("Shrink", -1, s.Child) }
func (s Shrink) keepWithNext() bool                     { return isKeepWithNext(s.Child) }

// UnconstrainedSpace says what an [Unconstrained] element reserves.
type UnconstrainedSpace uint8

// Unconstrained spaces.
const (
	// ReserveNothing reserves nothing: siblings are placed as if the element
	// were absent.
	ReserveNothing UnconstrainedSpace = iota
	// ReserveOffered reserves the width offered and the child's height (at
	// most the height offered).
	ReserveOffered
)

// Unconstrained lays its child out as if the room were unlimited: it keeps
// its natural size, is drawn from the top-left corner of its place, may
// overflow the parent and is not clipped. A page break inside it is an
// error.
type Unconstrained struct {
	Child Element
	Space UnconstrainedSpace
}

// Layout implements [Element].
func (u Unconstrained) Layout(ctx *Context, c Constraint) Result {
	r := ctx.Layout("Unconstrained", -1, u.Child, Constraint{W: inf, H: inf, AtTop: true})
	if r.Status == NoFit {
		return r
	}
	if r.Status != Complete {
		noSplit(ctx, "Unconstrained", c.W)
		return Result{Status: NoFit}
	}
	node := &Node{W: r.W, H: r.H, Name: "Unconstrained"}
	if r.Node != nil {
		node.Children = []*Node{r.Node}
	}
	if u.Space == ReserveOffered {
		w, h := r.W, r.H
		if finite(c.W) {
			w = c.W
		}
		if finite(c.H) {
			h = min(h, c.H)
		}
		return Result{Status: Complete, W: w, H: h, Node: node}
	}
	return Result{Status: Complete, Node: node, skipSpace: true}
}

// MinMax implements [MinMaxer].
func (u Unconstrained) MinMax(ctx *Context) (float64, float64) {
	if u.Space == ReserveOffered {
		return ctx.minMax("Unconstrained", -1, u.Child)
	}
	return 0, 0
}

// ScaleToFit scales its child down, uniformly, until it fits the room
// offered, and never up. A child that already fits is laid out exactly as
// without the wrapper. The child is first laid out at its natural size (as
// wide as the room offered, as tall as it needs, no page break inside); if it
// is too wide or too tall it is laid out again at a smaller scale in a room
// wider and taller by the same factor, so text reflows as it would at that
// scale, and the largest scale that fits is found by bisection. A child that
// fills whatever width it is offered (an image fit to width) cannot get
// smaller that way, so it is scaled after the first layout instead.
//
// In flowing content a child too tall for what is left of a page moves to
// the next page first and is scaled to the height only on an empty page; one
// too wide is scaled wherever it sits. When even MinScale does not fit, layout
// fails with an [OverflowError] (or moves on to the next page).
type ScaleToFit struct {
	Child Element
	// MinScale is the smallest scale tried; 0 means 0.05.
	MinScale float64
}

// Layout implements [Element].
func (s ScaleToFit) Layout(ctx *Context, c Constraint) Result {
	min0 := s.MinScale
	if min0 <= 0 {
		min0 = 0.05
	}
	if min0 > 1 || math.IsNaN(min0) {
		ctx.Fail(fmt.Errorf("%w: ScaleToFit minimum scale %g", ErrInvalid, s.MinScale))
		return Result{Status: NoFit}
	}
	natural := ctx.Layout("ScaleToFit", -1, s.Child, Constraint{W: c.W, H: inf, AtTop: true})
	if natural.Status == NoFit {
		return natural
	}
	if natural.Status != Complete {
		noSplit(ctx, "ScaleToFit", c.W)
		return Result{Status: NoFit}
	}
	tooWide := finite(c.W) && natural.W > c.W+fitEps
	tooTall := finite(c.H) && natural.H > c.H+fitEps
	if !tooWide && !tooTall {
		return ctx.Layout("ScaleToFit", -1, s.Child, c)
	}
	if tooTall && !tooWide && !c.AtTop {
		return Result{Status: NoFit}
	}
	fits := func(r Result, sc float64) bool {
		return r.Status == Complete && (!finite(c.W) || float64(r.W*sc) <= c.W+fitEps) && (!finite(c.H) || float64(r.H*sc) <= c.H+fitEps)
	}
	try := func(sc float64) (Result, bool) {
		r := ctx.Layout("ScaleToFit", -1, s.Child, Constraint{W: c.W / sc, H: inf, AtTop: true})
		return r, ctx.Err() == nil && fits(r, sc)
	}
	var best Result
	bestScale := 0.0
	if r, ok := try(min0); ok {
		lo, hi := min0, 1.0
		best, bestScale = r, lo
		for i := 0; i < 24 && hi-lo > 1e-4; i++ {
			mid := (lo + hi) / 2
			if r, ok := try(mid); ok {
				lo, best, bestScale = mid, r, mid
			} else {
				hi = mid
			}
		}
	} else if ctx.Err() != nil {
		return Result{Status: NoFit}
	} else {
		// A child that fills its width: scale the natural layout.
		sc := 1.0
		if finite(c.W) {
			sc = min(sc, c.W/natural.W)
		}
		if finite(c.H) {
			sc = min(sc, c.H/natural.H)
		}
		if sc >= min0 {
			best, bestScale = natural, sc
		}
	}
	if bestScale == 0 {
		if c.AtTop {
			ctx.Overflow(c, natural.W*min0, natural.H*min0)
		}
		return Result{Status: NoFit}
	}
	m := device.Matrix{A: bestScale, D: bestScale}
	node := &Node{W: best.W, H: best.H, Transform: &m, Name: "ScaleToFit"}
	if best.Node != nil {
		node.Children = []*Node{best.Node}
	}
	return Result{Status: Complete, W: best.W * bestScale, H: best.H * bestScale, Node: node}
}

// MinMax implements [MinMaxer]. It reports the child's own widths: scaling
// can always make the element narrower.
func (s ScaleToFit) MinMax(ctx *Context) (float64, float64) {
	_, mx := ctx.minMax("ScaleToFit", -1, s.Child)
	return 0, mx
}

// WithStyle sets the text style its child's text starts from: fields the
// style leaves at their zero value keep what the document's default style (or
// an enclosing WithStyle) sets, and text that sets a field itself keeps its
// own. It changes no geometry of its own.
type WithStyle struct {
	Style TextStyle
	Child Element
}

// Layout implements [Element].
func (w WithStyle) Layout(ctx *Context, c Constraint) Result {
	old := ctx.Engine.Defaults
	ctx.Engine.Defaults = old.merge(&w.Style)
	r := ctx.Layout("WithStyle", -1, w.Child, c)
	ctx.Engine.Defaults = old
	if r.Next != nil {
		r.Next = WithStyle{Style: w.Style, Child: r.Next}
	}
	return r
}

// MinMax implements [MinMaxer].
func (w WithStyle) MinMax(ctx *Context) (float64, float64) {
	old := ctx.Engine.Defaults
	ctx.Engine.Defaults = old.merge(&w.Style)
	mn, mx := ctx.minMax("WithStyle", -1, w.Child)
	ctx.Engine.Defaults = old
	return mn, mx
}
func (w WithStyle) keepWithNext() bool { return isKeepWithNext(w.Child) }
