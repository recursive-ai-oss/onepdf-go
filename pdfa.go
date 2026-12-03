package onepdf

import (
	"context"
	"errors"
	"fmt"
)

// PDFAPart is the part of ISO 19005 a file is written to: PDFAPart2 (PDF/A-2, on PDF 1.7) or PDFAPart3
// (PDF/A-3, which also allows embedded files of any kind). The zero value means PDFAPart2.
type PDFAPart int

// The parts the library writes and checks. PDF/A-1 and PDF/A-4 are not supported.
const (
	PDFAPart2 PDFAPart = 2
	PDFAPart3 PDFAPart = 3
)

// PDFAConformance is the conformance level: B (visual reproducibility), U (B plus a Unicode mapping for all
// text) or A (U plus a tagged logical structure). The zero value is B.
type PDFAConformance int

// Conformance levels.
const (
	PDFAConformanceB PDFAConformance = iota
	PDFAConformanceU
	PDFAConformanceA
)

// String returns "B", "U" or "A".
func (c PDFAConformance) String() string {
	switch c {
	case PDFAConformanceU:
		return "U"
	case PDFAConformanceA:
		return "A"
	}
	return "B"
}

// PDFAOption chooses the PDF/A flavour and the repairs of CheckPDFA, PreparePDFA and WithPDFA.
// Without options the flavour is PDF/A-2b, the library's own fonts are embedded and the file's
// fonts are left alone.
type PDFAOption interface {
	applyPDFA(*pdfaConfig)
}

type pdfaOpt func(*pdfaConfig)

func (f pdfaOpt) applyPDFA(c *pdfaConfig) { f(c) }

// WithPDFAPart selects PDF/A part 2 (PDFAPart2, the default) or part 3 (PDFAPart3).
func WithPDFAPart(p PDFAPart) PDFAOption { return pdfaOpt(func(c *pdfaConfig) { c.Part = p }) }

// WithPDFAConformance selects the level, B by default. Level A needs a tagged document
// (Document.IsTagged) and a language.
func WithPDFAConformance(l PDFAConformance) PDFAOption {
	return pdfaOpt(func(c *pdfaConfig) { c.Conformance = l })
}

// WithPDFALanguage sets the fallback /Lang for level A, used only when the catalog has none.
// The default is "en-US".
func WithPDFALanguage(lang string) PDFAOption {
	return pdfaOpt(func(c *pdfaConfig) { c.Language = lang })
}

// WithPDFALibraryFonts says whether the standard fonts that AddStandardFont added get an embedded
// subset from the document's font provider (the default, true). With false they stay without a
// program, which then fails the check (6.2.11.4.1).
func WithPDFALibraryFonts(on bool) PDFAOption {
	return pdfaOpt(func(c *pdfaConfig) { c.NoLibraryFonts = !on })
}

// WithPDFASubstituteFonts also embeds provider subsets into fonts that came with the file and
// have no program (Arial, say). It changes letter shapes, so it is off by default.
func WithPDFASubstituteFonts() PDFAOption {
	return pdfaOpt(func(c *pdfaConfig) { c.EmbedSubstituteFonts = true })
}

// PDFAName returns the flavour the options select as the standard names it: "PDF/A-2b" without
// options, "PDF/A-3u" with WithPDFAPart(PDFAPart3) and WithPDFAConformance(PDFAConformanceU).
func PDFAName(opts ...PDFAOption) string { return newPDFAConfig(opts).name() }

func newPDFAConfig(opts []PDFAOption) pdfaConfig {
	var c pdfaConfig
	for _, o := range opts {
		if o != nil {
			o.applyPDFA(&c)
		}
	}
	return c
}

// pdfaConfig says which PDF/A flavour to check or write. The zero value is PDF/A-2b with the library's
// own fonts embedded and no substitution of the file's fonts.
type pdfaConfig struct {
	// Part is PDFAPart2 (the default) or PDFAPart3.
	Part PDFAPart
	// Conformance is the level; level A needs a tagged document (Document.IsTagged) and a language.
	Conformance PDFAConformance
	// Language is the fallback /Lang for level A, used only when the catalog has none ("en-US").
	Language string
	// NoLibraryFonts leaves the standard fonts that AddStandardFont added without an embedded program,
	// which then fails the check (6.2.11.4.1). By default each gets a subset from the document's font provider.
	NoLibraryFonts bool
	// EmbedSubstituteFonts also embeds provider subsets into fonts that came with the file and have no
	// program (Arial, say). It changes letter shapes, so it is off by default.
	EmbedSubstituteFonts bool
}

func (o pdfaConfig) part() int {
	if o.Part == PDFAPart3 {
		return 3
	}
	return 2
}

// name returns the flavour as the standard names it: "PDF/A-2b", "PDF/A-3u" and so on.
func (o pdfaConfig) name() string {
	return fmt.Sprintf("PDF/A-%d%s", o.part(), lowerASCIIByte(o.Conformance.String()))
}

func lowerASCIIByte(s string) string {
	b := []byte(s)
	for i, c := range b {
		if c >= 'A' && c <= 'Z' {
			b[i] = c + 32
		}
	}
	return string(b)
}

// PDFAViolation is one requirement a document does not meet.
type PDFAViolation struct {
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
func (v PDFAViolation) String() string {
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

// ErrPDFA matches, with errors.Is, a PDFAError: the document breaks a requirement of the flavour asked for.
var ErrPDFA = errors.New("onepdf: the document does not meet PDF/A")

// PDFAError is returned by a PDF/A save or conversion that refuses. Nothing was written.
type PDFAError struct {
	// Violations lists every reason, in document order. Many findings of one kind are cut after twenty and
	// the list at 2000.
	Violations []PDFAViolation
}

// Error summarises the first violations.
func (e *PDFAError) Error() string {
	s := fmt.Sprintf("onepdf: %d PDF/A violation(s)", len(e.Violations))
	for i, v := range e.Violations {
		if i == 3 {
			s += "; ..."
			break
		}
		s += "; " + v.String()
	}
	return s
}

// Is reports a match with ErrPDFA.
func (e *PDFAError) Is(target error) bool { return target == ErrPDFA }

// CheckPDFA reports every violation of the flavour o names that the library can verify from the file's
// structure, without changing the document; it works on a document opened read-only. A clean result is not
// proof of conformance: the library is not a validator. Clauses it does not check: that every glyph shown is
// present in an embedded font program it did not write (ISO 19005-2 6.2.11.4.1), the accuracy of /CharSet and
// /CIDSet (6.2.11.4.2), and the PKCS#7 contents of existing signatures (6.4.3). Violations come in document
// order.
func (d *Document) CheckPDFA(opts ...PDFAOption) []PDFAViolation {
	vs, _ := d.CheckPDFAContext(context.Background(), opts...)
	return vs
}

// CheckPDFAContext is CheckPDFA with cancellation, checked between objects and pages. A cancelled check
// returns what it had found and the context's error.
func (d *Document) CheckPDFAContext(ctx context.Context, opts ...PDFAOption) ([]PDFAViolation, error) {
	o := newPDFAConfig(opts)
	d.createBeforeSave() // embedded fonts and the like are finished at save; check what the save would write
	vs, err := d.pdfaRun(ctx, o, false, false, false)
	if err == nil {
		err = ctx.Err()
	}
	return vs, err
}

// PreparePDFA makes the repairs that need no judgement (the output intent and its generated sRGB profile, the
// XMP packet written from the Info dictionary, the Print flag and missing appearances on annotations, embedded
// subsets for standard fonts, the language of a level A file) and returns what is still wrong. Calling it again
// changes nothing more. It needs an editable document (ErrNotEditable otherwise).
func (d *Document) PreparePDFA(opts ...PDFAOption) ([]PDFAViolation, error) {
	return d.PreparePDFAContext(context.Background(), opts...)
}

// PreparePDFAContext is PreparePDFA with cancellation. A cancelled preparation returns the context's error and
// leaves the repairs made so far in the document.
func (d *Document) PreparePDFAContext(ctx context.Context, opts ...PDFAOption) ([]PDFAViolation, error) {
	o := newPDFAConfig(opts)
	if !d.Editable() {
		return nil, ErrNotEditable
	}
	vs, err := d.pdfaRun(ctx, o, true, false, false)
	if err == nil {
		err = ctx.Err()
	}
	return vs, err
}

// WithPDFA makes a full save write PDF/A: it prepares the document as PreparePDFA does, checks it as
// CheckPDFA does, and either writes the file or returns a *PDFAError and writes nothing. The header is
// always PDF 1.7. A document that is encrypted is refused unless WithoutEncryption is also given; new
// encryption with WithEncryption is ErrArgument. The document must be editable (ErrNotEditable) and
// SaveIncremental refuses it (ErrArgument). The save changes the document in memory as SetInfo would.
func WithPDFA(opts ...PDFAOption) SaveOption {
	return withPDFAConfig(newPDFAConfig(opts))
}

func withPDFAConfig(o pdfaConfig) SaveOption {
	return saveOptionFunc(func(c *saveConfig) { c.pdfa = &o })
}

// pdfaBeforeSave is the PDF/A part of a full save: it runs before anything is written.
func (d *Document) pdfaBeforeSave(ctx context.Context, cfg *saveConfig) error {
	o := *cfg.pdfa
	if !d.Editable() {
		return ErrNotEditable
	}
	if cfg.encAction == encSet {
		return argErr("PDF/A forbids encryption: a PDF/A save cannot set it")
	}
	if err := d.createBeforeSave(); err != nil {
		return err
	}
	// An encrypted file stays a violation (6.1.3) unless the caller asked for the encryption to go.
	vs, err := d.pdfaRun(ctx, o, true, cfg.encAction == encRemove, true)
	if err != nil {
		return err
	}
	if len(vs) > 0 {
		return &PDFAError{Violations: vs}
	}
	// ISO 19005-2 6.1.2: the header is %PDF-1.n with n at most 7; the family writes exactly 1.7.
	if cfg.minVersion == "" || versionLess(cfg.minVersion, "1.7") {
		cfg.minVersion = "1.7"
	}
	cfg.capVersion = "1.7"
	return nil
}

// conformanceBeforeSave runs the PDF/A and PDF/UA parts of a conformance save, in that order, so that one file
// can claim both. PDF/UA adds its identification to the packet PDF/A wrote, with the extension schema PDF/A
// requires for it, and the PDF/A check then runs once more on the final document.
func (d *Document) conformanceBeforeSave(ctx context.Context, cfg *saveConfig) error {
	if cfg.pdfa == nil && cfg.ua == nil {
		return nil
	}
	if cfg.pdfa != nil && cfg.ua != nil && cfg.ua.Part.norm() == PDFUA2 {
		// PDF/A-2 and -3 are PDF 1.7 formats; PDF/UA-2 output is PDF 2.0.
		return &PDFAError{Violations: []PDFAViolation{{Clause: "6.1.2", Object: -1, Page: -1, Message: "PDF/UA-2 output is PDF 2.0, which PDF/A-2 and PDF/A-3 do not allow"}}}
	}
	if cfg.pdfa != nil {
		if err := d.pdfaBeforeSave(ctx, cfg); err != nil {
			return err
		}
	}
	if cfg.ua != nil {
		if err := d.uaBeforeSave(ctx, cfg); err != nil {
			return err
		}
		if cfg.pdfa != nil {
			vs, err := d.pdfaRun(ctx, *cfg.pdfa, false, cfg.encAction == encRemove, true)
			if err != nil {
				return err
			}
			if len(vs) > 0 {
				return &PDFAError{Violations: vs}
			}
		}
	}
	return nil
}
