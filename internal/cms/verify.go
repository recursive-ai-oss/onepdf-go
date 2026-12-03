package cms

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/rsa"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/sha512"
	"errors"
	"fmt"
	"hash"

	"recursiveai.org/go/onepdf/internal/der"
)

// ErrUnsupported means the algorithm is one this package does not check.
var ErrUnsupported = errors.New("cms: unsupported algorithm")

// ErrBadSignature means the signature does not verify.
var ErrBadSignature = errors.New("cms: signature does not verify")

// HashInfo describes a digest algorithm.
type HashInfo struct {
	Name string // as reported: SHA1, SHA256, ...
	Hash crypto.Hash
	Weak bool
}

var hashes = map[string]HashInfo{
	OIDSHA1:   {"SHA1", crypto.SHA1, true},
	OIDSHA256: {"SHA256", crypto.SHA256, false},
	OIDSHA384: {"SHA384", crypto.SHA384, false},
	OIDSHA512: {"SHA512", crypto.SHA512, false},
}

// LookupHash returns the digest algorithm with the OID. SHA-224 and MD5 are
// recognised only to be refused (ok is false, name says which).
func LookupHash(oid string) (info HashInfo, ok bool, name string) {
	if h, ok := hashes[oid]; ok {
		return h, true, h.Name
	}
	switch oid {
	case OIDSHA224:
		return HashInfo{}, false, "SHA224"
	case OIDMD5:
		return HashInfo{}, false, "MD5"
	}
	return HashInfo{}, false, oid
}

// NewHash returns a hasher for the algorithm.
func NewHash(h crypto.Hash) hash.Hash {
	switch h {
	case crypto.SHA1:
		return sha1.New()
	case crypto.SHA256:
		return sha256.New()
	case crypto.SHA384:
		return sha512.New384()
	case crypto.SHA512:
		return sha512.New()
	}
	return nil
}

// signature algorithm OIDs that fix the hash.
var sigHashOID = map[string]string{
	"1.2.840.113549.1.1.5":  OIDSHA1,   // sha1WithRSAEncryption
	"1.2.840.113549.1.1.11": OIDSHA256, // sha256WithRSAEncryption
	"1.2.840.113549.1.1.12": OIDSHA384,
	"1.2.840.113549.1.1.13": OIDSHA512,
	"1.2.840.10045.4.1":     OIDSHA1,   // ecdsa-with-SHA1
	"1.2.840.10045.4.3.2":   OIDSHA256, // ecdsa-with-SHA256
	"1.2.840.10045.4.3.3":   OIDSHA384,
	"1.2.840.10045.4.3.4":   OIDSHA512,
}

var ecdsaOIDs = map[string]bool{
	"1.2.840.10045.4.1":   true,
	"1.2.840.10045.4.3.2": true,
	"1.2.840.10045.4.3.3": true,
	"1.2.840.10045.4.3.4": true,
}

// SignatureKind classifies a signature algorithm identifier.
type SignatureKind int

// Kinds of signature algorithm.
const (
	KindUnknown SignatureKind = iota
	KindRSA
	KindPSS
	KindECDSA
	KindEd25519
)

// ClassifySignature says what family a signature algorithm OID belongs to and
// the digest OID it implies ("" when the identifier does not imply one).
func ClassifySignature(oid string) (kind SignatureKind, impliedHash string) {
	if h, ok := sigHashOID[oid]; ok {
		if ecdsaOIDs[oid] {
			return KindECDSA, h
		}
		return KindRSA, h
	}
	switch oid {
	case OIDRSAEncryption:
		return KindRSA, ""
	case OIDRSAPSS:
		return KindPSS, ""
	case OIDECPublicKey:
		return KindECDSA, ""
	case OIDEd25519:
		return KindEd25519, ""
	}
	return KindUnknown, ""
}

// SignatureName is the name reported for a signature algorithm.
func SignatureName(oid string) string {
	switch k, _ := ClassifySignature(oid); k {
	case KindRSA:
		return "RSA"
	case KindPSS:
		return "RSASSA-PSS"
	case KindECDSA:
		return "ECDSA"
	case KindEd25519:
		return "Ed25519"
	}
	return oid
}

// pssParams are the RSASSA-PSS parameters (RFC 4055 3.1) with their defaults.
type pssParams struct {
	hash string
	mgf  string
	salt int
}

func parsePSS(params []byte) (pssParams, error) {
	p := pssParams{hash: OIDSHA1, mgf: OIDSHA1, salt: 20}
	if len(params) == 0 {
		return p, nil
	}
	e, _, err := der.Parse(params)
	if err != nil {
		return p, err
	}
	if e.IsUniversal(der.TagNull) {
		return p, nil
	}
	kids, err := der.Children(e, 8)
	if err != nil {
		return p, err
	}
	for _, k := range kids {
		if k.Class != der.ClassContext {
			return p, ErrSyntax
		}
		inner, _, err := der.Parse(k.Content)
		if err != nil {
			return p, err
		}
		switch k.Tag {
		case 0:
			if p.hash, _, err = algorithm(inner); err != nil {
				return p, err
			}
		case 1:
			oid, mp, err := algorithm(inner)
			if err != nil || oid != OIDMGF1 {
				return p, ErrSyntax
			}
			me, _, err := der.Parse(mp)
			if err != nil {
				return p, err
			}
			if p.mgf, _, err = algorithm(me); err != nil {
				return p, err
			}
		case 2:
			v, err := der.Int(inner)
			if err != nil || v < 0 || v > 1<<16 {
				return p, ErrSyntax
			}
			p.salt = int(v)
		}
	}
	return p, nil
}

// Verify checks sig over msg with the public key. digestAlg is the signer's
// digest algorithm OID; sigAlg and params are the signature algorithm
// identifier. The message is hashed here. It returns ErrUnsupported or
// ErrBadSignature, wrapped with a reason.
func Verify(pub crypto.PublicKey, digestAlg, sigAlg string, params []byte, msg, sig []byte) error {
	kind, implied := ClassifySignature(sigAlg)
	if kind == KindUnknown {
		return fmt.Errorf("%w: signature algorithm %s", ErrUnsupported, sigAlg)
	}
	if kind == KindEd25519 {
		pk, ok := pub.(ed25519.PublicKey)
		if !ok {
			return fmt.Errorf("%w: key is not Ed25519", ErrBadSignature)
		}
		if !ed25519.Verify(pk, msg, sig) {
			return ErrBadSignature
		}
		return nil
	}
	if implied != "" && implied != digestAlg {
		return fmt.Errorf("%w: the signature algorithm and the digest algorithm disagree", ErrBadSignature)
	}
	hi, ok, name := LookupHash(digestAlg)
	if !ok {
		return fmt.Errorf("%w: digest algorithm %s", ErrUnsupported, name)
	}
	h := NewHash(hi.Hash)
	h.Write(msg)
	digest := h.Sum(nil)
	switch kind {
	case KindRSA:
		pk, ok := pub.(*rsa.PublicKey)
		if !ok {
			return fmt.Errorf("%w: key is not RSA", ErrBadSignature)
		}
		if rsa.VerifyPKCS1v15(pk, hi.Hash, digest, sig) != nil {
			return ErrBadSignature
		}
	case KindPSS:
		pk, ok := pub.(*rsa.PublicKey)
		if !ok {
			return fmt.Errorf("%w: key is not RSA", ErrBadSignature)
		}
		pp, err := parsePSS(params)
		if err != nil {
			return fmt.Errorf("%w: PSS parameters", ErrBadSignature)
		}
		if pp.hash != digestAlg || pp.mgf != digestAlg {
			return fmt.Errorf("%w: PSS hash, mask hash and digest algorithm differ", ErrUnsupported)
		}
		if rsa.VerifyPSS(pk, hi.Hash, digest, sig, &rsa.PSSOptions{SaltLength: pp.salt, Hash: hi.Hash}) != nil {
			return ErrBadSignature
		}
	case KindECDSA:
		pk, ok := pub.(*ecdsa.PublicKey)
		if !ok {
			return fmt.Errorf("%w: key is not ECDSA", ErrBadSignature)
		}
		if !ecdsa.VerifyASN1(pk, digest, sig) {
			return ErrBadSignature
		}
	}
	return nil
}

// PSSHash returns the OID of the hash an RSASSA-PSS parameters block names.
func PSSHash(params []byte) (string, bool) {
	p, err := parsePSS(params)
	if err != nil {
		return "", false
	}
	return p.hash, true
}
