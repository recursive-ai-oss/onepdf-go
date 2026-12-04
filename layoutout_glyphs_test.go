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

// BenchmarkShowGlyphRunPlain shows runs of 20 ASCII glyphs, one glyph for each byte, as a table cell
// is drawn: the case the layout engine produces most.
func BenchmarkShowGlyphRunPlain(b *testing.B) {
	ff := embedTestFont(b, "kit-text.ttf")
	w := NewDocumentWriter(&bytes.Buffer{}, WithDocumentID([]byte("0123456789abcdef")))
	font, err := w.AddFont(ff)
	if err != nil {
		b.Fatal(err)
	}
	pg, err := w.BeginPage(1000, 100, 0)
	if err != nil {
		b.Fatal(err)
	}
	pg.SetFont(font, 12)
	const text = "Item name number 1234"
	gl := make([]ShapedGlyph, len(text))
	for i := range gl {
		gl[i] = ShapedGlyph{GID: 1 + strings.IndexByte("Item namubr1234", text[i]), Cluster: i}
		gl[i].Advance = font.(glyphAdvancer).glyphAdvance(gl[i].GID)
	}
	pg.ShowGlyphRun(10, 50, gl, text)
	if pg.Err() != nil {
		b.Fatal(pg.Err(), ff.GlyphCount())
	}
	b.ReportAllocs()
	for b.Loop() {
		pg.ContentBuilder.w.buf = pg.ContentBuilder.w.buf[:0]
		pg.ShowGlyphRun(10, 50, gl, text)
	}
}

// The plain fast path writes the bytes of the general path, for runs of every kind: plain ones,
// ones with gaps, and ones it must decline.
func TestShowPlainWritesTheGeneralBytes(t *testing.T) {
	ff := embedTestFont(t, "kit-text.ttf")
	const chars = "Item namubr1234"
	rng := uint32(7)
	next := func(n int) int {
		rng = rng*1664525 + 1013904223
		return int(rng>>8) % n
	}
	type run struct {
		gl   []ShapedGlyph
		text string
	}
	var runs []run
	for i := 0; i < 300; i++ {
		n := 1 + next(30)
		text := make([]byte, n)
		for k := range text {
			text[k] = chars[next(len(chars))]
		}
		gl := make([]ShapedGlyph, n)
		for k := range gl {
			gl[k] = ShapedGlyph{GID: 1 + strings.IndexByte(chars, text[k]), Cluster: k}
		}
		runc := string(text)
		switch next(5) {
		case 0: // a glyph that stands for other text
			gl[next(n)].GID = 1 + next(14)
		case 1: // an offset
			gl[next(n)].DX = float64(next(40) - 20)
		case 2: // a cluster out of step
			if n > 1 {
				gl[next(n)].Cluster = next(n)
			}
		}
		runs = append(runs, run{gl, runc})
	}
	write := func(plain bool) ([]byte, []float64) {
		noPlainShow = !plain
		defer func() { noPlainShow = false }()
		w := NewDocumentWriter(&bytes.Buffer{}, WithDocumentID([]byte("0123456789abcdef")))
		font, err := w.AddFont(ff)
		if err != nil {
			t.Fatal(err)
		}
		pg, err := w.BeginPage(1000, 100, 0)
		if err != nil {
			t.Fatal(err)
		}
		pg.SetFont(font, 11.5)
		adv := font.(glyphAdvancer)
		var totals []float64
		for pass := 0; pass < 2; pass++ { // the second pass finds every glyph known
			for i, r := range runs {
				for k := range r.gl {
					r.gl[k].Advance = adv.glyphAdvance(r.gl[k].GID)
					if i%3 == 0 && k%4 == 1 {
						r.gl[k].Advance += 0.4 * float64(1+k%3) // off the font's width: a gap
					}
				}
				totals = append(totals, pg.ShowGlyphRun(10+float64(i), 50, r.gl, r.text))
			}
		}
		if pg.Err() != nil {
			t.Fatal(pg.Err())
		}
		return append([]byte(nil), pg.ContentBuilder.w.buf...), totals
	}
	want, wantTotals := write(false)
	got, gotTotals := write(true)
	if !bytes.Equal(got, want) {
		t.Fatalf("the fast path wrote %d bytes that differ from the general path's %d", len(got), len(want))
	}
	for i := range wantTotals {
		if gotTotals[i] != wantTotals[i] {
			t.Fatalf("run %d: total advance %v, general path %v", i, gotTotals[i], wantTotals[i])
		}
	}
}
