package device

import (
	"iter"
	"math"
)

// Verb is one path segment kind.
type Verb uint8

// Path segment kinds. The number of points each consumes from [Path.Points]
// is 1, 1, 3 and 0.
const (
	VerbMove  Verb = iota // start a subpath at one point
	VerbLine              // straight line to one point
	VerbCubic             // cubic Bézier: two control points, then the end point
	VerbClose             // close the current subpath
)

// Points is how many points the verb consumes.
func (v Verb) Points() int {
	switch v {
	case VerbMove, VerbLine:
		return 1
	case VerbCubic:
		return 3
	}
	return 0
}

// Path is a sequence of subpaths made of straight lines and cubic curves,
// the only segment kinds a PDF path or glyph outline needs. The zero value
// is an empty path ready for use.
//
// A path is written as constructed: filling does not add a Close, and the
// interpreter closes paths only where the operator does (b, b*, h).
//
// Paths handed to a [Device] call are valid for that call only; copy with
// [Path.Clone] to keep one.
type Path struct {
	Verbs  []Verb
	Points []Point
}

// Move starts a new subpath.
func (p *Path) Move(x, y float64) {
	p.Verbs = append(p.Verbs, VerbMove)
	p.Points = append(p.Points, Point{x, y})
}

// Line adds a straight segment.
func (p *Path) Line(x, y float64) {
	p.Verbs = append(p.Verbs, VerbLine)
	p.Points = append(p.Points, Point{x, y})
}

// Cubic adds a cubic Bézier segment.
func (p *Path) Cubic(x1, y1, x2, y2, x3, y3 float64) {
	p.Verbs = append(p.Verbs, VerbCubic)
	p.Points = append(p.Points, Point{x1, y1}, Point{x2, y2}, Point{x3, y3})
}

// Quad adds a quadratic segment from the current point (cx, cy) as the
// equivalent cubic (exact degree elevation), for TrueType outlines.
func (p *Path) Quad(cx, cy, x, y float64) {
	var sx, sy float64
	if n := len(p.Points); n > 0 {
		sx, sy = p.Points[n-1].X, p.Points[n-1].Y
	}
	p.Cubic(
		sx+float64(2.0/3.0*(cx-sx)), sy+float64(2.0/3.0*(cy-sy)),
		x+float64(2.0/3.0*(cx-x)), y+float64(2.0/3.0*(cy-y)),
		x, y)
}

// Close closes the current subpath.
func (p *Path) Close() { p.Verbs = append(p.Verbs, VerbClose) }

// Rect adds the closed rectangle that the PDF re operator makes: a move, three
// lines and a close.
func (p *Path) Rect(x, y, w, h float64) {
	p.Move(x, y)
	p.Line(x+w, y)
	p.Line(x+w, y+h)
	p.Line(x, y+h)
	p.Close()
}

// Reset empties the path and keeps its storage.
func (p *Path) Reset() {
	p.Verbs = p.Verbs[:0]
	p.Points = p.Points[:0]
}

// Empty reports whether the path has no segments.
func (p *Path) Empty() bool { return len(p.Verbs) == 0 }

// Clone returns an independent copy.
func (p *Path) Clone() *Path {
	return &Path{
		Verbs:  append([]Verb(nil), p.Verbs...),
		Points: append([]Point(nil), p.Points...),
	}
}

// Segments iterates over the segments in order. pts aliases the path's own
// storage (1 point for VerbMove and VerbLine, 3 for VerbCubic, none for Close) and
// must not be kept or modified. A path whose verbs and points disagree stops
// at the first segment that lacks points.
func (p *Path) Segments() iter.Seq2[Verb, []Point] {
	return func(yield func(Verb, []Point) bool) {
		i := 0
		for _, v := range p.Verbs {
			n := v.Points()
			if i+n > len(p.Points) {
				return
			}
			if !yield(v, p.Points[i:i+n:i+n]) {
				return
			}
			i += n
		}
	}
}

// Bounds is the box of every anchor and control point. A cubic stays inside
// the box of its control points, so this is a safe over-estimate for culling.
// An empty path has [EmptyRect]. Non-finite coordinates give [InfiniteRect].
func (p *Path) Bounds() Rect {
	if len(p.Points) == 0 {
		return EmptyRect
	}
	// Plain comparisons, not math.Min and math.Max: a NaN never wins one, so
	// it is caught on its own and the box is unbounded, as it always was.
	r := Rect{math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)}
	nan := false
	for _, q := range p.Points {
		if q.X < r.X0 {
			r.X0 = q.X
		}
		if q.X > r.X1 {
			r.X1 = q.X
		}
		if q.Y < r.Y0 {
			r.Y0 = q.Y
		}
		if q.Y > r.Y1 {
			r.Y1 = q.Y
		}
		nan = nan || q.X != q.X || q.Y != q.Y
	}
	if nan {
		return InfiniteRect
	}
	if !r.IsFinite() {
		return InfiniteRect
	}
	return r
}

// BoundsUnder is the bounds of the path mapped through m, without building
// the mapped path.
func (p *Path) BoundsUnder(m Matrix) Rect {
	if len(p.Points) == 0 {
		return EmptyRect
	}
	r := Rect{math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)}
	nan := false
	for _, q := range p.Points {
		x, y := m.Apply(q.X, q.Y)
		if x < r.X0 {
			r.X0 = x
		}
		if x > r.X1 {
			r.X1 = x
		}
		if y < r.Y0 {
			r.Y0 = y
		}
		if y > r.Y1 {
			r.Y1 = y
		}
		nan = nan || x != x || y != y
	}
	if nan {
		return InfiniteRect
	}
	if !r.IsFinite() {
		return InfiniteRect
	}
	return r
}

// Transform returns a new path with every point mapped through m.
func (p *Path) Transform(m Matrix) *Path {
	out := &Path{Verbs: append([]Verb(nil), p.Verbs...), Points: make([]Point, len(p.Points))}
	for i, q := range p.Points {
		out.Points[i].X, out.Points[i].Y = m.Apply(q.X, q.Y)
	}
	return out
}

// Equal reports whether both paths hold the same segments.
func (p *Path) Equal(o *Path) bool {
	if len(p.Verbs) != len(o.Verbs) || len(p.Points) != len(o.Points) {
		return false
	}
	for i, v := range p.Verbs {
		if o.Verbs[i] != v {
			return false
		}
	}
	for i, q := range p.Points {
		if o.Points[i] != q {
			return false
		}
	}
	return true
}
