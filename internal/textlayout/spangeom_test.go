package textlayout

import (
	"math"
	"testing"
)

// spanGlyphs makes a three-glyph /ActualText span whose glyphs step by 0.5 em
// along the writing direction, in the given frame.
func spanGlyphs(m [6]float64, vertical bool, step [2]float64) []Glyph {
	var gs []Glyph
	for i := 0; i < 3; i++ {
		g := Glyph{Text: "x", M: m, Advance: 0.5, Color: 0, MCID: -1, FontID: 0, Span: 1, Vertical: vertical}
		g.M[4] += float64(i) * step[0]
		g.M[5] += float64(i) * step[1]
		gs = append(gs, g)
	}
	gs[0].Actual = 1
	return gs
}

// TestActualTextSpanGeometry: the first glyph of a replaced span covers the span;
// the others keep no advance, sit at the first glyph's origin and are not
// dropped as duplicates of one another.
func TestActualTextSpanGeometry(t *testing.T) {
	near := func(a, b float64) bool { return math.Abs(a-b) < 1e-9 }
	cases := []struct {
		name     string
		m        [6]float64
		vertical bool
		step     [2]float64
	}{
		{"horizontal", [6]float64{12, 0, 0, 12, 100, 300}, false, [2]float64{6, 0}},
		{"rotated", [6]float64{0, 12, -12, 0, 200, 100}, false, [2]float64{0, 6}},
		{"vertical", [6]float64{12, 0, 0, 12, 300, 400}, true, [2]float64{0, -6}},
	}
	for _, c := range cases {
		gs := spanGlyphs(c.m, c.vertical, c.step)
		p := Analyze(Input{Width: 500, Height: 500, Glyphs: gs, Side: &Side{Actuals: []string{"AB"}}}, defaults())
		if len(p.Glyphs) != 3 {
			t.Fatalf("%s: %d glyphs", c.name, len(p.Glyphs))
		}
		f := p.Glyphs[0]
		if f.Text != "AB" || !near(f.Advance, 1.5) {
			t.Errorf("%s: first glyph %q advance %v, want AB and 1.5", c.name, f.Text, f.Advance)
		}
		if !c.vertical && !(near(f.Ascent, 0.9) && near(f.Descent, -0.2)) {
			t.Errorf("%s: first glyph extent %v %v", c.name, f.Ascent, f.Descent)
		}
		for _, g := range p.Glyphs[1:] {
			if g.Text != "" || g.Advance != 0 || g.M[4] != f.M[4] || g.M[5] != f.M[5] {
				t.Errorf("%s: later glyph %+v, want empty text, zero advance at %v,%v", c.name, g, f.M[4], f.M[5])
			}
		}
	}
}

// TestActualTextSpanStaysOneWordRun: the zero-advance glyphs of a replaced span
// do not open a gap before the text that follows it, so no cell break appears.
func TestActualTextSpanStaysOneWordRun(t *testing.T) {
	gs := run("a ", 20, 300, 12)
	span := run("xyz", endX("a ", 20, 12), 300, 12)
	for i := range span {
		span[i].Span = 1
	}
	span[0].Actual = 1
	gs = append(gs, span...)
	gs = append(gs, run(" b", endX("xyz", endX("a ", 20, 12), 12), 300, 12)...)
	p := Analyze(Input{Width: 500, Height: 400, Glyphs: gs, Side: &Side{Actuals: []string{"Hello"}}}, defaults())
	eq(t, blockTexts(p), []string{"a Hello b"})
}
