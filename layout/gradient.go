package layout

import (
	"fmt"
	"math"
)

// GradientKind is the shape of a [Gradient].
type GradientKind uint8

// Gradient kinds.
const (
	// GradientLinear runs along a line through the box's centre at Angle.
	GradientLinear GradientKind = iota
	// GradientRadial runs outwards from a centre.
	GradientRadial
)

// GradientStop is a colour at a position from 0 to 1 along the gradient. Layout
// has its own because its colours are 8-bit sRGB with optional gray or CMYK
// values, where the content builder's stop (onepdf.GradientStop) takes a
// [onepdf.GradientColor].
//
// A stop is an RGB colour by default. Set Gray (0 black to 1 white) or CMYK
// (each 0 to 1) instead for a stop in DeviceGray or DeviceCMYK; the stops of
// one gradient must all be in the same colour space (see [Gradient.Validate]).
// ColorAt blends the RGB values, and for gray and CMYK stops it uses the
// plain conversion to RGB.
type GradientStop struct {
	Pos   float64
	Color Color
	Gray  *float64
	CMYK  *[4]float64
}

// GradientReach says where position 1 of a radial gradient lies: the
// distance from the centre to the farthest corner (the zero value), the
// closest corner, the closest side or the farthest side of the box. Extent
// scales it.
type GradientReach uint8

// Radial gradient reaches.
const (
	ReachFarthestCorner GradientReach = iota
	ReachClosestCorner
	ReachClosestSide
	ReachFarthestSide
)

// Gradient is a smooth blend of colours that fills a box background.
//
// A linear gradient runs along Angle, in degrees clockwise from the
// direction left to right (0: left to right, 90: top to bottom). Position 0
// is where the line through the centre of the box touches the box's
// corner-most extent on the start side and position 1 the same on the other
// side, so the first and last colours reach the corners of the box exactly.
//
// A radial gradient is centred at (CenterX, CenterY), fractions of the box
// width and height (0 means the centre, 0.5 the middle: the zero value
// centres it; see [Gradient.Centre]); position 1 lies at Extent times the
// distance from the centre to the farthest corner (Extent 0 means 1).
//
// Stops must number at least two, lie in 0 to 1 and not decrease. Colours
// outside the first and last stop take those stops' colours.
type Gradient struct {
	Kind   GradientKind
	Angle  float64
	Stops  []GradientStop
	Center *[2]float64
	Extent float64
	// Reach picks the size position 1 stands for (see [GradientReach]).
	Reach GradientReach
	// Points, when set on a linear gradient, gives the axis explicitly as
	// (x0, y0, x1, y1), fractions of the box, instead of Angle.
	Points *[4]float64
}

// Centre returns the radial centre as fractions of the box, (0.5, 0.5) when
// Center is nil.
func (g *Gradient) Centre() (x, y float64) {
	if g.Center == nil {
		return 0.5, 0.5
	}
	return g.Center[0], g.Center[1]
}

func (s GradientStop) space() int {
	switch {
	case s.Gray != nil:
		return 1
	case s.CMYK != nil:
		return 4
	}
	return 3
}

// Validate reports why a gradient cannot be drawn, as an error wrapping
// [ErrInvalid], or nil.
func (g *Gradient) Validate() error {
	if len(g.Stops) < 2 {
		return fmt.Errorf("%w: a gradient needs at least two stops", ErrInvalid)
	}
	prev := 0.0
	space := g.Stops[0].space()
	for i, s := range g.Stops {
		if s.space() != space {
			return fmt.Errorf("%w: gradient stops are in different colour spaces", ErrInvalid)
		}
		if math.IsNaN(s.Pos) || s.Pos < 0 || s.Pos > 1 || s.Pos < prev {
			return fmt.Errorf("%w: gradient stop %d at %v is outside 0 to 1 or out of order", ErrInvalid, i, s.Pos)
		}
		prev = s.Pos
	}
	if math.IsNaN(g.Angle) || math.IsInf(g.Angle, 0) || math.IsNaN(g.Extent) || g.Extent < 0 || math.IsInf(g.Extent, 0) {
		return fmt.Errorf("%w: gradient angle or extent is not a finite number", ErrInvalid)
	}
	if g.Center != nil {
		for _, v := range g.Center {
			if math.IsNaN(v) || math.IsInf(v, 0) {
				return fmt.Errorf("%w: gradient centre is not a finite number", ErrInvalid)
			}
		}
	}
	return nil
}

// Axis returns the geometry of the gradient in a rectangle of size w by h,
// relative to its top-left corner: for a linear gradient the start and end
// points of position 0 and 1, for a radial one the centre and the radius of
// position 1 (x1, y1 are then the centre and r0 = 0 is not used).
func (g *Gradient) Axis(w, h float64) (x0, y0, x1, y1 float64) {
	if g.Kind == GradientRadial {
		cx, cy := g.Centre()
		x0, y0 = float64(cx*w), float64(cy*h)
		fx, fy := max(x0, w-x0), max(y0, h-y0)
		nx, ny := min(x0, w-x0), min(y0, h-y0)
		far := math.Sqrt(float64(fx*fx) + float64(fy*fy))
		switch g.Reach {
		case ReachClosestCorner:
			far = math.Sqrt(float64(nx*nx) + float64(ny*ny))
		case ReachClosestSide:
			far = min(nx, ny)
		case ReachFarthestSide:
			far = max(fx, fy)
		}
		ext := g.Extent
		if ext == 0 {
			ext = 1
		}
		return x0, y0, far * ext, 0
	}
	if g.Points != nil {
		return g.Points[0] * w, g.Points[1] * h, g.Points[2] * w, g.Points[3] * h
	}
	a := float64(g.Angle*math.Pi) / 180
	dx, dy := math.Cos(a), math.Sin(a)
	// Half the extent of the box along the axis.
	half := (math.Abs(float64(dx*w)) + math.Abs(float64(dy*h))) / 2
	cx, cy := float64(w/2), float64(h/2)
	ox, oy := float64(dx*half), float64(dy*half)
	return cx - ox, cy - oy, cx + ox, cy + oy
}

// ColorAt returns the gradient's colour at position t (0 to 1), blending
// between the stops in 8-bit sRGB, rounding to nearest.
func (g *Gradient) ColorAt(t float64) Color {
	s := g.Stops
	if len(s) == 0 {
		return Color{}
	}
	if t <= s[0].Pos {
		return s[0].Color
	}
	for i := 1; i < len(s); i++ {
		if t <= s[i].Pos {
			span := s[i].Pos - s[i-1].Pos
			if span <= 0 {
				return s[i].Color
			}
			f := (t - s[i-1].Pos) / span
			mix := func(a, b uint8) uint8 {
				return uint8(math.Round(float64(a) + float64(float64(float64(b)-float64(a))*f)))
			}
			return Color{mix(s[i-1].Color.R, s[i].Color.R), mix(s[i-1].Color.G, s[i].Color.G), mix(s[i-1].Color.B, s[i].Color.B)}
		}
	}
	return s[len(s)-1].Color
}
