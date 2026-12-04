package pdfua_test

import (
	"context"
	"testing"

	"recursiveai.org/go/onepdf/internal/ctxcheck"
	"recursiveai.org/go/onepdf/pdfua"
)

// A nil context.Context means context.Background in every exported function that takes one.
func TestNilContext(t *testing.T) {
	var nilCtx context.Context // a typed nil, so vet does not object to passing it
	cases := []ctxcheck.Case{
		{Name: "CheckContext", Call: func() { pdfua.CheckContext(nilCtx, openUAFile("figure-no-alt", false), pdfua.Part1) }},
		{Name: "PrepareContext", Call: func() { pdfua.PrepareContext(nilCtx, openUAEditing("figure-no-alt")) }},
	}
	ctxcheck.Run(t, ".", cases)
}
