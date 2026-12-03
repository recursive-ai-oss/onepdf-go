package device

import "math"

// Point is a position in whatever space the surrounding call states.
type Point struct{ X, Y float64 }

// Matrix is a PDF affine transform [a b c d e f] (ISO 32000-2 8.3.4). A point
// maps as x' = a*x + c*y + e, y' = b*x + d*y + f. The zero value maps every
// point to the origin; use [Identity] for "no change".
//
// Every product is wrapped in an explicit float64 conversion, which forbids
// fused multiply-add, so results are identical on every platform.
type Matrix struct{ A, B, C, D, E, F float64 }

// Identity is the matrix that changes nothing.
var Identity = Matrix{1, 0, 0, 1, 0, 0}

// Translate returns a translation by (tx, ty).
func Translate(tx, ty float64) Matrix { return Matrix{1, 0, 0, 1, tx, ty} }

// Scale returns a scale by (sx, sy).
func Scale(sx, sy float64) Matrix { return Matrix{sx, 0, 0, sy, 0, 0} }

// Mul returns the transform that applies m first and n second (the PDF
// convention: the matrix product m × n of row vectors).
func (m Matrix) Mul(n Matrix) Matrix {
	return Matrix{
		A: float64(m.A*n.A) + float64(m.B*n.C),
		B: float64(m.A*n.B) + float64(m.B*n.D),
		C: float64(m.C*n.A) + float64(m.D*n.C),
		D: float64(m.C*n.B) + float64(m.D*n.D),
		E: float64(m.E*n.A) + float64(m.F*n.C) + n.E,
		F: float64(m.E*n.B) + float64(m.F*n.D) + n.F,
	}
}

// Apply maps the point (x, y).
func (m Matrix) Apply(x, y float64) (float64, float64) {
	return float64(m.A*x) + float64(m.C*y) + m.E, float64(m.B*x) + float64(m.D*y) + m.F
}

// ApplyPoint maps p.
func (m Matrix) ApplyPoint(p Point) Point {
	x, y := m.Apply(p.X, p.Y)
	return Point{x, y}
}

// Det is the determinant a*d - b*c.
func (m Matrix) Det() float64 { return float64(m.A*m.D) - float64(m.B*m.C) }

// Invert returns the inverse transform. ok is false, and the result is the
// zero matrix, when m is singular or not finite.
func (m Matrix) Invert() (inv Matrix, ok bool) {
	d := m.Det()
	if d == 0 || math.IsNaN(d) || math.IsInf(d, 0) {
		return Matrix{}, false
	}
	a, b, c, dd := m.D/d, -m.B/d, -m.C/d, m.A/d
	e := -(float64(m.E*a) + float64(m.F*c))
	f := -(float64(m.E*b) + float64(m.F*dd))
	r := Matrix{a, b, c, dd, e, f}
	if !r.IsFinite() {
		return Matrix{}, false
	}
	return r, true
}

// IsFinite reports whether every entry is finite.
func (m Matrix) IsFinite() bool {
	for _, v := range [6]float64{m.A, m.B, m.C, m.D, m.E, m.F} {
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return false
		}
	}
	return true
}

// ScaleFactor is the geometric mean scale, sqrt(|det|): the factor by which
// the matrix scales lengths on average.
func (m Matrix) ScaleFactor() float64 { return math.Sqrt(math.Abs(m.Det())) }

// Rect is an axis-aligned box with X0 <= X1 and Y0 <= Y1 for a non-empty
// box. The PDF box order "left bottom right top" is X0 Y0 X1 Y1; in device
// space y grows downward, so Y0 is then the top edge.
//
// A Rect with X1 < X0 or Y1 < Y0 is empty. [EmptyRect] is the identity of
// [Rect.Union]; a zero-width or zero-height rectangle is not empty, so a
// hairline still has bounds. The zero value is the degenerate box at the
// origin.
type Rect struct{ X0, Y0, X1, Y1 float64 }

// EmptyRect is the empty box: the identity of Union and an annihilator of
// Intersect.
var EmptyRect = Rect{math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)}

// InfiniteRect covers every point. Items whose extent is unbounded (a
// shading painted over the whole clip) report it.
var InfiniteRect = Rect{math.Inf(-1), math.Inf(-1), math.Inf(1), math.Inf(1)}

// Empty reports whether r is inverted. A rectangle with a NaN edge is not
// empty: callers cull only on proof, so unknown extents stay visible.
func (r Rect) Empty() bool { return r.X1 < r.X0 || r.Y1 < r.Y0 }

// Width is X1 - X0.
func (r Rect) Width() float64 { return r.X1 - r.X0 }

// Height is Y1 - Y0.
func (r Rect) Height() float64 { return r.Y1 - r.Y0 }

// IsFinite reports whether all four edges are finite.
func (r Rect) IsFinite() bool {
	for _, v := range [4]float64{r.X0, r.Y0, r.X1, r.Y1} {
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return false
		}
	}
	return true
}

// Union is the smallest box holding both; an empty operand is ignored.
func (r Rect) Union(o Rect) Rect {
	if r.Empty() {
		return o
	}
	if o.Empty() {
		return r
	}
	return Rect{math.Min(r.X0, o.X0), math.Min(r.Y0, o.Y0), math.Max(r.X1, o.X1), math.Max(r.Y1, o.Y1)}
}

// Intersect is the overlap of the two boxes, or [EmptyRect] when they are
// disjoint.
func (r Rect) Intersect(o Rect) Rect {
	if !r.Intersects(o) {
		return EmptyRect
	}
	return Rect{math.Max(r.X0, o.X0), math.Max(r.Y0, o.Y0), math.Min(r.X1, o.X1), math.Min(r.Y1, o.Y1)}
}

// Intersects reports whether the boxes share a point. Touching edges count,
// so a hairline on a tile border is drawn by both tiles. It is false only
// when disjointness is certain: a NaN edge never culls.
func (r Rect) Intersects(o Rect) bool {
	if r.Empty() || o.Empty() {
		return false
	}
	disjoint := r.X1 < o.X0 || o.X1 < r.X0 || r.Y1 < o.Y0 || o.Y1 < r.Y0
	return !disjoint
}

// Inflate grows every edge outward by d (inward when d is negative; the
// result may then be empty).
func (r Rect) Inflate(d float64) Rect {
	if r.Empty() {
		return r
	}
	return Rect{r.X0 - d, r.Y0 - d, r.X1 + d, r.Y1 + d}
}

// Contains reports whether the point lies inside or on the edge.
func (r Rect) Contains(x, y float64) bool {
	return x >= r.X0 && x <= r.X1 && y >= r.Y0 && y <= r.Y1
}

// Transform returns the bounding box of the four mapped corners. An empty
// rectangle stays empty; a non-finite result is [InfiniteRect], so an
// overflowing transform never culls anything.
func (r Rect) Transform(m Matrix) Rect {
	if r.Empty() {
		return r
	}
	x0, y0 := m.Apply(r.X0, r.Y0)
	x1, y1 := m.Apply(r.X1, r.Y0)
	x2, y2 := m.Apply(r.X1, r.Y1)
	x3, y3 := m.Apply(r.X0, r.Y1)
	out := Rect{
		math.Min(math.Min(x0, x1), math.Min(x2, x3)),
		math.Min(math.Min(y0, y1), math.Min(y2, y3)),
		math.Max(math.Max(x0, x1), math.Max(x2, x3)),
		math.Max(math.Max(y0, y1), math.Max(y2, y3)),
	}
	if !out.IsFinite() {
		return InfiniteRect
	}
	return out
}
