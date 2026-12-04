package sign

import (
	"errors"
	"fmt"
)

// ErrSigning matches every *SigningError with errors.Is.
var ErrSigning = errors.New("sign: signing refused")

// Reason says why signing was refused.
type Reason uint8

// Reasons for refusing to sign. A bad option value (a page index out of
// range, a malformed rectangle) is reported as onepdf.ErrArgument instead.
const (
	// ReasonNoPrivateKey: the credential has no private key the process can use.
	ReasonNoPrivateKey Reason = iota + 1
	// ReasonUnsupportedAlgorithm: the digest or key type cannot be written (only SHA-256, SHA-384 and SHA-512 with RSA or ECDSA).
	ReasonUnsupportedAlgorithm
	// ReasonSignerFailed: the key or the external signer returned an error or a signature that does not verify with the certificate.
	ReasonSignerFailed
	// ReasonTimestampRejected: the time-stamp callback failed or its answer is not a granted token for the request.
	ReasonTimestampRejected
	// ReasonContentsTooSmall: the signature value does not fit the reserved space; SigningError.RequiredBytes says how much it needs.
	ReasonContentsTooSmall
	// ReasonBadField: the named field is not an unsigned signature field.
	ReasonBadField
	// ReasonCertificationNotFirst: only the first signature of a document may certify it.
	ReasonCertificationNotFirst
	// ReasonDocumentUsed: the document already took part in a signing call; reopen the output to sign again.
	ReasonDocumentUsed
	// ReasonBadHole: the offsets are not an unfilled signature placeholder.
	ReasonBadHole
	// ReasonNoPage: a new signature field needs a page and the document has none.
	ReasonNoPage
	// ReasonCertificationForbidsChanges: the document is certified with permission level 1 (no changes).
	ReasonCertificationForbidsChanges
)

var reasonNames = map[Reason]string{
	ReasonNoPrivateKey:                "no_private_key",
	ReasonUnsupportedAlgorithm:        "unsupported_algorithm",
	ReasonSignerFailed:                "signer_failed",
	ReasonTimestampRejected:           "timestamp_rejected",
	ReasonContentsTooSmall:            "contents_too_small",
	ReasonBadField:                    "bad_field",
	ReasonCertificationNotFirst:       "certification_not_first",
	ReasonDocumentUsed:                "document_used",
	ReasonBadHole:                     "bad_hole",
	ReasonNoPage:                      "no_page",
	ReasonCertificationForbidsChanges: "certification_forbids_changes",
}

// String returns the reason as a lower-case snake_case word, for example "contents_too_small".
func (r Reason) String() string {
	if s, ok := reasonNames[r]; ok {
		return s
	}
	return fmt.Sprintf("reason(%d)", uint8(r))
}

// SigningError is the error of a refused signing call. It matches ErrSigning.
type SigningError struct {
	Reason Reason
	// RequiredBytes is, for ReasonContentsTooSmall, the length of the CMS (or token) that did not fit; otherwise 0.
	RequiredBytes int
	// Message says what is wrong.
	Message string
	// Err is the underlying error, if any.
	Err error
}

// Error returns the reason signing failed, with the underlying error when there is one.
func (e *SigningError) Error() string {
	s := "sign: " + e.Message
	if e.Err != nil {
		s += ": " + e.Err.Error()
	}
	return s
}

// Is reports a match with ErrSigning.
func (e *SigningError) Is(target error) bool { return target == ErrSigning }

// Unwrap returns the underlying error.
func (e *SigningError) Unwrap() error { return e.Err }

func refuse(r Reason, format string, args ...any) *SigningError {
	return &SigningError{Reason: r, Message: fmt.Sprintf(format, args...)}
}
