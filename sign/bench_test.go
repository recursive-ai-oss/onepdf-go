package sign

import (
	"testing"

	"recursiveai.org/go/onepdf"
)

// BenchmarkVerifyOne verifies one signature in a small file: the byte range
// check, the digest, the CMS signature and the certificate chain.
func BenchmarkVerifyOne(b *testing.B) {
	p := newTestPKI(b, false)
	doc, err := onepdf.OpenBytes(p.signedPDF(b, signOpts{}))
	if err != nil {
		b.Fatal(err)
	}
	opts := p.opts()
	if v := Verify(doc, opts...).Signatures[0]; !v.IsValid {
		b.Fatalf("not valid: %+v", v)
	}
	b.ReportAllocs()
	for b.Loop() {
		Verify(doc, opts...)
	}
}

// BenchmarkVerifyRSA is the same with an RSA-2048 signer, whose signature check dominates.
func BenchmarkVerifyRSA(b *testing.B) {
	p := newTestPKI(b, true)
	doc, err := onepdf.OpenBytes(p.signedPDF(b, signOpts{}))
	if err != nil {
		b.Fatal(err)
	}
	opts := p.opts()
	if v := Verify(doc, opts...).Signatures[0]; !v.IsValid {
		b.Fatalf("not valid: %+v", v)
	}
	b.ReportAllocs()
	for b.Loop() {
		Verify(doc, opts...)
	}
}
