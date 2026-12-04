// Package conform is the seam between the onepdf engine and the pdfa and pdfua packages.
//
// The checks, repairs and the converter work on the document's unexported structures, so they live in the
// root package. The public packages cannot import them and the root cannot import the public packages, so the
// root fills in Engine from its init function and the public packages call through it. Documents travel as
// any, because this package cannot name the root's types; the root asserts them back.
package conform

import (
	"context"
	"io"
)

// Violation is one PDF/A finding: a requirement the document does not meet.
type Violation struct {
	Clause  string
	Message string
	Object  int
	Page    int
}

// UAViolation is one PDF/UA finding.
type UAViolation struct {
	Part       int
	Checkpoint string
	Clause     string
	Message    string
	Object     int
	Page       int
}

// PDFA is the PDF/A flavour and repairs a check, a preparation or a save follows.
type PDFA struct {
	Part                 int
	Conformance          int
	Language             string
	NoLibraryFonts       bool
	EmbedSubstituteFonts bool
}

// UA is what the PDF/UA options set.
type UA struct {
	Part                         int
	Language                     string
	LeaveStandardFontsUnembedded bool
	EmbedSubstituteFonts         bool
	RemoveInvisibleNotdef        bool
}

// ChangeKind numbers the kinds of repair a conversion reports; the public package names them.
type ChangeKind int

// Change kinds, in the order the public package lists them.
const (
	EncryptionRemoved ChangeKind = iota + 1
	ActionsRemoved
	AnnotationsRemoved
	EmbeddedFilesRemoved
	EmbeddedFilesCompleted
	ExternalReferencesRemoved
	StreamsRecompressed
	FontsEmbedded
	FontsRepaired
	OutputIntentAdded
	ColourSpacesAdded
	ForbiddenEntriesRemoved
	MetadataWritten
	MetadataRemoved
)

// Change is one kind of repair and how often it was made.
type Change struct {
	Kind        ChangeKind
	Count       int
	Description string
}

// Conversion is what a conversion did.
type Conversion struct {
	Changes  []Change
	Warnings []string
	Profile  string
}

// Convert is what a conversion is asked to do.
type Convert struct {
	PDFA PDFA
	// Provider is an onepdf.FontProvider or nil.
	Provider   any
	Substitute bool
	Unknown    bool
	RemoveForb bool
	ID         []byte
}

// Hooks are the engine's entry points. Every function that takes a document takes an *onepdf.Document.
// Where a function reports violations as an error it builds the error with the mk function it is given, so
// the public package owns the error type.
type Hooks struct {
	CheckPDFA    func(ctx context.Context, doc any, o PDFA) ([]Violation, error)
	PreparePDFA  func(ctx context.Context, doc any, o PDFA) ([]Violation, error)
	SavePDFA     func(o PDFA, mk func([]Violation) error) any
	CheckUA      func(ctx context.Context, doc any, part int) ([]UAViolation, error)
	PrepareUA    func(ctx context.Context, doc any, o UA) ([]UAViolation, error)
	SaveUA       func(o UA, mk func([]UAViolation) error) any
	ConvertCheck func(o Convert) error
	ConvertDoc   func(ctx context.Context, doc any, w io.Writer, o Convert, mk func([]Violation) error) (*Conversion, error)
}

// Engine is filled in by the root package's init. The public packages import the root, so it is set before
// any of them runs.
var Engine Hooks
