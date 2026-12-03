package sign

import (
	"bytes"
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
	if v := verifyAll(doc, opts...).Signatures[0]; !v.IsValid {
		b.Fatalf("not valid: %+v", v)
	}
	b.ReportAllocs()
	for b.Loop() {
		verifyAll(doc, opts...)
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
	if v := verifyAll(doc, opts...).Signatures[0]; !v.IsValid {
		b.Fatalf("not valid: %+v", v)
	}
	b.ReportAllocs()
	for b.Loop() {
		verifyAll(doc, opts...)
	}
}

// BenchmarkSign signs a small file with an ECDSA key: building the update, saving it, the digest and the CMS.
func BenchmarkSign(b *testing.B) {
	p := newTestPKI(b, false)
	cred, err := NewCredential(p.leaf, p.key, p.root)
	if err != nil {
		b.Fatal(err)
	}
	base := signBase()
	var out bytes.Buffer
	doc, _ := onepdf.OpenBytes(base, onepdf.WithEditing())
	if _, err := Sign(doc, &out, cred, WithSigningTime(testEpoch)); err != nil {
		b.Fatal(err)
	}
	if v := verifyAll(openPDF(b, out.Bytes()), p.opts()...).Signatures[0]; !v.IsValid {
		b.Fatalf("not valid: %+v", v)
	}
	b.ReportAllocs()
	for b.Loop() {
		out.Reset()
		doc, _ := onepdf.OpenBytes(base, onepdf.WithEditing())
		Sign(doc, &out, cred, WithSigningTime(testEpoch))
	}
}
