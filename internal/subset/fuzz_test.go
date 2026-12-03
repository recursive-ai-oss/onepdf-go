package subset_test

import (
	"bytes"
	"testing"

	"recursiveai.org/go/onepdf/internal/cff"
	"recursiveai.org/go/onepdf/internal/subset"
	"recursiveai.org/go/onepdf/internal/truetype"
)

// Subsetting a damaged TrueType program, with any glyph list, neither panics
// nor hangs, and gives the same bytes twice.
func FuzzSubset(f *testing.F) {
	f.Add(load(f, "kit-text.ttf"), uint16(1), uint16(2), uint16(40000))
	f.Add(load(f, "kit-symbolic.ttf"), uint16(0), uint16(3), uint16(7))
	f.Fuzz(func(t *testing.T, data []byte, g1, g2, g3 uint16) {
		font, err := truetype.ParseFace(data, 0)
		if err != nil {
			return
		}
		glyphs := []int{int(g1), int(g2), int(g3)}
		opt := subset.Options{Advances: map[int]int{int(g1): 500}, Unicode: []subset.CmapEntry{{Code: 'A', GID: int(g2)}}}
		a, err := subset.Subset(font, glyphs, opt)
		if err != nil {
			return
		}
		b, err := subset.Subset(font, glyphs, opt)
		if err != nil || !bytes.Equal(a.Data, b.Data) {
			t.Fatal("the same subset twice differs")
		}
		if _, err := truetype.ParseFace(a.Data, 0); err != nil {
			t.Fatalf("a subset does not read back: %v", err)
		}
		_, _ = subset.SetAdvances(font, map[int]int{int(g1): 300})
	})
}

// The CFF subsetter and the width rewriter on damaged programs.
func FuzzCFF(f *testing.F) {
	f.Add(load(f, "kit-text.cff"), uint16(3), uint16(9), uint16(650))
	f.Fuzz(func(t *testing.T, data []byte, g1, g2, w uint16) {
		font, err := cff.Parse(data)
		if err != nil {
			return
		}
		if r, err := subset.CFF(font, []int{int(g1), int(g2)}, "F"); err == nil {
			if _, err := cff.Parse(r.Data); err != nil {
				t.Fatalf("a subset does not read back: %v", err)
			}
		}
		out, err := subset.RewidthCFF(data, font, map[int]float64{int(g1): float64(w), int(g2): float64(w) / 4})
		if err != nil {
			return
		}
		back, err := cff.Parse(out)
		if err != nil {
			t.Fatalf("a rewritten program does not read back: %v", err)
		}
		if g := int(g1); g < font.NumGlyphs {
			if got, err := subset.GlyphWidth(back, g); err == nil && got != float64(w) && int(g2) != g {
				t.Fatalf("glyph %d has width %v, want %d", g, got, w)
			}
		}
	})
}
