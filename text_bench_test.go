package onepdf

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"recursiveai.org/go/onepdf/device"
)

// benchPage is a text-heavy page: two columns of 55 lines of about 45 glyphs.
func benchPage() []TextGlyph {
	var gs []TextGlyph
	for col := 0; col < 2; col++ {
		x0 := 40.0 + float64(col)*280
		for l := 0; l < 55; l++ {
			x, y := x0, 750-float64(l)*13
			for _, r := range fmt.Sprintf("line %02d of the running text that fills the column", l) {
				adv := 0.5
				if r == ' ' {
					adv = 0.25
				}
				gs = append(gs, TextGlyph{Text: string(r), Matrix: device.Matrix{A: 10, D: 10, E: x, F: y}, Advance: adv, MCID: -1, Color: 0})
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

// BenchmarkDocumentText times whole-document extraction of 100 such pages
// through the extraction device, with a stand-in page source.
func BenchmarkDocumentText(b *testing.B) {
	old := textRunPage
	defer func() { textRunPage = old }()
	f := &device.Font{Name: "F1", BaseFont: "Helvetica"}
	textRunPage = func(ctx context.Context, p *Page, dev device.Device) error {
		dev.BeginPage(&device.Page{Width: 612, Height: 792})
		for col := 0; col < 2; col++ {
			for l := 0; l < 55; l++ {
				dev.ShowText(fakeRun(f, fmt.Sprintf("line %02d of the running text that fills the column", l), 40+float64(col)*280, 750-float64(l)*13, 10), fakeState(792))
			}
		}
		dev.EndPage()
		return nil
	}
	var kids, pages strings.Builder
	objs := map[int]string{}
	for i := 0; i < 100; i++ {
		fmt.Fprintf(&kids, "%d 0 R ", 10+i)
		objs[10+i] = "<</Type /Page>>"
	}
	objs[2] = "<</Type /Pages/Kids [" + kids.String() + "]/Count 100>>"
	_ = pages
	d := pagesDoc(b, "", objs)
	for _, par := range []int{1, 4} {
		b.Run(fmt.Sprintf("parallel=%d", par), func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				out, err := d.Text(WithTextParallelism(par))
				if err != nil || len(out) != 100 {
					b.Fatal(err)
				}
			}
		})
	}
}
