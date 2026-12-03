package sign

import (
	"context"
	"crypto/x509"
	"strconv"
	"time"
)

// ByteRangeStatus is the result of checking /ByteRange (ISO 32000-2 12.8.1).
type ByteRangeStatus string

// Byte range results.
const (
	// ByteRangeValid means four non-negative numbers [0 b c d] whose gap is exactly the /Contents string and which end where a revision ends.
	ByteRangeValid ByteRangeStatus = "valid"
	// ByteRangeMissing means /ByteRange is absent or null.
	ByteRangeMissing ByteRangeStatus = "missing"
	// ByteRangeMalformed means it is not a direct array of four non-negative integers, or /Contents is indirect.
	ByteRangeMalformed ByteRangeStatus = "malformed"
	// ByteRangeDoesNotStartAtZero means the first range does not start at the beginning of the file.
	ByteRangeDoesNotStartAtZero ByteRangeStatus = "does_not_start_at_zero"
	// ByteRangeOverlapOrGap means the second range starts inside the first or leaves no room for the /Contents string.
	ByteRangeOverlapOrGap ByteRangeStatus = "overlap_or_gap"
	// ByteRangeOutsideFile means a range reaches past the end of the file.
	ByteRangeOutsideFile ByteRangeStatus = "outside_file"
	// ByteRangeContentsMismatch means the bytes in the gap are not exactly the /Contents string.
	ByteRangeContentsMismatch ByteRangeStatus = "contents_mismatch"
	// ByteRangeDoesNotCoverRevision means the signed bytes do not end where a revision ends.
	ByteRangeDoesNotCoverRevision ByteRangeStatus = "does_not_cover_revision"
)

// Check is the result of one verification step.
type Check string

// Check results.
const (
	CheckValid      Check = "valid"
	CheckInvalid    Check = "invalid"
	CheckNotChecked Check = "not_checked"
)

// ChainStatus is the result of validating a certificate chain (RFC 5280 6).
type ChainStatus string

// Chain results.
const (
	ChainTrusted       ChainStatus = "trusted"
	ChainUntrustedRoot ChainStatus = "untrusted_root"
	ChainExpired       ChainStatus = "expired"
	ChainNotYetValid   ChainStatus = "not_yet_valid"
	ChainIncomplete    ChainStatus = "incomplete"
	ChainRevoked       ChainStatus = "revoked"
	ChainInvalid       ChainStatus = "invalid"
	ChainNotChecked    ChainStatus = "not_checked"
)

// RevocationStatus is what a revocation callback says about a certificate.
type RevocationStatus string

// Revocation results.
const (
	RevocationNotChecked RevocationStatus = "not_checked"
	RevocationGood       RevocationStatus = "good"
	RevocationRevoked    RevocationStatus = "revoked"
	RevocationUnknown    RevocationStatus = "unknown"
)

// Coverage says how much of the current file the signature covers.
type Coverage string

// Coverage results.
const (
	// CoverageWholeDocument means nothing follows the signed bytes.
	CoverageWholeDocument Coverage = "whole_document"
	// CoverageAllowedChanges means later revisions changed only what the permission level allows.
	CoverageAllowedChanges Coverage = "earlier_revision_allowed_changes"
	// CoverageDisallowedChanges means a later change is not allowed.
	CoverageDisallowedChanges Coverage = "earlier_revision_disallowed_changes"
	// CoverageUnknown means the byte range is not valid, so no comparison was made.
	CoverageUnknown Coverage = "unknown"
)

// TimeSource says where a validation time came from.
type TimeSource string

// Validation time sources.
const (
	TimeExplicit    TimeSource = "explicit"
	TimeTimestamp   TimeSource = "timestamp"
	TimeSigningTime TimeSource = "signing_time"
	TimeNow         TimeSource = "now"
)

// ChangeCategory says what kind of object a later revision changed.
type ChangeCategory string

// Change categories.
const (
	ChangeFormFieldValue ChangeCategory = "form_field_value"
	ChangeNewSignature   ChangeCategory = "new_signature"
	ChangeAnnotation     ChangeCategory = "annotation"
	ChangePageContent    ChangeCategory = "page_content"
	ChangeValidationData ChangeCategory = "validation_data"
	ChangeOther          ChangeCategory = "other"
)

// Change is one difference between the signed revision and a later one.
type Change struct {
	// Object is the number of the changed object.
	Object int
	// Category says what the object is for.
	Category ChangeCategory
	// Allowed reports whether the signature's permission level lets the change through.
	Allowed bool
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
	// key usage valid (unless not required), any time-stamp valid, not revoked, and no disallowed later change.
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
type TimePolicy int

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
	anchors     []*x509.Certificate
	extra       []*x509.Certificate
	system      bool
	needKU      bool
	analyze     bool
	policy      TimePolicy
	at          time.Time
	hasAt       bool
	revocation  RevocationFunc
	clock       func() time.Time
	ctx         context.Context
	maxChanges  int
	maxCompares int
}

// Option configures Verify.
type Option interface{ apply(*config) }

type optionFunc func(*config)

func (f optionFunc) apply(c *config) { f(c) }

// WithTrustAnchors sets the certificates a chain may end at. Without anchors
// (and without WithSystemRoots) no chain is trusted.
func WithTrustAnchors(certs ...*x509.Certificate) Option {
	return optionFunc(func(c *config) { c.anchors = append(c.anchors, certs...) })
}

// WithExtraCertificates adds intermediate certificates to those embedded in the signature, for chain building.
func WithExtraCertificates(certs ...*x509.Certificate) Option {
	return optionFunc(func(c *config) { c.extra = append(c.extra, certs...) })
}

// WithSystemRoots also trusts the operating system's root store. It is off by default.
func WithSystemRoots() Option { return optionFunc(func(c *config) { c.system = true }) }

// WithKeyUsageRequired sets whether a signer certificate that may not sign documents makes the signature invalid. Default true.
// With false, the problem is still reported in Verification.KeyUsage and the warnings.
func WithKeyUsageRequired(required bool) Option {
	return optionFunc(func(c *config) { c.needKU = required })
}

// WithChangeAnalysis sets whether later revisions are compared with the signed one. Default true.
func WithChangeAnalysis(on bool) Option { return optionFunc(func(c *config) { c.analyze = on }) }

// WithTimePolicy chooses how the validation time is found when WithValidationTime is not given. Default TimeAuto.
func WithTimePolicy(p TimePolicy) Option { return optionFunc(func(c *config) { c.policy = p }) }

// WithValidationTime fixes the time chains are validated at, over any other source.
func WithValidationTime(t time.Time) Option {
	return optionFunc(func(c *config) { c.at, c.hasAt = t.UTC(), true })
}

// WithRevocation supplies the revocation answers. Without it revocation is reported as not checked.
func WithRevocation(f RevocationFunc) Option { return optionFunc(func(c *config) { c.revocation = f }) }

// WithClock replaces time.Now as the source of "now", for tests and reproducible runs.
func WithClock(now func() time.Time) Option { return optionFunc(func(c *config) { c.clock = now }) }

func newConfig(opts []Option) *config {
	c := &config{needKU: true, analyze: true, clock: time.Now, ctx: context.Background(), maxChanges: 1 << 20, maxCompares: 1 << 18}
	for _, o := range opts {
		if o != nil {
			o.apply(c)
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
