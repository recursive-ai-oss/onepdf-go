package text

import (
	"context"
	"testing"

	"recursiveai.org/go/onepdf"
	"recursiveai.org/go/onepdf/internal/ctxcheck"
)

// A nil context.Context means context.Background in every exported function that takes one.
func TestNilContext(t *testing.T) {
	var nilCtx context.Context // a typed nil, so vet does not object to passing it
	data := onePage("BT /F1 12 Tf 10 80 Td (Hello) Tj ET", runFont, nil)
	doc := func() *onepdf.Document { return open(t, data) }
	extractor := func() *Extractor {
		x, err := NewExtractor(doc())
		if err != nil {
			t.Fatal(err)
		}
		return x
	}
	cases := []ctxcheck.Case{
		{Name: "ExtractContext", Call: func() { ExtractContext(nilCtx, doc()) }},
		{Name: "PageContext", Call: func() { p, _ := doc().Page(0); PageContext(nilCtx, p) }},
		{Name: "PlainContext", Call: func() { PlainContext(nilCtx, doc()) }},
		{Name: "Extractor.PageContext", Call: func() { extractor().PageContext(nilCtx, 0) }},
		{Name: "Extractor.AllContext", Call: func() { extractor().AllContext(nilCtx) }},
	}
	ctxcheck.Run(t, ".", cases)
}
