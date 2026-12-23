package sign

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rsa"
	"crypto/x509"
	"math/bits"
)

// What work with certificates and public keys is charged to a report's budget.
// A step stands for about a tenth of a microsecond of a current processor, and
// the figures are measured ones, rounded up.

const noBudgetForCheck = "the signature was not checked in full: the report's budget of work is used up"

// checkPrice is the price of checking one signature with pub. It depends on the
// kind and the size of the key, which the file chooses: none is refused for its
// size, but a large one is paid for.
func checkPrice(pub crypto.PublicKey) int {
	switch k := pub.(type) {
	case *rsa.PublicKey:
		// Multiplications of numbers of the modulus' length: as many as the
		// exponent's bits ask for, and a few to set up.
		words := uint64(k.N.BitLen()+63) / 64
		e := uint(k.E)
		products := uint64(bits.Len(e)+bits.OnesCount(e)) + 8
		// Capped so that the figure fits an int anywhere.
		const most = 1 << 30
		if words >= 1<<20 {
			return most
		}
		return int(min(256+words*words*products/16, most))
	case *ecdsa.PublicKey:
		switch k.Curve {
		case elliptic.P256():
			return 1 << 10
		case elliptic.P224():
			return 1 << 11
		case elliptic.P384():
			return 1 << 13
		}
		return 3 << 13 // P-521
	case ed25519.PublicKey:
		return 1 << 9
	}
	return 1 << 8
}

// payCheck pays for checking a signature over n bytes with pub. It is called
// before every such check.
func (v *verifier) payCheck(pub crypto.PublicKey, n int) bool {
	return v.meter.Spend(checkPrice(pub) + n>>8)
}

// parseCerts reads the certificates a file brings, paying for each by its
// bytes before it is read. A report keeps what is parsed for every signature,
// so the price is also what bounds its memory, to about 1 GB: a parsed
// certificate holds some 16 times its bytes, and far more for each URI in it,
// which is paid for on top. Certificates there is no budget for are left out.
func (v *verifier) parseCerts(raw [][]byte) []*x509.Certificate {
	var out []*x509.Certificate
	for _, r := range raw {
		if !v.meter.Spend(4 * len(r)) {
			break
		}
		if c, err := x509.ParseCertificate(r); err == nil {
			if !v.meter.Spend(20 * len(c.URIs)) {
				break
			}
			out = append(out, c)
		}
	}
	return out
}
