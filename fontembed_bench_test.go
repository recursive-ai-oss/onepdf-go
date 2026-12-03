package onepdf

import (
	"bytes"
	"testing"
)

// BenchmarkFontEmbedderFinish: draw three glyphs and write the font.
func BenchmarkFontEmbedderFinish(b *testing.B) {
	ff := embedTestFont(b, "kit-text.ttf")
	run := func() {
		doc, err := New()
		if err != nil {
			b.Fatal(err)
		}
		e, err := NewFontEmbedder(ff)
		if err != nil {
			b.Fatal(err)
		}
		for g := 1; g <= 3; g++ {
			if err := e.Use(g, "x"); err != nil {
				b.Fatal(err)
			}
		}
		if _, err := e.Finish(doc); err != nil {
			b.Fatal(err)
		}
	}
	run()
	b.ReportAllocs()
	for b.Loop() {
		run()
	}
}

// BenchmarkBuilderEmbeddedFont: a page of text drawn with an embedded font and saved.
func BenchmarkBuilderEmbeddedFont(b *testing.B) {
	ff := embedTestFont(b, "kit-text.ttf")
	run := func() int {
		doc, err := New()
		if err != nil {
			b.Fatal(err)
		}
		font, err := doc.AddFont(ff)
		if err != nil {
			b.Fatal(err)
		}
		if err := doc.InsertBlankPage(0, 200, 200); err != nil {
			b.Fatal(err)
		}
		bl, err := doc.BeginContent(0, PlaceOver)
		if err != nil {
			b.Fatal(err)
		}
		bl.SetFont(font, 12)
		for i := 0; i < 20; i++ {
			bl.DrawText("ABC ABC ABC ABC", 10, float64(10+i*8))
		}
		if err := bl.Commit(); err != nil {
			b.Fatal(err)
		}
		var out bytes.Buffer
		if err := doc.Save(&out); err != nil {
			b.Fatal(err)
		}
		return out.Len()
	}
	if run() == 0 {
		b.Fatal("empty output")
	}
	b.ReportAllocs()
	for b.Loop() {
		run()
	}
}
