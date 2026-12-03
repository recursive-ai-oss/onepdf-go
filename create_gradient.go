package onepdf

import (
	"fmt"
	"math"
)

// GradientColor is a colour in one of the device colour spaces, for the stops
// of a Gradient.
type GradientColor struct {
	space int // 1 gray, 3 rgb, 4 cmyk
	v     [4]float64
}

// GrayColor is a DeviceGray colour, 0 (black) to 1 (white).
func GrayColor(g float64) GradientColor { return GradientColor{space: 1, v: [4]float64{g}} }

// RGBColor is a DeviceRGB colour.
func RGBColor(r, g, b float64) GradientColor { return GradientColor{space: 3, v: [4]float64{r, g, b}} }

// CMYKColor is a DeviceCMYK colour.
func CMYKColor(c, m, y, k float64) GradientColor {
	return GradientColor{space: 4, v: [4]float64{c, m, y, k}}
}

func (c GradientColor) spaceName() Name {
	switch c.space {
	case 1:
		return "DeviceGray"
	case 3:
		return "DeviceRGB"
	}
	return "DeviceCMYK"
}

func (c GradientColor) array() *Array {
	a := NewArray()
	for i := 0; i < c.space; i++ {
		a.Append(Real(roundContent(clamp01c(c.v[i]))))
	}
	return a
}

// roundContent rounds to the four decimals the content writer uses.
func roundContent(v float64) float64 { return math.Round(v*1e4) / 1e4 }

// GradientStop is a colour at a position along a gradient, 0 at the start and
// 1 at the end.
type GradientStop struct {
	Position float64
	Color    GradientColor
}

// Gradient is a smooth colour transition, painted over the current clipping
// region with ContentBuilder.PaintGradient (the sh operator, ISO 32000-2
// 8.7.4.2). A Gradient is immutable and may be used by any number of
// builders. Make one with NewAxialGradient or NewRadialGradient.
type Gradient struct {
	radial       bool
	coords       []float64
	stops        []GradientStop
	extendStart  bool
	extendEnd    bool
	fn           Object
	spaceNameVal Name
}

// GradientOption changes how a gradient is made.
type GradientOption func(*Gradient)

// GradientExtend says whether the end colours continue past the start and the
// end of the axis, or past the circles of a radial gradient. Both default to
// true.
func GradientExtend(start, end bool) GradientOption {
	return func(g *Gradient) { g.extendStart, g.extendEnd = start, end }
}

// NewAxialGradient makes a gradient along the line from (x0, y0) to (x1, y1).
// Coordinates are in the user space current where the gradient is painted.
//
// The stops must be at least two, in one colour space, with positions from 0
// to 1 that do not decrease; the colour before the first and after the last
// is held, and two stops at one position make a hard edge. Two stops become
// one exponential function (type 2), more become a stitching function
// (type 3). Anything else is ErrArgument.
func NewAxialGradient(x0, y0, x1, y1 float64, stops []GradientStop, opts ...GradientOption) (*Gradient, error) {
	return newGradient(false, []float64{x0, y0, x1, y1}, stops, opts)
}

// NewRadialGradient makes a gradient between the circle at (x0, y0) of radius
// r0 and the circle at (x1, y1) of radius r1. The radii cannot be negative.
// Stops and options are as for NewAxialGradient.
func NewRadialGradient(x0, y0, r0, x1, y1, r1 float64, stops []GradientStop, opts ...GradientOption) (*Gradient, error) {
	if r0 < 0 || r1 < 0 {
		return nil, argErr("a gradient radius cannot be negative")
	}
	return newGradient(true, []float64{x0, y0, r0, x1, y1, r1}, stops, opts)
}

func newGradient(radial bool, coords []float64, stops []GradientStop, opts []GradientOption) (*Gradient, error) {
	g := &Gradient{radial: radial, coords: coords, stops: append([]GradientStop(nil), stops...), extendStart: true, extendEnd: true}
	for _, o := range opts {
		if o != nil {
			o(g)
		}
	}
	if !contentFinite(coords...) {
		return nil, argErr("a gradient coordinate is not a finite number")
	}
	if len(stops) < 2 {
		return nil, argErr("a gradient needs at least two stops")
	}
	prev := -1.0
	for i, s := range stops {
		if !(s.Position >= 0 && s.Position <= 1) {
			return nil, argErr("stop %d: the position %v is not between 0 and 1", i, s.Position)
		}
		if s.Position < prev {
			return nil, argErr("stop %d: positions must not decrease", i)
		}
		prev = s.Position
		if s.Color.space != stops[0].Color.space || s.Color.space == 0 {
			return nil, argErr("stop %d: all stops must be in one colour space", i)
		}
		if !contentFinite(s.Color.v[:]...) {
			return nil, argErr("stop %d: a colour component is not finite", i)
		}
	}
	g.spaceNameVal = stops[0].Color.spaceName()
	g.fn = gradientFunction(g.stops)
	return g, nil
}

// gradientFunction builds the colour function over [0 1] of the stops: held
// colours before the first and after the last stop, hard edges at repeated
// positions.
func gradientFunction(stops []GradientStop) Object {
	list := append([]GradientStop(nil), stops...)
	if list[0].Position > 0 {
		list = append([]GradientStop{{Position: 0, Color: list[0].Color}}, list...)
	}
	if last := list[len(list)-1]; last.Position < 1 {
		list = append(list, GradientStop{Position: 1, Color: last.Color})
	}
	exp := func(a, b GradientColor) *Dict {
		d := NewDict()
		d.Set("FunctionType", Int(2))
		d.Set("Domain", NewArray(Int(0), Int(1)))
		d.Set("C0", a.array())
		d.Set("C1", b.array())
		d.Set("N", Int(1))
		return d
	}
	if len(list) == 2 {
		return exp(list[0].Color, list[1].Color)
	}
	fns, bounds, enc := NewArray(), NewArray(), NewArray()
	for i := 0; i+1 < len(list); i++ {
		if list[i+1].Position == list[i].Position {
			continue // a hard edge: the neighbours meet at the position
		}
		if fns.Len() > 0 {
			bounds.Append(Real(roundContent(list[i].Position)))
		}
		fns.Append(exp(list[i].Color, list[i+1].Color))
		enc.Append(Int(0))
		enc.Append(Int(1))
	}
	if fns.Len() == 1 {
		return fns.Get(0)
	}
	d := NewDict()
	d.Set("FunctionType", Int(3))
	d.Set("Domain", NewArray(Int(0), Int(1)))
	d.Set("Functions", fns)
	d.Set("Bounds", bounds)
	d.Set("Encode", enc)
	return d
}

// shading is the shading dictionary of the gradient.
func (g *Gradient) shading() *Dict {
	d := NewDict()
	if g.radial {
		d.Set("ShadingType", Int(3))
	} else {
		d.Set("ShadingType", Int(2))
	}
	d.Set("ColorSpace", g.spaceNameVal)
	c := NewArray()
	for _, v := range g.coords {
		c.Append(Real(roundContent(v)))
	}
	d.Set("Coords", c)
	d.Set("Function", g.fn)
	d.Set("Extend", NewArray(Bool(g.extendStart), Bool(g.extendEnd)))
	return d
}

// PaintGradient paints the gradient over the whole current clipping region
// (the sh operator). The current fill opacity applies. To fill a shape,
// clip to it first.
func (b *ContentBuilder) PaintGradient(g *Gradient) {
	if !b.ok() {
		return
	}
	if g == nil {
		b.fail(argErr("nil gradient"))
		return
	}
	name := b.resource("Shading", g.shading(), fmt.Sprintf("%p", g))
	b.w.name(name)
	b.w.op("sh")
}

// FillRectangle fills the rectangle at (x, y) with the gradient: it clips to
// the rectangle and paints the gradient, inside a Save and Restore.
func (b *ContentBuilder) FillRectangle(x, y, width, height float64, g *Gradient) {
	if !b.okNums(x, y, width, height) {
		return
	}
	b.Save()
	b.Rectangle(x, y, width, height)
	b.Clip()
	b.PaintGradient(g)
	b.Restore()
}
