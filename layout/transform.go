package layout

import (
	"errors"
	"fmt"
	"math"
	"recursiveai.org/go/onepdf/device"
)

// errNoSplit is recorded when an element that cannot split over pages is
// asked to.
var errNoSplit = errors.New("layout: element cannot be split over pages")

// noSplit records the refusal of an element whose content asks for a page
// break; w is the width the element was offered.
func noSplit(ctx *Context, what string, w float64) {
	ctx.Fail(&OverflowError{Path: ctx.pathString(), AvailW: w, AvailH: inf, NeedW: math.NaN(), NeedH: math.NaN(),
		Reason: fmt.Errorf("%s: content inside it needs a page break: %w", what, errNoSplit)})
}

// Rotate turns its child by Degrees clockwise. The element's box is the
// bounding box of the turned child. The child is laid out in an unbounded
// height and never splits; for a quarter turn the width it is offered is the
// height available, so put a fixed-width [Box] inside. Links and anchors
// inside are not recorded (the engine reports their boxes only for
// unrotated content).
type Rotate struct {
	Degrees float64
	Child   Element
}

// Layout implements [Element].
func (r Rotate) Layout(ctx *Context, c Constraint) Result {
	rad := r.Degrees * math.Pi / 180
	cos, sin := math.Cos(rad), math.Sin(rad)
	quarter := math.Abs(float64(math.Round(r.Degrees/90)*90)-r.Degrees) < 1e-9 && int(math.Round(math.Abs(r.Degrees)/90))%2 == 1
	offW := c.W
	if quarter {
		offW = c.H
	}
	res := ctx.Layout("Rotate", -1, r.Child, Constraint{W: offW, H: inf, AtTop: true})
	if res.Status == NoFit {
		return res
	}
	if res.Status != Complete {
		noSplit(ctx, "Rotate", c.W)
		return Result{Status: NoFit}
	}
	cw, ch := res.W, res.H
	if !finite(cw) {
		cw = 0
	}
	// Corners of the turned child.
	m := device.Matrix{A: cos, B: sin, C: -sin, D: cos}
	minx, miny, maxx, maxy := math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)
	for _, p := range [4][2]float64{{0, 0}, {cw, 0}, {0, ch}, {cw, ch}} {
		x, y := m.Apply(p[0], p[1])
		minx, miny, maxx, maxy = min(minx, x), min(miny, y), max(maxx, x), max(maxy, y)
	}
	w, h := maxx-minx, maxy-miny
	if finite(c.H) && h > c.H+fitEps {
		if c.AtTop {
			ctx.Overflow(c, w, h)
		}
		return Result{Status: NoFit}
	}
	m.E, m.F = -minx, -miny
	node := &Node{W: w, H: h, Transform: &m, Name: "Rotate"}
	if res.Node != nil {
		node.Children = []*Node{res.Node}
	}
	node.W, node.H = cw, ch // local frame: the transform maps it into the box
	return Result{Status: Complete, W: w, H: h, Node: node}
}

// MinMax implements [MinMaxer].
func (r Rotate) MinMax(ctx *Context) (float64, float64) {
	res := ctx.Layout("Rotate", -1, r, Constraint{W: inf, H: inf, AtTop: true})
	return res.W, res.W
}

// Scale scales its child by SX horizontally and SY vertically (SY 0 means
// SX). The element's box is the scaled box; the child is laid out in the
// offered room divided by the scale and never splits.
type Scale struct {
	SX, SY float64
	Child  Element
}

// Layout implements [Element].
func (s Scale) Layout(ctx *Context, c Constraint) Result {
	sx, sy := s.SX, s.SY
	if sy == 0 {
		sy = sx
	}
	if sx == 0 || math.IsNaN(sx) || math.IsNaN(sy) || math.IsInf(sx, 0) || math.IsInf(sy, 0) {
		ctx.Fail(fmt.Errorf("%w: scale %g x %g", ErrInvalid, sx, sy))
		return Result{Status: NoFit}
	}
	res := ctx.Layout("Scale", -1, s.Child, Constraint{W: c.W / math.Abs(sx), H: c.H / math.Abs(sy), AtTop: c.AtTop})
	if res.Status == NoFit {
		return res
	}
	if res.Status != Complete {
		noSplit(ctx, "Scale", c.W)
		return Result{Status: NoFit}
	}
	w, h := res.W*math.Abs(sx), res.H*math.Abs(sy)
	m := device.Matrix{A: sx, D: sy}
	if sx < 0 {
		m.E = res.W * -sx
	}
	if sy < 0 {
		m.F = res.H * -sy
	}
	node := &Node{W: res.W, H: res.H, Transform: &m, Name: "Scale"}
	if res.Node != nil {
		node.Children = []*Node{res.Node}
	}
	return Result{Status: Complete, W: w, H: h, Node: node}
}

// MinMax implements [MinMaxer].
func (s Scale) MinMax(ctx *Context) (float64, float64) {
	sx := math.Abs(s.SX)
	mn, mx := ctx.minMax("Scale", -1, s.Child)
	return mn * sx, mx * sx
}

// Translate moves the drawing of its child by (DX, DY) points without
// changing the room it takes. The child splits as usual.
type Translate struct {
	DX, DY float64
	Child  Element
}

// Layout implements [Element].
func (t Translate) Layout(ctx *Context, c Constraint) Result {
	res := ctx.Layout("Translate", -1, t.Child, c)
	if res.Node != nil {
		dx := t.DX
		if ctx.Direction() == RTL && finite(c.W) {
			// DX is a distance towards the end of the line: in right-to-left
			// content the child is mirrored inside the room offered.
			dx = c.W - res.W - t.DX
		} else if ctx.Direction() == RTL {
			dx = -dx
		}
		res.Node = &Node{W: res.W, H: res.H, Children: []*Node{res.Node}, Name: "Translate", X: dx, Y: t.DY}
	}
	if res.Next != nil {
		res.Next = Translate{t.DX, t.DY, res.Next}
	}
	return res
}

// MinMax implements [MinMaxer].
func (t Translate) MinMax(ctx *Context) (float64, float64) {
	return ctx.minMax("Translate", -1, t.Child)
}
func (t Translate) keepWithNext() bool { return isKeepWithNext(t.Child) }
