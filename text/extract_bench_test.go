package text

import (
	"fmt"
	"strings"
	"testing"

	"recursiveai.org/go/onepdf"
	"recursiveai.org/go/onepdf/device"
)

var benchVocabulary = strings.Fields("the of and to in is that for it as was with be by on not he this are or his from at which but have an had they you were their one all we can her has there been if more when will would who so no")

// benchDocument is a born-digital document: pages of Helvetica lines, ten words to a line.
func benchDocument(pages, lines int) []byte {
	objs := map[int]string{
		1: "<</Type/Catalog/Pages 2 0 R>>",
		3: "<</Type/Font/Subtype/Type1/BaseFont/Helvetica/Encoding/WinAnsiEncoding>>",
	}
	var kids []string
	seed := uint32(4)
	for p := 0; p < pages; p++ {
		var c strings.Builder
		c.WriteString("BT /F1 10 Tf 12 TL 40 760 Td\n")
		for l := 0; l < lines; l++ {
			ws := make([]string, 10)
			for i := range ws {
				seed = seed*1664525 + 1013904223
				ws[i] = benchVocabulary[int(seed>>16)%len(benchVocabulary)]
			}
			fmt.Fprintf(&c, "(%s) Tj T*\n", strings.Join(ws, " "))
		}
		c.WriteString("ET\n")
		objs[10+2*p] = "stream:\n" + c.String()
		objs[11+2*p] = fmt.Sprintf("<</Type/Page/Parent 2 0 R/MediaBox[0 0 612 792]/Resources<</Font<</F1 3 0 R>>>>/Contents %d 0 R>>", 10+2*p)
		kids = append(kids, fmt.Sprintf("%d 0 R", 11+2*p))
	}
	objs[2] = fmt.Sprintf("<</Type/Pages/Kids[%s]/Count %d>>", strings.Join(kids, " "), pages)
	return build(objs)
}

// BenchmarkExtract times whole-document extraction of 300 text pages at one
// worker, and the interpretation alone as the floor it cannot go under.
func BenchmarkExtract(b *testing.B) {
	data := benchDocument(300, 40)
	b.Run("text300", func(b *testing.B) {
		doc := open(b, data)
		pages, err := Extract(doc, WithParallelism(1))
		if err != nil || len(pages) != 300 || !strings.HasPrefix(pages[0].Text(), "") || len(pages[0].Blocks) != 1 {
			b.Fatal(err, len(pages))
		}
		b.ReportAllocs()
		for b.Loop() {
			d, err := onepdf.OpenBytes(data)
			if err != nil {
				b.Fatal(err)
			}
			ps, err := Extract(d, WithParallelism(1))
			if err != nil {
				b.Fatal(err)
			}
			n := 0
			for _, p := range ps {
				n += len(p.Text())
			}
			if n == 0 {
				b.Fatal("no text")
			}
		}
	})
	b.Run("interpret300", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			d, err := onepdf.OpenBytes(data)
			if err != nil {
				b.Fatal(err)
			}
			for i := 0; i < d.PageCount(); i++ {
				p, err := d.Page(i)
				if err != nil {
					b.Fatal(err)
				}
				if err := p.Interpret(&device.Base{}, onepdf.WithAnnotations(onepdf.AnnotationsNone), onepdf.WithGlyphOutlines(false)); err != nil {
					b.Fatal(err)
				}
			}
		}
	})
}
