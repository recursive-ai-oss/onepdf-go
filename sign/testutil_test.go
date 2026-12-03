package sign

import (
	"bytes"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"fmt"
	"math/big"
	"sort"
	"strings"
	"testing"
	"time"

	"recursiveai.org/go/onepdf"
	"recursiveai.org/go/onepdf/internal/cms"
	"recursiveai.org/go/onepdf/internal/der"
)

// testPKI is a throwaway root and signer for tests.
type testPKI struct {
	root    *x509.Certificate
	rootKey *ecdsa.PrivateKey
	leaf    *x509.Certificate
	key     crypto.Signer
}

var testEpoch = time.Date(2024, 6, 1, 12, 0, 0, 0, time.UTC)

func newTestPKI(tb testing.TB, rsaLeaf bool) *testPKI {
	tb.Helper()
	rootKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		tb.Fatal(err)
	}
	rootTmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "Test Root"},
		NotBefore: testEpoch.AddDate(-5, 0, 0), NotAfter: testEpoch.AddDate(5, 0, 0),
		IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign,
	}
	rootDER, err := x509.CreateCertificate(rand.Reader, rootTmpl, rootTmpl, &rootKey.PublicKey, rootKey)
	if err != nil {
		tb.Fatal(err)
	}
	root, _ := x509.ParseCertificate(rootDER)
	var key crypto.Signer
	if rsaLeaf {
		key, err = rsa.GenerateKey(rand.Reader, 2048)
	} else {
		key, err = ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	}
	if err != nil {
		tb.Fatal(err)
	}
	leafTmpl := &x509.Certificate{
		SerialNumber: big.NewInt(2), Subject: pkix.Name{CommonName: "Test Signer"},
		NotBefore: testEpoch.AddDate(-1, 0, 0), NotAfter: testEpoch.AddDate(1, 0, 0),
		KeyUsage: x509.KeyUsageDigitalSignature,
	}
	leafDER, err := x509.CreateCertificate(rand.Reader, leafTmpl, root, key.Public(), rootKey)
	if err != nil {
		tb.Fatal(err)
	}
	leaf, _ := x509.ParseCertificate(leafDER)
	return &testPKI{root: root, rootKey: rootKey, leaf: leaf, key: key}
}

// pdfWriter writes a small PDF and tracks object offsets.
type pdfWriter struct {
	buf  bytes.Buffer
	offs map[int]int
}

func newPDFWriter() *pdfWriter {
	w := &pdfWriter{offs: map[int]int{}}
	w.buf.WriteString("%PDF-1.7\n")
	return w
}

func (w *pdfWriter) obj(n int, body string) {
	w.offs[n] = w.buf.Len()
	fmt.Fprintf(&w.buf, "%d 0 obj\n%s\nendobj\n", n, body)
}

// finish writes a cross-reference table for the objects written since the last finish and the trailer.
func (w *pdfWriter) finish(trailer string, first bool) {
	start := w.buf.Len()
	nums := make([]int, 0, len(w.offs))
	for n := range w.offs {
		nums = append(nums, n)
	}
	sort.Ints(nums)
	w.buf.WriteString("xref\n")
	if first {
		w.buf.WriteString("0 1\n0000000000 65535 f \n")
	}
	for i := 0; i < len(nums); {
		j := i
		for j+1 < len(nums) && nums[j+1] == nums[j]+1 {
			j++
		}
		fmt.Fprintf(&w.buf, "%d %d\n", nums[i], j-i+1)
		for k := i; k <= j; k++ {
			fmt.Fprintf(&w.buf, "%010d 00000 n \n", w.offs[nums[k]])
		}
		i = j + 1
	}
	fmt.Fprintf(&w.buf, "trailer\n<<%s>>\nstartxref\n%d\n%%%%EOF\n", trailer, start)
	w.offs = map[int]int{}
}

const sigReserve = 4096 // bytes of CMS reserved; the hex string holds twice as many digits

// signedPDF builds a one-page PDF with a signature field, signs it with the PKI and returns the file.
// edit may change the CMS-building choices.
type signOpts struct {
	subFilter string
	// tamper changes the signed bytes after signing, in place.
	tamper func(b []byte)
}

func (p *testPKI) signedPDF(tb testing.TB, o signOpts) []byte {
	tb.Helper()
	w := newPDFWriter()
	w.obj(1, "<</Type/Catalog/Pages 2 0 R/AcroForm 4 0 R>>")
	w.obj(2, "<</Type/Pages/Kids[3 0 R]/Count 1>>")
	w.obj(3, "<</Type/Page/Parent 2 0 R/MediaBox[0 0 100 100]/Annots[5 0 R]/Contents 7 0 R>>")
	w.obj(4, "<</Fields[5 0 R]/SigFlags 3>>")
	w.obj(5, "<</Type/Annot/Subtype/Widget/FT/Sig/T(Sig1)/Rect[0 0 0 0]/P 3 0 R/V 6 0 R>>")
	sub := o.subFilter
	if sub == "" {
		sub = "adbe.pkcs7.detached"
	}
	w.obj(6, fmt.Sprintf("<</Type/Sig/Filter/Adobe.PPKLite/SubFilter/%s/ByteRange[0 0000000000 0000000000 0000000000]/Contents<%s>/M(D:20240601120000Z)/Name(Test Signer)>>",
		sub, strings.Repeat("0", 2*sigReserve)))
	w.obj(7, "<</Length 0>>\nstream\n\nendstream")
	w.finish("/Size 8/Root 1 0 R", true)
	b := w.buf.Bytes()
	lt := bytes.Index(b, []byte("/Contents<")) + len("/Contents")
	gt := lt + 1 + 2*sigReserve
	if b[lt] != '<' || b[gt] != '>' {
		tb.Fatal("placeholder not where expected")
	}
	rng := fmt.Sprintf("[0 %010d %010d %010d]", lt, gt+1, len(b)-gt-1)
	at := bytes.Index(b, []byte("[0 0000000000"))
	copy(b[at:], rng)
	signed := append(append([]byte{}, b[:lt]...), b[gt+1:]...)
	cmsDER := p.buildCMS(tb, signed, nil)
	if len(cmsDER) > sigReserve {
		tb.Fatalf("CMS of %d bytes does not fit", len(cmsDER))
	}
	copy(b[lt+1:], []byte(fmt.Sprintf("%X", cmsDER)))
	if o.tamper != nil {
		o.tamper(b)
	}
	return b
}

// buildCMS makes a detached CMS signature over data with SHA-256. The extra parts, if any, are added as unsigned attributes.
func (p *testPKI) buildCMS(tb testing.TB, data []byte, unsigned [][]byte) []byte {
	tb.Helper()
	digest := sha256.Sum256(data)
	attr := func(oid string, val []byte) []byte {
		return der.NewSequence(der.NewOID(oid), der.NewSet(val))
	}
	attrs := [][]byte{
		attr(cms.OIDContentType, der.NewOID(cms.OIDData)),
		attr(cms.OIDSigningTime, der.NewUTCTime(testEpoch)),
		attr(cms.OIDMessageDigest, der.NewOctetString(digest[:])),
	}
	// A DER SET OF is sorted by encoding.
	sort.Slice(attrs, func(i, j int) bool { return bytes.Compare(attrs[i], attrs[j]) < 0 })
	setBody := bytes.Join(attrs, nil)
	toSign := der.Encode(der.ClassUniversal, der.TagSet, true, setBody)
	h := sha256.Sum256(toSign)
	var sig []byte
	var sigAlg []byte
	var err error
	switch k := p.key.(type) {
	case *rsa.PrivateKey:
		sig, err = k.Sign(rand.Reader, h[:], crypto.SHA256)
		sigAlg = der.NewSequence(der.NewOID("1.2.840.113549.1.1.11"), der.NewNull())
	case *ecdsa.PrivateKey:
		sig, err = k.Sign(rand.Reader, h[:], crypto.SHA256)
		sigAlg = der.NewSequence(der.NewOID("1.2.840.10045.4.3.2"))
	}
	if err != nil {
		tb.Fatal(err)
	}
	sha256Alg := der.NewSequence(der.NewOID(cms.OIDSHA256), der.NewNull())
	issuerSerial := der.NewSequence(p.leaf.RawIssuer, der.NewBigInt(p.leaf.SerialNumber))
	siParts := [][]byte{
		der.NewInt(1), issuerSerial, sha256Alg,
		der.NewContext(0, true, setBody), sigAlg, der.NewOctetString(sig),
	}
	if len(unsigned) > 0 {
		siParts = append(siParts, der.NewContext(1, true, bytes.Join(unsigned, nil)))
	}
	si := der.NewSequence(siParts...)
	sd := der.NewSequence(
		der.NewInt(1),
		der.NewSet(sha256Alg),
		der.NewSequence(der.NewOID(cms.OIDData)),
		der.NewContext(0, true, bytes.Join([][]byte{p.leaf.Raw}, nil)),
		der.NewSet(si),
	)
	return der.NewSequence(der.NewOID(cms.OIDSignedData), der.NewContext(0, true, sd))
}

func openPDF(tb testing.TB, b []byte) *onepdf.Document {
	tb.Helper()
	doc, err := onepdf.OpenBytes(b)
	if err != nil {
		tb.Fatalf("open: %v", err)
	}
	return doc
}

func (p *testPKI) opts(extra ...VerifyOption) []VerifyOption {
	return append([]VerifyOption{WithTrustAnchors(p.root), WithValidationTime(testEpoch.AddDate(0, 0, 1))}, extra...)
}

// appendUpdate adds an incremental update with the objects (number to body) to a file.
func appendUpdate(base []byte, objs map[int]string, size int, root string) []byte {
	prev := bytes.LastIndex(base, []byte("startxref\n"))
	var startxref int
	fmt.Sscanf(string(base[prev+len("startxref\n"):]), "%d", &startxref)
	w := newPDFWriter()
	w.buf.Reset()
	w.buf.Write(base)
	nums := make([]int, 0, len(objs))
	for n := range objs {
		nums = append(nums, n)
	}
	sort.Ints(nums)
	for _, n := range nums {
		w.obj(n, objs[n])
	}
	w.finish(fmt.Sprintf("/Size %d/Root %s/Prev %d", size, root, startxref), false)
	return w.buf.Bytes()
}

// reissue makes a new signer certificate for the same key with the given key usage.
func reissue(tb testing.TB, p *testPKI, ku x509.KeyUsage) *x509.Certificate {
	tb.Helper()
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(3), Subject: pkix.Name{CommonName: "Test Signer"},
		NotBefore: testEpoch.AddDate(-1, 0, 0), NotAfter: testEpoch.AddDate(1, 0, 0), KeyUsage: ku,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, p.root, p.key.Public(), p.rootKey)
	if err != nil {
		tb.Fatal(err)
	}
	c, _ := x509.ParseCertificate(der)
	return c
}

// verifyAll is Verify for tests that expect no error.
func verifyAll(doc *onepdf.Document, opts ...VerifyOption) *Report {
	rep, err := Verify(doc, opts...)
	if err != nil {
		panic(err)
	}
	return rep
}
