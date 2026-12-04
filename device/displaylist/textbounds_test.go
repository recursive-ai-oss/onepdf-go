package displaylist

import (
	"math"
	"testing"

	"recursiveai.org/go/onepdf/device"
)

// textBoundsDirect is the plain definition: a matrix and a transformed box
// per glyph.
func textBoundsDirect(run *device.GlyphRun, st *device.State) device.Rect {
	out := device.EmptyRect
	fallback := device.Rect{X0: -1, Y0: -1, X1: 2, Y1: 2}
	for i := range run.Glyphs {
		m := run.GlyphMatrix(i, st.CTM)
		box := fallback
		if o := run.Glyphs[i].Outline; o != nil && !o.Empty() {
			box = o.Bounds()
		}
		out = out.Union(box.Transform(m))
	}
	if out.Empty() {
		return device.InfiniteRect
	}
	if run.Mode.Strokes() {
		out = out.Inflate(float64(float64(math.Abs(st.LineWidth)*st.CTM.ScaleFactor()) * math.Sqrt2))
	}
	return out
}

// The per-run shortcut in textBounds must give the very same bits as the
// plain definition, for rotated matrices, outlines and non-finite input.
func TestTextBoundsMatchesDirect(t *testing.T) {
	seed := uint64(99)
	rnd := func() float64 {
		seed = seed*6364136223846793005 + 1442695040888963407
		return float64(int64(seed>>11)%20000-10000) / 137
	}
	outline := &device.Path{
		Verbs:  []device.Verb{device.VerbMove, device.VerbLine, device.VerbLine},
		Points: []device.Point{{X: 0.1, Y: -0.2}, {X: 0.7, Y: 0.9}, {X: 0.3, Y: 0.4}},
	}
	for n := 0; n < 5000; n++ {
		run := &device.GlyphRun{
			Size: math.Abs(rnd()), HScale: 1 + rnd()/1000, Rise: rnd() / 10,
			Matrix: device.Matrix{A: rnd(), B: rnd(), C: rnd(), D: rnd(), E: rnd(), F: rnd()},
			Mode:   device.RenderMode(n % 8),
		}
		for k := 0; k < n%9; k++ {
			g := device.Glyph{X: rnd(), Y: rnd() / 10}
			if k%3 == 1 {
				g.Outline = outline
			}
			run.Glyphs = append(run.Glyphs, g)
		}
		st := &device.State{CTM: device.Matrix{A: rnd(), B: rnd(), C: rnd(), D: rnd(), E: rnd(), F: rnd()}, LineWidth: rnd()}
		if n%50 == 0 {
			st.CTM.A = math.Inf(1)
		}
		got, want := textBounds(run, st), textBoundsDirect(run, st)
		if math.Float64bits(got.X0) != math.Float64bits(want.X0) || math.Float64bits(got.Y0) != math.Float64bits(want.Y0) ||
			math.Float64bits(got.X1) != math.Float64bits(want.X1) || math.Float64bits(got.Y1) != math.Float64bits(want.Y1) {
			t.Fatalf("case %d: got %v, want %v", n, got, want)
		}
	}
}
