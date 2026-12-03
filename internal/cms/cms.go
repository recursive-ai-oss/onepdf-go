// Package cms reads CMS SignedData (RFC 5652) and RFC 3161 time-stamp tokens
// and checks their signatures. It is bounded: nesting, signers, certificates,
// attributes and embedded content all have fixed limits, and every length is
// checked before it is used.
package cms

import (
	"errors"
	"fmt"
	"math/big"
	"time"

	"recursiveai.org/go/onepdf/internal/der"
)

// Limits on what one CMS structure may hold.
const (
	MaxSigners      = 16
	MaxCertificates = 256
	MaxAttributes   = 64
	MaxContent      = 1 << 20
	maxChildren     = 1024
)

// Object identifiers used by the formats this package reads.
const (
	OIDSignedData     = "1.2.840.113549.1.7.2"
	OIDData           = "1.2.840.113549.1.7.1"
	OIDTSTInfo        = "1.2.840.113549.1.9.16.1.4"
	OIDContentType    = "1.2.840.113549.1.9.3"
	OIDMessageDigest  = "1.2.840.113549.1.9.4"
	OIDSigningTime    = "1.2.840.113549.1.9.5"
	OIDSigningCertV1  = "1.2.840.113549.1.9.16.2.12"
	OIDSigningCertV2  = "1.2.840.113549.1.9.16.2.47"
	OIDTimestampToken = "1.2.840.113549.1.9.16.2.14"
	OIDRSAEncryption  = "1.2.840.113549.1.1.1"
	OIDRSAPSS         = "1.2.840.113549.1.1.10"
	OIDMGF1           = "1.2.840.113549.1.1.8"
	OIDECPublicKey    = "1.2.840.10045.2.1"
	OIDEd25519        = "1.3.101.112"
	OIDSHA1           = "1.3.14.3.2.26"
	OIDSHA224         = "2.16.840.1.101.3.4.2.4"
	OIDSHA256         = "2.16.840.1.101.3.4.2.1"
	OIDSHA384         = "2.16.840.1.101.3.4.2.2"
	OIDSHA512         = "2.16.840.1.101.3.4.2.3"
	OIDMD5            = "1.2.840.113549.2.5"
)

// ErrSyntax is wrapped by every structural error this package reports.
var ErrSyntax = errors.New("cms: malformed structure")

func syntax(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrSyntax, fmt.Sprintf(format, args...))
}

// SignedData is a parsed CMS SignedData.
type SignedData struct {
	Version     int
	ContentType string
	// Content is the encapsulated content, nil when detached.
	Content    []byte
	HasContent bool
	// Certificates holds each embedded certificate's DER encoding.
	Certificates [][]byte
	Signers      []*SignerInfo
}

// SignerInfo is one signer of a SignedData (RFC 5652 5.3).
type SignerInfo struct {
	Version int
	// Issuer and Serial identify the signer certificate (issuerAndSerialNumber); Issuer is the DER of the Name.
	Issuer []byte
	Serial *big.Int
	// SubjectKeyID identifies the signer certificate when the signer uses subjectKeyIdentifier.
	SubjectKeyID []byte
	DigestAlg    string
	SignedAttrs  []der.Attribute
	// SignedAttrsDER is the encoding the signature covers: the attributes with the SET OF tag (RFC 5652 5.4). Nil when there are none.
	SignedAttrsDER []byte
	SigAlg         string
	SigParams      []byte // the parameters element's full encoding, nil when absent
	Signature      []byte
	UnsignedAttrs  []der.Attribute
}

// Attr returns the first value of the signed attribute with the given OID.
func (s *SignerInfo) Attr(oid string) (der.Elem, bool) {
	for _, a := range s.SignedAttrs {
		if a.OID == oid && len(a.Values) > 0 {
			return a.Values[0], true
		}
	}
	return der.Elem{}, false
}

// AttrCount returns how many signed attributes have the OID.
func (s *SignerInfo) AttrCount(oid string) int {
	n := 0
	for _, a := range s.SignedAttrs {
		if a.OID == oid {
			n++
		}
	}
	return n
}

// Unsigned returns the values of the unsigned attribute with the given OID.
func (s *SignerInfo) Unsigned(oid string) []der.Elem {
	for _, a := range s.UnsignedAttrs {
		if a.OID == oid {
			return a.Values
		}
	}
	return nil
}

// Parse reads a ContentInfo holding SignedData from the front of b; bytes
// after the structure (the zero padding of a PDF /Contents string) are ignored.
func Parse(b []byte) (*SignedData, error) {
	ci, _, err := der.Parse(b)
	if err != nil || !ci.IsUniversal(der.TagSequence) {
		return nil, syntax("not a ContentInfo")
	}
	kids, err := der.Children(ci, 3)
	if err != nil || len(kids) != 2 {
		return nil, syntax("ContentInfo shape")
	}
	oid, err := der.OID(kids[0])
	if err != nil || oid != OIDSignedData {
		return nil, syntax("content type is not signedData")
	}
	if !kids[1].Is(der.ClassContext, 0) || !kids[1].Constructed {
		return nil, syntax("signedData is not explicitly tagged")
	}
	sdElem, _, err := der.Parse(kids[1].Content)
	if err != nil || !sdElem.IsUniversal(der.TagSequence) {
		return nil, syntax("SignedData is not a SEQUENCE")
	}
	return parseSignedData(sdElem)
}

func parseSignedData(sd der.Elem) (*SignedData, error) {
	parts, err := der.Children(sd, maxChildren)
	if err != nil || len(parts) < 4 {
		return nil, syntax("SignedData shape")
	}
	out := &SignedData{}
	v, err := der.Int(parts[0])
	if err != nil {
		return nil, syntax("version")
	}
	out.Version = int(v)
	if !parts[1].IsUniversal(der.TagSet) {
		return nil, syntax("digestAlgorithms")
	}
	// encapContentInfo
	enc := parts[2]
	if !enc.IsUniversal(der.TagSequence) {
		return nil, syntax("encapContentInfo")
	}
	ek, err := der.Children(enc, 2)
	if err != nil || len(ek) < 1 {
		return nil, syntax("encapContentInfo shape")
	}
	if out.ContentType, err = der.OID(ek[0]); err != nil {
		return nil, syntax("eContentType")
	}
	if len(ek) == 2 {
		if !ek[1].Is(der.ClassContext, 0) || !ek[1].Constructed {
			return nil, syntax("eContent tag")
		}
		inner, _, err := der.Parse(ek[1].Content)
		if err != nil {
			return nil, syntax("eContent")
		}
		if inner.IsUniversal(der.TagOctetString) {
			out.Content, err = der.OctetString(inner, MaxContent)
			if err != nil {
				return nil, syntax("eContent octets")
			}
		} else {
			// Content types other than data are not octet strings; keep their value bytes.
			if len(inner.Full) > MaxContent {
				return nil, syntax("eContent too large")
			}
			out.Content = inner.Content
		}
		out.HasContent = true
	}
	rest := parts[3:]
	if len(rest) > 0 && rest[0].Is(der.ClassContext, 0) {
		certs, err := der.Children(rest[0], MaxCertificates+1)
		if err != nil || len(certs) > MaxCertificates {
			return nil, syntax("certificates")
		}
		for _, c := range certs {
			// Only plain certificates (SEQUENCE) are kept; other CertificateChoices are skipped.
			if c.IsUniversal(der.TagSequence) {
				out.Certificates = append(out.Certificates, c.Full)
			}
		}
		rest = rest[1:]
	}
	if len(rest) > 0 && rest[0].Is(der.ClassContext, 1) {
		rest = rest[1:] // crls
	}
	if len(rest) != 1 || !rest[0].IsUniversal(der.TagSet) {
		return nil, syntax("signerInfos")
	}
	sis, err := der.Children(rest[0], MaxSigners+1)
	if err != nil || len(sis) > MaxSigners {
		return nil, syntax("signerInfos count")
	}
	for _, si := range sis {
		s, err := parseSignerInfo(si)
		if err != nil {
			return nil, err
		}
		out.Signers = append(out.Signers, s)
	}
	return out, nil
}

func parseSignerInfo(e der.Elem) (*SignerInfo, error) {
	if !e.IsUniversal(der.TagSequence) {
		return nil, syntax("SignerInfo")
	}
	kids, err := der.Children(e, 16)
	if err != nil || len(kids) < 5 {
		return nil, syntax("SignerInfo shape")
	}
	s := &SignerInfo{}
	v, err := der.Int(kids[0])
	if err != nil {
		return nil, syntax("SignerInfo version")
	}
	s.Version = int(v)
	// sid
	switch {
	case kids[1].IsUniversal(der.TagSequence):
		is, err := der.Children(kids[1], 2)
		if err != nil || len(is) != 2 || !is[0].IsUniversal(der.TagSequence) {
			return nil, syntax("issuerAndSerialNumber")
		}
		s.Issuer = is[0].Full
		if s.Serial, err = der.BigInt(is[1]); err != nil {
			return nil, syntax("serial number")
		}
	case kids[1].Is(der.ClassContext, 0):
		s.SubjectKeyID = kids[1].Content
	default:
		return nil, syntax("signer identifier")
	}
	alg, _, err := algorithm(kids[2])
	if err != nil {
		return nil, err
	}
	s.DigestAlg = alg
	i := 3
	if kids[i].Is(der.ClassContext, 0) {
		attrs, err := der.Attributes(kids[i].Content, MaxAttributes)
		if err != nil {
			return nil, syntax("signedAttrs")
		}
		s.SignedAttrs = attrs
		// RFC 5652 5.4: the signature covers the DER encoding with the SET OF tag in place of [0].
		s.SignedAttrsDER = der.Encode(der.ClassUniversal, der.TagSet, true, kids[i].Content)
		i++
	}
	if i+1 >= len(kids) {
		return nil, syntax("SignerInfo truncated")
	}
	sa, params, err := algorithm(kids[i])
	if err != nil {
		return nil, err
	}
	s.SigAlg, s.SigParams = sa, params
	sig, err := der.OctetString(kids[i+1], MaxContent)
	if err != nil {
		return nil, syntax("signature value")
	}
	s.Signature = sig
	i += 2
	if i < len(kids) && kids[i].Is(der.ClassContext, 1) {
		attrs, err := der.Attributes(kids[i].Content, MaxAttributes)
		if err != nil {
			return nil, syntax("unsignedAttrs")
		}
		s.UnsignedAttrs = attrs
	}
	return s, nil
}

// algorithm reads an AlgorithmIdentifier: its OID and the full encoding of its parameters (nil when absent).
func algorithm(e der.Elem) (oid string, params []byte, err error) {
	if !e.IsUniversal(der.TagSequence) {
		return "", nil, syntax("AlgorithmIdentifier")
	}
	kids, err := der.Children(e, 2)
	if err != nil || len(kids) < 1 {
		return "", nil, syntax("AlgorithmIdentifier shape")
	}
	oid, err = der.OID(kids[0])
	if err != nil {
		return "", nil, syntax("algorithm OID")
	}
	if len(kids) == 2 {
		params = kids[1].Full
	}
	return oid, params, nil
}

// TSTInfo is the content of a time-stamp token (RFC 3161 2.4.2).
type TSTInfo struct {
	Policy     string
	ImprintAlg string
	Imprint    []byte
	Serial     *big.Int
	Time       time.Time
	Nonce      *big.Int
	HasNonce   bool
	TSAName    []byte
}

// ParseTSTInfo reads a TSTInfo from the encapsulated content of a token.
func ParseTSTInfo(b []byte) (*TSTInfo, error) {
	e, _, err := der.Parse(b)
	if err != nil || !e.IsUniversal(der.TagSequence) {
		return nil, syntax("TSTInfo")
	}
	kids, err := der.Children(e, 16)
	if err != nil || len(kids) < 5 {
		return nil, syntax("TSTInfo shape")
	}
	t := &TSTInfo{}
	if v, err := der.Int(kids[0]); err != nil || v != 1 {
		return nil, syntax("TSTInfo version")
	}
	if t.Policy, err = der.OID(kids[1]); err != nil {
		return nil, syntax("policy")
	}
	if !kids[2].IsUniversal(der.TagSequence) {
		return nil, syntax("messageImprint")
	}
	mi, err := der.Children(kids[2], 2)
	if err != nil || len(mi) != 2 {
		return nil, syntax("messageImprint shape")
	}
	if t.ImprintAlg, _, err = algorithm(mi[0]); err != nil {
		return nil, err
	}
	if t.Imprint, err = der.OctetString(mi[1], 1024); err != nil {
		return nil, syntax("imprint")
	}
	if t.Serial, err = der.BigInt(kids[3]); err != nil {
		return nil, syntax("serial")
	}
	if t.Time, err = der.Time(kids[4]); err != nil {
		return nil, syntax("genTime")
	}
	for _, k := range kids[5:] {
		switch {
		case k.IsUniversal(der.TagInteger):
			if n, err := der.BigInt(k); err == nil {
				t.Nonce, t.HasNonce = n, true
			}
		case k.Is(der.ClassContext, 0):
			t.TSAName = k.Full
		}
	}
	return t, nil
}
