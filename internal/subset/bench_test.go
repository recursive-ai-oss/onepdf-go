package subset_test

import (
	"testing"

	"recursiveai.org/go/onepdf/internal/cff"
	"recursiveai.org/go/onepdf/internal/subset"
	"recursiveai.org/go/onepdf/internal/truetype"
)

func BenchmarkSubsetTrueType(b *testing.B) {
	f, err := truetype.ParseFace(load(b, "kit-text.ttf"), 0)
	if err != nil {
		b.Fatal(err)
	}
	a, _ := f.GIDByName("A")
	if _, err := subset.Subset(f, []int{a, 3, 4}, subset.Options{}); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	for b.Loop() {
		if _, err := subset.Subset(f, []int{a, 3, 4}, subset.Options{}); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkSubsetCFF(b *testing.B) {
	f, err := cff.Parse(load(b, "kit-text.cff"))
	if err != nil {
		b.Fatal(err)
	}
	if _, err := subset.CFF(f, []int{3, 5, 9}, "B"); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	for b.Loop() {
		if _, err := subset.CFF(f, []int{3, 5, 9}, "B"); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkRewidthCFF(b *testing.B) {
	data := load(b, "kit-text.cff")
	f, err := cff.Parse(data)
	if err != nil {
		b.Fatal(err)
	}
	want := map[int]float64{3: 650, 5: 700}
	if _, err := subset.RewidthCFF(data, f, want); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	for b.Loop() {
		if _, err := subset.RewidthCFF(data, f, want); err != nil {
			b.Fatal(err)
		}
	}
}
