package sign

import (
	"bytes"
	"encoding/json"
	"fmt"
	"testing"
	"time"
)

// Every exported status type prints and marshals as the same snake_case word,
// and a value outside the set is an error for MarshalText.
func TestEnumWords(t *testing.T) {
	cases := []struct {
		v    fmt.Stringer
		want string
	}{
		{ByteRangeValid, "valid"}, {ByteRangeDoesNotCoverRevision, "does_not_cover_revision"},
		{CheckNotChecked, "not_checked"}, {CheckInvalid, "invalid"},
		{ChainUntrustedRoot, "untrusted_root"}, {ChainNotYetValid, "not_yet_valid"},
		{RevocationGood, "good"}, {CoverageAllowedChanges, "earlier_revision_allowed_changes"},
		{TimeSigningTime, "signing_time"}, {ChangeValidationData, "validation_data"},
		{KindDocumentTimestamp, "document_timestamp"}, {LockExclude, "exclude"},
		{FormatPKCS7, "pkcs7"}, {KeyECDSA, "ecdsa"}, {PaddingPSS, "pss"},
		{TimeNowOnly, "now_only"}, {ReasonBadHole, "bad_hole"},
	}
	for _, c := range cases {
		if got := c.v.String(); got != c.want {
			t.Errorf("%T String = %q, want %q", c.v, got, c.want)
		}
		m, ok := c.v.(interface{ MarshalText() ([]byte, error) })
		if !ok {
			t.Errorf("%T has no MarshalText", c.v)
			continue
		}
		if b, err := m.MarshalText(); err != nil || string(b) != c.want {
			t.Errorf("%T MarshalText = %q, %v", c.v, b, err)
		}
	}
	if s := Check(9).String(); s != "Check(9)" {
		t.Errorf("unknown Check prints %q", s)
	}
	if _, err := Check(9).MarshalText(); err == nil {
		t.Error("an unknown Check marshalled")
	}
}

// A report encodes to JSON with the words, the shape the kit compares.
func TestReportJSONWords(t *testing.T) {
	p := newTestPKI(t, false)
	rep := verifyAll(openPDF(t, p.signedPDF(t, signOpts{})), p.opts()...)
	b, err := json.Marshal(rep.Signatures[0])
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"ByteRange":"valid"`, `"Integrity":"valid"`, `"Chain":"trusted"`, `"Coverage":"whole_document"`, `"Revocation":"not_checked"`} {
		if !bytes.Contains(b, []byte(want)) {
			t.Errorf("JSON lacks %s", want)
		}
	}
}

// The zero value of each verdict is the cautious one.
func TestEnumZeroValues(t *testing.T) {
	var v Verification
	if v.ByteRange == ByteRangeValid || v.Integrity == CheckValid || v.Chain == ChainTrusted || v.Coverage == CoverageWholeDocument {
		t.Errorf("zero Verification reads as good: %+v", v)
	}
}

// WithClock sets the signing time of a signing call when no time is given,
// and WithSigningTime wins over it.
func TestSigningClock(t *testing.T) {
	p := newTestPKI(t, false)
	cred := p.credential(t)
	clock := time.Date(2031, 2, 3, 4, 5, 6, 0, time.UTC)
	sign := func(opts ...SignOption) *Signature {
		doc := openEdit(t, signBase())
		var out bytes.Buffer
		if _, err := Sign(doc, &out, cred, opts...); err != nil {
			t.Fatal(err)
		}
		return Signatures(openPDF(t, out.Bytes()))[0]
	}
	s := sign(WithFormat(FormatPKCS7), WithClock(func() time.Time { return clock }))
	if tm, ok := s.SigningTime(); !ok || !tm.Equal(clock) {
		t.Errorf("clock: signing time %v %v", tm, ok)
	}
	s = sign(WithFormat(FormatPKCS7), WithClock(func() time.Time { return clock }), WithSigningTime(testEpoch))
	if tm, _ := s.SigningTime(); !tm.Equal(testEpoch) {
		t.Errorf("explicit time lost to the clock: %v", tm)
	}
}
