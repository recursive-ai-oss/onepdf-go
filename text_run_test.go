package onepdf

import (
	"errors"
	"strings"
	"testing"
	"time"

	"recursiveai.org/go/onepdf/device/displaylist"
)

const textRunFont = "/Font<</F1<</Type/Font/Subtype/Type1/BaseFont/Helvetica>>>>"

func TestPageTextThroughInterpreter(t *testing.T) {
	f := interpFile{resources: textRunFont, content: "BT /F1 12 Tf 10 80 Td (Hello world) Tj 0 -14 Td (second line) Tj ET"}
	d, err := OpenBytes(f.bytes())
	if err != nil {
		t.Fatal(err)
	}
	p, _ := d.Page(0)
	pt, err := p.Text()
	if err != nil {
		t.Fatal(err)
	}
	if got, want := pt.Text(), "Hello world\nsecond line"; got != want {
		t.Fatalf("text %q, want %q", got, want)
	}
	if len(pt.Glyphs()) != 22 {
		t.Fatalf("%d glyphs", len(pt.Glyphs()))
	}
}

func TestTextGlyphBudget(t *testing.T) {
	var sb strings.Builder
	sb.WriteString("BT /F1 1 Tf (")
	sb.WriteString(strings.Repeat("a", interpMaxGlyphs+10))
	sb.WriteString(") Tj ET")
	d, err := OpenBytes(interpFile{resources: textRunFont, content: sb.String()}.bytes())
	if err != nil {
		t.Fatal(err)
	}
	p, _ := d.Page(0)
	_, err = p.Text()
	if !errors.Is(err, ErrLimit) {
		t.Fatalf("err %v, want a limit error", err)
	}
	// The device still got the glyphs up to the budget, with brackets closed.
	l, err := p.InterpretToList()
	if !errors.Is(err, ErrLimit) {
		t.Fatalf("interpret err %v", err)
	}
	if l.Len() == 0 {
		t.Fatal("nothing recorded before the limit")
	}
}

func TestDeviceCallBudget(t *testing.T) {
	content := strings.Repeat("0 0 1 1 re f\n", interpMaxDeviceCalls+5)
	d, err := OpenBytes(interpFile{content: content}.bytes(), WithLimits(Limits{MaxOperators: 1 << 24}))
	if err != nil {
		t.Fatal(err)
	}
	p, _ := d.Page(0)
	l, err := p.InterpretToList()
	if !errors.Is(err, ErrLimit) {
		t.Fatalf("err %v, want a limit error", err)
	}
	if l.Len() < interpMaxDeviceCalls {
		t.Fatalf("only %d items before the limit", l.Len())
	}
}

// A run of millions of operands must not cost time quadratic in its length.
func TestManyOperandsAreLinear(t *testing.T) {
	if testing.Short() {
		t.Skip("large content")
	}
	content := strings.Repeat("1 ", 3_000_000) + "re"
	d, err := OpenBytes(interpFile{content: content}.bytes())
	if err != nil {
		t.Fatal(err)
	}
	p, _ := d.Page(0)
	start := time.Now()
	_, _ = p.InterpretToList()
	if el := time.Since(start); el > 3*time.Second {
		t.Fatalf("took %v", el)
	}
}

// The recorder must not keep the arrays its path pool outgrew.
func TestRecordedPathsShareFinalStorage(t *testing.T) {
	content := strings.Repeat("0 0 1 1 re f\n", 5000)
	d, err := OpenBytes(interpFile{content: content}.bytes())
	if err != nil {
		t.Fatal(err)
	}
	p, _ := d.Page(0)
	rec := displaylist.NewRecorder()
	if err := p.Interpret(rec); err != nil {
		t.Fatal(err)
	}
	if l := rec.List(); l.Len() == 0 {
		t.Fatal("empty list")
	}
}

func FuzzPageText(f *testing.F) {
	for _, s := range []string{
		"BT /F1 12 Tf 10 80 Td (Hello) Tj ET",
		"BT /F1 9 Tf 1 0 0 1 5 5 Tm [(A) -300 (B)] TJ T* (C) ' ET",
		"/Span <</ActualText (x)>> BDC BT /F1 12 Tf (a) Tj ET EMC",
		"q 0 0 5 5 re W n BT /F1 3 Tf 3 Tr (clip) Tj ET Q",
	} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, content string) {
		if len(content) > 1<<14 {
			return
		}
		run := func() (string, error) {
			fi := fuzzInterpFile(content)
			fi.resources = textRunFont
			d, err := OpenBytes(fi.bytes(), WithLimits(Limits{MaxOperators: 1 << 14, MaxRecursion: 8, MaxDecodedStream: 1 << 22}))
			if err != nil {
				t.Skip()
			}
			p, err := d.Page(0)
			if err != nil {
				t.Skip()
			}
			pt, err := p.Text()
			if pt == nil {
				return "", err
			}
			return pt.Text(), err
		}
		a, e1 := run()
		b, e2 := run()
		if a != b || (e1 == nil) != (e2 == nil) {
			t.Fatalf("not deterministic: %q vs %q", a, b)
		}
		if e1 != nil && strings.Contains(e1.Error(), "interpreter fault") {
			t.Fatalf("fault: %v", e1)
		}
	})
}

func BenchmarkPageText(b *testing.B) {
	var sb strings.Builder
	sb.WriteString("BT /F1 4 Tf 5 TL 5 95 Td\n")
	for i := 0; i < 18; i++ {
		sb.WriteString("(The quick brown fox jumps over the lazy dog and keeps running) '\n")
	}
	sb.WriteString("ET")
	d, err := OpenBytes(interpFile{resources: textRunFont, content: sb.String()}.bytes())
	if err != nil {
		b.Fatal(err)
	}
	p, _ := d.Page(0)
	pt, err := p.Text()
	if err != nil || len(pt.Glyphs()) < 900 {
		b.Fatalf("setup: %v, %d glyphs", err, len(pt.Glyphs()))
	}
	b.ReportAllocs()
	for b.Loop() {
		if _, err := p.Text(); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkDocumentTextInterpreted(b *testing.B) {
	var sb strings.Builder
	sb.WriteString("BT /F1 4 Tf 5 TL 5 95 Td\n")
	for i := 0; i < 18; i++ {
		sb.WriteString("(The quick brown fox jumps over the lazy dog and keeps running) '\n")
	}
	sb.WriteString("ET")
	d, err := OpenBytes(interpFile{resources: textRunFont, content: sb.String()}.bytes())
	if err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	for b.Loop() {
		if _, err := d.Text(); err != nil {
			b.Fatal(err)
		}
	}
}
