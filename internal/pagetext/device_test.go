package pagetext

import (
	"testing"

	"recursiveai.org/go/onepdf/device"
)

// fakeRun is a string of glyphs of width 0.5 em with its origin at (x, y) in
// user space, the way the interpreter hands them over.
func fakeRun(font *device.Font, text string, x, y, size float64) *device.GlyphRun {
	r := &device.GlyphRun{Font: font, Size: size, HScale: 1, Matrix: device.Matrix{A: 1, D: 1, E: x, F: y}}
	px := 0.0
	for _, c := range text {
		w := 0.5
		r.Glyphs = append(r.Glyphs, device.Glyph{Unicode: string(c), HasGID: true, X: px, Width: w})
		px += w * size
	}
	r.AdvX = px
	return r
}

// fakeState maps user space to a y-down output space of the given height,
// as the interpreter's base matrix does.
func fakeState(h float64) *device.State {
	st := device.NewState()
	st.CTM = device.Matrix{A: 1, D: -1, F: h}
	return &st
}

func TestTextDeviceGlyphs(t *testing.T) {
	d := NewDevice()
	d.BeginPage(&device.Page{Width: 300, Height: 200})
	f := &device.Font{Name: "F1", BaseFont: "ABCDEF+Helvetica"}
	st := fakeState(200)
	st.Fill = device.RGBColor(1, 0, 0)

	d.BeginMarkedContent(&device.MarkedContent{Tag: "P", Props: "<</MCID 7>>"})
	d.ShowText(fakeRun(f, "ab", 20, 170, 12), st)
	d.EndMarkedContent()

	// A span of /ActualText: the first glyph carries the string.
	d.BeginMarkedContent(&device.MarkedContent{Tag: "Span", Props: "<</ActualText <feff0058>>>"})
	d.BeginMarkedContent(&device.MarkedContent{Tag: "Span", Props: "<</ActualText <feff0059>>>"}) // nested: part of the outer span
	d.ShowText(fakeRun(f, "cd", 20, 150, 12), st)
	d.EndMarkedContent()
	d.EndMarkedContent()

	// Invisible by mode and by opacity.
	inv := fakeRun(f, "i", 20, 130, 12)
	inv.Mode = device.TextInvisible
	d.ShowText(inv, st)
	clear := st.Clone()
	clear.FillAlpha = 0
	d.ShowText(fakeRun(f, "z", 40, 130, 12), &clear)

	// Not page text: annotations and Type 3 procedures.
	d.BeginAnnotation(&device.Annotation{Subtype: "Widget"})
	d.ShowText(fakeRun(f, "no", 20, 110, 12), st)
	d.EndAnnotation()
	d.BeginType3Glyph(&device.Type3Glyph{Font: f}, st)
	d.ShowText(fakeRun(f, "no", 20, 110, 12), st)
	d.EndType3Glyph()

	// Clipped: the clip excludes the glyph box.
	clipPath := &device.Path{}
	clipPath.Rect(0, 100, 100, 100)
	d.Clip(clipPath, device.NonZero, st)
	d.ShowText(fakeRun(f, "k", 20, 50, 12), st)
	d.PopClip()

	// No text, no glyph, no width: dropped; a glyph without text but with a GID is U+FFFD.
	odd := &device.GlyphRun{Font: f, Size: 12, HScale: 1, Matrix: device.Identity, Glyphs: []device.Glyph{{}, {HasGID: true, Width: 0.5}}}
	d.ShowText(odd, st)

	g := d.glyphs
	if len(g) != 2+2+1+1+1+1 {
		t.Fatalf("%d glyphs", len(g))
	}
	if g[0].Text != "a" || g[0].MCID != 7 || g[0].Color != 0xff0000 || d.Side().FontName(&g[0]) != "Helvetica" {
		t.Fatalf("first glyph %+v", g[0])
	}
	// The glyph stands on the upright page at its user-space baseline.
	if g[0].M[5] != 170 || g[0].M[3] != 12 || g[1].M[4] != 26 {
		t.Fatalf("matrix %v %v", g[0].M, g[1].M)
	}
	if g[2].Span != 1 || func() bool { a, ok := d.Side().ActualText(&g[2]); return !ok || a != "X" }() || g[3].Actual != 0 || g[3].Span != 1 {
		t.Fatalf("span %+v %+v", g[2], g[3])
	}
	if !g[4].Invisible || !g[5].Invisible || g[0].Invisible {
		t.Fatalf("invisible: %v %v %v", g[4].Invisible, g[5].Invisible, g[0].Invisible)
	}
	if !g[6].Clipped {
		t.Fatalf("clipped %+v", g[6])
	}
	if g[7].Text != "\uFFFD" {
		t.Fatalf("unknown text %q", g[7].Text)
	}
	if g[0].FontID != 0 || g[4].FontID != 0 {
		t.Fatalf("font ids")
	}
}

func TestTextDeviceVerticalAndLimit(t *testing.T) {
	d := NewDevice()
	d.BeginPage(&device.Page{Width: 100, Height: 100})
	run := &device.GlyphRun{Size: 10, HScale: 1, Vertical: true, Matrix: device.Matrix{A: 1, D: 1, E: 50, F: 20},
		Glyphs: []device.Glyph{{Unicode: "日", HasGID: true, Width: 1, VX: 0.5, VY: 0.88, W1: -1}}}
	d.ShowText(run, fakeState(100))
	g := d.glyphs[0]
	if !g.Vertical || g.Advance != 1 {
		t.Fatalf("%+v", g)
	}
	// Origin 1 is the origin plus the position vector (5, 8.8 points up).
	if g.M[4] != 55 || g.M[5] < 28 || g.M[5] > 29 {
		t.Fatalf("origin %v", g.M)
	}
	// The glyph limit is checked before each glyph is built.
	d = NewDevice()
	d.BeginPage(&device.Page{Width: 100, Height: 100})
	big := &device.GlyphRun{Size: 1, HScale: 1, Matrix: device.Identity, Glyphs: make([]device.Glyph, DefaultMaxGlyphs+10)}
	for i := range big.Glyphs {
		big.Glyphs[i] = device.Glyph{Unicode: "a", Width: 0.5}
	}
	d.ShowText(big, fakeState(100))
	if !d.overflow || len(d.glyphs) != DefaultMaxGlyphs {
		t.Fatalf("overflow %v glyphs %d", d.overflow, len(d.glyphs))
	}
}

func TestParseMarkedProps(t *testing.T) {
	cases := []struct {
		in     string
		mcid   int
		has    bool
		actual string
	}{
		{"<</MCID 3>>", 3, true, ""},
		{"<</ActualText <feff00480069> /MCID 12 /P 3 0 R>>", 12, true, "Hi"},
		{"<</A <</MCID 9>> /B [1 2 <</MCID 8>>] /MCID 4>>", 4, true, ""},
		{"<</Type /OC>>", 0, false, ""},
		{"", 0, false, ""},
		{"<</MCID", 0, false, ""},
		{"<<<<<<<<", 0, false, ""},
	}
	for _, c := range cases {
		p := parseMarkedProps(c.in)
		if p.mcid != c.mcid || p.hasMCID != c.has || p.actual != c.actual {
			t.Errorf("%q: %+v", c.in, p)
		}
	}
}
