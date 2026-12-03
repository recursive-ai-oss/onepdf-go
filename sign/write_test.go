package sign

import (
	"bytes"
	"context"
	"crypto"
	"crypto/rsa"
	"crypto/sha256"
	"errors"
	"fmt"
	"math/big"
	"strings"
	"testing"
	"time"

	"recursiveai.org/go/onepdf"
	"recursiveai.org/go/onepdf/internal/cms"
	"recursiveai.org/go/onepdf/internal/der"
)

// signBase is a one-page file with no form, and signBaseForm one whose form has an empty signature field.
func signBase() []byte {
	w := newPDFWriter()
	w.obj(1, "<</Type/Catalog/Pages 2 0 R>>")
	w.obj(2, "<</Type/Pages/Kids[3 0 R 6 0 R]/Count 2>>")
	w.obj(3, "<</Type/Page/Parent 2 0 R/MediaBox[0 0 200 200]/Contents 4 0 R>>")
	w.obj(4, "<</Length 0>>\nstream\n\nendstream")
	w.obj(6, "<</Type/Page/Parent 2 0 R/MediaBox[0 0 200 200]>>")
	w.finish("/Size 7/Root 1 0 R", true)
	return w.buf.Bytes()
}

func signBaseForm() []byte {
	w := newPDFWriter()
	w.obj(1, "<</Type/Catalog/Pages 2 0 R/AcroForm 5 0 R>>")
	w.obj(2, "<</Type/Pages/Kids[3 0 R]/Count 1>>")
	w.obj(3, "<</Type/Page/Parent 2 0 R/MediaBox[0 0 200 200]/Annots[6 0 R 7 0 R]>>")
	w.obj(5, "<</Fields[6 0 R 7 0 R]>>")
	w.obj(6, "<</Type/Annot/Subtype/Widget/FT/Sig/T(Approval)/Rect[0 0 0 0]/P 3 0 R>>")
	w.obj(7, "<</Type/Annot/Subtype/Widget/FT/Tx/T(Name)/Rect[10 10 90 30]/P 3 0 R/V(Ada)>>")
	w.finish("/Size 8/Root 1 0 R", true)
	return w.buf.Bytes()
}

func openEdit(tb testing.TB, b []byte) *onepdf.Document {
	tb.Helper()
	doc, err := onepdf.OpenBytes(b, onepdf.WithEditing())
	if err != nil {
		tb.Fatal(err)
	}
	return doc
}

func (p *testPKI) credential(tb testing.TB) *Credential {
	tb.Helper()
	c, err := NewCredential(p.leaf, p.key, p.root)
	if err != nil {
		tb.Fatal(err)
	}
	return c
}

func signedBy(tb testing.TB, p *testPKI, base []byte, opts ...SignOption) ([]byte, *Result) {
	tb.Helper()
	var out bytes.Buffer
	opts = append([]SignOption{WithSigningTime(testEpoch)}, opts...)
	r, err := Sign(openEdit(tb, base), &out, p.credential(tb), opts...)
	if err != nil {
		tb.Fatal(err)
	}
	return out.Bytes(), r
}

func mustValid(t *testing.T, p *testPKI, file []byte, n int) *Verification {
	t.Helper()
	rep := Verify(openPDF(t, file), p.opts()...)
	if len(rep.Signatures) <= n {
		t.Fatalf("%d signatures, want more than %d", len(rep.Signatures), n)
	}
	v := rep.Signatures[n]
	if !v.IsValid {
		t.Fatalf("signature %d is not valid: byte range %v, integrity %v, signature %v, chain %v, key usage %v, coverage %v, warnings %v",
			n, v.ByteRange, v.Integrity, v.SignatureCheck, v.Chain, v.KeyUsage, v.Coverage, v.Warnings)
	}
	return v
}

func TestSignRoundTrip(t *testing.T) {
	base := signBase()
	for _, rsaKey := range []bool{false, true} {
		p := newTestPKI(t, rsaKey)
		for _, format := range []Format{FormatPAdES, FormatPKCS7} {
			for _, h := range []crypto.Hash{crypto.SHA256, crypto.SHA384, crypto.SHA512} {
				for _, pss := range []bool{false, true} {
					if pss && !rsaKey {
						continue
					}
					opts := []SignOption{WithFormat(format), WithHash(h), WithFieldName("S")}
					if pss {
						opts = append(opts, WithRSAPSS())
					}
					out, res := signedBy(t, p, base, opts...)
					name := fmt.Sprintf("rsa=%v format=%v hash=%v pss=%v", rsaKey, format, h, pss)
					if !bytes.HasPrefix(out, base) {
						t.Fatalf("%s: the original bytes are not a prefix", name)
					}
					v := mustValid(t, p, out, 0)
					if v.Signature.FieldName() != "S" || res.SignedLength != int64(len(out)) || res.ContentsUsed > res.ContentsCapacity {
						t.Errorf("%s: field %q result %+v", name, v.Signature.FieldName(), res)
					}
					sub, _ := v.Signature.SubFilter()
					want := "ETSI.CAdES.detached"
					if format == FormatPKCS7 {
						want = "adbe.pkcs7.detached"
					}
					if sub != want {
						t.Errorf("%s: sub-filter %q", name, sub)
					}
					if v.Coverage != CoverageWholeDocument {
						t.Errorf("%s: coverage %v", name, v.Coverage)
					}
				}
			}
		}
	}
}

func TestSignIsDeterministicForRSA(t *testing.T) {
	p := newTestPKI(t, true)
	a, _ := signedBy(t, p, signBase(), WithFieldName("S"), WithReason("r"))
	b, _ := signedBy(t, p, signBase(), WithFieldName("S"), WithReason("r"))
	if !bytes.Equal(a, b) {
		t.Fatal("two signings of the same file with a fixed time differ")
	}
}

func TestSignDetectsTamperingAfterwards(t *testing.T) {
	p := newTestPKI(t, false)
	out, _ := signedBy(t, p, signBase())
	bad := bytes.Replace(out, []byte("/MediaBox[0 0 200 200]/Contents"), []byte("/MediaBox[0 0 200 201]/Contents"), 1)
	v := Verify(openPDF(t, bad), p.opts()...).Signatures[0]
	if v.IsValid || v.Integrity != CheckInvalid {
		t.Fatalf("a changed byte went unnoticed: %v %v", v.IsValid, v.Integrity)
	}
}

func TestSignTwiceChainsSignatures(t *testing.T) {
	p := newTestPKI(t, false)
	first, _ := signedBy(t, p, signBase(), WithFieldName("First"))
	second, _ := signedBy(t, p, first, WithFieldName("Second"))
	if !bytes.HasPrefix(second, first) {
		t.Fatal("the first signature's bytes changed")
	}
	rep := Verify(openPDF(t, second), p.opts()...)
	if len(rep.Signatures) != 2 {
		t.Fatalf("%d signatures", len(rep.Signatures))
	}
	for i, v := range rep.Signatures {
		if !v.IsValid {
			t.Errorf("signature %d: %+v", i, v)
		}
	}
	if rep.Signatures[0].Coverage == CoverageWholeDocument {
		t.Error("the first signature should report the later revision")
	}
}

func TestSignExistingFieldAndLock(t *testing.T) {
	p := newTestPKI(t, false)
	out, _ := signedBy(t, p, signBaseForm(), WithFieldName("Approval"),
		WithFieldLock(FieldLock{Action: LockInclude, Fields: []string{"Name"}, Permission: 2}),
		WithRect(onepdf.Rect{Left: 10, Bottom: 50, Right: 110, Top: 90}))
	v := mustValid(t, p, out, 0)
	l := v.Signature.FieldLock()
	if l == nil || l.Action != LockInclude || len(l.Fields) != 1 || l.Fields[0] != "Name" || l.Permission != 2 {
		t.Fatalf("lock %+v", l)
	}
	doc := openPDF(t, out)
	f := doc.Form().Find("Approval")
	if r := f.Dict.Array("Rect"); r == nil || r.Real(2, 0) != 110 {
		t.Fatalf("rect %v", f.Dict.Get("Rect"))
	}
	if f.Dict.Dict("AP") == nil {
		t.Error("a visible signature has no appearance")
	}
	if got := len(doc.Form().Fields()); got != 2 {
		t.Errorf("%d fields, the form should be unchanged", got)
	}
}

func TestSignNewFieldOnPage(t *testing.T) {
	p := newTestPKI(t, false)
	out, _ := signedBy(t, p, signBase(), WithPage(1), WithRect(onepdf.Rect{Left: 10, Bottom: 10, Right: 90, Top: 40}), WithReason("Because"), WithLocation("Paris"))
	doc := openPDF(t, out)
	pg, _ := doc.Page(1)
	if pg.Dict().Array("Annots").Len() != 1 {
		t.Fatalf("page 1 annotations %v", pg.Dict().Get("Annots"))
	}
	pg0, _ := doc.Page(0)
	if pg0.Dict().Array("Annots") != nil {
		t.Error("the widget went to the wrong page")
	}
	v := mustValid(t, p, out, 0)
	if v.Signature.FieldName() != "Signature1" {
		t.Errorf("default field name %q", v.Signature.FieldName())
	}
	if r, ok := v.Signature.Reason(); !ok || r != "Because" {
		t.Errorf("reason %q", r)
	}
	if n, _ := v.Signature.Name(); n != "Test Signer" {
		t.Errorf("name %q", n)
	}
}

func TestSignRefusals(t *testing.T) {
	p := newTestPKI(t, false)
	cred := p.credential(t)
	reason := func(err error) Reason {
		t.Helper()
		var se *SigningError
		if !errors.As(err, &se) || !errors.Is(err, ErrSigning) {
			t.Fatalf("not a signing refusal: %v", err)
		}
		return se.Reason
	}
	var sink bytes.Buffer
	// Not editable.
	doc, _ := onepdf.OpenBytes(signBase())
	if _, err := Sign(doc, &sink, cred); !errors.Is(err, onepdf.ErrNotEditable) {
		t.Errorf("read-only document: %v", err)
	}
	// An unsupported digest.
	if _, err := Sign(openEdit(t, signBase()), &sink, cred, WithHash(crypto.MD5)); reason(err) != ReasonUnsupportedAlgorithm {
		t.Errorf("md5: %v", err)
	}
	// A document is spent after one call.
	d := openEdit(t, signBase())
	if _, err := Sign(d, &sink, cred); err != nil {
		t.Fatal(err)
	}
	if _, err := Sign(d, &sink, cred); reason(err) != ReasonDocumentUsed {
		t.Errorf("second call: %v", err)
	}
	// Bad field: a text field, and an already signed one.
	if _, err := Sign(openEdit(t, signBaseForm()), &sink, cred, WithFieldName("Name")); reason(err) != ReasonBadField {
		t.Errorf("text field: %v", err)
	}
	signed, _ := signedBy(t, p, signBaseForm(), WithFieldName("Approval"))
	if _, err := Sign(openEdit(t, signed), &sink, cred, WithFieldName("Approval")); reason(err) != ReasonBadField {
		t.Errorf("signed field: %v", err)
	}
	// No page, bad page, bad reserve.
	w := newPDFWriter()
	w.obj(1, "<</Type/Catalog/Pages 2 0 R>>")
	w.obj(2, "<</Type/Pages/Kids[]/Count 0>>")
	w.finish("/Size 3/Root 1 0 R", true)
	if _, err := Sign(openEdit(t, w.buf.Bytes()), &sink, cred); reason(err) != ReasonNoPage {
		t.Errorf("no pages: %v", err)
	}
	if _, err := Sign(openEdit(t, signBase()), &sink, cred, WithPage(9)); !errors.Is(err, onepdf.ErrArgument) {
		t.Errorf("page 9: %v", err)
	}
	if _, err := Sign(openEdit(t, signBase()), &sink, cred, WithContentsReserve(10)); !errors.Is(err, onepdf.ErrArgument) {
		t.Errorf("reserve 10: %v", err)
	}
	// A reserve that is too small writes nothing and says what it needs.
	var none bytes.Buffer
	_, err := Sign(openEdit(t, signBase()), &none, cred, WithContentsReserve(100))
	var se *SigningError
	if reason(err) != ReasonContentsTooSmall || !errors.As(err, &se) || se.RequiredBytes <= 100 || none.Len() != 0 {
		t.Errorf("small reserve: %v (%d bytes written)", err, none.Len())
	}
	// Keys that cannot sign.
	if _, err := NewCredential(p.leaf, nil); reason(err) != ReasonNoPrivateKey {
		t.Errorf("no key: %v", err)
	}
	other := newTestPKI(t, true)
	if _, err := NewCredential(p.leaf, other.key); !errors.Is(err, onepdf.ErrArgument) {
		t.Errorf("foreign key: %v", err)
	}
}

func TestCertification(t *testing.T) {
	p := newTestPKI(t, false)
	cred := p.credential(t)
	var sink bytes.Buffer
	certified, _ := signedBy(t, p, signBase(), WithCertification(1), WithFieldName("Cert"))
	v := mustValid(t, p, certified, 0)
	if v.DocMDP != 1 {
		t.Fatalf("DocMDP %d", v.DocMDP)
	}
	// Level 1 forbids another signature unless the caller accepts breaking it.
	_, err := Sign(openEdit(t, certified), &sink, cred, WithFieldName("Second"))
	var se *SigningError
	if !errors.As(err, &se) || se.Reason != ReasonCertificationForbidsChanges {
		t.Fatalf("P=1: %v", err)
	}
	if _, err := AddPlaceholder(openEdit(t, certified), &sink, 1000, WithFieldName("Second")); !errors.As(err, &se) || se.Reason != ReasonCertificationForbidsChanges {
		t.Fatalf("placeholder at P=1: %v", err)
	}
	if _, err := Sign(openEdit(t, certified), &sink, cred, WithFieldName("Second"), WithAllowBreakingCertification()); err != nil {
		t.Fatalf("allowed breaking: %v", err)
	}
	// A document time-stamp is allowed at every level.
	if _, err := AddDocumentTimestamp(openEdit(t, certified), &sink, testTSA(t, p, nil)); err != nil {
		t.Fatalf("time-stamp at P=1: %v", err)
	}
	// Levels 2 and 3 allow signing, and only the first signature may certify.
	for _, lv := range []int{2, 3} {
		c, _ := signedBy(t, p, signBase(), WithCertification(lv), WithFieldName("Cert"))
		if _, err := Sign(openEdit(t, c), &sink, cred, WithFieldName("Second")); err != nil {
			t.Errorf("P=%d: %v", lv, err)
		}
	}
	plain, _ := signedBy(t, p, signBase(), WithFieldName("First"))
	if _, err := Sign(openEdit(t, plain), &sink, cred, WithCertification(2), WithFieldName("Second")); !errors.As(err, &se) || se.Reason != ReasonCertificationNotFirst {
		t.Errorf("certify second: %v", err)
	}
}

// testTSA answers requests like a time-stamp authority would, structurally: a token holding a TSTInfo
// for the request. alter may change the answer.
func testTSA(tb testing.TB, p *testPKI, alter func(imprint []byte, nonce []byte) (imp, non []byte, status int)) TimestampFunc {
	return func(r TimestampRequest) ([]byte, error) {
		imprint, nonce, status := r.Imprint, r.Nonce, 0
		if alter != nil {
			imprint, nonce, status = alter(r.Imprint, r.Nonce)
		}
		oid, _ := cms.HashOID(r.Hash)
		parts := [][]byte{
			der.NewInt(1), der.NewOID("1.2.3.4.1"),
			der.NewSequence(der.NewSequence(der.NewOID(oid)), der.NewOctetString(imprint)),
			der.NewInt(1), der.Encode(der.ClassUniversal, der.TagGeneralizedTime, false, []byte(testEpoch.Format("20060102150405Z"))),
		}
		if nonce != nil {
			parts = append(parts, der.NewBigInt(new(big.Int).SetBytes(nonce)))
		}
		tst := der.NewSequence(parts...)
		si := der.NewSequence(der.NewInt(1), der.NewSequence(p.leaf.RawIssuer, der.NewBigInt(p.leaf.SerialNumber)),
			der.NewSequence(der.NewOID(oid)), der.NewSequence(der.NewOID(cms.OIDRSASHA256)), der.NewOctetString([]byte{1}))
		sd := der.NewSequence(der.NewInt(3), der.NewSet(der.NewSequence(der.NewOID(oid))),
			der.NewSequence(der.NewOID(cms.OIDTSTInfo), der.NewContext(0, true, der.NewOctetString(tst))),
			der.NewContext(0, true, p.leaf.Raw), der.NewSet(si))
		token := der.NewSequence(der.NewOID(cms.OIDSignedData), der.NewContext(0, true, sd))
		return der.NewSequence(der.NewSequence(der.NewInt(int64(status))), token), nil
	}
}

func TestTimestamps(t *testing.T) {
	p := newTestPKI(t, false)
	var requests []TimestampRequest
	tsa := testTSA(t, p, nil)
	spy := func(r TimestampRequest) ([]byte, error) { requests = append(requests, r); return tsa(r) }
	out, res := signedBy(t, p, signBase(), WithTimestamp(spy))
	if !res.HasTimestamp || len(requests) != 1 {
		t.Fatalf("result %+v, %d requests", res, len(requests))
	}
	sd, err := cms.Parse(Signatures(openPDF(t, out))[0].Contents())
	if err != nil {
		t.Fatal(err)
	}
	if len(sd.Signers[0].Unsigned(cms.OIDTimestampToken)) != 1 {
		t.Error("no signatureTimeStampToken attribute")
	}
	// The imprint is the digest of the signature value.
	sum := sha256.Sum256(sd.Signers[0].Signature)
	if !bytes.Equal(requests[0].Imprint, sum[:]) || len(requests[0].Nonce) == 0 || len(requests[0].DER) == 0 {
		t.Errorf("request %+v", requests[0])
	}

	var sink bytes.Buffer
	cred := p.credential(t)
	cases := map[string]TimestampFunc{
		"garbage":        func(TimestampRequest) ([]byte, error) { return []byte{1, 2, 3}, nil },
		"callback error": func(TimestampRequest) ([]byte, error) { return nil, errors.New("down") },
		"rejected":       testTSA(t, p, func(i, n []byte) ([]byte, []byte, int) { return i, n, 2 }),
		"wrong imprint":  testTSA(t, p, func(i, n []byte) ([]byte, []byte, int) { return append([]byte{^i[0]}, i[1:]...), n, 0 }),
		"no nonce":       testTSA(t, p, func(i, n []byte) ([]byte, []byte, int) { return i, nil, 0 }),
		"wrong nonce":    testTSA(t, p, func(i, n []byte) ([]byte, []byte, int) { return i, []byte{9, 9}, 0 }),
	}
	for name, f := range cases {
		var se *SigningError
		_, err := Sign(openEdit(t, signBase()), &sink, cred, WithTimestamp(f))
		if !errors.As(err, &se) || se.Reason != ReasonTimestampRejected {
			t.Errorf("%s: %v", name, err)
		}
	}

	// A document time-stamp covers the whole earlier file.
	stamped := new(bytes.Buffer)
	r, err := AddDocumentTimestamp(openEdit(t, out), stamped, tsa, WithHash(crypto.SHA384))
	if err != nil {
		t.Fatal(err)
	}
	if r.FieldName != "Timestamp1" || !bytes.HasPrefix(stamped.Bytes(), out) {
		t.Errorf("result %+v", r)
	}
	s := Signatures(openPDF(t, stamped.Bytes()))[1]
	if s.Kind() != KindDocumentTimestamp {
		t.Errorf("kind %v", s.Kind())
	}
	if sub, _ := s.SubFilter(); sub != "ETSI.RFC3161" {
		t.Errorf("sub-filter %q", sub)
	}
}

func TestEncryptedDocumentKeepsContentsPlain(t *testing.T) {
	p := newTestPKI(t, false)
	var enc bytes.Buffer
	if err := openEdit(t, signBase()).Save(&enc, onepdf.WithEncryption(onepdf.CipherAES128, "", "owner")); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if _, err := Sign(openEdit(t, enc.Bytes()), &out, p.credential(t), WithSigningTime(testEpoch), WithReason("Visible reason")); err != nil {
		t.Fatal(err)
	}
	mustValid(t, p, out.Bytes(), 0)
	if bytes.Contains(out.Bytes()[enc.Len():], []byte("Visible reason")) {
		t.Error("the reason string of an encrypted document was written in the clear")
	}
	doc := openPDF(t, out.Bytes())
	if r, _ := Signatures(doc)[0].Reason(); r != "Visible reason" {
		t.Errorf("reason read back %q", r)
	}
}

func TestTwoPhase(t *testing.T) {
	p := newTestPKI(t, false)
	base := signBase()
	var out bytes.Buffer
	ph, err := AddPlaceholder(openEdit(t, base), &out, 6000, WithFieldName("Approval"), WithSigningTime(testEpoch), WithSubFilter("adbe.pkcs7.detached"))
	if err != nil {
		t.Fatal(err)
	}
	file := append([]byte(nil), out.Bytes()...)
	if ph.HoleEnd-ph.HoleStart != 2*6000+2 || file[ph.HoleStart] != '<' || file[ph.HoleEnd-1] != '>' || ph.SignedLength != int64(len(file)) {
		t.Fatalf("hole %+v", ph)
	}
	if strings.Trim(string(file[ph.HoleStart+1:ph.HoleEnd-1]), "0") != "" {
		t.Fatal("the hole is not zeros")
	}
	d, err := ComputeDigest(bytes.NewReader(file), int64(len(file)), ph.HoleStart, ph.HoleEnd, ph.Hash)
	if err != nil || !bytes.Equal(d, ph.Digest) {
		t.Fatalf("ComputeDigest %x, %v; want %x", d, err, ph.Digest)
	}
	covered := append(append([]byte(nil), file[:ph.HoleStart]...), file[ph.HoleEnd:]...)
	cmsDER := p.buildCMS(t, covered, nil)

	// Offsets that are not the hole, a CMS that does not fit, and a short digest range are refused, and write nothing.
	mem := &memFile{b: append([]byte(nil), file...)}
	var se *SigningError
	if err := Fill(mem, int64(len(file)), ph.HoleStart+3, ph.HoleEnd, cmsDER); !errors.As(err, &se) || se.Reason != ReasonBadHole {
		t.Errorf("wrong start: %v", err)
	}
	if err := ph.Fill(mem, int64(len(file)), make([]byte, 6001)); !errors.As(err, &se) || se.Reason != ReasonContentsTooSmall || se.RequiredBytes != 6001 {
		t.Errorf("too large: %v", err)
	}
	if !bytes.Equal(mem.b, file) {
		t.Fatal("a refused Fill wrote bytes")
	}
	if err := ph.Fill(mem, int64(len(file)), cmsDER); err != nil {
		t.Fatal(err)
	}
	// Only the hole changed, in upper-case hex, and a second fill is refused.
	for i := range file {
		if (int64(i) <= ph.HoleStart || int64(i) >= ph.HoleEnd-1) && file[i] != mem.b[i] {
			t.Fatalf("byte %d outside the hole changed", i)
		}
	}
	if err := ph.Fill(mem, int64(len(file)), cmsDER); !errors.As(err, &se) || se.Reason != ReasonBadHole {
		t.Errorf("filled twice: %v", err)
	}
	mustValid(t, p, mem.b, 0)
}

type memFile struct{ b []byte }

func (m *memFile) ReadAt(p []byte, off int64) (int, error) {
	if off < 0 || off > int64(len(m.b)) {
		return 0, errors.New("outside")
	}
	return copy(p, m.b[off:]), nil
}

func (m *memFile) WriteAt(p []byte, off int64) (int, error) {
	if off < 0 || off+int64(len(p)) > int64(len(m.b)) {
		return 0, errors.New("outside")
	}
	return copy(m.b[off:], p), nil
}

func TestExternalSigner(t *testing.T) {
	p := newTestPKI(t, true)
	for _, pss := range []bool{false, true} {
		var seen []SignRequest
		ext, err := NewExternalCredential(p.leaf, func(r SignRequest) ([]byte, error) {
			seen = append(seen, r)
			if pss {
				return p.key.Sign(randReader, r.Hash, pssOpts(r.HashAlgorithm))
			}
			return p.key.Sign(randReader, r.Hash, r.HashAlgorithm)
		}, p.root)
		if err != nil {
			t.Fatal(err)
		}
		opts := []SignOption{WithSigningTime(testEpoch)}
		if pss {
			opts = append(opts, WithRSAPSS())
		}
		var out bytes.Buffer
		if _, err := Sign(openEdit(t, signBase()), &out, ext, opts...); err != nil {
			t.Fatal(err)
		}
		mustValid(t, p, out.Bytes(), 0)
		if len(seen) != 1 || seen[0].KeyType != KeyRSA || (seen[0].RSAPadding == PaddingPSS) != pss || len(seen[0].Hash) != 32 {
			t.Errorf("pss=%v: requests %+v", pss, seen)
		}
	}
	// A wrong value and an error are refused.
	for name, f := range map[string]ExternalSigner{
		"garbage": func(SignRequest) ([]byte, error) { return []byte{1, 2, 3}, nil },
		"error":   func(SignRequest) ([]byte, error) { return nil, errors.New("down") },
	} {
		ext, _ := NewExternalCredential(p.leaf, f)
		var se *SigningError
		_, err := Sign(openEdit(t, signBase()), &bytes.Buffer{}, ext)
		if !errors.As(err, &se) || se.Reason != ReasonSignerFailed {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestSignContextCancelled(t *testing.T) {
	p := newTestPKI(t, false)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	var out bytes.Buffer
	if _, err := SignContext(ctx, openEdit(t, signBase()), &out, p.credential(t)); err == nil || out.Len() != 0 {
		t.Errorf("cancelled context: err %v, %d bytes", err, out.Len())
	}
}

func TestSigningTimeDefaultsToNow(t *testing.T) {
	p := newTestPKI(t, false)
	var out bytes.Buffer
	before := time.Now().Add(-2 * time.Second)
	if _, err := Sign(openEdit(t, signBase()), &out, p.credential(t)); err != nil {
		t.Fatal(err)
	}
	got, ok := Signatures(openPDF(t, out.Bytes()))[0].SigningTime()
	if !ok || got.Before(before) || got.After(time.Now().Add(time.Second)) {
		t.Errorf("signing time %v", got)
	}
}

func pssOpts(h crypto.Hash) *rsa.PSSOptions {
	return &rsa.PSSOptions{SaltLength: rsa.PSSSaltLengthEqualsHash, Hash: h}
}
