package onepdf

import "math"

// Rect is a rectangle in default user space units (ISO 32000-2 7.9.5):
// Left <= Right and Bottom <= Top once built with NewRect. The zero Rect is
// the empty rectangle at the origin.
type Rect struct {
	Left, Bottom, Right, Top float64
}

// Unbounded is the rectangle that covers the whole plane. It is not finite.
var Unbounded = Rect{math.Inf(-1), math.Inf(-1), math.Inf(1), math.Inf(1)}

// NewRect builds the rectangle with the two given diagonally opposite
// corners, in any of the four orders PDF allows (ISO 32000-2 7.9.5).
func NewRect(x0, y0, x1, y1 float64) Rect {
	if x0 > x1 {
		x0, x1 = x1, x0
	}
	if y0 > y1 {
		y0, y1 = y1, y0
	}
	return Rect{x0, y0, x1, y1}
}

// Width is Right - Left.
func (r Rect) Width() float64 { return r.Right - r.Left }

// Height is Top - Bottom.
func (r Rect) Height() float64 { return r.Top - r.Bottom }

// IsEmpty reports whether the rectangle has no area: zero or negative width or height.
func (r Rect) IsEmpty() bool { return !(r.Right > r.Left) || !(r.Top > r.Bottom) }

// IsFinite reports whether every edge is a finite number.
func (r Rect) IsFinite() bool {
	for _, v := range [...]float64{r.Left, r.Bottom, r.Right, r.Top} {
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return false
		}
	}
	return true
}

// Intersect returns the overlap of r and s. ok is false when they share no
// area; rectangles that only touch along an edge do not overlap.
func (r Rect) Intersect(s Rect) (o Rect, ok bool) {
	o = Rect{math.Max(r.Left, s.Left), math.Max(r.Bottom, s.Bottom), math.Min(r.Right, s.Right), math.Min(r.Top, s.Top)}
	if !(o.Right > o.Left) || !(o.Top > o.Bottom) {
		return Rect{}, false
	}
	return o, true
}

// Intersects reports whether r and s share area.
func (r Rect) Intersects(s Rect) bool {
	_, ok := r.Intersect(s)
	return ok
}

// Union returns the smallest rectangle that contains r and s.
func (r Rect) Union(s Rect) Rect {
	return Rect{math.Min(r.Left, s.Left), math.Min(r.Bottom, s.Bottom), math.Max(r.Right, s.Right), math.Max(r.Top, s.Top)}
}

// Inflate grows the rectangle by d on every side; a negative d shrinks it.
func (r Rect) Inflate(d float64) Rect {
	return Rect{r.Left - d, r.Bottom - d, r.Right + d, r.Top + d}
}

// Contains reports whether the point lies inside the rectangle or on its edge.
func (r Rect) Contains(x, y float64) bool {
	return x >= r.Left && x <= r.Right && y >= r.Bottom && y <= r.Top
}

// rectFrom reads a four-number array as a normalised rectangle. It fails for
// any other array, for non-numbers and for non-finite values.
func rectFrom(a *Array) (Rect, bool) {
	if a == nil || a.Len() != 4 {
		return Rect{}, false
	}
	var v [4]float64
	for i := range v {
		switch n := a.Get(i).(type) {
		case Int:
			v[i] = float64(n)
		case Real:
			v[i] = float64(n)
		default:
			return Rect{}, false
		}
		if math.IsNaN(v[i]) || math.IsInf(v[i], 0) {
			return Rect{}, false
		}
	}
	return NewRect(v[0], v[1], v[2], v[3]), true
}
