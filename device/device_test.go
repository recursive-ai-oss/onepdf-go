package device_test

import (
	"math"
	"testing"

	"recursiveai.org/go/onepdf/device"
)

func TestMatrixMulOrder(t *testing.T) {
	// Translate then scale: a point is moved first, then scaled.
	m := device.Translate(10, 20).Mul(device.Scale(2, 3))
	x, y := m.Apply(1, 1)
	if x != 22 || y != 63 {
		t.Fatalf("Apply = %v,%v, want 22,63", x, y)
	}
}

func TestMatrixInvert(t *testing.T) {
	m := device.Matrix{A: 2, B: 1, C: -1, D: 3, E: 5, F: -7}
	inv, ok := m.Invert()
	if !ok {
		t.Fatal("not invertible")
	}
	x, y := inv.Apply(m.Apply(4, 9))
	if math.Abs(x-4) > 1e-12 || math.Abs(y-9) > 1e-12 {
		t.Fatalf("round trip = %v,%v", x, y)
	}
	if _, ok := (device.Matrix{A: 1, B: 2, C: 2, D: 4}).Invert(); ok {
		t.Fatal("singular matrix inverted")
	}
	if _, ok := (device.Matrix{A: math.NaN(), D: 1}).Invert(); ok {
		t.Fatal("NaN matrix inverted")
	}
}

// A fused multiply-add computes a*a - a*a as the rounding error of a*a (2^-60
// here) instead of zero. The library wraps every product in an explicit float64
// conversion, so the result is exactly zero on every platform; run the tests
// with GOAMD64=v3 on amd64 to see the fusion a missing conversion lets through.
func TestNoFusedMultiplyAdd(t *testing.T) {
	a := 1 + math.Ldexp(1, -30)
	m := device.Matrix{A: a, B: a, C: a, D: a}
	if d := m.Det(); d != 0 {
		t.Fatalf("Det = %g, want 0 (a product was fused)", d)
	}
	// Mul.A is m.A*n.A + m.B*n.C = a*a + a*(-a).
	p := device.Matrix{A: a, B: a}.Mul(device.Matrix{A: a, C: -a})
	if p.A != 0 {
		t.Fatalf("Mul.A = %g, want 0", p.A)
	}
}

func TestRect(t *testing.T) {
	r := device.Rect{X0: 0, Y0: 0, X1: 10, Y1: 10}
	if !r.Intersects(device.Rect{X0: 10, Y0: 10, X1: 20, Y1: 20}) {
		t.Error("touching boxes must intersect")
	}
	if r.Intersects(device.Rect{X0: 10.5, Y0: 0, X1: 20, Y1: 5}) {
		t.Error("disjoint boxes intersect")
	}
	if r.Intersects(device.EmptyRect) || device.EmptyRect.Intersects(r) {
		t.Error("empty rect intersects")
	}
	if got := device.EmptyRect.Union(r); got != r {
		t.Errorf("Union with empty = %v", got)
	}
	if !(device.Rect{X0: 3, Y0: 3, X1: 3, Y1: 9}).Intersects(r) {
		t.Error("a zero-width box is not empty")
	}
	if got := r.Inflate(1); got != (device.Rect{X0: -1, Y0: -1, X1: 11, Y1: 11}) {
		t.Errorf("Inflate = %v", got)
	}
	if !r.Intersects(device.InfiniteRect) {
		t.Error("infinite rect must intersect")
	}
	nan := device.Rect{X0: math.NaN(), Y0: 0, X1: 1, Y1: 1}
	if !r.Intersects(nan) {
		t.Error("a NaN box must not cull")
	}
	if nan.IsFinite() || !r.IsFinite() {
		t.Error("IsFinite")
	}
	rot := r.Transform(device.Matrix{A: 0, B: 1, C: -1, D: 0})
	if rot != (device.Rect{X0: -10, Y0: 0, X1: 0, Y1: 10}) {
		t.Errorf("Transform = %v", rot)
	}
	if got := r.Transform(device.Matrix{A: math.Inf(1)}); got != device.InfiniteRect {
		t.Errorf("overflowing transform = %v, want infinite", got)
	}
	if got := r.Intersect(device.Rect{X0: 5, Y0: 5, X1: 20, Y1: 20}); got != (device.Rect{X0: 5, Y0: 5, X1: 10, Y1: 10}) {
		t.Errorf("Intersect = %v", got)
	}
}

func TestPath(t *testing.T) {
	var p device.Path
	p.Rect(1, 2, 3, 4)
	if len(p.Verbs) != 5 || len(p.Points) != 4 {
		t.Fatalf("rect has %d verbs, %d points", len(p.Verbs), len(p.Points))
	}
	if b := p.Bounds(); b != (device.Rect{X0: 1, Y0: 2, X1: 4, Y1: 6}) {
		t.Errorf("Bounds = %v", b)
	}
	n := 0
	for v, pts := range p.Segments() {
		if len(pts) != v.Points() {
			t.Errorf("verb %d has %d points", v, len(pts))
		}
		n++
	}
	if n != 5 {
		t.Errorf("%d segments", n)
	}
	c := p.Clone()
	if !c.Equal(&p) {
		t.Error("clone differs")
	}
	c.Points[0].X = 99
	if p.Points[0].X == 99 {
		t.Error("clone shares storage")
	}
	// A path whose verbs outrun its points stops instead of panicking.
	bad := device.Path{Verbs: []device.Verb{device.VerbMove, device.VerbCubic}, Points: []device.Point{{}}}
	for range bad.Segments() {
	}
	var q device.Path
	q.Move(0, 0)
	q.Quad(3, 3, 6, 0)
	// Degree elevation: control points at 2/3 of the way to the quadratic's.
	if got := q.Points[1]; math.Abs(got.X-2) > 1e-12 || math.Abs(got.Y-2) > 1e-12 {
		t.Errorf("quad control point = %v", got)
	}
	if !(&device.Path{}).Empty() || (&device.Path{}).Bounds() != device.EmptyRect {
		t.Error("empty path")
	}
}

func TestStateEqualClone(t *testing.T) {
	a := device.NewState()
	a.Dash = []float64{3, 2}
	b := a.Clone()
	if !a.Equal(&b) {
		t.Fatal("clone not equal")
	}
	b.Dash[0] = 4
	if a.Dash[0] != 3 {
		t.Fatal("clone shares dash")
	}
	if a.Equal(&b) {
		t.Fatal("dash change not seen")
	}
	c := a.Clone()
	c.Fill = device.RGBColor(1, 0, 0)
	if a.Equal(&c) {
		t.Fatal("colour change not seen")
	}
	d := a.Clone()
	d.TextKnockout = false
	if a.Equal(&d) {
		t.Fatal("tk change not seen")
	}
}

func TestColorEqual(t *testing.T) {
	p1 := device.NewICCProfile(3, []byte("profile"))
	p2 := device.NewICCProfile(3, []byte("profile"))
	p3 := device.NewICCProfileDigest(3, p1.Size(), p1.Hash())
	c1 := device.Color{Space: device.ColorSpace{Kind: device.ICC, Profile: p1}}
	if !c1.Equal(device.Color{Space: device.ColorSpace{Kind: device.ICC, Profile: p2}}) ||
		!c1.Equal(device.Color{Space: device.ColorSpace{Kind: device.ICC, Profile: p3}}) {
		t.Error("equal profiles compare unequal")
	}
	if c1.Space.NumComps() != 3 {
		t.Error("ICC NumComps")
	}
	pat := &device.Pattern{Name: "P"}
	tint := device.RGBColor(1, 0, 0)
	pc := device.PatternColor(pat, &tint)
	if !pc.HasTint() || pc.TintColor() != tint {
		t.Error("tint round trip")
	}
	if pc.Equal(device.PatternColor(pat, nil)) {
		t.Error("tinted equals untinted")
	}
	if device.FNV64([]byte("a")) != 0xaf63dc4c8601ec8c {
		t.Errorf("FNV64(a) = %x", device.FNV64([]byte("a")))
	}
}

// ramp is a one-input function that maps t to a gray level and, for a
// function-based shading, x+y.
type ramp struct{}

func (ramp) Eval(in [2]float64, out []float64) { out[0] = in[0] + in[1] }

func TestShadingAxial(t *testing.T) {
	sh := &device.Shading{
		Type: device.AxialShading, Function: ramp{},
		Coords: [6]float64{0, 0, 100, 0}, Domain: [4]float64{0, 1},
	}
	out := make([]float64, 1)
	if !sh.EvalAt(25, 7, out) || out[0] != 0.25 {
		t.Errorf("EvalAt(25,7) = %v", out)
	}
	if sh.EvalAt(-1, 0, out) || sh.EvalAt(101, 0, out) {
		t.Error("painted beyond a non-extended end")
	}
	sh.Extend = [2]bool{true, true}
	if !sh.EvalAt(-50, 0, out) || out[0] != 0 {
		t.Errorf("extended start = %v", out)
	}
	if !sh.EvalAt(500, 0, out) || out[0] != 1 {
		t.Errorf("extended end = %v", out)
	}
	if sh.EvalAt(1, 1, out[:0]) {
		t.Error("short out accepted")
	}
	sh.Coords = [6]float64{5, 5, 5, 5}
	if sh.EvalAt(5, 5, out) {
		t.Error("degenerate axis painted")
	}
}

func TestShadingRadial(t *testing.T) {
	sh := &device.Shading{
		Type: device.RadialShading, Function: ramp{},
		Coords: [6]float64{0, 0, 0, 0, 0, 10}, Domain: [4]float64{0, 1},
	}
	out := make([]float64, 1)
	if !sh.EvalAt(5, 0, out) || math.Abs(out[0]-0.5) > 1e-12 {
		t.Errorf("EvalAt(5,0) = %v", out)
	}
	if sh.EvalAt(11, 0, out) {
		t.Error("outside the outer circle painted without extend")
	}
	sh.Extend[1] = true
	if !sh.EvalAt(11, 0, out) || out[0] != 1 {
		t.Errorf("extended = %v", out)
	}
	// Circles that are not nested: the cone's far side is not painted.
	cone := &device.Shading{
		Type: device.RadialShading, Function: ramp{},
		Coords: [6]float64{0, 0, 2, 10, 0, 4}, Domain: [4]float64{0, 1},
	}
	// |10-10s| = 2+2s has the roots s = 2/3 and s = 3/2; only 2/3 is in range.
	if !cone.EvalAt(10, 0, out) || math.Abs(out[0]-2.0/3) > 1e-12 {
		t.Errorf("cone point = %v", out)
	}
	cone.Extend[1] = true // now the larger root, 3/2, counts and clamps to 1
	if !cone.EvalAt(10, 0, out) || out[0] != 1 {
		t.Errorf("extended cone point = %v", out)
	}
	cone.Extend[1] = false
	if cone.EvalAt(-20, 0, out) {
		t.Error("cone painted outside its extent")
	}
}

func TestShadingFunctionBased(t *testing.T) {
	sh := &device.Shading{
		Type: device.FunctionShading, Function: ramp{},
		Domain: [4]float64{0, 2, 0, 4}, Matrix: device.Matrix{A: 1, D: 1, E: 20, F: 20},
	}
	out := make([]float64, 1)
	if !sh.EvalAt(21, 22, out) || out[0] != 3 {
		t.Errorf("EvalAt = %v", out)
	}
	if sh.EvalAt(19, 22, out) || sh.EvalAt(21, 30, out) {
		t.Error("outside the domain painted")
	}
	// EvalParam clamps t to the first domain pair, here [0 2].
	if !sh.EvalParam(5, out) || out[0] != 2 {
		t.Errorf("EvalParam = %v", out)
	}
}

func TestShadingAllocs(t *testing.T) {
	sh := &device.Shading{
		Type: device.RadialShading, Function: ramp{},
		Coords: [6]float64{0, 0, 1, 3, 4, 9}, Domain: [4]float64{0, 1}, Extend: [2]bool{true, true},
	}
	out := make([]float64, 1)
	if n := testing.AllocsPerRun(100, func() { sh.EvalAt(2, 3, out) }); n != 0 {
		t.Errorf("EvalAt allocates %v", n)
	}
}

func TestRunGlyphMatrix(t *testing.T) {
	run := &device.GlyphRun{
		Size: 10, HScale: 0.5, Rise: 3, Matrix: device.Translate(100, 200),
		Glyphs: []device.Glyph{{X: 6, Y: 0}},
	}
	m := run.GlyphMatrix(0, device.Scale(1, -1))
	// em (1,1) -> text (6+10*0.5, 0+3+10) = (11,13) -> + (100,200) -> flipped.
	x, y := m.Apply(1, 1)
	if x != 111 || y != -213 {
		t.Errorf("GlyphMatrix maps (1,1) to %v,%v", x, y)
	}
}

func TestBlendAndIntentNames(t *testing.T) {
	for i := device.BlendNormal; i <= device.BlendLuminosity; i++ {
		got, ok := device.ParseBlendMode(i.String())
		if !ok || got != i {
			t.Errorf("blend %d: %q -> %v %v", i, i.String(), got, ok)
		}
	}
	if m, ok := device.ParseBlendMode("Compatible"); !ok || m != device.BlendNormal {
		t.Error("Compatible")
	}
	if _, ok := device.ParseBlendMode("Bogus"); ok {
		t.Error("Bogus accepted")
	}
	for i := device.RelativeColorimetric; i <= device.Perceptual; i++ {
		if got, ok := device.ParseRenderingIntent(i.String()); !ok || got != i {
			t.Errorf("intent %d", i)
		}
	}
}

func TestFillStrokeFallback(t *testing.T) {
	var log []string
	d := &logDev{log: &log}
	var p device.Path
	p.Rect(0, 0, 1, 1)
	st := device.NewState()
	device.FillStroke(d, &p, device.EvenOdd, &st)
	if len(log) != 2 || log[0] != "fill" || log[1] != "stroke" {
		t.Errorf("fallback delivered %v", log)
	}
	e := &logFS{logDev{log: &log}}
	log = nil
	device.FillStroke(e, &p, device.NonZero, &st)
	if len(log) != 1 || log[0] != "fillstroke" {
		t.Errorf("FillStroker delivered %v", log)
	}
}

type logDev struct {
	device.Base
	log *[]string
}

func (d *logDev) FillPath(*device.Path, device.FillRule, *device.State) {
	*d.log = append(*d.log, "fill")
}
func (d *logDev) StrokePath(*device.Path, *device.State) { *d.log = append(*d.log, "stroke") }

type logFS struct{ logDev }

func (d *logFS) FillStrokePath(*device.Path, device.FillRule, *device.State) {
	*d.log = append(*d.log, "fillstroke")
}

// A NaN coordinate makes the box unbounded, wherever it sits in the path, and
// the box of ordinary points is exact.
func TestPathBoundsNaNAndExact(t *testing.T) {
	nan := math.NaN()
	p := &device.Path{Verbs: []device.Verb{device.VerbMove, device.VerbLine, device.VerbLine}, Points: []device.Point{{X: 1, Y: 2}, {X: nan, Y: 3}, {X: 4, Y: -5}}}
	if p.Bounds() != device.InfiniteRect || p.BoundsUnder(device.Identity) != device.InfiniteRect {
		t.Errorf("NaN path: %v, %v, want the infinite box", p.Bounds(), p.BoundsUnder(device.Identity))
	}
	q := &device.Path{Verbs: []device.Verb{device.VerbMove, device.VerbLine, device.VerbLine}, Points: []device.Point{{X: 1, Y: 2}, {X: -3, Y: 3}, {X: 4, Y: -5}}}
	want := device.Rect{X0: -3, Y0: -5, X1: 4, Y1: 3}
	if q.Bounds() != want || q.BoundsUnder(device.Identity) != want {
		t.Errorf("bounds %v, %v, want %v", q.Bounds(), q.BoundsUnder(device.Identity), want)
	}
}
