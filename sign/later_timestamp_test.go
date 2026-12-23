package sign_test

// A later visible signature as a change to an earlier one: what its time-stamp,
// certificate, key usage and revocation state do to the earlier verdict.

import (
	"bytes"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"math/big"
	"slices"
	"testing"
	"time"

	"recursiveai.org/go/onepdf"
	"recursiveai.org/go/onepdf/internal/cms"
	"recursiveai.org/go/onepdf/internal/der"
	"recursiveai.org/go/onepdf/sign"
)

type issued struct {
	root, leaf *x509.Certificate
	key        *ecdsa.PrivateKey
}

// issue makes a root and a leaf under it. The root outlives the leaf, which is
// valid for a year either side of laterEpoch.
func issue(tb testing.TB, name string, ku x509.KeyUsage, eku ...x509.ExtKeyUsage) issued {
	tb.Helper()
	gen := func() *ecdsa.PrivateKey {
		k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		if err != nil {
			tb.Fatal(err)
		}
		return k
	}
	create := func(tmpl, parent *x509.Certificate, pub *ecdsa.PublicKey, key *ecdsa.PrivateKey) *x509.Certificate {
		raw, err := x509.CreateCertificate(rand.Reader, tmpl, parent, pub, key)
		if err != nil {
			tb.Fatal(err)
		}
		c, err := x509.ParseCertificate(raw)
		if err != nil {
			tb.Fatal(err)
		}
		return c
	}
	rootKey, key := gen(), gen()
	rootTmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: name + " Root"},
		NotBefore: laterEpoch.AddDate(-5, 0, 0), NotAfter: laterEpoch.AddDate(5, 0, 0),
		IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign,
	}
	root := create(rootTmpl, rootTmpl, &rootKey.PublicKey, rootKey)
	leaf := create(&x509.Certificate{
		SerialNumber: big.NewInt(2), Subject: pkix.Name{CommonName: name},
		NotBefore: laterEpoch.AddDate(-1, 0, 0), NotAfter: laterEpoch.AddDate(1, 0, 0),
		KeyUsage: ku, ExtKeyUsage: eku,
	}, root, &key.PublicKey, rootKey)
	return issued{root: root, leaf: leaf, key: key}
}

// stamper answers as a time-stamp authority that says it is the time at.
// A broken one signs its token with a signature that does not verify.
func stamper(tb testing.TB, tsa issued, at time.Time, broken bool) sign.TimestampFunc {
	return func(r sign.TimestampRequest) ([]byte, error) {
		if r.Hash != crypto.SHA256 {
			tb.Fatalf("hash %v", r.Hash)
		}
		alg := der.NewSequence(der.NewOID(cms.OIDSHA256))
		info := der.NewSequence(
			der.NewInt(1), der.NewOID("1.2.3.4.1"),
			der.NewSequence(alg, der.NewOctetString(r.Imprint)),
			der.NewInt(1), der.Encode(der.ClassUniversal, der.TagGeneralizedTime, false, []byte(at.Format("20060102150405Z"))),
			der.NewBigInt(new(big.Int).SetBytes(r.Nonce)),
		)
		sum := sha256.Sum256(info)
		attrs := [][]byte{
			der.NewSequence(der.NewOID(cms.OIDContentType), der.NewSet(der.NewOID(cms.OIDTSTInfo))),
			der.NewSequence(der.NewOID(cms.OIDMessageDigest), der.NewSet(der.NewOctetString(sum[:]))),
		}
		slices.SortFunc(attrs, bytes.Compare) // a DER SET OF is sorted by encoding
		body := bytes.Join(attrs, nil)
		signed := sha256.Sum256(der.Encode(der.ClassUniversal, der.TagSet, true, body))
		if broken {
			signed[0] ^= 1
		}
		value, err := ecdsa.SignASN1(rand.Reader, tsa.key, signed[:])
		if err != nil {
			return nil, err
		}
		signer := der.NewSequence(der.NewInt(1),
			der.NewSequence(tsa.leaf.RawIssuer, der.NewBigInt(tsa.leaf.SerialNumber)), alg,
			der.NewContext(0, true, body), der.NewSequence(der.NewOID(cms.OIDECDSASHA256)), der.NewOctetString(value))
		data := der.NewSequence(der.NewInt(3), der.NewSet(alg),
			der.NewSequence(der.NewOID(cms.OIDTSTInfo), der.NewContext(0, true, der.NewOctetString(info))),
			der.NewContext(0, true, bytes.Join([][]byte{tsa.leaf.Raw, tsa.root.Raw}, nil)), der.NewSet(signer))
		return der.NewSequence(der.NewOID(cms.OIDSignedData), der.NewContext(0, true, data)), nil
	}
}

// TestLaterSignatureTimestamp signs a file, adds a second visible signature and
// asks what the first one now says. The second signer's certificate has expired
// by the time of verification, so the time used for its chain matters.
func TestLaterSignatureTimestamp(t *testing.T) {
	first := issue(t, "First", x509.KeyUsageDigitalSignature)
	second := issue(t, "Second", x509.KeyUsageDigitalSignature)
	noSigning := issue(t, "Encryption only", x509.KeyUsageKeyEncipherment)
	known := issue(t, "Known authority", x509.KeyUsageDigitalSignature, x509.ExtKeyUsageTimeStamping)
	unknown := issue(t, "Unknown authority", x509.KeyUsageDigitalSignature, x509.ExtKeyUsageTimeStamping)

	// A page with an empty visible signature field besides the usual content.
	objs := baseObjects()
	objs[1] = "<</Type/Catalog/Pages 2 0 R/AcroForm<</Fields[11 0 R]>>>>"
	objs[3] = "<</Type/Page/Parent 2 0 R/MediaBox[0 0 200 200]/Contents 4 0 R/Resources 5 0 R/Annots[10 0 R 11 0 R]>>"
	objs[11] = "<</Type/Annot/Subtype/Widget/FT/Sig/T(Empty)/Rect[20 20 180 80]/P 3 0 R/F 4>>"
	base := buildBase(objs, nil)

	add := func(file []byte, who issued, field string, opts ...sign.SignOption) []byte {
		t.Helper()
		doc, err := onepdf.OpenBytes(file, onepdf.WithEditing())
		if err != nil {
			t.Fatal(err)
		}
		cred, err := sign.NewCredential(who.leaf, who.key, who.root)
		if err != nil {
			t.Fatal(err)
		}
		var out bytes.Buffer
		if _, err := sign.Sign(doc, &out, cred, append(opts, sign.WithFieldName(field))...); err != nil {
			t.Fatal(err)
		}
		return out.Bytes()
	}
	signed := add(base, first, "First", sign.WithSigningTime(laterEpoch))

	inTime, late := laterEpoch, laterEpoch.AddDate(2, 0, 0)
	now := sign.WithClock(func() time.Time { return laterEpoch.AddDate(3, 0, 0) })
	revoked := sign.WithRevocation(func(c, _ *x509.Certificate) sign.RevocationStatus {
		if c.Equal(second.leaf) {
			return sign.RevocationRevoked
		}
		return sign.RevocationGood
	})

	stamps := []struct {
		name string
		opts []sign.SignOption
	}{
		{"none", nil},
		{"trusted", []sign.SignOption{sign.WithTimestamp(stamper(t, known, laterEpoch, false))}},
		{"untrusted", []sign.SignOption{sign.WithTimestamp(stamper(t, unknown, laterEpoch, false))}},
		{"broken", []sign.SignOption{sign.WithTimestamp(stamper(t, known, laterEpoch, true))}},
	}
	cases := []struct {
		name    string
		by      issued
		claimed time.Time // the signer's own signing time
		opts    []sign.VerifyOption
		// accepted says whether the second signature is an allowed change,
		// without a trusted time-stamp and with one.
		accepted, stamped bool
	}{
		{"chain good when claimed", second, inTime, nil, true, true},
		// The signer says it signed after the certificate expired. Only the
		// trusted time-stamp can show otherwise.
		{"expired when claimed", second, late, nil, false, true},
		{"key usage", noSigning, inTime, nil, false, false},
		{"key usage not required", noSigning, inTime, []sign.VerifyOption{sign.WithKeyUsageRequired(false)}, true, true},
		{"revoked", second, inTime, []sign.VerifyOption{revoked}, false, false},
		{"revoked, expired when claimed", second, late, []sign.VerifyOption{revoked}, false, false},
	}
	for _, field := range []string{"New", "Empty"} {
		for _, c := range cases {
			for _, ts := range stamps {
				t.Run(field+"/"+c.name+"/"+ts.name, func(t *testing.T) {
					opts := append([]sign.SignOption{sign.WithSigningTime(c.claimed)}, ts.opts...)
					if field == "New" {
						opts = append(opts, sign.WithPage(0), sign.WithRect(onepdf.NewRect(0, 0, 200, 200)))
					}
					file := add(signed, c.by, field, opts...)
					verify := append([]sign.VerifyOption{now, sign.WithTrustAnchors(first.root, second.root, noSigning.root, known.root)}, c.opts...)
					rep, err := sign.Verify(mustOpen(t, file), verify...)
					if err != nil || len(rep.Signatures) != 2 {
						t.Fatal(rep, err)
					}
					var one, two *sign.Verification
					for _, v := range rep.Signatures {
						if v.Signature.FieldName() == "First" {
							one = v
						} else {
							two = v
						}
					}
					trusted := ts.name == "trusted"
					want := c.accepted
					if trusted {
						want = c.stamped
					}
					t.Logf("first: %v valid=%v; second: valid=%v chain=%v time=%v", one.Coverage, one.IsValid, two.IsValid, two.Chain, two.ValidationTimeSource)
					if got := one.Coverage.String() == "earlier_revision_allowed_changes"; got != want || one.IsValid != want {
						t.Errorf("first: coverage %v, valid %v, want accepted %v; %+v", one.Coverage, one.IsValid, want, one.Changes)
					}
					// The second signature's own verdict still requires its time-stamp.
					if own := want && (ts.name == "none" || trusted); two.IsValid != own {
						t.Errorf("second: valid %v, want %v; %q", two.IsValid, own, two.Warnings)
					}
					if (two.Timestamp == nil) != (ts.name == "none") || two.Timestamp != nil && two.Timestamp.IsValid != trusted {
						t.Errorf("second: time-stamp %+v", two.Timestamp)
					}
				})
			}
		}
	}
}

// A budget that ends before the time-stamp is checked leaves the time of the
// signature unknown, so the certificate is not called expired.
func TestSpentBudgetJudgesNoDates(t *testing.T) {
	p := newLaterPKI(t)
	tsa := issue(t, "Stamps", x509.KeyUsageDigitalSignature, x509.ExtKeyUsageTimeStamping)
	doc, err := onepdf.OpenBytes(buildBase(baseObjects(), nil), onepdf.WithEditing())
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	// The claimed time is after the certificate's end, the stamped one is not.
	if _, err := sign.Sign(doc, &out, p.cred, sign.WithSigningTime(laterEpoch.AddDate(2, 0, 0)),
		sign.WithTimestamp(stamper(t, tsa, laterEpoch, false))); err != nil {
		t.Fatal(err)
	}
	signed := mustOpen(t, out.Bytes())
	trust := sign.WithTrustAnchors(p.root, tsa.root)
	full := sign.VerifyMeasured(signed, 0, trust)
	if v := full.Signatures[0]; !v.IsValid || v.Chain != sign.ChainTrusted {
		t.Fatalf("full run: valid %v, chain %v %q", v.IsValid, v.Chain, v.Warnings)
	}
	cut := 0
	for budget := 1; budget < full.Spent; budget += 97 {
		v := sign.VerifyMeasured(signed, budget, trust).Signatures[0]
		if v.IsValid || v.Coverage != sign.CoverageUnknown || v.Chain != sign.ChainNotChecked && v.Chain != sign.ChainIncomplete {
			t.Fatalf("budget %d: valid %v, coverage %v, chain %v", budget, v.IsValid, v.Coverage, v.Chain)
		}
		if v.Chain == sign.ChainIncomplete && v.SignatureCheck == sign.CheckValid {
			cut++
		}
	}
	if cut == 0 {
		t.Error("no budget ended between the signature and its time-stamp")
	}
}
