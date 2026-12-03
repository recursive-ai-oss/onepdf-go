package onepdf

import (
	"bytes"
	"fmt"
	"testing"
)

// benchFile has n small objects (10..) and one Flate content stream.
func benchFile(n int) []byte {
	b := newPDF("1.7")
	offs := map[int]int{0: 0}
	offs[1] = b.obj(1, 0, "<</Type /Catalog/Pages 2 0 R>>")
	offs[2] = b.obj(2, 0, "<</Type /Pages/Kids [3 0 R]/Count 1>>")
	offs[3] = b.obj(3, 0, "<</Type /Page/Parent 2 0 R/MediaBox [0 0 200 200]/Contents 4 0 R>>")
	offs[4] = b.stream(4, "/Filter /FlateDecode", zlibBytes(bytes.Repeat([]byte("0 0 m 10 10 l S\n"), 4000)))
	for i := 10; i < 10+n; i++ {
		offs[i] = b.obj(i, 0, fmt.Sprintf("<</N %d/Pad [1 2 3 4 5 6 7 8]/S (abcdefgh)>>", i))
	}
	b.table(offs, fmt.Sprintf("/Size %d/Root 1 0 R", 10+n))
	return b.bytes()
}

func BenchmarkOpenManyObjects(b *testing.B) {
	data := benchFile(50000)
	b.ReportAllocs()
	for b.Loop() {
		d, err := OpenBytes(data)
		if err != nil || d.PageCount() != 1 {
			b.Fatal(err)
		}
	}
}

// BenchmarkObjectsRandom reads objects in a scattered order, the first pass
// cold and later passes from the cache.
func BenchmarkObjectsRandom(b *testing.B) {
	const n = 50000
	data := benchFile(n)
	d, err := OpenBytes(data)
	if err != nil {
		b.Fatal(err)
	}
	if o, _ := d.Object(10 + 777); o == nil || o.(*Dict).IntOr("N", 0) != 10+777 {
		b.Fatal("wrong object")
	}
	b.ReportAllocs()
	i := 0
	for b.Loop() {
		i = (i + 7919) % n
		d.Object(10 + i)
	}
}

func BenchmarkObjectsRandomParallel(b *testing.B) {
	const n = 50000
	data := benchFile(n)
	d, err := OpenBytes(data)
	if err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		i := 0
		for pb.Next() {
			i = (i + 7919) % n
			d.Object(10 + i)
		}
	})
}

// BenchmarkDecodeStreamRepeat decodes the same Flate stream over and over, as a
// page read twice does.
func BenchmarkDecodeStreamRepeat(b *testing.B) {
	d, err := OpenBytes(benchFile(10))
	if err != nil {
		b.Fatal(err)
	}
	o, _ := d.Object(4)
	s := o.(*Stream)
	if x, err := s.Decode(); err != nil || len(x) != 16*4000 {
		b.Fatal(err, len(x))
	}
	b.ReportAllocs()
	for b.Loop() {
		s.Decode()
	}
}
