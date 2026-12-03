package truetype

import (
	"os"
	"testing"
)

func BenchmarkParse(b *testing.B) {
	data, err := os.ReadFile("../../testdata/fonts/kit-tt.ttf")
	if err != nil {
		b.Skip(err)
	}
	if _, err := Parse(data); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	for b.Loop() {
		Parse(data)
	}
}

func BenchmarkOutline(b *testing.B) {
	f := load(b, "kit-tt.ttf")
	p, err := f.Outline(2)
	if err != nil || p.Empty() {
		b.Fatal("no outline", err)
	}
	b.ReportAllocs()
	for b.Loop() {
		f.Outline(2)
	}
}

func BenchmarkOutlineTricky(b *testing.B) {
	f := load(b, "kit-tricky-mingliu.ttf")
	b.ReportAllocs()
	for b.Loop() {
		for g := 0; g < f.NumGlyphs; g++ {
			f.Outline(g)
		}
	}
}
