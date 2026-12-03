package cff

import "testing"

func BenchmarkParse(b *testing.B) {
	data := cffTable(b)
	if _, err := Parse(data); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	for b.Loop() {
		Parse(data)
	}
}

func BenchmarkOutline(b *testing.B) {
	f, err := Parse(cffTable(b))
	if err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	for b.Loop() {
		for g := 0; g < f.NumGlyphs; g++ {
			f.Outline(g)
		}
	}
}
