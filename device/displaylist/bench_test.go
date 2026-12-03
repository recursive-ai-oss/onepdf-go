package displaylist_test

import (
	"io"
	"testing"

	"recursiveai.org/go/onepdf/device"
	"recursiveai.org/go/onepdf/device/displaylist"
)

// drive feeds a synthetic text-and-vector page to dev: n paths with a state
// change every few items, and a text run for every tenth.
func drive(dev device.Device, n int) {
	st := device.NewState()
	st.CTM = device.Matrix{A: 1, D: -1, F: 800}
	font := &device.Font{Name: "F1"}
	var p device.Path
	run := &device.GlyphRun{Font: font, Size: 10, HScale: 1, Matrix: device.Identity, Codes: []byte("hello"),
		Glyphs: []device.Glyph{{Code: 'h', Width: 0.5, Unicode: "h"}, {Code: 'e', X: 5, Width: 0.5, Unicode: "e"},
			{Code: 'l', X: 10, Width: 0.5, Unicode: "l"}, {Code: 'l', X: 15, Width: 0.5, Unicode: "l"},
			{Code: 'o', X: 20, Width: 0.5, Unicode: "o"}}}
	dev.BeginPage(&device.Page{Box: device.Rect{X1: 600, Y1: 800}, BoxName: device.CropBox, UserUnit: 1, Scale: 1,
		Width: 600, Height: 800, Base: st.CTM})
	for i := 0; i < n; i++ {
		if i%3 == 0 {
			st.Fill = device.RGBColor(float64(i%7)/7, 0.5, 0.25)
		}
		x, y := float64(i%60)*10, float64(i/60%80)*10
		p.Reset()
		p.Rect(x, y, 8, 8)
		dev.FillPath(&p, device.NonZero, &st)
		if i%10 == 0 {
			run.Matrix = device.Translate(x, y)
			dev.ShowText(run, &st)
		}
	}
	dev.EndPage()
}

func record(n int) *displaylist.List {
	rec := displaylist.NewRecorder()
	drive(rec, n)
	return rec.List()
}

type sink struct {
	device.Base
	n int
}

func (s *sink) FillPath(*device.Path, device.FillRule, *device.State) { s.n++ }
func (s *sink) ShowText(*device.GlyphRun, *device.State)              { s.n++ }

func BenchmarkRecord(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		record(4800)
	}
}

func BenchmarkReplayAll(b *testing.B) {
	l := record(4800)
	var s sink
	l.Replay(&s, nil)
	if s.n != 4800+480 {
		b.Fatalf("replayed %d calls", s.n)
	}
	b.ReportAllocs()
	for b.Loop() {
		l.Replay(&s, nil)
	}
}

func BenchmarkReplayTile(b *testing.B) {
	l := record(4800)
	clip := device.Rect{X0: 0, Y0: 0, X1: 256, Y1: 256}
	var s sink
	l.Replay(&s, &clip)
	if s.n == 0 || s.n >= 4800 {
		b.Fatalf("tile replayed %d calls", s.n)
	}
	b.ReportAllocs()
	for b.Loop() {
		l.Replay(&s, &clip)
	}
}

func BenchmarkWriteText(b *testing.B) {
	l := record(4800)
	b.ReportAllocs()
	for b.Loop() {
		if err := l.WriteText(io.Discard); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkParseText(b *testing.B) {
	text := []byte(record(4800).Text())
	if _, err := displaylist.ParseText(text); err != nil {
		b.Fatal(err)
	}
	b.SetBytes(int64(len(text)))
	b.ReportAllocs()
	for b.Loop() {
		displaylist.ParseText(text)
	}
}
