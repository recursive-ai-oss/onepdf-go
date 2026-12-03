package type1

import "testing"

func BenchmarkParse(b *testing.B) {
	data := readFont(b)
	if _, err := Parse(data); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	for b.Loop() {
		Parse(data)
	}
}

func BenchmarkOutline(b *testing.B) {
	f, err := Parse(readFont(b))
	if err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	for b.Loop() {
		f.Outline("A")
	}
}
