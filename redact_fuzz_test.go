package onepdf

import (
	"bytes"
	"math"
	"testing"
)

// FuzzRedact redacts a page whose content stream is arbitrary bytes. Nothing may panic, a call
// either fails closed or leaves a file that reopens, and the result repeats byte for byte.
func FuzzRedact(f *testing.F) {
	f.Add([]byte(redTextContent), 40.0, 79.0, 76.0, 91.0)
	f.Add([]byte("BT/F1 10 Tf 10 80 Td(SECRET)Tj T*(x)' 0 Tw ET q 1 0 0 rg 0 0 50 50 re f Q BI /W 1 /H 1 /CS /G /BPC 8 ID \x00 EI"), 0.0, 0.0, 60.0, 90.0)
	f.Add([]byte("BT /F1 10 Tf [(a) -500 (b)] TJ 14 TL (c) \" ET % comment (\n"), 5.0, 5.0, 95.0, 95.0)
	f.Fuzz(func(t *testing.T, content []byte, x0, y0, x1, y1 float64) {
		for _, v := range []float64{x0, y0, x1, y1} {
			if math.IsNaN(v) || math.IsInf(v, 0) {
				return
			}
		}
		data := redTestFile(string(content)).bytes()
		limits := WithLimits(Limits{MaxDecodedStream: 1 << 20, MaxObjects: 1 << 16})
		run := func() []byte {
			d, err := OpenBytes(data, WithEditing(), limits)
			if err != nil {
				return nil
			}
			if _, err := d.Redact([]RedactRegion{{Page: 0, Rect: NewRect(x0, y0, x1, y1)}}, RedactWithOverlay(RedactOverlay{})); err != nil {
				return nil
			}
			var buf bytes.Buffer
			if err := d.Save(&buf, WithDocumentID([]byte("0123456789abcdef"))); err != nil {
				return nil
			}
			if _, err := OpenBytes(buf.Bytes()); err != nil {
				t.Fatalf("a redacted file does not reopen: %v", err)
			}
			return buf.Bytes()
		}
		a, b := run(), run()
		if !bytes.Equal(a, b) {
			t.Fatal("two runs differ")
		}
	})
}

// BenchmarkRedactText redacts a page of 400 lines of text, a small area on one of them.
func BenchmarkRedactText(b *testing.B) {
	var sb []byte
	for i := 0; i < 400; i++ {
		sb = append(sb, []byte("BT /F1 4 Tf 5 "+itoa(990-i*2)+" Td (The quick brown fox jumps over the lazy dog 0123456789) Tj ET\n")...)
	}
	data := redTestFile(string(sb)).bytes()
	regions := []RedactRegion{{Page: 0, Rect: NewRect(40, 400, 80, 420)}}
	run := func() int {
		d, err := OpenBytes(data, WithEditing())
		if err != nil {
			b.Fatal(err)
		}
		res, err := d.Redact(regions)
		if err != nil {
			b.Fatal(err)
		}
		return res.GlyphsRemoved
	}
	if run() == 0 {
		b.Fatal("nothing was redacted")
	}
	b.SetBytes(int64(len(data)))
	b.ReportAllocs()
	for b.Loop() {
		run()
	}
}

// BenchmarkRedactSave is a redaction followed by the full save.
func BenchmarkRedactSave(b *testing.B) {
	data := redTestFile(redTextContent).bytes()
	regions := []RedactRegion{{Page: 0, Rect: NewRect(40, 79, 76, 91)}}
	var out bytes.Buffer
	b.ReportAllocs()
	for b.Loop() {
		d, err := OpenBytes(data, WithEditing())
		if err != nil {
			b.Fatal(err)
		}
		if _, err := d.Redact(regions); err != nil {
			b.Fatal(err)
		}
		out.Reset()
		if err := d.Save(&out); err != nil {
			b.Fatal(err)
		}
	}
}
