package onepdf

import (
	"bytes"
	"fmt"
	"runtime"
	"testing"
)

// A writer that compresses pages on other goroutines writes the bytes a writer that
// compresses in place would: the order of the objects and every offset are the same,
// whatever the scheduler does.
func TestStreamWriterOutputDoesNotDependOnParallelism(t *testing.T) {
	build := func() []byte {
		var out bytes.Buffer
		w := NewDocumentWriter(&out, WithDocumentID([]byte("0123456789abcdef")))
		f, err := w.AddStandardFont(FontHelvetica)
		if err != nil {
			t.Fatal(err)
		}
		for i := 0; i < 40; i++ {
			p, err := w.BeginPage(200, 200, 0)
			if err != nil {
				t.Fatal(err)
			}
			p.SetFont(f, 12)
			for l := 0; l < 30; l++ {
				p.DrawText(fmt.Sprintf("page %d line %d of the same words again", i, l), 10, float64(190-l*6))
			}
			if err := p.Commit(); err != nil {
				t.Fatal(err)
			}
			if i == 17 {
				// A write between pages must wait for the pages still being compressed.
				if w.BytesWritten() == 0 {
					t.Error("nothing written after 18 pages")
				}
			}
		}
		if err := w.Finish(); err != nil {
			t.Fatal(err)
		}
		return out.Bytes()
	}
	old := runtime.GOMAXPROCS(1)
	defer runtime.GOMAXPROCS(old)
	serial := build()
	for _, n := range []int{4, 8} {
		runtime.GOMAXPROCS(n)
		if got := build(); !bytes.Equal(serial, got) {
			t.Fatalf("GOMAXPROCS=%d: output differs: %d bytes serial, %d parallel", n, len(serial), len(got))
		}
	}
	parallel := serial
	d, err := OpenBytes(parallel)
	if err != nil || d.PageCount() != 40 {
		t.Fatalf("reading it back: %v", err)
	}
}
