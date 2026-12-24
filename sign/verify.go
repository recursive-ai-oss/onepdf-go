package sign

import (
	"bytes"
	"context"
	"crypto"
	"crypto/rsa"
	"crypto/x509"
	"encoding/hex"
	"errors"
	"time"

	"recursiveai.org/go/onepdf"
	"recursiveai.org/go/onepdf/internal/cms"
	"recursiveai.org/go/onepdf/internal/der"
	"recursiveai.org/go/onepdf/internal/hook"
)

// Verify checks every signature in the document. A bad signature is not an
// error: each verdict, good or bad, is in the report. The error is
// onepdf.ErrArgument for a nil document (VerifyContext adds the context's
// error). See the package documentation for what is checked and the options
// for what is trusted.
func Verify(doc *onepdf.Document, opts ...VerifyOption) (*Report, error) {
	return VerifyContext(context.Background(), doc, opts...)
}

// VerifyContext is Verify with cancellation, checked between signatures and
// while the signed bytes are hashed. On cancellation it returns the verdicts
// made so far and the context's error.
func VerifyContext(ctx context.Context, doc *onepdf.Document, opts ...VerifyOption) (*Report, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	cfg := newConfig(opts)
	cfg.ctx = ctx
	v := newVerifier(cfg, doc)
	rep := &Report{}
	if doc == nil {
		return rep, argument("nil document")
	}
	v.sigs = Signatures(doc)
	if len(v.sigs) == 0 && doc.Catalog().Dict("AcroForm") == nil && len(doc.Revisions()) > 1 {
		rep.Notes = append(rep.Notes, "the newest catalog has no form, so no signatures are listed")
	}
	if len(v.sigs) == 0 && v.earlierSignature() {
		rep.Notes = append(rep.Notes, "an earlier revision holds a signature that the newest one does not list")
	}
	for _, s := range v.sigs {
		if err := ctx.Err(); err != nil {
			return rep, err
		}
		rep.Signatures = append(rep.Signatures, v.verify(s))
	}
	return rep, ctx.Err()
}

// earlierSignature reports whether one of the latest earlier revisions lists a
// signature. It is asked of a document that now lists none.
func (v *verifier) earlierSignature() bool {
	revs := v.doc.Revisions()
	for k := len(revs) - 2; k >= 0 && k >= len(revs)-1-maxRevisionsSearched && v.cfg.ctx.Err() == nil && !v.meter.Spent(); k-- {
		doc, _, err := hook.OpenPrefix(v.cfg.ctx, v.doc, revs[k].EndOffset(), v.store())
		if d, ok := doc.(*onepdf.Document); err == nil && ok && len(walkSignatures(d, v.meter.Spend)) > 0 {
			return true
		}
	}
	return false
}

const maxRevisionsSearched = 16

// Verify checks this signature alone, with the same options as the package function.
func (s *Signature) Verify(opts ...VerifyOption) (*Verification, error) {
	return s.VerifyContext(context.Background(), opts...)
}

// VerifyContext is Verify with cancellation.
func (s *Signature) VerifyContext(ctx context.Context, opts ...VerifyOption) (*Verification, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	cfg := newConfig(opts)
	cfg.ctx = ctx
	v := newVerifier(cfg, s.doc)
	v.sigs = Signatures(s.doc)
	out := v.verify(s)
	return out, ctx.Err()
}

// newVerifier returns a verifier with the report's whole budget of work.
func newVerifier(cfg *config, doc *onepdf.Document) *verifier {
	return &verifier{cfg: cfg, doc: doc, meter: hook.Meter{Left: cfg.maxCompares, Context: cfg.ctx}}
}

// store is what the revisions opened for one report have in common.
func (v *verifier) store() any {
	if v.shared == nil {
		v.shared = hook.NewShared(v.doc, &v.meter)
	}
	return v.shared
}

type verifier struct {
	cfg  *config
	doc  *onepdf.Document
	sigs []*Signature
	now  time.Time

	// Shared by the signatures of one report: the work left to do, later
	// revisions as opened and what they have decoded, what their bytes hold,
	// what was found by comparing them, and what is known of each signature.
	meter      hook.Meter
	views      map[int64]*view
	tick       int
	shared     any
	verdicts   map[verdictKey]bool // about appearance streams
	reads      int                 // of their content
	updates    map[[2]int64]updateResult
	changed    map[[2]int64][]int
	changedLen int
	outcomes   map[[2]int64]outcome
	soundness  map[*Signature]bool
	digests    map[digestKey][]byte
	mdp        map[int]int   // certification level in force, by revision
	rebuild    *updateResult // what the search of the whole file found
	// Field names as they are compared (samename.go).
	names     map[nameEdge]*nameNode
	lockNames map[string]*nameNode
	// Which signature values are of their type (entries.go).
	sigValues map[objectAt]bool
}

type digestKey struct {
	br [4]int64
	h  crypto.Hash
}

func (v *verifier) nowTime() time.Time {
	if v.now.IsZero() {
		v.now = v.cfg.clock().UTC()
	}
	return v.now
}

// checkRange fills the byte range result and returns the CMS bytes to read.
func (v *verifier) checkRange(s *Signature, out *Verification) []byte {
	cms := s.contents
	switch {
	case s.rangeFailed:
		out.ByteRange = s.rangeState
		return cms
	case !s.geometry:
		out.ByteRange = ByteRangeMalformed
		return cms
	}
	if _, ok := s.dict.Raw("Contents").(onepdf.Ref); ok {
		out.ByteRange = ByteRangeMalformed
		out.Warnings = append(out.Warnings, "/Contents is an indirect object; a signature value must be direct (ISO 32000-2 12.8.1)")
		return nil
	}
	gap, err := s.read(s.br[1], int(s.br[2]-s.br[1]))
	if s.br[2]-s.br[1] > 1<<24 || err != nil {
		out.ByteRange = ByteRangeContentsMismatch
		return cms
	}
	val, ok := parseHexString(gap)
	if !ok && s.br[1] > 0 && s.br[2] < s.size {
		// A range that leaves out only the digits between the brackets is accepted with a warning.
		edge, err2 := s.read(s.br[1]-1, int(s.br[2]-s.br[1])+2)
		if err2 == nil {
			if v2, ok2 := parseHexString(edge); ok2 && edge[0] == '<' && edge[len(edge)-1] == '>' {
				val, ok = v2, true
				out.Warnings = append(out.Warnings, "the byte range leaves out only the digits of /Contents, not its brackets")
			}
		}
	}
	if !ok {
		out.ByteRange = ByteRangeContentsMismatch
		return cms
	}
	if v.doc.Encrypted() {
		// The /Contents string is never encrypted (ISO 32000-2 7.6.2); the file's own bytes are what was signed.
		cms = val
	} else if !s.contentsOK || !bytes.Equal(val, s.contents) {
		out.ByteRange = ByteRangeContentsMismatch
		return cms
	}
	if s.covered < 0 {
		out.ByteRange = ByteRangeDoesNotCoverRevision
		return cms
	}
	out.ByteRange = ByteRangeValid
	return cms
}

// parseHexString reads "<hex>" exactly, with optional white space inside.
func parseHexString(b []byte) ([]byte, bool) {
	if len(b) < 2 || b[0] != '<' || b[len(b)-1] != '>' {
		return nil, false
	}
	in := b[1 : len(b)-1]
	clean := make([]byte, 0, len(in))
	for _, c := range in {
		switch {
		case c == ' ' || c == '\n' || c == '\r' || c == '\t' || c == '\f' || c == 0:
		case c >= '0' && c <= '9', c >= 'a' && c <= 'f', c >= 'A' && c <= 'F':
			clean = append(clean, c)
		default:
			return nil, false
		}
	}
	if len(clean)%2 == 1 {
		clean = append(clean, '0')
	}
	out := make([]byte, len(clean)/2)
	if _, err := hex.Decode(out, clean); err != nil {
		return nil, false
	}
	return out, true
}

// rangeDigest hashes the signed bytes, once for each byte range and hash.
func (v *verifier) rangeDigest(s *Signature, h crypto.Hash) ([]byte, error) {
	sd, ok := s.OpenSignedData()
	if !ok || len(s.br) != 4 {
		return nil, errors.New("the byte range cannot be read")
	}
	key := digestKey{[4]int64(s.br), h}
	if sum, ok := v.digests[key]; ok {
		return sum, nil
	}
	if !v.meter.Spend(1 + int(sd.Size()>>8)) {
		return nil, errors.New("the report's budget of work is used up")
	}
	hh := cms.NewHash(h)
	if hh == nil {
		return nil, errors.New("unsupported hash")
	}
	buf := make([]byte, 1<<16)
	var off int64
	for off < sd.Size() {
		if err := v.cfg.ctx.Err(); err != nil {
			return nil, err
		}
		n, err := sd.ReadAt(buf, off)
		hh.Write(buf[:n])
		off += int64(n)
		if err != nil && off < sd.Size() {
			return nil, err
		}
		if n == 0 {
			break
		}
	}
	if v.digests == nil {
		v.digests = map[digestKey][]byte{}
	}
	sum := hh.Sum(nil)
	v.digests[key] = sum
	return sum, nil
}

// findSigner locates the signer certificate among the candidates.
func findSigner(si *cms.SignerInfo, lists ...[]*x509.Certificate) *x509.Certificate {
	for _, list := range lists {
		for _, c := range list {
			switch {
			case si.Serial != nil:
				if c.SerialNumber.Cmp(si.Serial) == 0 && bytes.Equal(c.RawIssuer, si.Issuer) {
					return c
				}
			case len(si.SubjectKeyID) > 0:
				if bytes.Equal(c.SubjectKeyId, si.SubjectKeyID) {
					return c
				}
			}
		}
	}
	return nil
}

// signerOutcome is what checking one SignerInfo produced.
type signerOutcome struct {
	cert      *x509.Certificate
	digest    Check
	sig       Check
	weak      bool
	digestAlg string
	sigAlg    string
	warns     []string
}

func digestName(oid string) string {
	if _, _, name := cms.LookupHash(oid); name != "" {
		return name
	}
	return oid
}

// checkSigner checks a signer's digest and signature. contentDigest returns the
// digest of the signed content for a hash; it is how the messageDigest attribute is compared.
func (v *verifier) checkSigner(si *cms.SignerInfo, certs []*x509.Certificate, contentDigest func(crypto.Hash) ([]byte, error)) signerOutcome {
	o := signerOutcome{digest: CheckNotChecked, sig: CheckNotChecked}
	o.digestAlg = digestName(si.DigestAlg)
	o.sigAlg = cms.SignatureName(si.SigAlg)
	hi, ok, name := cms.LookupHash(si.DigestAlg)
	if !ok {
		o.warns = append(o.warns, "unsupported digest algorithm "+name)
		return o
	}
	if hi.Weak {
		o.weak = true
	}
	if kind, implied := cms.ClassifySignature(si.SigAlg); kind != cms.KindUnknown && implied != "" {
		if h, ok, _ := cms.LookupHash(implied); ok && h.Weak {
			o.weak = true
		}
	}
	o.cert = findSigner(si, certs, v.cfg.extra, v.cfg.anchors)
	if si.SignedAttrsDER == nil {
		o.warns = append(o.warns, "the signer has no signed attributes, so the signed content cannot be compared with its digest")
		return o
	}
	// The message digest attribute commits to the signed content (RFC 5652 11.2).
	if si.AttrCount(cms.OIDMessageDigest) != 1 {
		o.digest = CheckInvalid
		o.warns = append(o.warns, "the signed attributes do not hold exactly one message digest")
	} else {
		mdE, _ := si.Attr(cms.OIDMessageDigest)
		md, err := der.OctetString(mdE, 128)
		want, derr := contentDigest(hi.Hash)
		switch {
		case err != nil:
			o.digest = CheckInvalid
			o.warns = append(o.warns, "the message digest attribute is malformed")
		case derr != nil:
			o.warns = append(o.warns, "the signed bytes could not be hashed: "+derr.Error())
		case bytes.Equal(md, want):
			o.digest = CheckValid
		default:
			o.digest = CheckInvalid
			o.warns = append(o.warns, "the digest of the signed bytes differs from the signature's message digest")
		}
	}
	if o.cert == nil {
		if v.meter.Spent() {
			o.warns = append(o.warns, noBudgetForCheck)
			return o
		}
		o.warns = append(o.warns, "the signer certificate is not in the signature")
		return o
	}
	if pk, ok := o.cert.PublicKey.(*rsa.PublicKey); ok && pk.N.BitLen() < 2048 {
		o.weak = true
	}
	if !v.payCheck(o.cert.PublicKey, len(si.SignedAttrsDER)) {
		o.warns = append(o.warns, noBudgetForCheck)
		return o
	}
	err := cms.Verify(o.cert.PublicKey, si.DigestAlg, si.SigAlg, si.SigParams, si.SignedAttrsDER, si.Signature)
	switch {
	case err == nil:
		o.sig = CheckValid
	case errors.Is(err, cms.ErrUnsupported):
		o.warns = append(o.warns, err.Error())
	default:
		o.sig = CheckInvalid
		o.warns = append(o.warns, "the signature does not verify with the signer certificate's key")
	}
	if o.sig == CheckValid {
		if msg := essProblem(si, o.cert); msg != "" {
			o.sig = CheckInvalid
			o.warns = append(o.warns, msg)
		}
	}
	return o
}

// essProblem checks the CAdES signing-certificate attribute (ETSI EN 319 122-1 5.2.2): it must name the signer certificate.
func essProblem(si *cms.SignerInfo, cert *x509.Certificate) string {
	for _, oid := range []string{cms.OIDSigningCertV2, cms.OIDSigningCertV1} {
		e, ok := si.Attr(oid)
		if !ok {
			continue
		}
		hashOID := cms.OIDSHA1
		if oid == cms.OIDSigningCertV2 {
			hashOID = cms.OIDSHA256
		}
		bad := "the signing-certificate attribute does not name the signer certificate"
		kids, err := der.Children(e, 4)
		if err != nil || len(kids) < 1 {
			return bad
		}
		ids, err := der.Children(kids[0], 16)
		if err != nil || len(ids) < 1 {
			return bad
		}
		idKids, err := der.Children(ids[0], 4)
		if err != nil || len(idKids) < 1 {
			return bad
		}
		i := 0
		if oid == cms.OIDSigningCertV2 && idKids[0].IsUniversal(der.TagSequence) {
			ak, err := der.Children(idKids[0], 2)
			if err != nil || len(ak) < 1 {
				return bad
			}
			if hashOID, err = der.OID(ak[0]); err != nil {
				return bad
			}
			i = 1
		}
		if i >= len(idKids) {
			return bad
		}
		want, err := der.OctetString(idKids[i], 128)
		hi, ok, _ := cms.LookupHash(hashOID)
		if err != nil || !ok {
			return bad
		}
		h := cms.NewHash(hi.Hash)
		h.Write(cert.Raw)
		if !bytes.Equal(h.Sum(nil), want) {
			return bad
		}
		return ""
	}
	return ""
}

// verify checks one signature and what changed after it.
func (v *verifier) verify(s *Signature) *Verification {
	out := v.check(s)
	if out.Changes != nil {
		return out // not examined
	}
	v.analyzeChanges(s, out)
	out.IsValid = v.passes(out) && (out.Coverage == CoverageWholeDocument || out.Coverage == CoverageAllowedChanges)
	return out
}

// passes reports whether every check of the signature itself succeeded.
func (v *verifier) passes(out *Verification) bool {
	return v.signerPasses(out) && (out.Timestamp == nil || out.Timestamp.IsValid)
}

// signerPasses is passes without the embedded time-stamp.
func (v *verifier) signerPasses(out *Verification) bool {
	return out.ByteRange == ByteRangeValid && out.Integrity == CheckValid && out.SignatureCheck == CheckValid &&
		out.Chain == ChainTrusted && (out.KeyUsage == CheckValid || !v.cfg.needKU) &&
		out.Revocation != RevocationRevoked
}

// check checks a signature, leaving later changes aside.
func (v *verifier) check(s *Signature) *Verification {
	out := &Verification{
		Signature: s, ByteRange: ByteRangeMissing,
		Integrity: CheckNotChecked, SignatureCheck: CheckNotChecked, KeyUsage: CheckNotChecked,
		Chain: ChainNotChecked, Revocation: RevocationNotChecked, Coverage: CoverageUnknown,
	}
	// The signature value and the gap around it are read, and the certificates
	// with them. Without budget for that, the signature is left unexamined.
	size := int64(len(s.contents))
	if s.geometry {
		size += min(s.br[2]-s.br[1], 1<<24)
	}
	if !v.meter.Spend(1 + int(size>>6)) {
		out.Changes = []Change{}
		out.Warnings = append(out.Warnings, "the signature was not checked: the report's budget of work is used up")
		return out
	}
	cmsBytes := v.checkRange(s, out)
	if out.ByteRange == ByteRangeValid && s.dictOutsideRange() {
		// A signature dictionary rewritten by a later update lies outside the signed bytes; the signed copy is not the one in force.
		out.ByteRange = ByteRangeDoesNotCoverRevision
		out.Warnings = append(out.Warnings, "the signature dictionary was rewritten after signing")
	}
	if s.covered >= 0 {
		out.DocMDP = v.docMDPAt(s.covered)
	}
	if t, ok := s.SigningTime(); ok {
		out.ClaimedSigningTime = t
	}
	sub, _ := s.SubFilter()
	var tsTime time.Time
	var tsOK bool
	var certs []*x509.Certificate
	var signerChainCerts []*x509.Certificate

	switch {
	case sub == "adbe.x509.rsa_sha1":
		out.UsesWeakAlgorithm = true
		out.DigestAlgorithm, out.SignatureAlgorithm = "SHA1", "RSA"
		out.Warnings = append(out.Warnings, "the legacy adbe.x509.rsa_sha1 signature format is not supported, and it uses SHA-1")
	default:
		sd, err := cms.Parse(cmsBytes)
		if err != nil || len(sd.Signers) == 0 {
			msg := "the signature value is not readable CMS SignedData"
			if err == nil {
				msg = "the CMS structure has no signer"
			}
			out.Warnings = append(out.Warnings, msg)
			break
		}
		if len(sd.Signers) > 1 {
			out.Warnings = append(out.Warnings, "the CMS structure has several signers; only the first is checked")
		}
		si := sd.Signers[0]
		certs = v.parseCerts(sd.Certificates)
		signerChainCerts = certs
		if s.kind == KindDocumentTimestamp {
			tsTime, tsOK = v.verifyDocTimestamp(s, out, sd, si, certs)
		} else if sub == "adbe.pkcs7.sha1" {
			v.verifyLegacySHA1(s, out, sd, si, certs)
		} else {
			v.verifyDetached(s, out, sd, si, certs)
			if tr := v.verifyEmbeddedTimestamp(si, certs); tr != nil {
				out.Timestamp = tr
				if tr.IsValid {
					tsTime, tsOK = tr.Time, true
				}
			}
		}
	}

	// Claimed signing time: the signed attribute is authenticated by the signature, /M is not.
	// (verifyDetached sets it when the attribute is present.)

	// Validation time.
	switch {
	case v.cfg.hasAt:
		out.ValidationTime, out.ValidationTimeSource = v.cfg.at, TimeExplicit
	case v.cfg.policy == TimeAuto && tsOK:
		out.ValidationTime, out.ValidationTimeSource = tsTime, TimeTimestamp
	case v.cfg.policy == TimeAuto && !out.ClaimedSigningTime.IsZero() && s.kind != KindDocumentTimestamp:
		out.ValidationTime, out.ValidationTimeSource = out.ClaimedSigningTime, TimeSigningTime
	default:
		out.ValidationTime, out.ValidationTimeSource = v.nowTime(), TimeNow
	}

	if out.Signer != nil {
		pool := v.pool(signerChainCerts)
		if s.kind == KindDocumentTimestamp {
			// The authority's chain is judged at the token's own time.
			at := out.ValidationTime
			cr := v.buildChain(out.Signer, pool, at, signerChainCerts)
			out.Chain, out.ChainElements = cr.status, cr.elements
			if t := out.Timestamp; t != nil {
				t.Chain, t.ChainElements = cr.status, cr.elements
				t.IsValid = t.Imprint == CheckValid && t.Signature == CheckValid && cr.status == ChainTrusted && timestampKeyUsageProblem(out.Signer) == ""
			}
		} else {
			cr := v.buildChain(out.Signer, pool, out.ValidationTime, signerChainCerts)
			out.Chain, out.ChainElements = cr.status, cr.elements
			v.revocation(out)
		}
		if s.kind == KindDocumentTimestamp {
			if p := timestampKeyUsageProblem(out.Signer); p != "" {
				out.KeyUsage = CheckInvalid
				out.Warnings = append(out.Warnings, p)
			} else {
				out.KeyUsage = CheckValid
			}
		} else if p := signerKeyUsageProblem(out.Signer); p != "" {
			out.KeyUsage = CheckInvalid
			out.Warnings = append(out.Warnings, p+" (key usage)")
		} else {
			out.KeyUsage = CheckValid
		}
	}
	if out.UsesWeakAlgorithm {
		out.Warnings = append(out.Warnings, "weak algorithm: SHA-1 or an RSA key under 2048 bits")
	}
	if out.Revocation == RevocationNotChecked && s.kind != KindDocumentTimestamp && out.Signer != nil {
		out.Warnings = append(out.Warnings, "revocation was not checked: no revocation callback was given")
	}
	return out
}

// pool assembles the chain-building candidates.
func (v *verifier) pool(embedded []*x509.Certificate) *certPool {
	p := &certPool{anchors: v.cfg.anchors}
	p.others = append(p.others, embedded...)
	p.others = append(p.others, v.cfg.extra...)
	return p
}

// revocation asks the callback about each certificate of the chain that has an issuer.
func (v *verifier) revocation(out *Verification) {
	if v.cfg.revocation == nil || len(out.ChainElements) == 0 {
		return
	}
	agg := RevocationGood
	for i, e := range out.ChainElements {
		var issuer *x509.Certificate
		if i+1 < len(out.ChainElements) {
			issuer = out.ChainElements[i+1].Certificate
		} else if selfIssued(e.Certificate) {
			continue // a root is not revoked by anyone
		}
		switch v.cfg.revocation(e.Certificate, issuer) {
		case RevocationRevoked:
			agg = RevocationRevoked
		case RevocationGood:
		default:
			if agg != RevocationRevoked {
				agg = RevocationUnknown
			}
		}
	}
	out.Revocation = agg
	if agg == RevocationRevoked && out.Chain == ChainTrusted {
		out.Chain = ChainRevoked
	}
	if agg == RevocationUnknown {
		out.Warnings = append(out.Warnings, "the revocation callback could not say whether a certificate is revoked")
	}
}

// docMDPAt reads the certification level in force in revision rev: the
// permission of the DocMDP signature the catalog's /Perms names.
// The answer is kept for the report: the objects are read through the caller's
// document, which does not keep a very large one, and many signatures may cover
// one revision.
func (v *verifier) docMDPAt(rev int) int {
	if p, ok := v.mdp[rev]; ok {
		return p
	}
	if v.mdp == nil {
		v.mdp = map[int]int{}
	}
	p := v.readDocMDP(rev)
	v.mdp[rev] = p
	return p
}

func (v *verifier) readDocMDP(rev int) int {
	revs := v.doc.Revisions()
	v.meter.Spend(len(revs) >> 4)
	if rev < 0 || rev >= len(revs) {
		return 0
	}
	cat := revs[rev].Catalog()
	sig := cat.Dict("Perms").Dict("DocMDP")
	if sig == nil {
		return 0
	}
	tmp := &Signature{dict: sig}
	if p, ok := tmp.CertificationLevel(); ok {
		return p
	}
	return 0
}

// verifyDetached checks an adbe.pkcs7.detached or CAdES signature.
func (v *verifier) verifyDetached(s *Signature, out *Verification, sd *cms.SignedData, si *cms.SignerInfo, certs []*x509.Certificate) {
	var cache = map[crypto.Hash][]byte{}
	o := v.checkSigner(si, certs, func(h crypto.Hash) ([]byte, error) {
		if d, ok := cache[h]; ok {
			return d, nil
		}
		if !s.geometry {
			return nil, errors.New("the byte range cannot be read")
		}
		d, err := v.rangeDigest(s, h)
		if err == nil {
			cache[h] = d
		}
		return d, err
	})
	out.Integrity, out.SignatureCheck = o.digest, o.sig
	out.UsesWeakAlgorithm = out.UsesWeakAlgorithm || o.weak
	out.DigestAlgorithm, out.SignatureAlgorithm = o.digestAlg, o.sigAlg
	out.Signer = o.cert
	out.Warnings = append(out.Warnings, o.warns...)
	if e, ok := si.Attr(cms.OIDSigningTime); ok {
		if t, err := der.Time(e); err == nil {
			out.ClaimedSigningTime = t
		}
	}
}

// verifyLegacySHA1 checks adbe.pkcs7.sha1: the encapsulated content is the SHA-1 digest of the signed bytes.
func (v *verifier) verifyLegacySHA1(s *Signature, out *Verification, sd *cms.SignedData, si *cms.SignerInfo, certs []*x509.Certificate) {
	out.UsesWeakAlgorithm = true
	out.DigestAlgorithm, out.SignatureAlgorithm = digestName(si.DigestAlg), cms.SignatureName(si.SigAlg)
	out.Signer = findSigner(si, certs, v.cfg.extra, v.cfg.anchors)
	if !sd.HasContent {
		out.Warnings = append(out.Warnings, "the legacy SHA-1 signature carries no digest")
		return
	}
	if s.geometry {
		if d, err := v.rangeDigest(s, crypto.SHA1); err == nil {
			if bytes.Equal(d, sd.Content) {
				out.Integrity = CheckValid
			} else {
				out.Integrity = CheckInvalid
			}
		}
	}
	if out.Signer == nil {
		if v.meter.Spent() {
			out.Warnings = append(out.Warnings, noBudgetForCheck)
			return
		}
		out.Warnings = append(out.Warnings, "the signer certificate is not in the signature")
		return
	}
	msg := sd.Content
	if si.SignedAttrsDER != nil {
		msg = si.SignedAttrsDER
	}
	if !v.payCheck(out.Signer.PublicKey, len(msg)) {
		out.Warnings = append(out.Warnings, noBudgetForCheck)
		return
	}
	switch err := cms.Verify(out.Signer.PublicKey, si.DigestAlg, si.SigAlg, si.SigParams, msg, si.Signature); {
	case err == nil:
		out.SignatureCheck = CheckValid
	case errors.Is(err, cms.ErrUnsupported):
		out.Warnings = append(out.Warnings, err.Error())
	default:
		out.SignatureCheck = CheckInvalid
	}
}

// verifyDocTimestamp checks an ETSI.RFC3161 document time-stamp: the contents
// are the token, whose imprint is the hash of the signed bytes.
func (v *verifier) verifyDocTimestamp(s *Signature, out *Verification, sd *cms.SignedData, si *cms.SignerInfo, certs []*x509.Certificate) (time.Time, bool) {
	tr := v.checkToken(sd, si, certs, func(alg string) ([]byte, error) {
		hi, ok, _ := cms.LookupHash(alg)
		if !ok || !s.geometry {
			return nil, errors.New("cannot hash the signed bytes")
		}
		return v.rangeDigest(s, hi.Hash)
	})
	out.Timestamp = tr.res
	out.Integrity, out.SignatureCheck = tr.res.Imprint, tr.res.Signature
	out.DigestAlgorithm, out.SignatureAlgorithm = digestName(si.DigestAlg), cms.SignatureName(si.SigAlg)
	out.UsesWeakAlgorithm = tr.weak
	out.Signer = tr.res.Signer
	out.Warnings = append(out.Warnings, tr.res.Warnings...)
	if tr.res.Time.IsZero() {
		return time.Time{}, false
	}
	return tr.res.Time, true
}

type tokenOutcome struct {
	res  *TimestampResult
	weak bool
}

// checkToken verifies the imprint and signature of a time-stamp token. The
// chain and key usage are judged by the caller, which knows the anchors.
func (v *verifier) checkToken(sd *cms.SignedData, si *cms.SignerInfo, certs []*x509.Certificate, imprintOf func(alg string) ([]byte, error)) tokenOutcome {
	res := &TimestampResult{Imprint: CheckNotChecked, Signature: CheckNotChecked, Chain: ChainNotChecked}
	t := tokenOutcome{res: res}
	if sd.ContentType != cms.OIDTSTInfo || !sd.HasContent {
		res.Warnings = append(res.Warnings, "the token does not contain a TSTInfo")
		return t
	}
	tst, err := cms.ParseTSTInfo(sd.Content)
	if err != nil {
		res.Warnings = append(res.Warnings, "the TSTInfo cannot be read")
		return t
	}
	res.Time = tst.Time
	if want, err := imprintOf(tst.ImprintAlg); err != nil {
		res.Warnings = append(res.Warnings, "the time-stamped data could not be hashed: "+err.Error())
	} else if bytes.Equal(want, tst.Imprint) {
		res.Imprint = CheckValid
	} else {
		res.Imprint = CheckInvalid
		res.Warnings = append(res.Warnings, "the time-stamp's message imprint differs from the data it stamps")
	}
	o := v.checkSigner(si, certs, func(h crypto.Hash) ([]byte, error) {
		hh := cms.NewHash(h)
		hh.Write(sd.Content)
		return hh.Sum(nil), nil
	})
	res.Signer = o.cert
	t.weak = o.weak
	res.Warnings = append(res.Warnings, o.warns...)
	if o.sig == CheckValid && o.digest == CheckValid {
		res.Signature = CheckValid
	} else if o.sig == CheckInvalid || o.digest == CheckInvalid {
		res.Signature = CheckInvalid
	}
	// The signature on the token and the data it signs are one check here.
	return t
}

// verifyEmbeddedTimestamp reads the signatureTimeStampToken unsigned attribute (CAdES-T)
// and checks it: the imprint is the hash of the signer's signature value.
func (v *verifier) verifyEmbeddedTimestamp(si *cms.SignerInfo, certs []*x509.Certificate) *TimestampResult {
	vals := si.Unsigned(cms.OIDTimestampToken)
	if len(vals) == 0 {
		return nil
	}
	res := &TimestampResult{Imprint: CheckNotChecked, Signature: CheckNotChecked, Chain: ChainNotChecked}
	tsd, err := cms.Parse(vals[0].Full)
	if err != nil || len(tsd.Signers) == 0 {
		res.Warnings = append(res.Warnings, "the time-stamp token cannot be read")
		return res
	}
	tcerts := v.parseCerts(tsd.Certificates)
	tok := v.checkToken(tsd, tsd.Signers[0], tcerts, func(alg string) ([]byte, error) {
		hi, ok, name := cms.LookupHash(alg)
		if !ok {
			return nil, errors.New("unsupported digest algorithm " + name)
		}
		h := cms.NewHash(hi.Hash)
		h.Write(si.Signature)
		return h.Sum(nil), nil
	})
	res = tok.res
	if res.Signer == nil {
		return res
	}
	// Chain at the token's own time (RFC 3161 and RFC 5280 6: the authority's certificate is checked when the token was made).
	cr := v.buildChain(res.Signer, v.pool(tcerts), res.Time, tcerts)
	res.Chain, res.ChainElements = cr.status, cr.elements
	purpose := timestampKeyUsageProblem(res.Signer)
	if purpose != "" {
		res.Warnings = append(res.Warnings, purpose)
	}
	res.IsValid = res.Imprint == CheckValid && res.Signature == CheckValid && res.Chain == ChainTrusted && purpose == ""
	return res
}
