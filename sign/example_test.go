package sign

import (
	"bytes"
	"crypto"
	"errors"
	"fmt"
	"io"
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
	report, err := Verify(doc, WithTrustAnchors(p.root), WithValidationTime(testEpoch.AddDate(0, 0, 1)))
	if err != nil {
		panic(err)
	}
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

// Sign a document with a local key. The document is opened for editing; the
// result is the original file followed by an incremental update, so earlier
// bytes never change. The signing time is fixed here so the output is stable.
func ExampleSign() {
	p := newTestPKI(quietTB{}, false)
	cred, err := NewCredential(p.leaf, p.key, p.root)
	if err != nil {
		panic(err)
	}
	doc, err := onepdf.OpenBytes(signBase(), onepdf.WithEditing())
	if err != nil {
		panic(err)
	}
	var out bytes.Buffer
	res, err := Sign(doc, &out, cred, WithFieldName("Approval"), WithReason("I approve"), WithSigningTime(testEpoch))
	if err != nil {
		panic(err)
	}
	signed, _ := onepdf.OpenBytes(out.Bytes())
	v := verifyAll(signed, WithTrustAnchors(p.root), WithValidationTime(testEpoch.AddDate(0, 0, 1))).Signatures[0]
	fmt.Println(res.FieldName, v.IsValid, bytes.HasPrefix(out.Bytes(), signBase()), res.SignedLength == int64(out.Len()))
	// Output:
	// Approval true true true
}

// Two-phase signing: write a file with an empty signature hole, build the
// CMS somewhere else over the digest, then fill the hole. Nothing outside
// the hole changes, so the digest stays valid.
func ExampleAddPlaceholder() {
	p := newTestPKI(quietTB{}, false)
	doc, _ := onepdf.OpenBytes(signBase(), onepdf.WithEditing())
	var out bytes.Buffer
	ph, err := AddPlaceholder(doc, &out, 6000, WithFieldName("Approval"), WithSigningTime(testEpoch))
	if err != nil {
		panic(err)
	}
	file := out.Bytes()
	covered := append(append([]byte(nil), file[:ph.HoleStart]...), file[ph.HoleEnd:]...)
	cmsDER := p.buildCMS(quietTB{}, covered, nil) // any signer, any process
	if err := ph.Fill(&byteFile{file}, int64(len(file)), cmsDER); err != nil {
		panic(err)
	}
	signed, _ := onepdf.OpenBytes(file)
	v := verifyAll(signed, WithTrustAnchors(p.root), WithValidationTime(testEpoch.AddDate(0, 0, 1))).Signatures[0]
	fmt.Println(ph.FieldName, ph.ContentsReserve, v.IsValid)
	// Output:
	// Approval 6000 true
}

// Digest hashes the file without the hole, reading it in pieces, the way a
// signer that only holds the file does.
func ExamplePlaceholder_Digest() {
	doc, _ := onepdf.OpenBytes(signBase(), onepdf.WithEditing())
	var out bytes.Buffer
	ph, _ := AddPlaceholder(doc, &out, 1000)
	d, err := ph.Digest(bytes.NewReader(out.Bytes()), int64(out.Len()))
	fmt.Println(err, bytes.Equal(d, ph.ByteRangeDigest))
	// Output:
	// <nil> true
}

// HoleDigest and FillHole work from offsets alone, for a file that another
// process wrote.
func ExampleFillHole() {
	doc, _ := onepdf.OpenBytes(signBase(), onepdf.WithEditing())
	var out bytes.Buffer
	ph, _ := AddPlaceholder(doc, &out, 1000)
	file := out.Bytes()
	d, err := HoleDigest(bytes.NewReader(file), int64(len(file)), ph.HoleStart, ph.HoleEnd, crypto.SHA256)
	fmt.Println(err, bytes.Equal(d, ph.ByteRangeDigest))
	err = FillHole(&byteFile{file}, int64(len(file)), ph.HoleStart, ph.HoleEnd, []byte{0x30, 0x00})
	fmt.Println(err, string(file[ph.HoleStart:ph.HoleStart+7]))
	// Output:
	// <nil> true
	// <nil> <300000
}

// byteFile is an in-memory HoleFile.
type byteFile struct{ b []byte }

func (f *byteFile) ReadAt(p []byte, off int64) (int, error)  { return copy(p, f.b[off:]), nil }
func (f *byteFile) WriteAt(p []byte, off int64) (int, error) { return copy(f.b[off:], p), nil }

// A refused signature says why: errors.As gives the Reason.
func ExampleSigningError() {
	p := newTestPKI(quietTB{}, false)
	cred, _ := NewCredential(p.leaf, p.key)
	doc, _ := onepdf.OpenBytes(signBase(), onepdf.WithEditing())
	_, err := Sign(doc, io.Discard, cred, WithContentsReserve(100))
	var se *SigningError
	if errors.As(err, &se) {
		fmt.Println(se.Reason, se.RequiredBytes > 100, errors.Is(err, ErrSigning))
	}
	// Output:
	// contents_too_small true true
}

// Add a document time-stamp with an authority you reach yourself. The callback here answers
// with a token built in-process; a real one posts req.DER to the authority and returns its reply.
func ExampleAddDocumentTimestamp() {
	p := newTestPKI(quietTB{}, false)
	doc, _ := onepdf.OpenBytes(signBase(), onepdf.WithEditing())
	var out bytes.Buffer
	res, err := AddDocumentTimestamp(doc, &out, testTSA(quietTB{}, p, nil))
	if err != nil {
		panic(err)
	}
	stamped, _ := onepdf.OpenBytes(out.Bytes())
	s := Signatures(stamped)[0]
	sub, _ := s.SubFilter()
	fmt.Println(res.FieldName, s.Kind(), sub)
	// Output:
	// Timestamp1 document_timestamp ETSI.RFC3161
}
