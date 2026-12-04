package tag

import (
	"errors"
	"strconv"
)

// Role is a standard structure type (ISO 32000-2 14.8.4): the /S of a structure element a plan
// writes. The zero value is not a role. The names of custom types, which a file's /RoleMap
// maps onto these, are strings: see Elem.Type and Tree.MapRole.
type Role uint8

// The standard structure types a plan accepts. The names are the PDF names.
const (
	P Role = iota + 1
	H
	H1
	H2
	H3
	H4
	H5
	H6
	L
	LI
	Lbl
	LBody
	Table
	THead
	TBody
	TFoot
	TR
	TH
	TD
	Caption
	Figure
	Formula
	Link
	Span
	Div
	Part
	Art
	Sect
	BlockQuote
	Quote
	Note
	Reference
	Code
	Form
	TOC
	TOCI
	// Annot is the role of an annotation that is neither a link nor a form widget.
	Annot
	// Aside, FENote and Title are PDF 2.0 structure types (ISO 32000-2 14.8.4.3); a PDF/UA-1 save
	// refuses them.
	Aside
	FENote
	Title
)

var roleNames = [...]string{"", "P", "H", "H1", "H2", "H3", "H4", "H5", "H6", "L", "LI", "Lbl", "LBody", "Table", "THead", "TBody", "TFoot",
	"TR", "TH", "TD", "Caption", "Figure", "Formula", "Link", "Span", "Div", "Part", "Art", "Sect", "BlockQuote", "Quote", "Note",
	"Reference", "Code", "Form", "TOC", "TOCI", "Annot", "Aside", "FENote", "Title"}

// String returns the PDF name of the role, or "Role(n)" for a value that is none.
func (r Role) String() string {
	if r > 0 && int(r) < len(roleNames) {
		return roleNames[r]
	}
	return "Role(" + strconv.Itoa(int(r)) + ")"
}

// MarshalText returns the PDF name of the role.
func (r Role) MarshalText() ([]byte, error) { return []byte(r.String()), nil }

// ParseRole returns the role with the given PDF name, and false when the name is not one
// of the standard types a plan accepts (a custom type, say).
func ParseRole(name string) (Role, bool) {
	for i := 1; i < len(roleNames); i++ {
		if roleNames[i] == name {
			return Role(i), true
		}
	}
	return 0, false
}

// Scope is the /Scope of a table header cell (ISO 32000-2 14.8.5.7).
type Scope uint8

// The scopes of a header cell.
const (
	ScopeNone Scope = iota
	ScopeRow
	ScopeColumn
	ScopeBoth
)

var scopeNames = [...]string{"", "Row", "Column", "Both"}

// String returns "Row", "Column" or "Both", and "" for ScopeNone.
func (s Scope) String() string {
	if int(s) < len(scopeNames) {
		return scopeNames[s]
	}
	return "Scope(" + strconv.Itoa(int(s)) + ")"
}

// MarshalText returns the scope's name.
func (s Scope) MarshalText() ([]byte, error) { return []byte(s.String()), nil }

// ArtifactKind says what an artifact is (ISO 32000-2 14.8.2.2).
type ArtifactKind uint8

// The artifact kinds. Header, Footer and Watermark are written as pagination
// artifacts, Layout and Page with their type, Plain as a bare /Artifact.
const (
	ArtifactPlain ArtifactKind = iota
	ArtifactHeader
	ArtifactFooter
	ArtifactWatermark
	ArtifactLayout
	ArtifactPage
)

var artifactKindNames = [...]string{"Plain", "Header", "Footer", "Watermark", "Layout", "Page"}

// String returns the kind's name.
func (k ArtifactKind) String() string {
	if int(k) < len(artifactKindNames) {
		return artifactKindNames[k]
	}
	return "ArtifactKind(" + strconv.Itoa(int(k)) + ")"
}

// MarshalText returns the kind's name.
func (k ArtifactKind) MarshalText() ([]byte, error) { return []byte(k.String()), nil }

// Reason says why a tagging call refused.
type Reason uint8

// The reasons a tagging call refuses.
const (
	// AlreadyTagged: the catalog has a /StructTreeRoot or /MarkInfo /Marked true, or a page
	// has marked content with an /MCID. Call Remove first to replace tags.
	AlreadyTagged Reason = iota + 1
	// ForeignContent: a reference is from another document, from an extraction without
	// glyphs, to a page the document does not have, or to an annotation that is not a page's.
	ForeignContent
	// DuplicateContent: the same glyph, mark or annotation is referenced twice.
	DuplicateContent
	// InvalidNesting: an element is placed where its role cannot go.
	InvalidNesting
	// ContentChanged: the page shows a different number of glyphs than the extraction saw.
	ContentChanged
	// ContentUnreadable: the page cannot be rewritten safely: a form draws itself or
	// nests deeper than the recursion limit, or glyphs do not match their string.
	ContentUnreadable
)

var reasonNames = [...]string{"", "AlreadyTagged", "ForeignContent", "DuplicateContent", "InvalidNesting", "ContentChanged", "ContentUnreadable"}

// String returns the reason's name.
func (r Reason) String() string {
	if r > 0 && int(r) < len(reasonNames) {
		return reasonNames[r]
	}
	return "Unknown"
}

// MarshalText returns the reason's name.
func (r Reason) MarshalText() ([]byte, error) { return []byte(r.String()), nil }

// ErrTagging means a tagging call refused; the error is an *Error that says why.
// The document is as it was.
var ErrTagging = errors.New("tag: tagging refused")

// Error describes a refused tagging call. It matches ErrTagging.
type Error struct {
	// Reason says why the call refused.
	Reason Reason
	// Page is the zero-based page the problem was found on, or -1.
	Page int
	// Message says more.
	Message string
}

// Error returns the failure message.
func (e *Error) Error() string {
	s := "tag: tagging refused (" + e.Reason.String() + ")"
	if e.Page >= 0 {
		s += " on page " + strconv.Itoa(e.Page)
	}
	if e.Message != "" {
		s += ": " + e.Message
	}
	return s
}

// Is reports a match with ErrTagging.
func (e *Error) Is(target error) bool { return target == ErrTagging }

func tagErr(r Reason, page int, format string, a ...any) error {
	return &Error{Reason: r, Page: page, Message: sprintf(format, a...)}
}

// Result says what Apply did.
type Result struct {
	// AnnotationsMadeIndirect counts annotations written directly in /Annots that became
	// indirect objects, which an object reference needs.
	AnnotationsMadeIndirect int
	// AnnotationsTagged counts annotations tied to the tree by an object reference.
	AnnotationsTagged int
	// ArtifactSequences and ContentSequences count the marked-content sequences written.
	ArtifactSequences int
	ContentSequences  int
	// ElementsWritten counts the structure elements written, the Document element included.
	ElementsWritten int
	// FormsCopied counts the form XObjects copied because their content belongs to several owners.
	FormsCopied int
	// PagesChanged counts the pages whose content was rewritten.
	PagesChanged int
	// Warnings are notes for the caller: an element with no content, a link over an
	// artifact, signatures the save will invalidate.
	Warnings []string
}

// MarkedContent says what Remove does with a sequence that has an /MCID.
type MarkedContent uint8

const (
	// DropSequences drops the BDC and EMC around the content.
	DropSequences MarkedContent = iota
	// ConvertToBMC keeps the tag as a plain BMC sequence.
	ConvertToBMC
)

var markedContentNames = [...]string{"DropSequences", "ConvertToBMC"}

// String returns the mode's name.
func (m MarkedContent) String() string {
	if int(m) < len(markedContentNames) {
		return markedContentNames[m]
	}
	return "MarkedContent(" + strconv.Itoa(int(m)) + ")"
}

// MarshalText returns the mode's name.
func (m MarkedContent) MarshalText() ([]byte, error) { return []byte(m.String()), nil }
