package redact_test

import (
	"context"
	"testing"

	"recursiveai.org/go/onepdf/internal/ctxcheck"
	"recursiveai.org/go/onepdf/redact"
)

// A nil context.Context means context.Background in every exported function that takes one.
func TestNilContext(t *testing.T) {
	var nilCtx context.Context // a typed nil, so vet does not object to passing it
	cases := []ctxcheck.Case{
		{Name: "ApplyContext", Call: func() {
			redact.ApplyContext(nilCtx, editable(t), []redact.Region{{Page: 0, Rect: secret}})
		}},
		{Name: "ApplyAnnotationsContext", Call: func() { redact.ApplyAnnotationsContext(nilCtx, editable(t)) }},
	}
	ctxcheck.Run(t, ".", cases)
}
