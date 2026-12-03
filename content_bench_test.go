package onepdf

import (
	"bytes"
	"io"
	"testing"
)

// BenchmarkBuilderText draws a text-heavy page: wrapping and showing a paragraph box.
func BenchmarkBuilderText(b *testing.B) {
	d := newCreateDoc(b, 1)
	f, _ := d.AddStandardFont("Helvetica")
	para := "The quick brown fox jumps over the lazy dog, and then the dog wakes up and chases it across the field. "
	var text string
	for i := 0; i < 20; i++ {
		text += para
	}
	run := func() int {
		pc, _ := d.BeginContent(0, PlaceOver)
		pc.SetFont(f, 10)
		pc.DrawTextBox(text, 36, 36, 540, 720, AlignJustify, 1.2)
		n := len(pc.w.buf)
		pc.Close()
		return n
	}
	if run() < 1000 {
		b.Fatal("the box drew nothing")
	}
	b.ReportAllocs()
	for b.Loop() {
		run()
	}
}

// BenchmarkBuilderPaths writes ten thousand path operators.
func BenchmarkBuilderPaths(b *testing.B) {
	d := newCreateDoc(b, 1)
	b.ReportAllocs()
	for b.Loop() {
		pc, _ := d.BeginContent(0, PlaceOver)
		for i := 0; i < 2500; i++ {
			x := float64(i % 500)
			pc.MoveTo(x, 10)
			pc.LineTo(x+3.25, 20.5)
			pc.CurveTo(x, 1, x+1, 2, x+2, 3)
			pc.Stroke()
		}
		if pc.Err() != nil {
			b.Fatal(pc.Err())
		}
		pc.Close()
	}
}

// BenchmarkWriterPages streams a hundred pages of text to a discarding output.
func BenchmarkWriterPages(b *testing.B) {
	page := func(w io.Writer) int64 {
		dw := NewDocumentWriter(w, WithWriterDocumentID(bytes.Repeat([]byte{1}, 16)))
		f, _ := dw.AddStandardFont("Times-Roman")
		for i := 0; i < 100; i++ {
			p, err := dw.BeginPage(612, 792, 0)
			if err != nil {
				b.Fatal(err)
			}
			p.SetFont(f, 11)
			for l := 0; l < 40; l++ {
				p.DrawText("A line of body text that is long enough to be typical of a page.", 72, 720-float64(l*16))
			}
			if err := p.Commit(); err != nil {
				b.Fatal(err)
			}
		}
		if err := dw.Finish(); err != nil {
			b.Fatal(err)
		}
		return dw.BytesWritten()
	}
	var buf bytes.Buffer
	if n := page(&buf); n < 10000 || int64(buf.Len()) != n {
		b.Fatalf("wrote %d bytes, buffer %d", n, buf.Len())
	}
	if d, err := OpenBytes(buf.Bytes()); err != nil || d.NumPages() != 100 {
		b.Fatalf("the output does not read back: %v", err)
	}
	b.ReportAllocs()
	for b.Loop() {
		page(io.Discard)
	}
}
