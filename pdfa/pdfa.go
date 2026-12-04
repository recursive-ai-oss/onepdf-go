// Package pdfa checks, prepares, writes and converts to PDF/A (ISO 19005-2 and -3).
//
// The package works on an [onepdf.Document] and adds nothing to the file's
// look. There are four things to do:
//
//   - [Check] lists the requirements of a flavour that the document does not
//     meet, without changing it.
//   - [Prepare] makes the repairs that need no judgement, in memory, and lists
//     what is still wrong.
//   - [WithPDFA] makes a full save write PDF/A: it prepares, checks, and either
//     writes a file that passes the library's own check or fails with an
//     [*Error] and writes nothing.
//   - [Convert], [ConvertFile] and [ConvertDocument] take an arbitrary file and
//     write PDF/A-2b (or what the options say), repairing the common real-world
//     failures and refusing the rest with every reason.
//
// A clean result is not proof of conformance: the library is not a validator.
// Level A needs a tagged document; the converter never invents a logical
// structure, so tag the file first (see onepdf/tag).
//
// # Options
//
// One [Option] type serves every call; a call ignores the options that mean
// nothing to it. A zero-argument constructor turns on something that is off by
// default; a constructor that takes a bool controls something that is on by
// default, except [WithSubstituteFonts], whose default differs between the
// calls and is stated in its comment. Without options the flavour is PDF/A-2b.
package pdfa

import (
	"context"
	"errors"
	"fmt"

	"recursiveai.org/go/onepdf"
	"recursiveai.org/go/onepdf/internal/conform"
)

// Part is the part of ISO 19005 a file is written to: Part2 (PDF/A-2, on PDF 1.7) or Part3 (PDF/A-3, which
// also allows embedded files of any kind). The zero value means Part2. PDF/A-1 and PDF/A-4 are not supported.
type Part int

// The parts the library writes and checks.
const (
	Part2 Part = 2
	Part3 Part = 3
)

// String returns "2" or "3", the part's number.
func (p Part) String() string {
	if p == Part2 || p == Part3 {
		return fmt.Sprint(int(p))
	}
	return fmt.Sprintf("Part(%d)", int(p))
}

// Conformance is the conformance level: B (visual reproducibility), U (B plus a Unicode mapping for all
// text) or A (U plus a tagged logical structure). The zero value is B.
type Conformance int

// Conformance levels.
const (
	ConformanceB Conformance = iota
	ConformanceU
	ConformanceA
)

// String returns "B", "U" or "A".
func (c Conformance) String() string {
	switch c {
	case ConformanceU:
		return "U"
	case ConformanceA:
		return "A"
	}
	return "B"
}

// Option chooses the flavour, the repairs and, for a conversion, the way the file is read and written. Without
// options the flavour is PDF/A-2b, the library's own fonts are embedded and the file's fonts are left alone
// (a conversion substitutes fonts, see [WithSubstituteFonts]). Option is sealed: only this package makes them.
type Option interface {
	apply(*config)
}

type optFunc func(*config)

func (f optFunc) apply(c *config) { f(c) }

type config struct {
	part        Part
	conformance Conformance
	language    string
	noLibFonts  bool
	substitute  *bool
	provider    onepdf.FontProvider
	unknown     bool // true means leave unknown fonts alone
	keepForb    bool
	id          []byte
	password    string
	hasPassword bool
}

func newConfig(opts []Option) config {
	var c config
	for _, o := range opts {
		if o != nil {
			o.apply(&c)
		}
	}
	return c
}

func (c config) engine() conform.PDFA {
	return conform.PDFA{Part: int(c.part), Conformance: int(c.conformance), Language: c.language,
		NoLibraryFonts: c.noLibFonts, EmbedSubstituteFonts: c.substitute != nil && *c.substitute}
}

// WithPart selects PDF/A part 2 ([Part2], the default) or part 3 ([Part3]).
func WithPart(p Part) Option { return optFunc(func(c *config) { c.part = p }) }

// WithConformance selects the level, B by default. Level A needs a tagged document ([onepdf.Document.IsTagged])
// and a language. A conversion refuses level A with [onepdf.ErrArgument].
func WithConformance(l Conformance) Option { return optFunc(func(c *config) { c.conformance = l }) }

// WithLanguage sets the fallback /Lang for level A and for a conversion, used only when the catalog has none.
// The default is "en-US".
func WithLanguage(lang string) Option { return optFunc(func(c *config) { c.language = lang }) }

// WithLibraryFonts says whether the standard fonts that AddStandardFont added get an embedded subset from the
// document's font provider (the default, true). With false they stay without a program, which then fails the
// check (6.2.11.4.1). Check, Prepare and WithPDFA only.
func WithLibraryFonts(on bool) Option { return optFunc(func(c *config) { c.noLibFonts = !on }) }

// WithSubstituteFonts says whether fonts that have no program get an embedded subset from the font provider
// (Arial, say). It changes letter shapes. The default differs by call: off for [Check], [Prepare] and
// [WithPDFA], on for a conversion.
func WithSubstituteFonts(on bool) Option { return optFunc(func(c *config) { c.substitute = &on }) }

// WithUnknownFonts says whether a conversion gives a non-symbolic font the provider does not know a sans,
// serif or monospace stand-in chosen by its descriptor flags. The default is true; it needs
// [WithSubstituteFonts]. Conversions only.
func WithUnknownFonts(on bool) Option { return optFunc(func(c *config) { c.unknown = !on }) }

// WithRemoveForbidden says whether a conversion removes the features PDF/A forbids (JavaScript and other
// actions, sound and movie annotations, hidden annotations, embedded files in part 2, transfer functions and
// the like). The default is true. When false they stay and the conversion is refused for them. Conversions only.
func WithRemoveForbidden(on bool) Option { return optFunc(func(c *config) { c.keepForb = !on }) }

// WithFontProvider sets the provider the substitute fonts of a conversion come from, instead of the document's
// or the registered ones. Conversions only.
func WithFontProvider(p onepdf.FontProvider) Option {
	return optFunc(func(c *config) { c.provider = p })
}

// WithPassword supplies the password of an encrypted input of [Convert] or [ConvertFile]. An input whose user
// password is empty needs none.
func WithPassword(pw string) Option {
	return optFunc(func(c *config) { c.password, c.hasPassword = pw, true })
}

// WithDocumentID sets the file identifier a conversion writes, both strings. By default the file's own is kept,
// or a hash of the output is used for a file that had none. Conversions only.
func WithDocumentID(id []byte) Option {
	return optFunc(func(c *config) { c.id = append([]byte(nil), id...) })
}

// Name returns the flavour the options select as the standard names it: "PDF/A-2b" without options,
// "PDF/A-3u" with [WithPart]([Part3]) and [WithConformance]([ConformanceU]).
func Name(opts ...Option) string {
	c := newConfig(opts)
	p := 2
	if c.part == Part3 {
		p = 3
	}
	return fmt.Sprintf("PDF/A-%d%c", p, lowerASCII(c.conformance.String()[0]))
}

func lowerASCII(b byte) byte {
	if b >= 'A' && b <= 'Z' {
		return b + 32
	}
	return b
}

// Violation is one requirement a document does not meet.
type Violation struct {
	// Clause is the clause of ISO 19005-2 (part 3 uses the same numbers), such as "6.2.11.4.1".
	Clause string
	// Message says what is wrong in words.
	Message string
	// Object is the number of the object concerned, -1 when the file as a whole or no object.
	Object int
	// Page is the zero-based page the problem is on, -1 when it is not on a page.
	Page int
}

// String returns "clause: message (object N, page M)".
func (v Violation) String() string {
	s := v.Clause + ": " + v.Message
	if v.Object >= 0 {
		s += fmt.Sprintf(" (object %d", v.Object)
		if v.Page >= 0 {
			s += fmt.Sprintf(", page %d", v.Page+1)
		}
		s += ")"
	} else if v.Page >= 0 {
		s += fmt.Sprintf(" (page %d)", v.Page+1)
	}
	return s
}

func violations(in []conform.Violation) []Violation {
	if in == nil {
		return nil
	}
	out := make([]Violation, len(in))
	for i, v := range in {
		out[i] = Violation(v)
	}
	return out
}

// ErrViolation matches, with errors.Is, an [*Error]: the document breaks a requirement of the flavour asked for.
var ErrViolation = errors.New("pdfa: the document does not meet PDF/A")

// Error is returned by a PDF/A save or conversion that refuses. Nothing was written. It matches
// [ErrViolation].
type Error struct {
	// Violations lists every reason, in document order. Many findings of one kind are cut after twenty and
	// the list at 2000.
	Violations []Violation
}

// Error summarises the first violations.
func (e *Error) Error() string {
	s := fmt.Sprintf("pdfa: %d PDF/A violation(s)", len(e.Violations))
	for i, v := range e.Violations {
		if i == 3 {
			s += "; ..."
			break
		}
		s += "; " + v.String()
	}
	return s
}

// Is reports a match with [ErrViolation].
func (e *Error) Is(target error) bool { return target == ErrViolation }

func makeError(vs []conform.Violation) error { return &Error{Violations: violations(vs)} }

// Check reports every violation of the flavour the options name that the library can verify from the file's
// structure, without changing the document; it works on a document opened read-only. A clean result is not
// proof of conformance: the library is not a validator. Clauses it does not check: that every glyph shown is
// present in an embedded font program it did not write (ISO 19005-2 6.2.11.4.1), the accuracy of /CharSet and
// /CIDSet (6.2.11.4.2), and the PKCS#7 contents of existing signatures (6.4.3). Violations come in document
// order. A nil document yields nil.
func Check(doc *onepdf.Document, opts ...Option) []Violation {
	vs, _ := CheckContext(context.Background(), doc, opts...)
	return vs
}

// CheckContext is [Check] with cancellation, checked between objects and pages. A cancelled check returns what
// it had found and the context's error.
func CheckContext(ctx context.Context, doc *onepdf.Document, opts ...Option) ([]Violation, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	vs, err := conform.Engine.CheckPDFA(ctx, doc, newConfig(opts).engine())
	return violations(vs), err
}

// Prepare makes the repairs that need no judgement (the output intent and its generated sRGB profile, the XMP
// packet written from the Info dictionary, the Print flag and missing appearances on annotations, embedded
// subsets for standard fonts, the language of a level A file) and returns what is still wrong. Calling it again
// changes nothing more. It needs an editable document ([onepdf.ErrNotEditable] otherwise).
func Prepare(doc *onepdf.Document, opts ...Option) ([]Violation, error) {
	return PrepareContext(context.Background(), doc, opts...)
}

// PrepareContext is [Prepare] with cancellation. A cancelled preparation returns the context's error and
// leaves the repairs made so far in the document.
func PrepareContext(ctx context.Context, doc *onepdf.Document, opts ...Option) ([]Violation, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	vs, err := conform.Engine.PreparePDFA(ctx, doc, newConfig(opts).engine())
	return violations(vs), err
}

// WithPDFA makes a full save write PDF/A: it prepares the document as [Prepare] does, checks it as [Check]
// does, and either writes the file or returns an [*Error] and writes nothing. The header is always PDF 1.7. A
// document that is encrypted is refused unless onepdf.WithoutEncryption is also given; new encryption with
// onepdf.WithEncryption is [onepdf.ErrArgument]. The document must be editable ([onepdf.ErrNotEditable]) and
// SaveIncremental refuses it ([onepdf.ErrArgument]). The save changes the document in memory as SetInfo would.
// It combines with pdfua.WithPDFUA in one save.
func WithPDFA(opts ...Option) onepdf.SaveOption {
	return conform.Engine.SavePDFA(newConfig(opts).engine(), makeError).(onepdf.SaveOption)
}
