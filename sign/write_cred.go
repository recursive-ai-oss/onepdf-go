package sign

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/rsa"
	"crypto/x509"
	"errors"
	"fmt"
	"math/big"

	"recursiveai.org/go/onepdf"
)

// KeyType is the kind of key a signature is made with.
type KeyType uint8

// Key types.
const (
	KeyRSA KeyType = iota + 1
	KeyECDSA
)

// String returns "rsa" or "ecdsa".
func (k KeyType) String() string {
	switch k {
	case KeyRSA:
		return "rsa"
	case KeyECDSA:
		return "ecdsa"
	}
	return "unknown"
}

// RSAPadding selects the RSA signature scheme.
type RSAPadding uint8

// RSA signature schemes. The zero value is PKCS#1 v1.5.
const (
	PaddingPKCS1 RSAPadding = iota
	PaddingPSS
)

// String returns "pkcs1" or "pss".
func (p RSAPadding) String() string {
	if p == PaddingPSS {
		return "pss"
	}
	return "pkcs1"
}

// SignRequest is what an external signer is asked to sign: the digest of the
// DER-encoded signed attributes.
type SignRequest struct {
	// Hash is the digest to sign, computed with HashAlgorithm.
	Hash          []byte
	HashAlgorithm crypto.Hash
	KeyType       KeyType
	// RSAPadding is the scheme to use for an RSA key. For PSS the salt is as long as the hash and the MGF1 hash is HashAlgorithm.
	RSAPadding RSAPadding
}

// ExternalSigner signs a digest somewhere else (a hardware module, a remote
// service). It returns the signature value: for RSA the raw signature; for
// ECDSA either the DER Ecdsa-Sig-Value or the fixed-width r||s of IEEE P1363.
// The value is checked with the certificate's public key before it is used.
type ExternalSigner func(SignRequest) ([]byte, error)

// Credential is the signer's certificate, the chain to embed after it, and
// the means to sign: a private key, or an external signer.
type Credential struct {
	cert  *x509.Certificate
	chain []*x509.Certificate
	key   crypto.Signer
	ext   ExternalSigner
	kind  KeyType
}

// NewCredential makes a credential that signs with key, which must be the RSA
// or ECDSA key of cert. chain is embedded in the signature after cert, in the
// order given; the library does not build chains. A nil key is refused with
// ReasonNoPrivateKey, a key of another type with ReasonUnsupportedAlgorithm,
// and a key that does not belong to the certificate with onepdf.ErrArgument.
func NewCredential(cert *x509.Certificate, key crypto.Signer, chain ...*x509.Certificate) (*Credential, error) {
	if cert == nil {
		return nil, fmt.Errorf("%w: no signer certificate", onepdf.ErrArgument)
	}
	if key == nil {
		return nil, refuse(ReasonNoPrivateKey, "the certificate has no private key")
	}
	c := &Credential{cert: cert, chain: chain, key: key}
	if err := c.checkKey(key.Public()); err != nil {
		return nil, err
	}
	return c, nil
}

// NewExternalCredential makes a credential whose signature values come from
// signer. The certificate says which kind of key it holds (RSA or ECDSA).
func NewExternalCredential(cert *x509.Certificate, signer ExternalSigner, chain ...*x509.Certificate) (*Credential, error) {
	if cert == nil {
		return nil, fmt.Errorf("%w: no signer certificate", onepdf.ErrArgument)
	}
	if signer == nil {
		return nil, refuse(ReasonNoPrivateKey, "no external signer")
	}
	c := &Credential{cert: cert, chain: chain, ext: signer}
	if err := c.checkKey(cert.PublicKey); err != nil {
		return nil, err
	}
	return c, nil
}

// checkKey sets the key type from pub and, for a local key, checks that it is the certificate's.
func (c *Credential) checkKey(pub crypto.PublicKey) error {
	switch k := pub.(type) {
	case *rsa.PublicKey:
		c.kind = KeyRSA
		if !samePublic(c.cert.PublicKey, k) {
			return fmt.Errorf("%w: the key does not belong to the certificate", onepdf.ErrArgument)
		}
	case *ecdsa.PublicKey:
		c.kind = KeyECDSA
		if !samePublic(c.cert.PublicKey, k) {
			return fmt.Errorf("%w: the key does not belong to the certificate", onepdf.ErrArgument)
		}
	default:
		return refuse(ReasonUnsupportedAlgorithm, "only RSA and ECDSA keys can sign")
	}
	return nil
}

func samePublic(a any, b any) bool {
	switch x := a.(type) {
	case *rsa.PublicKey:
		y, ok := b.(*rsa.PublicKey)
		return ok && x.E == y.E && x.N.Cmp(y.N) == 0
	case *ecdsa.PublicKey:
		y, ok := b.(*ecdsa.PublicKey)
		return ok && x.Curve == y.Curve && x.X.Cmp(y.X) == 0 && x.Y.Cmp(y.Y) == 0
	}
	return false
}

// Certificate returns the signer certificate.
func (c *Credential) Certificate() *x509.Certificate { return c.cert }

// KeyType returns the kind of key the credential signs with.
func (c *Credential) KeyType() KeyType { return c.kind }

// keySize returns the signature size in bytes, used to estimate the space a signature needs.
func (c *Credential) keySize() int {
	switch k := c.cert.PublicKey.(type) {
	case *rsa.PublicKey:
		return (k.N.BitLen() + 7) / 8
	case *ecdsa.PublicKey:
		return 2*((k.Curve.Params().BitSize+7)/8) + 8
	}
	return 512
}

var errBadSignatureValue = errors.New("the signature value does not verify with the certificate's public key")

// sign produces the signature value over digest, a hash of the signed attributes.
// For ECDSA the result is the DER Ecdsa-Sig-Value.
func (c *Credential) sign(digest []byte, h crypto.Hash, pad RSAPadding) ([]byte, error) {
	var sig []byte
	var err error
	switch {
	case c.ext != nil:
		sig, err = c.ext(SignRequest{Hash: append([]byte(nil), digest...), HashAlgorithm: h, KeyType: c.kind, RSAPadding: pad})
		if err != nil {
			return nil, refuseErr(ReasonSignerFailed, "the external signer failed", err)
		}
	case c.kind == KeyRSA && pad == PaddingPSS:
		sig, err = c.key.Sign(randReader, digest, &rsa.PSSOptions{SaltLength: rsa.PSSSaltLengthEqualsHash, Hash: h})
	default:
		sig, err = c.key.Sign(randReader, digest, h)
	}
	if err != nil {
		return nil, refuseErr(ReasonSignerFailed, "the key could not sign", err)
	}
	sig, err = c.checkSignature(sig, digest, h, pad)
	if err != nil {
		return nil, refuseErr(ReasonSignerFailed, "the signer returned a bad signature", err)
	}
	return sig, nil
}

func refuseErr(r Reason, msg string, err error) *SigningError {
	return &SigningError{Reason: r, Message: msg, Err: err}
}

// checkSignature verifies sig against the certificate and returns it in the form CMS stores
// (ECDSA values given as r||s are converted to DER).
func (c *Credential) checkSignature(sig, digest []byte, h crypto.Hash, pad RSAPadding) ([]byte, error) {
	switch k := c.cert.PublicKey.(type) {
	case *rsa.PublicKey:
		var err error
		if pad == PaddingPSS {
			err = rsa.VerifyPSS(k, h, digest, sig, &rsa.PSSOptions{SaltLength: rsa.PSSSaltLengthEqualsHash})
		} else {
			err = rsa.VerifyPKCS1v15(k, h, digest, sig)
		}
		if err != nil {
			return nil, errBadSignatureValue
		}
		return sig, nil
	case *ecdsa.PublicKey:
		if ecdsa.VerifyASN1(k, digest, sig) {
			return sig, nil
		}
		n := (k.Curve.Params().BitSize + 7) / 8
		if len(sig) == 2*n {
			der := ecdsaDER(new(big.Int).SetBytes(sig[:n]), new(big.Int).SetBytes(sig[n:]))
			if ecdsa.VerifyASN1(k, digest, der) {
				return der, nil
			}
		}
	}
	return nil, errBadSignatureValue
}
