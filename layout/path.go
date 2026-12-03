package layout

import "math"

// Point is a position in points.
type Point struct{ X, Y float64 }

// PathOp is one drawing operation of a [Path].
type PathOp uint8

// Path operations. MoveTo and LineTo take one point from Path.Pts, CubicTo
// three (two control points and the end) and Close none.
const (
	MoveTo PathOp = iota
	LineTo
	CubicTo
	Close
)

// Path is a sequence of subpaths made of lines and cubic curves, in the
// coordinates of the canvas call that receives it.
type Path struct {
	Ops []PathOp
	Pts []Point
}

// MoveTo starts a new subpath.
func (p *Path) MoveTo(x, y float64) {
	p.Ops = append(p.Ops, MoveTo)
	p.Pts = append(p.Pts, Point{x, y})
}

// LineTo adds a line to (x, y).
func (p *Path) LineTo(x, y float64) {
	p.Ops = append(p.Ops, LineTo)
	p.Pts = append(p.Pts, Point{x, y})
}

// CubicTo adds a cubic Bezier curve.
func (p *Path) CubicTo(x1, y1, x2, y2, x, y float64) {
	p.Ops = append(p.Ops, CubicTo)
	p.Pts = append(p.Pts, Point{x1, y1}, Point{x2, y2}, Point{x, y})
}

// Close closes the current subpath.
func (p *Path) Close() { p.Ops = append(p.Ops, Close) }

// Transform returns the path mapped through m.
func (p *Path) Transform(m Matrix) *Path {
	q := &Path{Ops: append([]PathOp(nil), p.Ops...), Pts: make([]Point, len(p.Pts))}
	for i, pt := range p.Pts {
		q.Pts[i].X, q.Pts[i].Y = m.Apply(pt.X, pt.Y)
	}
	return q
}

// Bounds returns the box that holds every point of the path, control points
// included, and false for an empty path.
func (p *Path) Bounds() (Rect, bool) {
	if len(p.Pts) == 0 {
		return Rect{}, false
	}
	x0, y0, x1, y1 := math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)
	for _, pt := range p.Pts {
		x0, y0 = min(x0, pt.X), min(y0, pt.Y)
		x1, y1 = max(x1, pt.X), max(y1, pt.Y)
	}
	return Rect{X: x0, Y: y0, W: x1 - x0, H: y1 - y0}, true
}

// Line caps and joins of a [PathStyle].
const (
	CapButt uint8 = iota
	CapRound
	CapSquare
)

// Line joins.
const (
	JoinMiter uint8 = iota
	JoinRound
	JoinBevel
)

// PathStyle says how [Canvas.DrawPath] paints a path: filled with Fill when
// set (by the non-zero rule, or even-odd with EvenOdd), then stroked with
// Stroke when set. Width is the stroke width, Dash the dash lengths (on, off,
// ...) starting DashPhase into the pattern, and MiterLimit the miter limit
// (0 means 4).
type PathStyle struct {
	Fill       *Color
	Stroke     *Color
	EvenOdd    bool
	Width      float64
	Cap, Join  uint8
	MiterLimit float64
	Dash       []float64
	DashPhase  float64
}
