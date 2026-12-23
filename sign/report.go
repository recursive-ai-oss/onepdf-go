package sign

import (
	"context"
	"crypto/x509"
	"strconv"
	"time"
)

// ByteRangeStatus is the result of checking /ByteRange (ISO 32000-2 12.8.1).
// The zero value is ByteRangeMissing, so an unchecked signature never reads as valid.
type ByteRangeStatus uint8

// Byte range results.
const (
	// ByteRangeMissing means /ByteRange is absent or null.
	ByteRangeMissing ByteRangeStatus = iota
	// ByteRangeValid means four non-negative numbers [0 b c d] whose gap is exactly the /Contents string and which end where a revision ends.
	ByteRangeValid
	// ByteRangeMalformed means it is not a direct array of four non-negative integers, or /Contents is indirect.
	ByteRangeMalformed
	// ByteRangeDoesNotStartAtZero means the first range does not start at the beginning of the file.
	ByteRangeDoesNotStartAtZero
	// ByteRangeOverlapOrGap means the second range starts inside the first or leaves no room for the /Contents string.
	ByteRangeOverlapOrGap
	// ByteRangeOutsideFile means a range reaches past the end of the file.
	ByteRangeOutsideFile
	// ByteRangeContentsMismatch means the bytes in the gap are not exactly the /Contents string.
	ByteRangeContentsMismatch
	// ByteRangeDoesNotCoverRevision means the signed bytes do not end where a revision ends.
	ByteRangeDoesNotCoverRevision
)

// Check is the result of one verification step. The zero value is CheckNotChecked.
type Check uint8

// Check results.
const (
	// CheckNotChecked means the step could not run.
	CheckNotChecked Check = iota
	// CheckValid means the step ran and passed.
	CheckValid
	// CheckInvalid means the step ran and failed.
	CheckInvalid
)

// ChainStatus is the result of validating a certificate chain (RFC 5280 6).
// The zero value is ChainNotChecked.
type ChainStatus uint8

// Chain results.
const (
	// ChainNotChecked means no chain was validated (no signer certificate).
	ChainNotChecked ChainStatus = iota
	// ChainTrusted means the chain leads to a trust anchor at the validation time.
	ChainTrusted
	// ChainUntrustedRoot means the chain ends at a certificate that is not a trust anchor.
	ChainUntrustedRoot
	// ChainExpired means a certificate of the chain had expired at the validation time.
	ChainExpired
	// ChainNotYetValid means a certificate of the chain was not yet valid at the validation time.
	ChainNotYetValid
	// ChainIncomplete means an issuer certificate is missing.
	ChainIncomplete
	// ChainRevoked means the revocation callback reported a certificate of the chain as revoked.
	ChainRevoked
	// ChainInvalid means the chain failed for another reason (signature, constraints).
	ChainInvalid
)

// RevocationStatus is what a revocation callback says about a certificate.
// The zero value is RevocationNotChecked.
type RevocationStatus uint8

// Revocation results.
const (
	// RevocationNotChecked means no answer was asked for.
	RevocationNotChecked RevocationStatus = iota
	// RevocationGood means the certificate is not revoked.
	RevocationGood
	// RevocationRevoked means the certificate is revoked.
	RevocationRevoked
	// RevocationUnknown means the callback could not tell.
	RevocationUnknown
)

// Coverage says how much of the current file the signature covers.
// The zero value is CoverageUnknown.
type Coverage uint8

// Coverage results.
const (
	// CoverageUnknown means that what follows the signed bytes could not be
	// judged: the byte range is not valid; change analysis is switched off;
	// a later update holds bytes or cross-reference data that readers may take
	// differently; or the comparison could not be finished, also because there
	// are more changes than the report lists. Verification.Warnings says which
	// and IsValid is false. A change that is not allowed, and content that
	// could not be checked, outrank this.
	CoverageUnknown Coverage = iota
	// CoverageWholeDocument means nothing follows the signed bytes.
	CoverageWholeDocument
	// CoverageAllowedChanges means later revisions changed only what the permission level allows.
	CoverageAllowedChanges
	// CoverageDisallowedChanges means a later change is not allowed.
	CoverageDisallowedChanges
	// CoverageUncheckedContent means visible content was added or changed after
	// signing, and the check could not confirm that it leaves the page's content
	// readable and unchanged. IsValid is false. WithUncheckedContentAllowed
	// accepts such changes. A change that is not allowed outranks this, and
	// this outranks CoverageUnknown.
	CoverageUncheckedContent
)

// TimeSource says where a validation time came from.
// The zero value is TimeNow.
type TimeSource uint8

// Validation time sources.
const (
	// TimeNow means the clock's current time.
	TimeNow TimeSource = iota
	// TimeExplicit means the time given with WithValidationTime.
	TimeExplicit
	// TimeTimestamp means the time of a verified time-stamp token.
	TimeTimestamp
	// TimeSigningTime means the signer's claimed signing time.
	TimeSigningTime
)

// ChangeCategory says what kind of object a later revision changed.
// The zero value is ChangeOther.
type ChangeCategory uint8

// Change categories.
const (
	// ChangeOther is a change that fits no other category.
	ChangeOther ChangeCategory = iota
	// ChangeFormFieldValue is a form field's value or appearance.
	ChangeFormFieldValue
	// ChangeNewSignature is a signature field or signature added.
	ChangeNewSignature
	// ChangeAnnotation is an annotation added, changed or removed.
	ChangeAnnotation
	// ChangePageContent is a page's content, resources or tree.
	ChangePageContent
	// ChangeValidationData is certificate, CRL or OCSP data added for long-term validation.
	ChangeValidationData
)

// Change is one difference between the signed revision and a later one.
type Change struct {
	// Object is the number of the changed object.
	Object int
	// Category says what the object is for.
	Category ChangeCategory
	// Allowed reports whether the change is accepted: the signature's permission
	// level lets it through and what it shows could be confirmed.
	Allowed bool
	// Unchecked is set for visible content the check could not confirm harmless.
	// Allowed is then false unless WithUncheckedContentAllowed was given.
	Unchecked bool
	// Description says what changed, in words.
	Description string
}

// ChainElement is one certificate of a validated chain, signer first.
type ChainElement struct {
	Certificate *x509.Certificate
	// Problems lists what is wrong with this certificate at the validation time.
	Problems []string
}

// TimestampResult is the verdict on an RFC 3161 time-stamp token.
type TimestampResult struct {
	// Imprint checks the token's message imprint against the data it stamps.
	Imprint Check
	// Signature checks the authority's signature on the token.
	Signature Check
	// Chain validates the authority's certificate at the token's time.
	Chain ChainStatus
	// IsValid is true when the imprint, signature and chain are good and the certificate may time-stamp.
	IsValid bool
	// Time is the token's generation time; zero when the token could not be read.
	Time time.Time
	// Signer is the authority's certificate, if found.
	Signer        *x509.Certificate
	Warnings      []string
	ChainElements []ChainElement
}

// Verification is the verdict on one signature.
type Verification struct {
	// Signature is the signature that was checked.
	Signature *Signature
	// ByteRange, Integrity, SignatureCheck and KeyUsage are the individual checks.
	ByteRange      ByteRangeStatus
	Integrity      Check
	SignatureCheck Check
	KeyUsage       Check
	// Chain is the signer chain at ValidationTime.
	Chain ChainStatus
	// Revocation is the aggregate of the callback's answers.
	Revocation RevocationStatus
	// IsValid is the conjunction: byte range valid, digest matches, signature verifies, chain trusted,
	// key usage valid (unless not required), any time-stamp valid, not revoked, and nothing after the signed bytes
	// but allowed changes: Coverage is CoverageWholeDocument or CoverageAllowedChanges.
	IsValid bool
	// UsesWeakAlgorithm is set for SHA-1 and for RSA keys under 2048 bits. It is a warning, not a failure.
	UsesWeakAlgorithm bool
	// Coverage and Changes describe what happened to the file after signing.
	Coverage Coverage
	Changes  []Change
	// DocMDP is the certification level in force at the signed revision (1 to 3), or 0 for none.
	DocMDP int
	// DigestAlgorithm and SignatureAlgorithm name the algorithms used.
	DigestAlgorithm    string
	SignatureAlgorithm string
	// ValidationTime is the time the chain was checked at, and ValidationTimeSource says why.
	ValidationTime       time.Time
	ValidationTimeSource TimeSource
	// ClaimedSigningTime is the signer's own claim (the signingTime attribute, else /M); zero when none.
	ClaimedSigningTime time.Time
	// Signer is the signer certificate, if found.
	Signer        *x509.Certificate
	ChainElements []ChainElement
	// Warnings lists everything that went wrong or could not be checked, in words.
	Warnings []string
	// Timestamp is the verdict on the embedded time-stamp, or nil.
	Timestamp *TimestampResult
}

// Report is the verdict on every signature of a document.
type Report struct {
	// Signatures holds one verdict per signature, in file order.
	Signatures []*Verification
	// Notes lists document-level observations, such as a later catalog with no form.
	Notes []string
}

// HasSignatures reports whether the document has any signature.
func (r *Report) HasSignatures() bool { return len(r.Signatures) > 0 }

// AllValid reports whether the document has signatures and every one is valid.
func (r *Report) AllValid() bool {
	if len(r.Signatures) == 0 {
		return false
	}
	for _, v := range r.Signatures {
		if !v.IsValid {
			return false
		}
	}
	return true
}

// Summary describes the report in one line.
func (r *Report) Summary() string {
	if len(r.Signatures) == 0 {
		return "no signatures"
	}
	valid := 0
	for _, v := range r.Signatures {
		if v.IsValid {
			valid++
		}
	}
	return plural(len(r.Signatures), "signature") + ": " + strconv.Itoa(valid) + " valid, " + strconv.Itoa(len(r.Signatures)-valid) + " not valid"
}

// TimePolicy chooses the validation time when none is given explicitly.
type TimePolicy uint8

const (
	// TimeAuto uses the time of a verified time-stamp, then the signer's claimed signing time, then now.
	TimeAuto TimePolicy = iota
	// TimeNowOnly always validates at the current time.
	TimeNowOnly
)

// RevocationFunc answers whether cert, issued by issuer (nil when the chain ends before an issuer is found),
// is revoked. It is called from data the caller already holds; the package never fetches.
type RevocationFunc func(cert, issuer *x509.Certificate) RevocationStatus

type config struct {
	allowUnchecked bool
	anchors        []*x509.Certificate
	extra          []*x509.Certificate
	system         bool
	needKU         bool
	analyze        bool
	policy         TimePolicy
	at             time.Time
	hasAt          bool
	revocation     RevocationFunc
	clock          func() time.Time
	ctx            context.Context
	maxChanges     int
	maxCompares    int
}

// VerifyOption configures Verify. Values come from the With... constructors;
// the interface is sealed.
type VerifyOption interface{ applyVerify(*config) }

type optionFunc func(*config)

func (f optionFunc) applyVerify(c *config) { f(c) }

// WithTrustAnchors sets the certificates a chain may end at. Without anchors
// (and without WithSystemRoots) no chain is trusted.
func WithTrustAnchors(certs ...*x509.Certificate) VerifyOption {
	return optionFunc(func(c *config) { c.anchors = append(c.anchors, certs...) })
}

// WithExtraCertificates adds intermediate certificates to those embedded in the signature, for chain building.
func WithExtraCertificates(certs ...*x509.Certificate) VerifyOption {
	return optionFunc(func(c *config) { c.extra = append(c.extra, certs...) })
}

// WithSystemRoots also trusts the operating system's root store. It is off by default.
func WithSystemRoots() VerifyOption { return optionFunc(func(c *config) { c.system = true }) }

// WithKeyUsageRequired sets whether a signer certificate that may not sign documents makes the signature invalid. Default true.
// With false, the problem is still reported in Verification.KeyUsage and the warnings.
func WithKeyUsageRequired(required bool) VerifyOption {
	return optionFunc(func(c *config) { c.needKU = required })
}

// WithChangeAnalysis sets whether later revisions are compared with the signed
// one. Default true. With false, a signature that does not cover the whole file
// has CoverageUnknown and is not valid, since nothing was checked.
func WithChangeAnalysis(on bool) VerifyOption { return optionFunc(func(c *config) { c.analyze = on }) }

// WithUncheckedContentAllowed accepts visible changes that the permission
// level lets through but the check cannot confirm harmless: they are listed
// with Unchecked and Allowed set, and no longer give CoverageUncheckedContent.
// Off by default. It changes nothing else: what the level forbids, and what
// cannot be accounted for, still fail.
//
// The risk: anyone holding the signed file, with no key, can then paint over
// or rewrite what a page shows and the signature still reads as valid. Use it
// only when a person sees the listed changes before relying on the document.
func WithUncheckedContentAllowed() VerifyOption {
	return optionFunc(func(c *config) { c.allowUnchecked = true })
}

// WithTimePolicy chooses how the validation time is found when WithValidationTime is not given. Default TimeAuto.
func WithTimePolicy(p TimePolicy) VerifyOption { return optionFunc(func(c *config) { c.policy = p }) }

// WithValidationTime fixes the time chains are validated at, over any other source.
func WithValidationTime(t time.Time) VerifyOption {
	return optionFunc(func(c *config) { c.at, c.hasAt = t.UTC(), true })
}

// WithRevocation supplies the revocation answers. Without it revocation is reported as not checked.
func WithRevocation(f RevocationFunc) VerifyOption {
	return optionFunc(func(c *config) { c.revocation = f })
}

// ClockOption is the option WithClock returns. It is accepted by Verify and
// by every signing call.
type ClockOption interface {
	VerifyOption
	SignOption
}

type clockOption func() time.Time

func (f clockOption) applyVerify(c *config) {
	if f != nil {
		c.clock = f
	}
}

func (f clockOption) applySign(c *signConfig) {
	if f != nil {
		c.clock = f
	}
}

func (f clockOption) applyPlaceholder(c *signConfig) { f.applySign(c) }

// WithClock replaces time.Now as the source of "now", for tests and
// reproducible runs. Verify uses it as the validation time when nothing
// better is known; a signing call uses it for /M and the signingTime
// attribute when WithSigningTime is not given. The default is time.Now.
// A nil function leaves the default.
func WithClock(now func() time.Time) ClockOption { return clockOption(now) }

func newConfig(opts []VerifyOption) *config {
	c := &config{needKU: true, analyze: true, clock: time.Now, ctx: context.Background(), maxChanges: 1 << 16, maxCompares: 1 << 27}
	for _, o := range opts {
		if o != nil {
			o.applyVerify(c)
		}
	}
	return c
}

func plural(n int, word string) string {
	if n == 1 {
		return "1 " + word
	}
	return strconv.Itoa(n) + " " + word + "s"
}
