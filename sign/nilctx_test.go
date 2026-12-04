package sign

import (
	"context"
	"io"
	"testing"

	"recursiveai.org/go/onepdf/internal/ctxcheck"
)

// A nil context.Context means context.Background in every exported function that takes one.
func TestNilContext(t *testing.T) {
	var nilCtx context.Context // a typed nil, so vet does not object to passing it
	p := newTestPKI(t, false)
	signed, _ := signedBy(t, p, signBase())
	cases := []ctxcheck.Case{
		{Name: "SignContext", Call: func() {
			SignContext(nilCtx, openEdit(t, signBase()), io.Discard, p.credential(t))
		}},
		{Name: "AddDocumentTimestampContext", Call: func() {
			AddDocumentTimestampContext(nilCtx, openEdit(t, signBase()), io.Discard, testTSA(t, p, nil))
		}},
		{Name: "AddPlaceholderContext", Call: func() {
			AddPlaceholderContext(nilCtx, openEdit(t, signBase()), io.Discard, 4000)
		}},
		{Name: "VerifyContext", Call: func() {
			VerifyContext(nilCtx, openEdit(t, signed), p.opts()...)
		}},
		{Name: "Signature.VerifyContext", Call: func() {
			sigs := Signatures(openEdit(t, signed))
			if len(sigs) == 0 {
				t.Fatal("no signature to verify")
			}
			sigs[0].VerifyContext(nilCtx, p.opts()...)
		}},
	}
	ctxcheck.Run(t, ".", cases)
}
