package layout_test

import (
	"context"
	"io"
	"testing"

	"recursiveai.org/go/onepdf"
	"recursiveai.org/go/onepdf/internal/ctxcheck"
)

// A nil context.Context means context.Background in every exported function that takes one.
func TestNilContext(t *testing.T) {
	var nilCtx context.Context // a typed nil, so vet does not object to passing it
	cases := []ctxcheck.Case{
		{Name: "Document.RenderContext", Call: func() { demoDocument().RenderContext(nilCtx, &textTarget{}) }},
		{Name: "Document.WritePDFContext", Call: func() { demoDocument().WritePDFContext(nilCtx, io.Discard) }},
		{Name: "Document.PDFContext", Call: func() { demoDocument().PDFContext(nilCtx) }},
		{Name: "Document.RenderPDFContext", Call: func() {
			w := onepdf.NewDocumentWriter(io.Discard)
			demoDocument().RenderPDFContext(nilCtx, w)
		}},
	}
	ctxcheck.Run(t, ".", cases)
}
