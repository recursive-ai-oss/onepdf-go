package layout

import (
	"fmt"
	"io"
	"strings"
	"testing"
)

var benchSink int

// bookDoc is 500 justified pages of paragraphs.
func bookDoc(b testing.TB) (*Document, int) {
	f := NewFonts()
	if _, err := f.Add(fontData(b, "kit-serif.ttf"), FontSpec{Family: "Serif"}); err != nil {
		b.Fatal(err)
	}
	f.Default = "Serif"
	var words []string
	for i := 0; i < 90; i++ {
		words = append(words, fmt.Sprintf("word%d", i%37))
	}
	para := strings.Join(words, " ")
	col := &Column{Spacing: 4}
	for i := 0; i < 2600; i++ {
		col.Items = append(col.Items, &TextBlock{Paragraph: Paragraph{Spans: []Span{{Text: para}}, Align: AlignJustify}})
	}
	d := &Document{Fonts: f, DefaultStyle: TextStyle{Size: 10, LineHeight: 1.2},
		Sections: []*Section{{Size: A5, Margin: All(40), Content: col}}}
	return d, 500
}

func countPages(b testing.TB, d *Document) int {
	run := d.Begin()
	n := 0
	for _, err := range run.Pages() {
		if err != nil {
			b.Fatal(err)
		}
		n++
	}
	return n
}

// BenchmarkBook500 lays out about 500 justified pages (engine only, no output).
func BenchmarkBook500(b *testing.B) {
	d, _ := bookDoc(b)
	pages := countPages(b, d)
	if pages < 400 || pages > 700 {
		b.Fatalf("book has %d pages", pages)
	}
	b.ReportAllocs()
	for b.Loop() {
		benchSink += countPages(b, d)
	}
	b.ReportMetric(float64(pages), "pages")
}

func tableDoc(b testing.TB, rows int) *Document {
	f := NewFonts()
	if _, err := f.Add(fontData(b, "kit-serif.ttf"), FontSpec{Family: "Serif"}); err != nil {
		b.Fatal(err)
	}
	f.Default = "Serif"
	t := &Table{
		Columns:     []TableColumn{{Kind: WidthConstant, Width: 50}, {Kind: WidthRelative}, {Kind: WidthRelative}, {Kind: WidthConstant, Width: 60}},
		CellPadding: All(2),
		CellBorder:  AllBorders(0.5, Black),
		Header:      []*TableRow{{Cells: []*TableCell{{Content: Text("No")}, {Content: Text("Name")}, {Content: Text("Note")}, {Content: Text("Total")}}}},
	}
	for i := 0; i < rows; i++ {
		t.Rows = append(t.Rows, &TableRow{Cells: []*TableCell{
			{Content: Text(fmt.Sprint(i))}, {Content: Text("Item name number " + fmt.Sprint(i))},
			{Content: Text("A note of a few words for row " + fmt.Sprint(i))}, {Content: Text(fmt.Sprintf("%d.%02d", i, i%100))}}})
	}
	return &Document{Fonts: f, DefaultStyle: TextStyle{Size: 10}, Sections: []*Section{{Size: A4, Margin: All(36), Content: t}}}
}

// BenchmarkTable10k lays out a 10,000-row table (engine only, no output).
func BenchmarkTable10k(b *testing.B) {
	d := tableDoc(b, 10000)
	pages := countPages(b, d)
	if pages < 100 {
		b.Fatalf("table has %d pages", pages)
	}
	b.ReportAllocs()
	for b.Loop() {
		benchSink += countPages(b, d)
	}
	b.ReportMetric(float64(pages), "pages")
}

// BenchmarkParagraph shapes and breaks one long paragraph.
func BenchmarkParagraph(b *testing.B) {
	f := NewFonts()
	if _, err := f.Add(fontData(b, "kit-serif.ttf"), FontSpec{Family: "Serif"}); err != nil {
		b.Fatal(err)
	}
	e := NewEngine(f)
	e.Defaults = TextStyle{Size: 10}
	text := strings.Repeat("The quick brown fox jumps over the lazy dog. ", 200)
	b.ReportAllocs()
	for b.Loop() {
		sp, err := e.Shape(&Paragraph{Spans: []Span{{Text: text}}, Align: AlignJustify})
		if err != nil {
			b.Fatal(err)
		}
		benchSink += len(sp.Layout(300).Lines)
	}
}

func TestBookLaysOut(t *testing.T) {
	if testing.Short() {
		t.Skip("book layout is a stress test")
	}
	d, _ := bookDoc(t)
	if n := countPages(t, d); n < 400 {
		t.Fatalf("%d pages", n)
	}
}

// reportDoc is a report of heading, text and a table per section row group; rows
// sets its length. It is written as a PDF, so the benchmark covers output too.
func reportDoc(b testing.TB, rows int) *Document {
	d := tableDoc(b, rows)
	return d
}

func benchPDF(b *testing.B, d *Document) {
	if _, err := d.WritePDF(io.Discard); err != nil {
		b.Fatal(err)
	}
	pages := countPages(b, d)
	b.ReportAllocs()
	for b.Loop() {
		if _, err := d.WritePDF(io.Discard); err != nil {
			b.Fatal(err)
		}
	}
	b.ReportMetric(float64(pages), "pages")
}

// BenchmarkInvoice writes a one-page document with a small table as a PDF.
func BenchmarkInvoice(b *testing.B) { benchPDF(b, reportDoc(b, 20)) }

// BenchmarkReport50 writes a table report of about 50 pages as a PDF.
func BenchmarkReport50(b *testing.B) { benchPDF(b, reportDoc(b, 2300)) }
