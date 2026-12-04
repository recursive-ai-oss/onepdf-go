package text

import (
	"fmt"
	"strings"
	"testing"

	"recursiveai.org/go/onepdf/device"
)

// benchPage is a text-heavy page: two columns of 55 lines of about 45 glyphs.
func benchPage() []Glyph {
	var gs []Glyph
	for col := 0; col < 2; col++ {
		x0 := 40.0 + float64(col)*280
		for l := 0; l < 55; l++ {
			x, y := x0, 750-float64(l)*13
			for _, r := range fmt.Sprintf("line %02d of the running text that fills the column", l) {
				adv := 0.5
				if r == ' ' {
					adv = 0.25
				}
				gs = append(gs, Glyph{Text: string(r), Matrix: device.Matrix{A: 10, D: 10, E: x, F: y}, Advance: adv, MCID: -1, Color: 0})
				x += adv * 10
			}
		}
	}
	return gs
}

// BenchmarkAnalyzeGlyphs times the layout of one text-heavy page: words with
// positions, lines, blocks and the three plain-text forms.
func BenchmarkAnalyzeGlyphs(b *testing.B) {
	gs := benchPage()
	pg := GlyphPage{Width: 612, Height: 792, Glyphs: gs}
	p := AnalyzeGlyphs(pg)
	if n := len(p.Blocks); n != 2 || !strings.HasPrefix(p.Blocks[0].Lines[0].Text(), "line 00") {
		b.Fatalf("check failed: %d blocks", n)
	}
	words := 0
	for range p.Words() {
		words++
	}
	b.ReportAllocs()
	b.SetBytes(int64(len(gs)))
	for b.Loop() {
		p := AnalyzeGlyphs(pg)
		words = 0
		for w := range p.Words() {
			_ = w.Bounds
			words++
		}
	}
	b.ReportMetric(float64(words), "words/page")
}
