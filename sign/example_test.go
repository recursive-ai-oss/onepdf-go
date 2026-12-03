package sign

import (
	"fmt"
	"testing"

	"recursiveai.org/go/onepdf"
)

// quietTB lets an example reuse the test helpers that take a testing.TB.
type quietTB struct{ testing.TB }

func (quietTB) Helper()                           {}
func (quietTB) Fatal(args ...any)                 { panic(fmt.Sprint(args...)) }
func (quietTB) Fatalf(format string, args ...any) { panic(fmt.Sprintf(format, args...)) }

// Verify a signed document against a trust anchor. The validation time is
// fixed here so the output does not depend on the clock.
func ExampleVerify() {
	p := newTestPKI(quietTB{}, false)
	file := p.signedPDF(quietTB{}, signOpts{})
	doc, err := onepdf.OpenBytes(file)
	if err != nil {
		panic(err)
	}
	report := Verify(doc, WithTrustAnchors(p.root), WithValidationTime(testEpoch.AddDate(0, 0, 1)))
	fmt.Println(report.Summary())
	for _, v := range report.Signatures {
		fmt.Println(v.Signature.FieldName(), v.Integrity, v.SignatureCheck, v.Chain, v.Coverage)
	}
	// Output:
	// 1 signature: 1 valid, 0 not valid
	// Sig1 valid valid trusted whole_document
}

// List the signatures of a document without checking them.
func ExampleSignatures() {
	p := newTestPKI(quietTB{}, false)
	doc, _ := onepdf.OpenBytes(p.signedPDF(quietTB{}, signOpts{}))
	for _, s := range Signatures(doc) {
		sub, _ := s.SubFilter()
		fmt.Println(s.FieldName(), s.Kind(), sub, s.ByteRange()[0])
	}
	// Output:
	// Sig1 signature adbe.pkcs7.detached 0
}

// Read the exact bytes a signature covers.
func ExampleSignature_OpenSignedData() {
	p := newTestPKI(quietTB{}, false)
	file := p.signedPDF(quietTB{}, signOpts{})
	doc, _ := onepdf.OpenBytes(file)
	s := Signatures(doc)[0]
	data, _ := s.OpenSignedData()
	br := s.ByteRange()
	fmt.Println(data.Size() == br[1]+br[3], br[2]+br[3] == int64(len(file)))
	// Output:
	// true true
}
