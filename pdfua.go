package onepdf

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

// PDFUAPart selects the part of ISO 14289 a check or a conformance save follows.
type PDFUAPart int

const (
	// PDFUA1 is ISO 14289-1 (PDF/UA-1), on ISO 32000-1. It is the default.
	PDFUA1 PDFUAPart = 1
	// PDFUA2 is ISO 14289-2 (PDF/UA-2), on ISO 32000-2 (PDF 2.0).
	PDFUA2 PDFUAPart = 2
)

func (p PDFUAPart) norm() PDFUAPart {
	if p == PDFUA2 {
		return PDFUA2
	}
	return PDFUA1
}

// UAViolation is one finding of a PDF/UA check.
type UAViolation struct {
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
func (v UAViolation) String() string {
	return fmt.Sprintf("PDF/UA-%d %s: %s", v.Part, v.Clause, v.Message)
}

// PDFUAOption chooses what PreparePDFUA repairs and what a conformance save does. Without options
// the part is PDF/UA-1, there is no language fallback and nothing is removed.
type PDFUAOption interface {
	applyPDFUA(*uaConfig)
}

type uaOpt func(*uaConfig)

func (f uaOpt) applyPDFUA(c *uaConfig) { f(c) }

// WithPDFUAPart selects PDF/UA-1 (the default) or PDF/UA-2.
func WithPDFUAPart(p PDFUAPart) PDFUAOption { return uaOpt(func(c *uaConfig) { c.Part = p }) }

// WithPDFUALanguage sets a language tag to write as the catalog's /Lang when it has none. Without it a
// missing language is a violation: the library never guesses a language. A document that has a language
// keeps it.
func WithPDFUALanguage(lang string) PDFUAOption {
	return uaOpt(func(c *uaConfig) { c.Language = lang })
}

// WithPDFUALibraryFonts says whether the standard fonts added with AddStandardFont are embedded as
// faces from the font provider (the default, true; see RegisterFontProvider and the fonts module), so the
// file meets ISO 14289-1 7.21.4.1. With false they stay as they are and the check reports them.
func WithPDFUALibraryFonts(on bool) PDFUAOption {
	return uaOpt(func(c *uaConfig) { c.LeaveStandardFontsUnembedded = !on })
}

// WithPDFUASubstituteFonts also gives a face from the font provider to every font the document names but
// does not embed (Arial, Times New Roman, Courier New, the standard 14), with the document's widths (see
// Document.EmbedSubstituteFonts). It is off by default because the letter shapes change.
func WithPDFUASubstituteFonts() PDFUAOption {
	return uaOpt(func(c *uaConfig) { c.EmbedSubstituteFonts = true })
}

// WithPDFUARemoveInvisibleNotdef also removes text that is never drawn and shows the font's .notdef glyph
// (ISO 14289-1 7.21.8), part 1 only. Removing it changes the extracted text, so it is the caller's decision.
func WithPDFUARemoveInvisibleNotdef() PDFUAOption {
	return uaOpt(func(c *uaConfig) { c.RemoveInvisibleNotdef = true })
}

func newUAConfig(opts []PDFUAOption) uaConfig {
	var c uaConfig
	for _, o := range opts {
		if o != nil {
			o.applyPDFUA(&c)
		}
	}
	c.Part = c.Part.norm()
	return c
}

// uaConfig is what the PDF/UA options set. The zero value means PDF/UA-1, no language fallback and
// nothing removed.
type uaConfig struct {
	// Part selects PDF/UA-1 (the default) or PDF/UA-2.
	Part PDFUAPart
	// Language is a language tag to write as the catalog's /Lang when it has none. Without it a missing language
	// is a violation: the library never guesses a language. A document that has a language keeps it.
	Language string
	// LeaveStandardFontsUnembedded stops the library from embedding the standard fonts added with
	// AddStandardFont. By default they are embedded as faces from the font provider (see RegisterFontProvider and
	// the fonts module), so the file meets ISO 14289-1 7.21.4.1; with no provider they stay as they are and the
	// check reports them.
	LeaveStandardFontsUnembedded bool
	// EmbedSubstituteFonts also gives a face from the font provider to every font the document names but does
	// not embed (Arial, Times New Roman, Courier New, the standard 14), with the document's widths (see
	// Document.EmbedSubstituteFonts). It is off by default because the letter shapes change.
	EmbedSubstituteFonts bool
	// RemoveInvisibleNotdef also removes text that is never drawn and shows the font's .notdef glyph (ISO 14289-1
	// 7.21.8), part 1 only. Removing it changes the extracted text, so it is the caller's decision.
	RemoveInvisibleNotdef bool
}

// ErrPDFUA means a PDF/UA conformance save was refused because the document breaks requirements the
// library does not repair on its own judgement. The error is a *PDFUAError that lists every violation.
var ErrPDFUA = errors.New("onepdf: the document does not conform to PDF/UA")

// PDFUAError is the refusal of a PDF/UA conformance save. It matches ErrPDFUA; nothing was written.
type PDFUAError struct {
	// Violations is every finding left after the repairs, in the order the check found them, at most 2000, and at
	// most twenty of one kind.
	Violations []UAViolation
}

func (e *PDFUAError) Error() string {
	var b strings.Builder
	b.WriteString("onepdf: the document does not conform to PDF/UA:")
	for i, v := range e.Violations {
		if i == 5 {
			fmt.Fprintf(&b, " ... and %d more", len(e.Violations)-i)
			break
		}
		b.WriteString(" [" + v.String() + "]")
	}
	return b.String()
}

// Is reports a match with ErrPDFUA.
func (e *PDFUAError) Is(target error) bool { return target == ErrPDFUA }

// CheckPDFUA checks the document against the requirements of the given part that this library can verify and
// returns every violation, in the order found. It changes nothing and works on a document opened read-only. A nil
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
// A part other than PDFUA2 means PDFUA1.
func (d *Document) CheckPDFUA(part PDFUAPart) []UAViolation {
	v, _ := d.CheckPDFUAContext(context.Background(), part)
	return v
}

// CheckPDFUAContext is CheckPDFUA with cancellation, checked between pages. It returns the findings so far
// and the context's error when it stops early.
func (d *Document) CheckPDFUAContext(ctx context.Context, part PDFUAPart) ([]UAViolation, error) {
	c := newUAChecker(d, part.norm(), ctx)
	c.run()
	return c.out, c.err
}

// PreparePDFUA makes the repairs that need no judgement, in memory, and returns what is still wrong. The repairs
// are /MarkInfo, /Lang from opts.Language when the catalog has none, /ViewerPreferences /DisplayDocTitle when
// there is a title, the XMP identification (pdfuaid:part, and pdfuaid:rev 2024 for part 2) and dc:title from the
// information dictionary, /Tabs /S on pages with annotations, /Contents on links, /Scope on header cells where
// a row makes the answer plain, /Name on optional content configurations, and for part 2 the structure
// namespaces, Note changed to FENote and /Ref on TOCI elements. It never invents a title, alternate text or
// language, and never tags content.
//
// The document must have been opened with WithEditing; otherwise the error matches ErrNotEditable.
// A conformance save (WithPDFUA) calls PreparePDFUA itself.
func (d *Document) PreparePDFUA(opts ...PDFUAOption) ([]UAViolation, error) {
	return d.PreparePDFUAContext(context.Background(), opts...)
}

// PreparePDFUAContext is PreparePDFUA with cancellation.
func (d *Document) PreparePDFUAContext(ctx context.Context, options ...PDFUAOption) ([]UAViolation, error) {
	if err := d.editCheck(d.newest); err != nil {
		return nil, err
	}
	opts := newUAConfig(options)
	if err := d.uaPrepare(ctx, opts); err != nil {
		return nil, err
	}
	c := newUAChecker(d, opts.Part, ctx)
	c.willWrite2 = true // a save writes the version
	c.run()
	return c.out, c.err
}

// WithPDFUA makes a full save a PDF/UA conformance save: it prepares the document (PreparePDFUA), checks it
// (CheckPDFUA) and writes the file only when nothing is left, or fails with a *PDFUAError, which matches ErrPDFUA,
// and writes nothing. Part 1 output is written as PDF 1.7 or older (ISO 14289-1 6.1), with the Adobe extension
// entry for AES-256 when the file is encrypted that way; part 2 output is PDF 2.0.
//
// The document must have been opened with WithEditing (otherwise the error matches ErrNotEditable), and the
// option applies to Save only: SaveIncremental refuses it with ErrArgument. A document that is encrypted, or a
// WithEncryption setting, must keep the accessibility permission (PermAccessibility, 7.16). The preparation
// stays in the open document whether or not the save succeeds.
func WithPDFUA(options ...PDFUAOption) SaveOption {
	opts := newUAConfig(options)
	return saveOptionFunc(func(c *saveConfig) { c.ua = &opts })
}

// uaBeforeSave runs the conformance save's preparation and check and sets the save's version.
func (d *Document) uaBeforeSave(ctx context.Context, cfg *saveConfig) error {
	if err := d.editCheck(d.newest); err != nil {
		return err
	}
	o := *cfg.ua
	if err := d.uaPrepare(ctx, o); err != nil {
		return err
	}
	c := newUAChecker(d, o.Part, ctx)
	c.willWrite2 = true
	c.newPerms, c.hasNewPerms = cfg.encSettings.perms, cfg.encAction == encSet
	c.run()
	if c.err != nil {
		return c.err
	}
	if len(c.out) > 0 {
		return &PDFUAError{Violations: c.out}
	}
	if o.Part == PDFUA2 {
		if cfg.minVersion == "" || versionLess(cfg.minVersion, "2.0") {
			cfg.minVersion = "2.0"
		}
		return nil
	}
	// ISO 14289-1 6.1: the header is %PDF-1.n. AES-256 (revision 6) is an Adobe extension to 1.7 (ADBE level 8).
	cfg.capVersion = "1.7"
	if cat := d.Catalog(); cat != nil {
		if n, ok := cat.Name("Version"); ok && versionLess("1.7", string(n)) {
			if err := cat.Set("Version", Name("1.7")); err != nil {
				return err
			}
		}
	}
	if (cfg.encAction == encSet && cfg.encSettings.cipher == CipherAES256) || (cfg.encAction == encKeep && d.uaKeepsAES256()) {
		return d.uaAdobeExtension()
	}
	return nil
}
