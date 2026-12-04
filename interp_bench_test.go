package onepdf

import (
	"fmt"
	"strings"
	"testing"

	"recursiveai.org/go/onepdf/device"
)

// vectorPage is a map-like page: many short curved and straight strokes and
// small filled polygons with changing colours.
func vectorPage(n int) interpFile {
	var b strings.Builder
	x := uint32(12345)
	rnd := func() float64 {
		x = x*1664525 + 1013904223
		return float64(x>>8&0xffff) / 655.35
	}
	for i := 0; i < n; i++ {
		fmt.Fprintf(&b, "%.2f %.2f %.2f rg %.2f %.2f %.2f RG %.1f w\n", rnd()/100, rnd()/100, rnd()/100, rnd()/100, rnd()/100, rnd()/100, rnd()/50)
		fmt.Fprintf(&b, "%.2f %.2f m %.2f %.2f l %.2f %.2f %.2f %.2f %.2f %.2f c ", rnd(), rnd(), rnd(), rnd(), rnd(), rnd(), rnd(), rnd(), rnd(), rnd())
		if i%3 == 0 {
			b.WriteString("h b\n")
		} else {
			b.WriteString("S\n")
		}
	}
	return interpFile{content: b.String()}
}

// textPage is a text-heavy page: lines of Courier text with kerning arrays.
func textPage(lines int) interpFile {
	var b strings.Builder
	b.WriteString("BT /F1 9 Tf 10 TL 10 780 Td\n")
	for i := 0; i < lines; i++ {
		fmt.Fprintf(&b, "[(The quick brown fox) -20 ( jumps over the lazy dog, line %d of the page,) 15 ( again and again until the end.)] TJ T*\n", i)
	}
	b.WriteString("ET")
	return interpFile{content: b.String(), resources: "/Font<</F1<</Type/Font/Subtype/Type1/BaseFont/Courier>>>>"}
}

func benchInterpret(b *testing.B, f interpFile, wantItems int) {
	d, err := OpenBytes(f.bytes())
	if err != nil {
		b.Fatal(err)
	}
	p, _ := d.Page(0)
	l, err := p.InterpretToList()
	if err != nil {
		b.Fatal(err)
	}
	if l.Len() < wantItems {
		b.Fatalf("list has %d items, want at least %d", l.Len(), wantItems)
	}
	b.ReportAllocs()
	b.SetBytes(int64(len(f.content)))
	for b.Loop() {
		if err := p.Interpret(device.Base{}); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkInterpretVector(b *testing.B) { benchInterpret(b, vectorPage(5000), 5000) }
func BenchmarkInterpretText(b *testing.B)   { benchInterpret(b, textPage(70), 70) }

func BenchmarkInterpretVectorToList(b *testing.B) {
	f := vectorPage(5000)
	d, _ := OpenBytes(f.bytes())
	p, _ := d.Page(0)
	b.ReportAllocs()
	b.SetBytes(int64(len(f.content)))
	for b.Loop() {
		if _, err := p.InterpretToList(); err != nil {
			b.Fatal(err)
		}
	}
}

// Path painting must not allocate per operator, and recording must not
// allocate per item: the bounds are loose multiples of the page's item count
// that a regression to one allocation per operand or per state copy exceeds.
func TestInterpretAllocationBounds(t *testing.T) {
	const n = 1000
	d, err := OpenBytes(vectorPage(n).bytes())
	if err != nil {
		t.Fatal(err)
	}
	p, err := d.Page(0)
	if err != nil {
		t.Fatal(err)
	}
	if err := p.Interpret(device.Base{}); err != nil { // warm caches
		t.Fatal(err)
	}
	bare := testing.AllocsPerRun(5, func() {
		if err := p.Interpret(device.Base{}); err != nil {
			t.Fatal(err)
		}
	})
	if bare > 100 {
		t.Errorf("interpreting %d paths into a bare device made %.0f allocations, want a constant", n, bare)
	}
	rec := testing.AllocsPerRun(5, func() {
		if _, err := p.InterpretToList(); err != nil {
			t.Fatal(err)
		}
	})
	if rec > n/2 {
		t.Errorf("recording %d paths made %.0f allocations, want well under one per path", n, rec)
	}
}

// Showing a string makes no allocation of its own: one run, one glyph buffer
// and one string buffer serve the page. What is left is the parser's, about
// nine allocations a line; a run, its glyphs and its codes per string would
// add nine more and pass the bound.
func TestInterpretTextAllocationBound(t *testing.T) {
	const lines = 500
	d, err := OpenBytes(textPage(lines).bytes())
	if err != nil {
		t.Fatal(err)
	}
	p, err := d.Page(0)
	if err != nil {
		t.Fatal(err)
	}
	if err := p.Interpret(device.Base{}); err != nil { // warm caches
		t.Fatal(err)
	}
	got := testing.AllocsPerRun(5, func() {
		if err := p.Interpret(device.Base{}); err != nil {
			t.Fatal(err)
		}
	})
	if got > 12*lines {
		t.Errorf("showing %d strings made %.0f allocations, want under 12 a line", 3*lines, got)
	}
}
