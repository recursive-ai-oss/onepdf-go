package cms

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"math/big"
	"testing"
	"time"

	"recursiveai.org/go/onepdf/internal/der"
)

// minimalSignedData builds a SignedData with one signer and no certificates.
func minimalSignedData(sig []byte, unsigned []byte) []byte {
	alg := der.NewSequence(der.NewOID(OIDSHA256), der.NewNull())
	parts := [][]byte{der.NewInt(1), der.NewSequence(der.NewSequence(), der.NewInt(5)), alg,
		der.NewSequence(der.NewOID("1.2.840.10045.4.3.2")), der.NewOctetString(sig)}
	if unsigned != nil {
		parts = append(parts, der.NewContext(1, true, unsigned))
	}
	sd := der.NewSequence(der.NewInt(1), der.NewSet(alg), der.NewSequence(der.NewOID(OIDData)), der.NewSet(der.NewSequence(parts...)))
	return der.NewSequence(der.NewOID(OIDSignedData), der.NewContext(0, true, sd))
}

func TestParse(t *testing.T) {
	b := minimalSignedData([]byte{1, 2, 3}, nil)
	sd, err := Parse(append(b, make([]byte, 100)...)) // zero padding after the DER, as in a PDF
	if err != nil {
		t.Fatal(err)
	}
	if len(sd.Signers) != 1 || sd.Signers[0].DigestAlg != OIDSHA256 || !bytes.Equal(sd.Signers[0].Signature, []byte{1, 2, 3}) || sd.Signers[0].Serial.Int64() != 5 {
		t.Fatalf("signer %+v", sd.Signers)
	}
	if sd.HasContent {
		t.Error("detached content reported as present")
	}
}

func TestParseRefusals(t *testing.T) {
	good := minimalSignedData([]byte{1}, nil)
	for name, in := range map[string][]byte{
		"empty":     nil,
		"zeros":     make([]byte, 64),
		"truncated": good[:len(good)-4],
		"not cms":   der.NewSequence(der.NewOID("1.2.3"), der.NewNull()),
	} {
		if _, err := Parse(in); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
	// More signers than the limit.
	alg := der.NewSequence(der.NewOID(OIDSHA256), der.NewNull())
	si := der.NewSequence(der.NewInt(1), der.NewSequence(der.NewSequence(), der.NewInt(5)), alg, der.NewSequence(der.NewOID("1.2.840.10045.4.3.2")), der.NewOctetString(nil))
	sd := der.NewSequence(der.NewInt(1), der.NewSet(alg), der.NewSequence(der.NewOID(OIDData)), der.NewSet(bytes.Repeat(si, MaxSigners+1)))
	in := der.NewSequence(der.NewOID(OIDSignedData), der.NewContext(0, true, sd))
	if _, err := Parse(in); !errors.Is(err, ErrSyntax) {
		t.Errorf("signer limit: %v", err)
	}
}

func TestVerifyECDSA(t *testing.T) {
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	msg := []byte("signed attributes")
	h := sha256.Sum256(msg)
	sig, _ := ecdsa.SignASN1(rand.Reader, key, h[:])
	const ecdsaSHA256 = "1.2.840.10045.4.3.2"
	if err := Verify(&key.PublicKey, OIDSHA256, ecdsaSHA256, nil, msg, sig); err != nil {
		t.Fatal(err)
	}
	if err := Verify(&key.PublicKey, OIDSHA256, ecdsaSHA256, nil, []byte("other"), sig); !errors.Is(err, ErrBadSignature) {
		t.Errorf("wrong message: %v", err)
	}
	// The signature algorithm names SHA-256 and the signer says SHA-384: they must agree.
	if err := Verify(&key.PublicKey, OIDSHA384, ecdsaSHA256, nil, msg, sig); !errors.Is(err, ErrBadSignature) {
		t.Errorf("disagreeing algorithms: %v", err)
	}
	if err := Verify(&key.PublicKey, OIDSHA224, ecdsaSHA256, nil, msg, sig); !errors.Is(err, ErrBadSignature) && !errors.Is(err, ErrUnsupported) {
		t.Errorf("sha224: %v", err)
	}
	if err := Verify(&key.PublicKey, OIDSHA256, "1.2.3.4", nil, msg, sig); !errors.Is(err, ErrUnsupported) {
		t.Errorf("unknown algorithm: %v", err)
	}
}

func TestTSTInfo(t *testing.T) {
	tm := time.Date(2024, 6, 1, 12, 0, 0, 0, time.UTC)
	imprint := sha256.Sum256([]byte("x"))
	in := der.NewSequence(der.NewInt(1), der.NewOID("1.2.3.4.1"),
		der.NewSequence(der.NewSequence(der.NewOID(OIDSHA256), der.NewNull()), der.NewOctetString(imprint[:])),
		der.NewInt(1), der.Encode(der.ClassUniversal, der.TagGeneralizedTime, false, []byte(tm.Format("20060102150405Z"))), der.NewBigInt(big.NewInt(99)))
	got, err := ParseTSTInfo(in)
	if err != nil || !got.Time.Equal(tm) || !bytes.Equal(got.Imprint, imprint[:]) || !got.HasNonce || got.Nonce.Int64() != 99 {
		t.Fatalf("%+v %v", got, err)
	}
	if _, err := ParseTSTInfo(in[:len(in)-3]); err == nil {
		t.Error("truncated TSTInfo accepted")
	}
}

func FuzzParse(f *testing.F) {
	f.Add(minimalSignedData([]byte{1, 2, 3}, nil))
	f.Add(minimalSignedData([]byte{1}, der.NewSequence(der.NewOID(OIDTimestampToken), der.NewSet(der.NewSequence()))))
	f.Add(make([]byte, 40))
	f.Fuzz(func(t *testing.T, b []byte) {
		sd, err := Parse(b)
		if err == nil {
			for _, s := range sd.Signers {
				s.Attr(OIDMessageDigest)
				s.Unsigned(OIDTimestampToken)
				ClassifySignature(s.SigAlg)
				LookupHash(s.DigestAlg)
			}
			if len(sd.Certificates) > MaxCertificates || len(sd.Signers) > MaxSigners {
				t.Fatal("limits exceeded")
			}
			if sd.HasContent {
				ParseTSTInfo(sd.Content)
			}
		}
		ParseTSTInfo(b)
	})
}

func FuzzParseTimestampAnswer(f *testing.F) {
	token := der.NewSequence(der.NewOID(OIDSignedData), der.NewContext(0, true, der.NewSequence(der.NewInt(3))))
	f.Add(der.NewSequence(der.NewSequence(der.NewInt(0)), token))
	f.Add(der.NewSequence(der.NewSequence(der.NewInt(2))))
	f.Add(token)
	f.Add([]byte{0x30, 0x80, 0x30, 0x80, 0x00, 0x00, 0x00, 0x00})
	f.Add([]byte{})
	f.Fuzz(func(t *testing.T, b []byte) {
		tok, err := ParseTimestampAnswer(b)
		if err == nil && (len(tok) == 0 || len(tok) > len(b)) {
			t.Fatal("a token that is not part of the answer")
		}
		if err != nil && !errors.Is(err, ErrTimestampRejected) {
			t.Fatalf("unexpected error %v", err)
		}
	})
}
