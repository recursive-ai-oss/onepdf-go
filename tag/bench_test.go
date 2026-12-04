package tag_test

import (
	"strings"
	"testing"

	"recursiveai.org/go/onepdf"
	"recursiveai.org/go/onepdf/tag"
	"recursiveai.org/go/onepdf/text"
)

// BenchmarkTag tags a page of 60 lines, each its own block, and reports what it costs.
func BenchmarkTag(b *testing.B) {
	var sb strings.Builder
	sb.WriteString("BT /F1 8 Tf ")
	for i := 0; i < 60; i++ {
		sb.WriteString("1 0 0 1 10 ")
		sb.WriteString(strings.Repeat("9", 1))
		sb.WriteString(" Tm (line of words in a paragraph) Tj ")
	}
	sb.WriteString("ET")
	data := pdfWith(sb.String(), "/Resources <</Font <</F1 5 0 R>>>>", tagFont)
	b.ReportAllocs()
	for b.Loop() {
		doc, err := onepdf.OpenBytes(data, onepdf.WithEditing())
		if err != nil {
			b.Fatal(err)
		}
		pages, err := text.Extract(doc, text.WithRetainGlyphs(true))
		if err != nil {
			b.Fatal(err)
		}
		if _, err := tag.Tag(doc, pages, func(tag.BlockInfo) tag.BlockRole { return tag.BlockParagraph() }); err != nil {
			b.Fatal(err)
		}
	}
}
