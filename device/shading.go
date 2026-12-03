package device

import "math"

// ColorFunc maps shading parameters to a colour in the shading's final
// space. The interpreter composes the shading's /Function (or array of
// functions) with the tint transform and conversion to that space, so a
// device never evaluates PDF functions.
//
// Eval reads in[0] for a one-input function (axial, radial and mesh
// parameters) or in[0] and in[1] for a function-based shading, and writes
// the colour's components to out, which has at least the space's component
// count. It must be deterministic, safe for concurrent use and must not
// allocate.
type ColorFunc interface {
	Eval(in [2]float64, out []float64)
}

// ShadingType is the PDF shading type, 1 to 7.
type ShadingType uint8

// Shading types (ISO 32000-2 8.7.4.5).
const (
	FunctionShading      ShadingType = 1
	AxialShading         ShadingType = 2
	RadialShading        ShadingType = 3
	FreeFormMesh         ShadingType = 4
	LatticeMesh          ShadingType = 5
	CoonsPatchMesh       ShadingType = 6
	TensorProductPatches ShadingType = 7
)

// MeshVertex is one decoded mesh vertex in shading space.
type MeshVertex struct {
	X, Y float64
	// V holds the colour components in the shading's space, or, when the
	// shading has a Function, the function parameter in V[0]. The device
	// interpolates V across a triangle and then maps it to a colour (through
	// Function for parameters), as ISO 32000-2 8.7.4.5.5 requires.
	V [4]float64
}

// MeshCounts are the sizes a text snapshot reports for a mesh whose vertex
// data it does not keep.
type MeshCounts struct{ Vertices, Triangles int }

// Mesh is the decoded geometry of a type 4 to 7 shading. Patch meshes (6 and
// 7) arrive already tessellated, at 8, 4 or 2 divisions per patch side
// depending on the patch count and never above 2^20 triangles; Truncated is
// set when data was dropped at that cap.
type Mesh struct {
	Vertices []MeshVertex
	// Triangles holds three vertex indices per triangle.
	Triangles []uint32
	// Patches and Div describe a tessellated patch mesh; both are 0 for
	// types 4 and 5.
	Patches, Div int
	Truncated    bool
	// PatchPoints holds the control points of every patch of a type 6 or 7
	// mesh as decoded: 32 numbers per patch, x then y of the 16 points of the
	// 4x4 control grid in row-major order (ISO 32000-2 8.7.4.5.7:
	// row 0 is p00 p01 p02 p03, row 1 p10 p11 p12 p13, and so on). Interior
	// points are read from the stream for a type 7 patch and derived from the
	// boundary for a type 6 patch. A patch that continues the previous one
	// (flag 1, 2 or 3) has its shared edge filled in. Coordinates are in
	// shading space after /Decode. Nil for types 4 and 5.
	PatchPoints []float64
	// PatchParameters holds the colour operands of the four corners of every
	// patch, as decoded from the stream before any conversion: per patch,
	// four groups in the corner order of the stream, each of one parameter
	// when the shading has a Function and otherwise one value per component
	// of the shading's space. Nil for types 4 and 5.
	PatchParameters []float64
	// Counts, when set, overrides the vertex and triangle counts reported by
	// NumVertices and NumTriangles. It is set by lists parsed from text.
	Counts *MeshCounts
}

// NumVertices is the number of vertices.
func (m *Mesh) NumVertices() int {
	if m.Counts != nil {
		return m.Counts.Vertices
	}
	return len(m.Vertices)
}

// NumTriangles is the number of triangles.
func (m *Mesh) NumTriangles() int {
	if m.Counts != nil {
		return m.Counts.Triangles
	}
	return len(m.Triangles) / 3
}

// Shading is a decoded shading, passed to [Device.PaintShading] for the sh
// operator and held by a shading [Pattern]. Everything in it is immutable
// and may be kept.
type Shading struct {
	Type ShadingType
	// Space is the final colour space of every colour the shading yields.
	Space ColorSpace
	// Function maps parameters to colours. It is nil for a mesh whose
	// vertices carry colour directly.
	Function ColorFunc
	// BBox, if set, clips the shading in shading space.
	BBox *Rect
	// Background, if set, is the colour of the area outside the shading's
	// extent, in Space; the sh operator ignores it, patterns use it.
	Background []float64
	AntiAlias  bool

	// Domain is [x0 x1 y0 y1] for a function-based shading and [t0 t1] in its
	// first two entries for axial and radial shadings.
	Domain [4]float64
	// Matrix maps the domain of a function-based shading to shading space.
	Matrix Matrix
	// Coords is [x0 y0 x1 y1] for axial, [x0 y0 r0 x1 y1 r1] for radial.
	Coords [6]float64
	// Extend says whether the shading continues past its start and end.
	Extend [2]bool

	// Mesh is set for types 4 to 7.
	Mesh *Mesh
}

// EvalParam evaluates the colour for parameter t of an axial or radial
// shading (t is clamped to the domain), writing NumComps values to out. It
// reports false when the shading has no function or out is too short.
func (s *Shading) EvalParam(t float64, out []float64) bool {
	if s.Function == nil || len(out) < s.Space.NumComps() {
		return false
	}
	t0, t1 := s.Domain[0], s.Domain[1]
	lo, hi := math.Min(t0, t1), math.Max(t0, t1)
	if t < lo {
		t = lo
	} else if t > hi {
		t = hi
	}
	s.Function.Eval([2]float64{t, 0}, out)
	return true
}

// EvalAt evaluates the colour at the point (x, y) in shading space for types
// 1, 2 and 3, writing NumComps values to out. It reports false when the
// point is not painted: outside the domain of a function-based shading,
// beyond a non-extended end, or inside no circle of a radial shading; and
// also for meshes, a missing function or a short out. Nothing allocates and
// the operations run in a fixed order.
func (s *Shading) EvalAt(x, y float64, out []float64) bool {
	if s.Function == nil || len(out) < s.Space.NumComps() {
		return false
	}
	switch s.Type {
	case FunctionShading:
		inv, ok := s.Matrix.Invert()
		if !ok {
			return false
		}
		u, v := inv.Apply(x, y)
		d := &s.Domain
		if !(u >= d[0] && u <= d[1] && v >= d[2] && v <= d[3]) {
			return false
		}
		s.Function.Eval([2]float64{u, v}, out)
		return true
	case AxialShading:
		x0, y0, x1, y1 := s.Coords[0], s.Coords[1], s.Coords[2], s.Coords[3]
		dx, dy := x1-x0, y1-y0
		den := float64(dx*dx) + float64(dy*dy)
		if den == 0 || math.IsNaN(den) {
			return false
		}
		f := (float64((x-x0)*dx) + float64((y-y0)*dy)) / den
		if f < 0 {
			if !s.Extend[0] {
				return false
			}
			f = 0
		} else if f > 1 {
			if !s.Extend[1] {
				return false
			}
			f = 1
		}
		return s.EvalParam(s.paramAt(f), out)
	case RadialShading:
		f, ok := s.radialFraction(x, y)
		if !ok {
			return false
		}
		return s.EvalParam(s.paramAt(f), out)
	}
	return false
}

func (s *Shading) paramAt(f float64) float64 {
	return s.Domain[0] + float64(f*(s.Domain[1]-s.Domain[0]))
}

// radialFraction finds the largest s with a non-negative radius whose circle
// passes through (x, y) and that lies in [0, 1] or in an extended end
// (ISO 32000-2 8.7.4.5.4). The result is clamped to [0, 1].
func (s *Shading) radialFraction(x, y float64) (float64, bool) {
	x0, y0, r0 := s.Coords[0], s.Coords[1], s.Coords[2]
	x1, y1, r1 := s.Coords[3], s.Coords[4], s.Coords[5]
	dx, dy, dr := x1-x0, y1-y0, r1-r0
	px, py := x-x0, y-y0
	a := float64(dx*dx) + float64(dy*dy) - float64(dr*dr)
	b := float64(px*dx) + float64(py*dy) + float64(r0*dr)
	c := float64(px*px) + float64(py*py) - float64(r0*r0)
	valid := func(t float64) bool {
		if math.IsNaN(t) || r0+float64(t*dr) < 0 {
			return false
		}
		return (t >= 0 && t <= 1) || (t < 0 && s.Extend[0]) || (t > 1 && s.Extend[1])
	}
	clamp := func(t float64) float64 { return math.Min(1, math.Max(0, t)) }
	if a == 0 {
		if b == 0 {
			return 0, false
		}
		t := c / (2 * b)
		if valid(t) {
			return clamp(t), true
		}
		return 0, false
	}
	disc := float64(b*b) - float64(a*c)
	if disc < 0 || math.IsNaN(disc) {
		return 0, false
	}
	sq := math.Sqrt(disc)
	t1, t2 := (b+sq)/a, (b-sq)/a
	if t1 < t2 {
		t1, t2 = t2, t1
	}
	if valid(t1) {
		return clamp(t1), true
	}
	if valid(t2) {
		return clamp(t2), true
	}
	return 0, false
}
