package cms

import (
	"bytes"
	"crypto"
	"crypto/sha256"
	"crypto/x509"
	"errors"
	"math/big"
	"sort"
	"time"

	"recursiveai.org/go/onepdf/internal/der"
)

// The writers below produce the CMS and time-stamp structures PDF signing
// needs (RFC 5652, RFC 5035, RFC 3161). They are the counterpart of Parse and
// Verify: everything they write, those read back.

// Object identifiers of the signature algorithms written.
const (
	OIDECDSASHA256 = "1.2.840.10045.4.3.2"
	OIDECDSASHA384 = "1.2.840.10045.4.3.3"
	OIDECDSASHA512 = "1.2.840.10045.4.3.4"
	OIDRSASHA256   = "1.2.840.113549.1.1.11"
	OIDRSASHA384   = "1.2.840.113549.1.1.12"
	OIDRSASHA512   = "1.2.840.113549.1.1.13"
)

// HashOID returns the OID of a digest algorithm the writer supports (SHA-256, SHA-384, SHA-512).
func HashOID(h crypto.Hash) (string, bool) {
	switch h {
	case crypto.SHA256:
		return OIDSHA256, true
	case crypto.SHA384:
		return OIDSHA384, true
	case crypto.SHA512:
		return OIDSHA512, true
	}
	return "", false
}

// DigestAlgorithm encodes a digest AlgorithmIdentifier with absent parameters (RFC 5754 2).
func DigestAlgorithm(h crypto.Hash) []byte {
	oid, _ := HashOID(h)
	return der.NewSequence(der.NewOID(oid))
}

// SignatureAlgorithm encodes the signature AlgorithmIdentifier of a signer.
// kind selects RSA PKCS#1 v1.5, RSASSA-PSS (hash and MGF1 hash equal, salt as
// long as the hash, RFC 4055) or ECDSA.
func SignatureAlgorithm(kind SignatureKind, h crypto.Hash) []byte {
	switch kind {
	case KindPSS:
		hashAlg := DigestAlgorithm(h)
		mgf := der.NewSequence(der.NewOID(OIDMGF1), hashAlg)
		saltLen := h.Size()
		params := der.NewSequence(
			der.NewContext(0, true, hashAlg),
			der.NewContext(1, true, mgf),
			der.NewContext(2, true, der.NewInt(int64(saltLen))),
		)
		return der.NewSequence(der.NewOID(OIDRSAPSS), params)
	case KindECDSA:
		oid := OIDECDSASHA256
		switch h {
		case crypto.SHA384:
			oid = OIDECDSASHA384
		case crypto.SHA512:
			oid = OIDECDSASHA512
		}
		return der.NewSequence(der.NewOID(oid))
	}
	oid := OIDRSASHA256
	switch h {
	case crypto.SHA384:
		oid = OIDRSASHA384
	case crypto.SHA512:
		oid = OIDRSASHA512
	}
	return der.NewSequence(der.NewOID(oid), der.NewNull())
}

// Attribute encodes one attribute: SEQUENCE { OID, SET { value } }.
func Attribute(oid string, value []byte) []byte {
	return der.NewSequence(der.NewOID(oid), der.NewSet(value))
}

// AttrSet is a SET OF attributes: Body is the concatenation in DER order
// and DER the whole SET, the bytes a signature over signed attributes covers
// (RFC 5652 5.4).
type AttrSet struct {
	Body []byte
	DER  []byte
}

// NewAttrSet sorts the attributes into DER order (X.690 11.6) and encodes the set.
func NewAttrSet(attrs [][]byte) AttrSet {
	sorted := append([][]byte(nil), attrs...)
	sort.Slice(sorted, func(i, j int) bool { return bytes.Compare(sorted[i], sorted[j]) < 0 })
	body := bytes.Join(sorted, nil)
	return AttrSet{Body: body, DER: der.Encode(der.ClassUniversal, der.TagSet, true, body)}
}

// SignedAttributes describes the signed attributes of a detached signature over a PDF.
type SignedAttributes struct {
	// Digest is the digest of the signed bytes (messageDigest).
	Digest []byte
	// SigningTime, when not zero, is written as the signingTime attribute (the PKCS#7 profile).
	SigningTime time.Time
	// SigningCert, when not nil, adds the signingCertificateV2 attribute naming it (the CAdES profile, RFC 5035).
	SigningCert *x509.Certificate
}

// Build encodes the signed attributes: contentType (id-data), messageDigest,
// and the optional signingTime and signingCertificateV2.
func (a SignedAttributes) Build() AttrSet {
	attrs := [][]byte{
		Attribute(OIDContentType, der.NewOID(OIDData)),
		Attribute(OIDMessageDigest, der.NewOctetString(a.Digest)),
	}
	if !a.SigningTime.IsZero() {
		attrs = append(attrs, Attribute(OIDSigningTime, der.NewUTCTime(a.SigningTime)))
	}
	if a.SigningCert != nil {
		// ESSCertIDv2 (RFC 5035 4): the hash algorithm is left out because SHA-256 is its default.
		sum := sha256.Sum256(a.SigningCert.Raw)
		issuerSerial := der.NewSequence(
			der.NewSequence(der.NewContext(4, true, a.SigningCert.RawIssuer)),
			der.NewBigInt(a.SigningCert.SerialNumber),
		)
		certID := der.NewSequence(der.NewOctetString(sum[:]), issuerSerial)
		attrs = append(attrs, Attribute(OIDSigningCertV2, der.NewSequence(der.NewSequence(certID))))
	}
	return NewAttrSet(attrs)
}

// Assembly is everything a detached SignedData needs once the signature value exists.
type Assembly struct {
	Signer *x509.Certificate
	// Chain is embedded after the signer certificate, in the order given.
	Chain []*x509.Certificate
	Hash  crypto.Hash
	// SigAlg is the encoded signature AlgorithmIdentifier.
	SigAlg []byte
	Attrs  AttrSet
	// Signature is the signature value; for ECDSA the DER of the Ecdsa-Sig-Value.
	Signature []byte
	// Unsigned holds encoded attributes for the unsignedAttrs field (a signature time-stamp token).
	Unsigned [][]byte
}

// Assemble encodes the ContentInfo holding the SignedData: version 1, one
// digest algorithm, an empty encapsulated content (detached), the
// certificates and one SignerInfo identified by issuer and serial number.
func (a Assembly) Assemble() []byte {
	digestAlg := DigestAlgorithm(a.Hash)
	issuerSerial := der.NewSequence(a.Signer.RawIssuer, der.NewBigInt(a.Signer.SerialNumber))
	parts := [][]byte{
		der.NewInt(1), issuerSerial, digestAlg,
		der.NewContext(0, true, a.Attrs.Body), a.SigAlg, der.NewOctetString(a.Signature),
	}
	if len(a.Unsigned) > 0 {
		parts = append(parts, der.NewContext(1, true, bytes.Join(sortedCopy(a.Unsigned), nil)))
	}
	si := der.NewSequence(parts...)
	certs := a.Signer.Raw
	seen := map[string]bool{string(a.Signer.Raw): true}
	for _, c := range a.Chain {
		if c == nil || seen[string(c.Raw)] {
			continue
		}
		seen[string(c.Raw)] = true
		certs = append(certs[:len(certs):len(certs)], c.Raw...)
	}
	sd := der.NewSequence(
		der.NewInt(1),
		der.NewSet(digestAlg),
		der.NewSequence(der.NewOID(OIDData)),
		der.NewContext(0, true, certs),
		der.NewSet(si),
	)
	return der.NewSequence(der.NewOID(OIDSignedData), der.NewContext(0, true, sd))
}

func sortedCopy(in [][]byte) [][]byte {
	out := append([][]byte(nil), in...)
	sort.Slice(out, func(i, j int) bool { return bytes.Compare(out[i], out[j]) < 0 })
	return out
}

// TimestampAttribute wraps a time-stamp token (a ContentInfo) as the
// signature-time-stamp unsigned attribute (RFC 3161 and ETSI EN 319 122-1 5.3).
func TimestampAttribute(token []byte) []byte { return Attribute(OIDTimestampToken, token) }

// NewTimestampRequest encodes a TimeStampReq (RFC 3161 2.4.1) for the
// imprint, with the nonce and certReq set so the token carries the authority's certificates.
func NewTimestampRequest(h crypto.Hash, imprint, nonce []byte) []byte {
	var n []byte
	if len(nonce) > 0 {
		n = der.NewBigInt(new(big.Int).SetBytes(nonce))
	}
	parts := [][]byte{
		der.NewInt(1),
		der.NewSequence(DigestAlgorithm(h), der.NewOctetString(imprint)),
	}
	if n != nil {
		parts = append(parts, n)
	}
	parts = append(parts, der.Encode(der.ClassUniversal, der.TagBoolean, false, []byte{0xff}))
	return der.NewSequence(parts...)
}

// ErrTimestampRejected is wrapped by every reason a time-stamp answer is not usable.
var ErrTimestampRejected = errors.New("cms: time-stamp answer rejected")

// ParseTimestampAnswer takes what a time-stamp authority returned: a
// TimeStampResp (RFC 3161 2.4.2) or the bare token, and returns the token (a
// ContentInfo). A status other than granted and grantedWithMods, or a
// response with no token, is ErrTimestampRejected.
func ParseTimestampAnswer(b []byte) ([]byte, error) {
	e, _, err := der.Parse(b)
	if err != nil || !e.IsUniversal(der.TagSequence) {
		return nil, ErrTimestampRejected
	}
	kids, err := der.Children(e, 4)
	if err != nil || len(kids) == 0 {
		return nil, ErrTimestampRejected
	}
	if kids[0].IsUniversal(der.TagOID) {
		return e.Full, nil
	}
	if !kids[0].IsUniversal(der.TagSequence) || len(kids) < 2 {
		return nil, ErrTimestampRejected
	}
	st, err := der.Children(kids[0], 8)
	if err != nil || len(st) == 0 {
		return nil, ErrTimestampRejected
	}
	if v, err := der.Int(st[0]); err != nil || (v != 0 && v != 1) {
		return nil, ErrTimestampRejected
	}
	return kids[1].Full, nil
}
