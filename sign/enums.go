package sign

import (
	"fmt"
	"strconv"
)

// The status and choice types of this package are small integers. Each has a
// String method giving the lower-case snake_case word used in reports (for
// example "not_checked"), and a MarshalText that gives the same word, so a
// report encodes to JSON with readable values. A value outside the defined
// set prints as "typename(n)" and MarshalText refuses it.

// enumName returns names[v], or "typename(v)" when v is outside the table.
func enumName(names []string, v uint8, typename string) string {
	if int(v) < len(names) && names[v] != "" {
		return names[v]
	}
	return typename + "(" + strconv.Itoa(int(v)) + ")"
}

// enumText is enumName for MarshalText: an unknown value is an error.
func enumText(names []string, v uint8, typename string) ([]byte, error) {
	if int(v) < len(names) && names[v] != "" {
		return []byte(names[v]), nil
	}
	return nil, fmt.Errorf("sign: invalid %s %d", typename, v)
}

var (
	byteRangeNames  = []string{"missing", "valid", "malformed", "does_not_start_at_zero", "overlap_or_gap", "outside_file", "contents_mismatch", "does_not_cover_revision"}
	checkNames      = []string{"not_checked", "valid", "invalid"}
	chainNames      = []string{"not_checked", "trusted", "untrusted_root", "expired", "not_yet_valid", "incomplete", "revoked", "invalid"}
	revocationNames = []string{"not_checked", "good", "revoked", "unknown"}
	coverageNames   = []string{"unknown", "whole_document", "earlier_revision_allowed_changes", "earlier_revision_disallowed_changes", "earlier_revision_unchecked_content"}
	timeSourceNames = []string{"now", "explicit", "timestamp", "signing_time"}
	categoryNames   = []string{"other", "form_field_value", "new_signature", "annotation", "page_content", "validation_data"}
	kindNames       = []string{"signature", "document_timestamp"}
	lockActionNames = []string{"all", "include", "exclude"}
	formatNames     = []string{"pades", "pkcs7"}
	keyTypeNames    = []string{"", "rsa", "ecdsa"}
	paddingNames    = []string{"pkcs1", "pss"}
	policyNames     = []string{"auto", "now_only"}
)

// String returns the status as a snake_case word, for example "valid".
func (s ByteRangeStatus) String() string {
	return enumName(byteRangeNames, uint8(s), "ByteRangeStatus")
}

// MarshalText implements encoding.TextMarshaler with the String word.
func (s ByteRangeStatus) MarshalText() ([]byte, error) {
	return enumText(byteRangeNames, uint8(s), "ByteRangeStatus")
}

// String returns the result as a snake_case word: "not_checked", "valid" or "invalid".
func (c Check) String() string { return enumName(checkNames, uint8(c), "Check") }

// MarshalText implements encoding.TextMarshaler with the String word.
func (c Check) MarshalText() ([]byte, error) { return enumText(checkNames, uint8(c), "Check") }

// String returns the status as a snake_case word, for example "untrusted_root".
func (s ChainStatus) String() string { return enumName(chainNames, uint8(s), "ChainStatus") }

// MarshalText implements encoding.TextMarshaler with the String word.
func (s ChainStatus) MarshalText() ([]byte, error) {
	return enumText(chainNames, uint8(s), "ChainStatus")
}

// String returns the status as a snake_case word, for example "not_checked".
func (s RevocationStatus) String() string {
	return enumName(revocationNames, uint8(s), "RevocationStatus")
}

// MarshalText implements encoding.TextMarshaler with the String word.
func (s RevocationStatus) MarshalText() ([]byte, error) {
	return enumText(revocationNames, uint8(s), "RevocationStatus")
}

// String returns the coverage as a snake_case word, for example "whole_document".
func (c Coverage) String() string { return enumName(coverageNames, uint8(c), "Coverage") }

// MarshalText implements encoding.TextMarshaler with the String word.
func (c Coverage) MarshalText() ([]byte, error) { return enumText(coverageNames, uint8(c), "Coverage") }

// String returns the source as a snake_case word, for example "signing_time".
func (s TimeSource) String() string { return enumName(timeSourceNames, uint8(s), "TimeSource") }

// MarshalText implements encoding.TextMarshaler with the String word.
func (s TimeSource) MarshalText() ([]byte, error) {
	return enumText(timeSourceNames, uint8(s), "TimeSource")
}

// String returns the category as a snake_case word, for example "form_field_value".
func (c ChangeCategory) String() string { return enumName(categoryNames, uint8(c), "ChangeCategory") }

// MarshalText implements encoding.TextMarshaler with the String word.
func (c ChangeCategory) MarshalText() ([]byte, error) {
	return enumText(categoryNames, uint8(c), "ChangeCategory")
}

// String returns "signature" or "document_timestamp".
func (k Kind) String() string { return enumName(kindNames, uint8(k), "Kind") }

// MarshalText implements encoding.TextMarshaler with the String word.
func (k Kind) MarshalText() ([]byte, error) { return enumText(kindNames, uint8(k), "Kind") }

// String returns "all", "include" or "exclude".
func (a LockAction) String() string { return enumName(lockActionNames, uint8(a), "LockAction") }

// MarshalText implements encoding.TextMarshaler with the String word.
func (a LockAction) MarshalText() ([]byte, error) {
	return enumText(lockActionNames, uint8(a), "LockAction")
}

// String returns "pades" or "pkcs7".
func (f Format) String() string { return enumName(formatNames, uint8(f), "Format") }

// MarshalText implements encoding.TextMarshaler with the String word.
func (f Format) MarshalText() ([]byte, error) { return enumText(formatNames, uint8(f), "Format") }

// MarshalText implements encoding.TextMarshaler with the String word.
func (k KeyType) MarshalText() ([]byte, error) { return enumText(keyTypeNames, uint8(k), "KeyType") }

// MarshalText implements encoding.TextMarshaler with the String word.
func (p RSAPadding) MarshalText() ([]byte, error) {
	return enumText(paddingNames, uint8(p), "RSAPadding")
}

// String returns "auto" or "now_only".
func (p TimePolicy) String() string { return enumName(policyNames, uint8(p), "TimePolicy") }

// MarshalText implements encoding.TextMarshaler with the String word.
func (p TimePolicy) MarshalText() ([]byte, error) {
	return enumText(policyNames, uint8(p), "TimePolicy")
}

// MarshalText implements encoding.TextMarshaler with the String word.
func (r Reason) MarshalText() ([]byte, error) {
	if s, ok := reasonNames[r]; ok {
		return []byte(s), nil
	}
	return nil, fmt.Errorf("sign: invalid Reason %d", uint8(r))
}
