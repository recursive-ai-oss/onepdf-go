// Package pdfua checks, prepares and writes PDF/UA (ISO 14289-1 and -2), the accessibility profile of PDF.
//
//   - [Check] lists the requirements of a part that the document does not meet, without changing it.
//   - [Prepare] makes the repairs that need no judgement, in memory, and lists what is still wrong.
//   - [WithPDFUA] makes a full save a conformance save: it prepares, checks, and either writes the file or
//     fails with an [*Error] and writes nothing.
//
// The library never invents a title, alternate text or a language, and never tags content on its own: a
// document that is not tagged is refused with the violations that say so (onepdf/tag adds a structure tree
// from roles the caller supplies). A clean check is not proof of conformance: reading order, colour contrast
// and the meaning of alternate text need a person.
//
// One [Option] type serves every call; a call ignores the options that mean nothing to it. A zero-argument
// constructor turns on something that is off by default and one that takes a bool controls something that is on
// by default.
package pdfua

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"recursiveai.org/go/onepdf"
	"recursiveai.org/go/onepdf/internal/conform"
)

// Part selects the part of ISO 14289 a check or a conformance save follows.
type Part int

const (
	// Part1 is ISO 14289-1 (PDF/UA-1), on ISO 32000-1. It is the default.
	Part1 Part = 1
	// Part2 is ISO 14289-2 (PDF/UA-2), on ISO 32000-2 (PDF 2.0).
	Part2 Part = 2
)

// String returns "1" or "2", the part's number.
func (p Part) String() string {
	if p == Part1 || p == Part2 {
		return fmt.Sprint(int(p))
	}
	return fmt.Sprintf("Part(%d)", int(p))
}

func (p Part) norm() int {
	if p == Part2 {
		return 2
	}
	return 1
}

// Violation is one finding of a PDF/UA check.
type Violation struct {
	// Part is 1 or 2: the part of ISO 14289 whose clause Clause is.
	Part int
	// Checkpoint is the Matterhorn Protocol checkpoint number the finding falls under, such as "13" for
	// graphics. Part 2 findings carry the checkpoint of the matching part 1 requirement, or "" when there is none.
	Checkpoint string
	// Clause is the clause of the part: "7.3" for a figure without alternate text in part 1, "8.2.5.28.2" in part 2.
	// The clause "-" means the file is not a PDF 2.0 file, which part 2 requires.
	Clause string
	// Message says what is wrong, naming the object where there is one.
	Message string
	// Object is the number of the object the finding is about, or -1 when it is about the document.
	Object int
	// Page is the zero-based index of the page the finding was found on, or -1.
	Page int
}

// String formats the finding as "PDF/UA-1 7.3: message".
func (v Violation) String() string {
	return fmt.Sprintf("PDF/UA-%d %s: %s", v.Part, v.Clause, v.Message)
}

func violations(in []conform.UAViolation) []Violation {
	if in == nil {
		return nil
	}
	out := make([]Violation, len(in))
	for i, v := range in {
		out[i] = Violation(v)
	}
	return out
}

// Option chooses what [Prepare] repairs and what a conformance save does. Without options the part is PDF/UA-1,
// there is no language fallback and nothing is removed. Option is sealed: only this package makes them.
type Option interface {
	apply(*conform.UA)
}

type optFunc func(*conform.UA)

func (f optFunc) apply(c *conform.UA) { f(c) }

func newConfig(opts []Option) conform.UA {
	var c conform.UA
	for _, o := range opts {
		if o != nil {
			o.apply(&c)
		}
	}
	return c
}

// WithPart selects PDF/UA-1 ([Part1], the default) or PDF/UA-2 ([Part2]). Any other value means part 1.
func WithPart(p Part) Option { return optFunc(func(c *conform.UA) { c.Part = p.norm() }) }

// WithLanguage sets a language tag to write as the catalog's /Lang when it has none. Without it a missing
// language is a violation: the library never guesses a language. A document that has a language keeps it.
func WithLanguage(lang string) Option { return optFunc(func(c *conform.UA) { c.Language = lang }) }

// WithLibraryFonts says whether the standard fonts added with AddStandardFont are embedded as faces from the
// font provider (the default, true; see onepdf.RegisterFontProvider and the fonts module), so the file meets
// ISO 14289-1 7.21.4.1. With false they stay as they are and the check reports them.
func WithLibraryFonts(on bool) Option {
	return optFunc(func(c *conform.UA) { c.LeaveStandardFontsUnembedded = !on })
}

// WithSubstituteFonts also gives a face from the font provider to every font the document names but does not
// embed (Arial, Times New Roman, Courier New, the standard 14), with the document's widths (see
// onepdf.Document.EmbedSubstituteFonts). It is off by default because the letter shapes change.
func WithSubstituteFonts() Option {
	return optFunc(func(c *conform.UA) { c.EmbedSubstituteFonts = true })
}

// WithRemoveInvisibleNotdef also removes text that is never drawn and shows the font's .notdef glyph
// (ISO 14289-1 7.21.8), part 1 only. Removing it changes the extracted text, so it is the caller's decision.
func WithRemoveInvisibleNotdef() Option {
	return optFunc(func(c *conform.UA) { c.RemoveInvisibleNotdef = true })
}

// ErrViolation means a PDF/UA conformance save was refused because the document breaks requirements the
// library does not repair on its own judgement. The error is an [*Error] that lists every violation.
var ErrViolation = errors.New("pdfua: the document does not conform to PDF/UA")

// Error is the refusal of a PDF/UA conformance save. It matches [ErrViolation]; nothing was written.
type Error struct {
	// Violations is every finding left after the repairs, in the order the check found them, at most 2000, and at
	// most twenty of one kind.
	Violations []Violation
}

// Error lists the first findings.
func (e *Error) Error() string {
	var b strings.Builder
	b.WriteString("pdfua: the document does not conform to PDF/UA:")
	for i, v := range e.Violations {
		if i == 5 {
			fmt.Fprintf(&b, " ... and %d more", len(e.Violations)-i)
			break
		}
		b.WriteString(" [" + v.String() + "]")
	}
	return b.String()
}

// Is reports a match with [ErrViolation].
func (e *Error) Is(target error) bool { return target == ErrViolation }

func makeError(vs []conform.UAViolation) error { return &Error{Violations: violations(vs)} }

// Check checks the document against the requirements of the given part that this library can verify and returns
// every violation, in the order found. It changes nothing and works on a document opened read-only. A nil
// result means the checks passed; that is not proof of conformance, since reading order, contrast and the meaning
// of alternate text need a person.
//
// What is checked, each finding naming its Matterhorn checkpoint and ISO 14289 clause:
//   - tagging: /MarkInfo /Marked true and no /Suspects, a structure tree, every painted mark inside an
//     artifact or marked content with an /MCID that the tree references, no tagged content inside an artifact,
//     /StructParents on pages with tagged content;
//   - structure types: standard, or mapped to a standard type by the role map; no circular or remapped types;
//     in part 2 every element names the PDF 2.0 or PDF 1.7 namespace that defines its type;
//   - metadata: an XMP packet with pdfuaid:part (and pdfuaid:rev 2024 in part 2) and a dc:title, and
//     /ViewerPreferences /DisplayDocTitle true;
//   - language: a catalog /Lang that is a language tag;
//   - figures and formulas with /Alt or /ActualText; heading levels (part 1: the first is H1, each at most one
//     level deeper; H and H1..H6 not mixed; part 2: no H); tables (header cells, rows of equal width, header
//     cells the data cells can find); lists; optional content configurations with a /Name;
//   - annotations: links inside Link elements with /Contents, widgets inside Form elements with /TU, the
//     others in the tree with /Contents, /StructParent, and /Tabs /S on the page;
//   - fonts: an embedded program for every font but Type 3, a Unicode mapping, and (part 1) no text that shows
//     .notdef;
//   - a stream a save would need that cannot be read, decrypted or decoded, and a needed part that leads
//     to no object, such as a missing /FontFile2;
//   - part 1 security: an encrypted document keeps the accessibility-extraction permission;
//   - part 2 only: a PDF 2.0 file; destinations that name structure elements rather than pages; the rules for
//     Ruby, Warichu, Caption, MathML, associated files of a Formula, TOCI /Ref, ListNumbering and the structure
//     type table of ISO 14289-2.
//
// Not checked: reading order, colour and contrast, the meaning of alternate text, whether a /Headers list names
// the right cells, fonts used only in invisible text, the Unicode mapping of foreign symbolic fonts, and forms
// inside XObjects.
//
// At most 2000 findings are listed, and findings of one kind past the twentieth are cut off.
// A part other than [Part2] means [Part1]. A nil document yields nil.
func Check(doc *onepdf.Document, part Part) []Violation {
	v, _ := CheckContext(context.Background(), doc, part)
	return v
}

// CheckContext is [Check] with cancellation, checked between pages. It returns the findings so far and the
// context's error when it stops early.
func CheckContext(ctx context.Context, doc *onepdf.Document, part Part) ([]Violation, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	v, err := conform.Engine.CheckUA(ctx, doc, part.norm())
	return violations(v), err
}

// Prepare makes the repairs that need no judgement, in memory, and returns what is still wrong. The repairs are
// /MarkInfo, /Lang from [WithLanguage] when the catalog has none, /ViewerPreferences /DisplayDocTitle when there
// is a title, the XMP identification (pdfuaid:part, and pdfuaid:rev 2024 for part 2) and dc:title from the
// information dictionary, /Tabs /S on pages with annotations, /Contents on links, /Scope on header cells where
// a row makes the answer plain, /Name on optional content configurations, and for part 2 the structure
// namespaces, Note changed to FENote and /Ref on TOCI elements. It never invents a title, alternate text or
// language, and never tags content.
//
// The document must have been opened with onepdf.WithEditing; otherwise the error matches
// [onepdf.ErrNotEditable]. A conformance save ([WithPDFUA]) calls Prepare itself.
func Prepare(doc *onepdf.Document, opts ...Option) ([]Violation, error) {
	return PrepareContext(context.Background(), doc, opts...)
}

// PrepareContext is [Prepare] with cancellation.
func PrepareContext(ctx context.Context, doc *onepdf.Document, opts ...Option) ([]Violation, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	v, err := conform.Engine.PrepareUA(ctx, doc, newConfig(opts))
	return violations(v), err
}

// WithPDFUA makes a full save a PDF/UA conformance save: it prepares the document ([Prepare]), checks it
// ([Check]) and writes the file only when nothing is left, or fails with an [*Error], which matches
// [ErrViolation], and writes nothing. Part 1 output is written as PDF 1.7 or older (ISO 14289-1 6.1), with the
// Adobe extension entry for AES-256 when the file is encrypted that way; part 2 output is PDF 2.0.
//
// The document must have been opened with onepdf.WithEditing (otherwise the error matches
// [onepdf.ErrNotEditable]), and the option applies to Save only: SaveIncremental refuses it with
// [onepdf.ErrArgument]. A document that is encrypted, or a onepdf.WithEncryption setting, must keep the
// accessibility permission (PermAccessibility, 7.16). The preparation stays in the open document whether or not
// the save succeeds.
func WithPDFUA(opts ...Option) onepdf.SaveOption {
	return conform.Engine.SaveUA(newConfig(opts), makeError).(onepdf.SaveOption)
}
