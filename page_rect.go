package onepdf

import (
	"math"

	"recursiveai.org/go/onepdf/device"
)

// Rect is a rectangle in default user space units (ISO 32000-2 7.9.5), the
// device package's type: X0, Y0 is the lower left corner and X1, Y1 the upper
// right, in the order of the PDF rectangle array [llx lly urx ury]. Page boxes,
// annotation rectangles and every other rectangle of the API use it. Build a
// normalised one with NewRect.
type Rect = device.Rect

// NewRect builds the rectangle with the two given diagonally opposite
// corners, in any of the four orders PDF allows (ISO 32000-2 7.9.5).
func NewRect(x0, y0, x1, y1 float64) Rect {
	if x0 > x1 {
		x0, x1 = x1, x0
	}
	if y0 > y1 {
		y0, y1 = y1, y0
	}
	return Rect{X0: x0, Y0: y0, X1: x1, Y1: y1}
}

// rectNoArea reports whether r has zero or negative width or height.
func rectNoArea(r Rect) bool { return !(r.X1 > r.X0) || !(r.Y1 > r.Y0) }

// rectOverlap returns the overlap of r and s; ok is false when they share no
// area (rectangles that only touch along an edge do not overlap).
func rectOverlap(r, s Rect) (o Rect, ok bool) {
	o = Rect{X0: math.Max(r.X0, s.X0), Y0: math.Max(r.Y0, s.Y0), X1: math.Min(r.X1, s.X1), Y1: math.Min(r.Y1, s.Y1)}
	if rectNoArea(o) {
		return Rect{}, false
	}
	return o, true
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
