package sign

import (
	"bytes"
	"context"
	"crypto/x509"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"recursiveai.org/go/onepdf"
)

func TestVerifyValid(t *testing.T) {
	for _, rsaKey := range []bool{false, true} {
		p := newTestPKI(t, rsaKey)
		doc := openPDF(t, p.signedPDF(t, signOpts{}))
		rep := verifyAll(doc, p.opts()...)
		if len(rep.Signatures) != 1 {
			t.Fatalf("rsa=%v: %d signatures", rsaKey, len(rep.Signatures))
		}
		v := rep.Signatures[0]
		if v.ByteRange != ByteRangeValid || v.Integrity != CheckValid || v.SignatureCheck != CheckValid || v.Chain != ChainTrusted || v.KeyUsage != CheckValid {
			t.Fatalf("rsa=%v: verdict %+v", rsaKey, v)
		}
		if !v.IsValid || v.Coverage != CoverageWholeDocument || v.Revocation != RevocationNotChecked {
			t.Errorf("rsa=%v: IsValid=%v coverage=%v revocation=%v", rsaKey, v.IsValid, v.Coverage, v.Revocation)
		}
		if v.ValidationTimeSource != TimeExplicit || v.ClaimedSigningTime != testEpoch {
			t.Errorf("time %v %v", v.ValidationTimeSource, v.ClaimedSigningTime)
		}
		if !rep.AllValid() || !strings.Contains(rep.Summary(), "1 valid") {
			t.Errorf("report: %v %q", rep.AllValid(), rep.Summary())
		}
	}
}

func TestVerifyNoAnchorsIsUntrusted(t *testing.T) {
	p := newTestPKI(t, false)
	doc := openPDF(t, p.signedPDF(t, signOpts{}))
	v := verifyAll(doc, WithValidationTime(testEpoch)).Signatures[0]
	if v.Chain != ChainIncomplete || v.IsValid {
		t.Fatalf("no issuer: chain %v valid %v", v.Chain, v.IsValid)
	}
	v = verifyAll(doc, WithValidationTime(testEpoch), WithExtraCertificates(p.root)).Signatures[0]
	if v.Chain != ChainUntrustedRoot || v.IsValid {
		t.Fatalf("chain %v valid %v", v.Chain, v.IsValid)
	}
	// With a validation time outside the signer's validity the chain is expired, even with an anchor.
	v = verifyAll(doc, WithTrustAnchors(p.root), WithValidationTime(testEpoch.AddDate(3, 0, 0))).Signatures[0]
	if v.Chain != ChainExpired || v.IsValid {
		t.Fatalf("chain %v valid %v", v.Chain, v.IsValid)
	}
}

func TestVerifyTimePolicy(t *testing.T) {
	p := newTestPKI(t, false)
	doc := openPDF(t, p.signedPDF(t, signOpts{}))
	// No explicit time: the signer's claimed time (2024-06-01) is the validation time.
	v := verifyAll(doc, WithTrustAnchors(p.root)).Signatures[0]
	if v.ValidationTimeSource != TimeSigningTime || !v.IsValid {
		t.Errorf("auto: %v valid=%v", v.ValidationTimeSource, v.IsValid)
	}
	fixed := time.Date(2035, 1, 1, 0, 0, 0, 0, time.UTC)
	v = verifyAll(doc, WithTrustAnchors(p.root), WithTimePolicy(TimeNowOnly), WithClock(func() time.Time { return fixed })).Signatures[0]
	if v.ValidationTimeSource != TimeNow || v.Chain != ChainExpired {
		t.Errorf("now: %v %v", v.ValidationTimeSource, v.Chain)
	}
}

func TestIntegrity(t *testing.T) {
	p := newTestPKI(t, false)
	good := p.signedPDF(t, signOpts{})
	// A byte of the page in the signed range changes: the digest no longer matches.
	bad := bytes.Replace(good, []byte("/MediaBox[0 0 100 100]"), []byte("/MediaBox[0 0 100 101]"), 1)
	v := verifyAll(openPDF(t, bad), p.opts()...).Signatures[0]
	if v.Integrity != CheckInvalid || v.SignatureCheck != CheckValid || v.IsValid {
		t.Fatalf("integrity %v signature %v valid %v", v.Integrity, v.SignatureCheck, v.IsValid)
	}
	// A flipped bit in the signature value: the digest matches, the signature does not.
	flipped := p.signedPDF(t, signOpts{tamper: func(b []byte) {
		i := bytes.Index(b, []byte("/Contents<"))
		// The last bytes of the CMS are the signature value; flip a digit near the end of the hex.
		end := i + 10 + 2*sigReserve
		for end > i && b[end-1] == '0' {
			end--
		}
		b[end-10] ^= 1
	}})
	v = verifyAll(openPDF(t, flipped), p.opts()...).Signatures[0]
	if v.IsValid || v.SignatureCheck == CheckValid && v.Integrity == CheckValid {
		t.Fatalf("tampered signature value verified: %+v", v)
	}
}

func TestByteRangeAttacks(t *testing.T) {
	p := newTestPKI(t, false)
	good := p.signedPDF(t, signOpts{})
	cases := []struct {
		name string
		edit func([]byte) []byte
		want ByteRangeStatus
	}{
		{"absent", func(b []byte) []byte { return bytes.Replace(b, []byte("/ByteRange"), []byte("/ByteRangX"), 1) }, ByteRangeMissing},
		{"null", func(b []byte) []byte {
			return replaceRange(b, "null")
		}, ByteRangeMissing},
		{"name", func(b []byte) []byte { return replaceRange(b, "/Name") }, ByteRangeMalformed},
		{"not from zero", func(b []byte) []byte { b[bytes.Index(b, []byte("[0 0000"))+1] = '1'; return b }, ByteRangeDoesNotStartAtZero},
	}
	for _, c := range cases {
		b := c.edit(append([]byte{}, good...))
		sigs := Signatures(openPDF(t, b))
		if len(sigs) != 1 {
			t.Fatalf("%s: %d signatures", c.name, len(sigs))
		}
		v, err := sigs[0].Verify(p.opts()...)
		if err != nil {
			t.Fatal(err)
		}
		if v.ByteRange != c.want || v.IsValid {
			t.Errorf("%s: byte range %v (want %v), valid %v", c.name, v.ByteRange, c.want, v.IsValid)
		}
	}
	br := Signatures(openPDF(t, good))[0].ByteRange()
	if len(br) != 4 || br[0] != 0 || br[2]+br[3] != int64(len(good)) {
		t.Fatalf("byte range %v for %d bytes", br, len(good))
	}
}

// replaceRange overwrites the byte range array with text of the same length, so no offset moves.
func replaceRange(b []byte, text string) []byte {
	const arr = "[0 0000000000 0000000000 0000000000]"
	i := bytes.Index(b, []byte("[0 0000"))
	copy(b[i:i+len(arr)], text+strings.Repeat(" ", len(arr)-len(text)))
	return b
}

func TestSignedData(t *testing.T) {
	p := newTestPKI(t, false)
	b := p.signedPDF(t, signOpts{})
	sig := Signatures(openPDF(t, b))[0]
	sd, ok := sig.OpenSignedData()
	if !ok {
		t.Fatal("no signed data")
	}
	got, err := io.ReadAll(sd)
	if err != nil {
		t.Fatal(err)
	}
	br := sig.ByteRange()
	want := append(append([]byte{}, b[:br[1]]...), b[br[2]:]...)
	if !bytes.Equal(got, want) || sd.Size() != int64(len(want)) {
		t.Fatalf("signed data differs: %d bytes, want %d", len(got), len(want))
	}
	// Random access across the join.
	buf := make([]byte, 10)
	if _, err := sd.ReadAt(buf, br[1]-5); err != nil || !bytes.Equal(buf, want[br[1]-5:br[1]+5]) {
		t.Errorf("ReadAt across the join: %v %q", err, buf)
	}
	if pos, err := sd.Seek(-3, io.SeekEnd); err != nil || pos != sd.Size()-3 {
		t.Errorf("Seek: %d %v", pos, err)
	}
}

func TestRevocationCallback(t *testing.T) {
	p := newTestPKI(t, false)
	doc := openPDF(t, p.signedPDF(t, signOpts{}))
	var asked []string
	revoked := func(cert, issuer *x509.Certificate) RevocationStatus {
		asked = append(asked, cert.Subject.CommonName)
		if cert.Subject.CommonName == "Test Signer" {
			return RevocationRevoked
		}
		return RevocationGood
	}
	v := verifyAll(doc, p.opts(WithRevocation(revoked))...).Signatures[0]
	if v.Revocation != RevocationRevoked || v.Chain != ChainRevoked || v.IsValid {
		t.Fatalf("revocation %v chain %v valid %v", v.Revocation, v.Chain, v.IsValid)
	}
	if len(asked) == 0 || asked[0] != "Test Signer" {
		t.Errorf("callback asked about %v", asked)
	}
	v = verifyAll(doc, p.opts(WithRevocation(func(_, _ *x509.Certificate) RevocationStatus { return RevocationGood }))...).Signatures[0]
	if v.Revocation != RevocationGood || !v.IsValid || len(v.Warnings) != 0 {
		t.Errorf("good: %v valid=%v warnings=%v", v.Revocation, v.IsValid, v.Warnings)
	}
}

func TestKeyUsageOption(t *testing.T) {
	p := newTestPKI(t, false)
	// Reissue the signer with a key usage that cannot sign documents.
	p2 := *p
	p2.leaf = reissue(t, p, x509.KeyUsageKeyEncipherment)
	doc := openPDF(t, p2.signedPDF(t, signOpts{}))
	v := verifyAll(doc, p.opts()...).Signatures[0]
	if v.KeyUsage != CheckInvalid || v.IsValid {
		t.Fatalf("key usage %v valid %v", v.KeyUsage, v.IsValid)
	}
	v = verifyAll(doc, p.opts(WithKeyUsageRequired(false))...).Signatures[0]
	if v.KeyUsage != CheckInvalid || !v.IsValid {
		t.Fatalf("not required: key usage %v valid %v", v.KeyUsage, v.IsValid)
	}
}

func TestChangesAfterSigning(t *testing.T) {
	p := newTestPKI(t, false)
	base := p.signedPDF(t, signOpts{})
	// A new text field appended to the form and the page: allowed for an approval signature.
	field := appendUpdate(base, map[int]string{
		3: "<</Type/Page/Parent 2 0 R/MediaBox[0 0 100 100]/Annots[5 0 R 8 0 R]/Contents 7 0 R>>",
		4: "<</Fields[5 0 R 8 0 R]/SigFlags 3>>",
		8: "<</Type/Annot/Subtype/Widget/FT/Tx/T(Name)/Rect[0 0 0 0]/P 3 0 R>>",
	}, 9, "1 0 R")
	v := verifyAll(openPDF(t, field), p.opts()...).Signatures[0]
	if !v.IsValid || v.Coverage != CoverageAllowedChanges || !v.Signature.HasLaterRevisions() {
		t.Fatalf("field added: valid=%v coverage=%v changes=%+v", v.IsValid, v.Coverage, v.Changes)
	}
	if !hasCategory(v.Changes, ChangeFormFieldValue) {
		t.Errorf("no form_field_value change: %+v", v.Changes)
	}
	// Page content is replaced: not allowed.
	page := appendUpdate(base, map[int]string{7: "<</Length 4>>\nstream\nq Q \nendstream"}, 8, "1 0 R")
	v = verifyAll(openPDF(t, page), p.opts()...).Signatures[0]
	if v.IsValid || v.Coverage != CoverageDisallowedChanges || !hasCategory(v.Changes, ChangePageContent) {
		t.Fatalf("page change: valid=%v coverage=%v changes=%+v", v.IsValid, v.Coverage, v.Changes)
	}
	// With change analysis off nothing was compared, so nothing is known.
	v = verifyAll(openPDF(t, page), p.opts(WithChangeAnalysis(false))...).Signatures[0]
	if v.IsValid || v.Coverage != CoverageUnknown || len(v.Changes) != 0 {
		t.Errorf("analysis off: valid=%v changes=%v", v.IsValid, v.Changes)
	}
	// Rewriting an object unchanged is not a change.
	same := appendUpdate(base, map[int]string{2: "<</Type/Pages/Kids[3 0 R]/Count 1>>"}, 8, "1 0 R")
	v = verifyAll(openPDF(t, same), p.opts()...).Signatures[0]
	if len(v.Changes) != 0 || !v.IsValid {
		t.Errorf("unchanged rewrite: %+v", v.Changes)
	}
	// Data after the last revision is not covered by anything.
	trailing := append(append([]byte{}, base...), []byte("1 0 obj <</Evil true>> endobj\n")...)
	v = verifyAll(openPDF(t, trailing), p.opts()...).Signatures[0]
	if v.IsValid || v.Coverage != CoverageDisallowedChanges {
		t.Errorf("trailing data: valid=%v coverage=%v", v.IsValid, v.Coverage)
	}
}

func hasCategory(cs []Change, c ChangeCategory) bool {
	for _, ch := range cs {
		if ch.Category == c {
			return true
		}
	}
	return false
}

func TestListAndFields(t *testing.T) {
	p := newTestPKI(t, false)
	doc := openPDF(t, p.signedPDF(t, signOpts{}))
	sigs := Signatures(doc)
	if len(sigs) != 1 {
		t.Fatal(len(sigs))
	}
	s := sigs[0]
	name, _ := s.Name()
	sf, _ := s.SubFilter()
	tm, _ := s.SigningTime()
	if s.FieldName() != "Sig1" || name != "Test Signer" || sf != "adbe.pkcs7.detached" || !tm.Equal(testEpoch) || s.Kind() != KindSignature {
		t.Errorf("%q %q %q %v %v", s.FieldName(), name, sf, tm, s.Kind())
	}
	if s.CoveredRevision() != 0 || s.HasLaterRevisions() {
		t.Errorf("covered %d later %v", s.CoveredRevision(), s.HasLaterRevisions())
	}
	if fl := s.FieldLock(); fl != nil {
		t.Errorf("lock %+v", fl)
	}
	f := Fields(doc)
	if len(f) != 1 || !f[0].Signed || f[0].Signature == nil || f[0].Name != "Sig1" {
		t.Errorf("fields %+v", f)
	}
	rep, err := Verify(nil)
	if len(Signatures(nil)) != 0 || len(rep.Signatures) != 0 || !errors.Is(err, onepdf.ErrArgument) {
		t.Errorf("nil document: %v", err)
	}
}

func TestCancelled(t *testing.T) {
	p := newTestPKI(t, false)
	doc := openPDF(t, p.signedPDF(t, signOpts{}))
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	rep, err := VerifyContext(ctx, doc, p.opts()...)
	if !errors.Is(err, context.Canceled) || len(rep.Signatures) != 0 {
		t.Errorf("err=%v signatures=%d", err, len(rep.Signatures))
	}
}

func TestGarbageContents(t *testing.T) {
	p := newTestPKI(t, false)
	b := p.signedPDF(t, signOpts{})
	i := bytes.Index(b, []byte("/Contents<")) + len("/Contents<")
	copy(b[i:], strings.Repeat("A", 200)) // not a CMS structure
	v := verifyAll(openPDF(t, b), p.opts()...).Signatures[0]
	if v.IsValid || v.Integrity != CheckNotChecked || v.SignatureCheck != CheckNotChecked || len(v.Warnings) == 0 {
		t.Errorf("garbage: %+v", v)
	}
}
