package onepdf

import (
	"bytes"
	"strings"
	"testing"
)

// Showing a run of shaped glyphs allocates a fixed few objects, however long
// the run is: no map, string or code slice per glyph or cluster.
func TestShowGlyphRunAllocsDoNotGrowWithGlyphs(t *testing.T) {
	ff := embedTestFont(t, "kit-text.ttf")
	w := NewDocumentWriter(&bytes.Buffer{}, WithDocumentID([]byte("0123456789abcdef")))
	font, err := w.AddFont(ff)
	if err != nil {
		t.Fatal(err)
	}
	pg, err := w.BeginPage(1000, 100, 0)
	if err != nil {
		t.Fatal(err)
	}
	pg.SetFont(font, 12)
	run := func(n int) []ShapedGlyph {
		gl := make([]ShapedGlyph, n)
		for i := range gl {
			gl[i] = ShapedGlyph{GID: 1 + i%3, Cluster: i, Advance: 600.25}
		}
		return gl
	}
	allocs := func(n int) float64 {
		gl, text := run(n), strings.Repeat("A", n)
		pg.ShowGlyphRun(10, 50, gl, text) // the first call records the glyphs in the font
		return testing.AllocsPerRun(10, func() { pg.ShowGlyphRun(10, 50, gl, text) })
	}
	small, large := allocs(4), allocs(400)
	// Buffer growth is logarithmic; nothing may scale with the run.
	if large > small+12 {
		t.Fatalf("allocations: %v for 4 glyphs, %v for 400", small, large)
	}
}
