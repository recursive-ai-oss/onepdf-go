package sign

import (
	"bytes"
	"crypto/x509"
	"errors"
	"time"
)

const maxChainDepth = 16

// Extended key usage OIDs that allow signing documents beyond the ones crypto/x509 names.
var (
	ekuAdobePDF     = "1.2.840.113583.1.1.5"
	ekuMSDocSigning = "1.3.6.1.4.1.311.10.3.12"
	ekuDocSigning   = "1.3.6.1.5.5.7.3.36"
)

// chainResult is the outcome of building and validating one chain.
type chainResult struct {
	status   ChainStatus
	elements []ChainElement
}

// certPool holds candidate certificates for chain building.
type certPool struct {
	anchors []*x509.Certificate
	others  []*x509.Certificate
}

func (p *certPool) isAnchor(c *x509.Certificate) bool {
	for _, a := range p.anchors {
		if bytes.Equal(a.Raw, c.Raw) {
			return true
		}
	}
	return false
}

// issuers returns the candidates whose subject is c's issuer, anchors first.
func (p *certPool) issuers(c *x509.Certificate) []*x509.Certificate {
	var out []*x509.Certificate
	for _, list := range [][]*x509.Certificate{p.anchors, p.others} {
		for _, k := range list {
			if !bytes.Equal(k.RawSubject, c.RawIssuer) {
				continue
			}
			// When both name a key identifier, they must agree.
			if len(c.AuthorityKeyId) > 0 && len(k.SubjectKeyId) > 0 && !bytes.Equal(c.AuthorityKeyId, k.SubjectKeyId) {
				continue
			}
			out = append(out, k)
		}
	}
	return out
}

func selfIssued(c *x509.Certificate) bool { return bytes.Equal(c.RawSubject, c.RawIssuer) }

// buildChain builds the chain from leaf and validates it at the given time
// (RFC 5280 6, reduced to what documents need: signatures, validity, CA
// status of the issuers; no name or policy constraints).
func (v *verifier) buildChain(leaf *x509.Certificate, pool *certPool, at time.Time, intermediates []*x509.Certificate) chainResult {
	cur := leaf
	elems := []ChainElement{{Certificate: leaf}}
	seen := map[string]bool{string(leaf.Raw): true}
	anchored, incomplete, invalid := false, false, false
	for depth := 0; ; depth++ {
		if pool.isAnchor(cur) {
			anchored = true
			break
		}
		if selfIssued(cur) {
			if !v.payCheck(cur.PublicKey, len(cur.RawTBSCertificate)) {
				incomplete = true
				break
			}
			if err := cur.CheckSignature(cur.SignatureAlgorithm, cur.RawTBSCertificate, cur.Signature); err != nil && !isInsecure(err) {
				elems[len(elems)-1].Problems = append(elems[len(elems)-1].Problems, "the certificate's own signature does not verify")
				invalid = true
			}
			break
		}
		if depth >= maxChainDepth {
			incomplete = true
			break
		}
		var parent *x509.Certificate
		var bad *x509.Certificate
		var badErr error
		tried := map[string]bool{} // a file may list one certificate many times
		for _, cand := range pool.issuers(cur) {
			if seen[string(cand.Raw)] || tried[string(cand.Raw)] {
				continue
			}
			tried[string(cand.Raw)] = true
			// A file can bring any number of certificates to try.
			if !v.payCheck(cand.PublicKey, len(cur.RawTBSCertificate)) {
				bad = nil // the chain was not built: incomplete, not invalid
				break
			}
			err := cur.CheckSignatureFrom(cand)
			if err == nil || isInsecure(err) {
				parent = cand
				break
			}
			if bad == nil {
				bad, badErr = cand, err
			}
		}
		if parent == nil {
			if bad == nil {
				incomplete = true
				break
			}
			msg := "the issuer's signature on this certificate does not verify"
			var cie x509.CertificateInvalidError
			if errors.As(badErr, &cie) && cie.Reason == x509.NotAuthorizedToSign {
				msg = "the issuer is not allowed to sign certificates"
			}
			elems[len(elems)-1].Problems = append(elems[len(elems)-1].Problems, msg)
			invalid = true
			parent = bad
			elems = append(elems, ChainElement{Certificate: parent})
			break
		}
		seen[string(parent.Raw)] = true
		elems = append(elems, ChainElement{Certificate: parent})
		cur = parent
	}
	// Without budget a time-stamp may not have been read, and the time the
	// chain is judged at not be the right one: say nothing about dates.
	cut := v.meter.Spent()
	incomplete = incomplete || cut
	expired, notYet := false, false
	for i := range elems {
		if cut {
			break
		}
		c := elems[i].Certificate
		if at.Before(c.NotBefore) {
			elems[i].Problems = append(elems[i].Problems, "not yet valid at the validation time")
			notYet = true
		} else if at.After(c.NotAfter) {
			elems[i].Problems = append(elems[i].Problems, "expired at the validation time")
			expired = true
		}
	}
	res := chainResult{elements: elems}
	switch {
	case invalid:
		res.status = ChainInvalid
	case expired:
		res.status = ChainExpired
	case notYet:
		res.status = ChainNotYetValid
	case incomplete:
		res.status = ChainIncomplete
	case anchored:
		res.status = ChainTrusted
	default:
		res.status = ChainUntrustedRoot
		if v.cfg.system {
			if chain, ok := systemChain(leaf, intermediates, at); ok {
				res.status = ChainTrusted
				res.elements = chain
			}
		}
	}
	return res
}

// systemChain asks the platform's root store whether leaf chains to a system root.
func systemChain(leaf *x509.Certificate, intermediates []*x509.Certificate, at time.Time) ([]ChainElement, bool) {
	roots, err := x509.SystemCertPool()
	if err != nil || roots == nil {
		return nil, false
	}
	inter := x509.NewCertPool()
	for _, c := range intermediates {
		inter.AddCert(c)
	}
	chains, err := leaf.Verify(x509.VerifyOptions{Roots: roots, Intermediates: inter, CurrentTime: at, KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageAny}})
	if err != nil || len(chains) == 0 {
		return nil, false
	}
	var out []ChainElement
	for _, c := range chains[0] {
		out = append(out, ChainElement{Certificate: c})
	}
	return out, true
}

// isInsecure reports an error that only says the certificate was signed with
// an algorithm crypto/x509 refuses (such as SHA-1). The chain is still built
// with it; the weak algorithm is the caller's to weigh.
func isInsecure(err error) bool {
	var ia x509.InsecureAlgorithmError
	return errors.As(err, &ia)
}

// hasExtension reports whether the certificate carries the extension.
func hasExtension(c *x509.Certificate, oid string) bool {
	for _, e := range c.Extensions {
		if e.Id.String() == oid {
			return true
		}
	}
	return false
}

// signerKeyUsageProblem says why c may not sign documents, or "" when it may.
// A key usage extension needs digitalSignature or nonRepudiation; an extended
// key usage, when present, needs document signing, e-mail protection, Adobe
// PDF signing or any purpose.
func signerKeyUsageProblem(c *x509.Certificate) string {
	if hasExtension(c, "2.5.29.15") && c.KeyUsage&(x509.KeyUsageDigitalSignature|x509.KeyUsageContentCommitment) == 0 {
		return "the certificate's key usage does not include digitalSignature or nonRepudiation"
	}
	if len(c.ExtKeyUsage)+len(c.UnknownExtKeyUsage) > 0 {
		for _, u := range c.ExtKeyUsage {
			if u == x509.ExtKeyUsageAny || u == x509.ExtKeyUsageEmailProtection {
				return ""
			}
		}
		for _, u := range c.UnknownExtKeyUsage {
			if s := u.String(); s == ekuAdobePDF || s == ekuMSDocSigning || s == ekuDocSigning {
				return ""
			}
		}
		return "the certificate's extended key usage does not allow signing documents"
	}
	return ""
}

// timestampKeyUsageProblem says why c may not issue time-stamps (RFC 3161 2.3).
func timestampKeyUsageProblem(c *x509.Certificate) string {
	for _, u := range c.ExtKeyUsage {
		if u == x509.ExtKeyUsageTimeStamping {
			if hasExtension(c, "2.5.29.15") && c.KeyUsage&(x509.KeyUsageDigitalSignature|x509.KeyUsageContentCommitment) == 0 {
				return "the time-stamp authority's key usage does not include digitalSignature or nonRepudiation"
			}
			return ""
		}
	}
	return "the time-stamp authority's certificate does not have the time-stamping extended key usage"
}
