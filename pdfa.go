package onepdf

import (
	"context"
	"fmt"

	"recursiveai.org/go/onepdf/internal/conform"
)

// The PDF/A and PDF/UA checks, repairs and the converter live here, behind the onepdf/pdfa and onepdf/pdfua
// packages, which reach them through internal/conform. The names below are the engine's own and unexported.

// pdfaPart is the part of ISO 19005 a file is written to; the zero value means part 2.
type pdfaPart int

const (
	pdfaPart2 pdfaPart = 2
	pdfaPart3 pdfaPart = 3
)

// pdfaConformance is the conformance level: B, U or A. The zero value is B.
type pdfaConformance int

const (
	pdfaConformanceB pdfaConformance = iota
	pdfaConformanceU
	pdfaConformanceA
)

func (c pdfaConformance) String() string {
	switch c {
	case pdfaConformanceU:
		return "U"
	case pdfaConformanceA:
		return "A"
	}
	return "B"
}

type pdfaViolation = conform.Violation

// pdfaConfig says which PDF/A flavour to check or write. The zero value is PDF/A-2b with the library's
// own fonts embedded and no substitution of the file's fonts.
type pdfaConfig struct {
	Part                 pdfaPart
	Conformance          pdfaConformance
	Language             string
	NoLibraryFonts       bool
	EmbedSubstituteFonts bool
}

func pdfaFromConform(o conform.PDFA) pdfaConfig {
	return pdfaConfig{Part: pdfaPart(o.Part), Conformance: pdfaConformance(o.Conformance), Language: o.Language,
		NoLibraryFonts: o.NoLibraryFonts, EmbedSubstituteFonts: o.EmbedSubstituteFonts}
}

func (o pdfaConfig) part() int {
	if o.Part == pdfaPart3 {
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

// pdfaCheckContext reports every violation of the flavour o names that the library can verify from the file's
// structure, without changing the document. Embedded fonts and the like are finished at save, so it checks what
// the save would write.
func (d *Document) pdfaCheckContext(ctx context.Context, o pdfaConfig) ([]pdfaViolation, error) {
	d.createBeforeSave()
	vs, err := d.pdfaRun(ctx, o, false, false, false)
	if err == nil {
		err = ctx.Err()
	}
	return vs, err
}

// pdfaPrepareContext makes the repairs that need no judgement and returns what is still wrong.
func (d *Document) pdfaPrepareContext(ctx context.Context, o pdfaConfig) ([]pdfaViolation, error) {
	if !d.Editable() {
		return nil, ErrNotEditable
	}
	vs, err := d.pdfaRun(ctx, o, true, false, false)
	if err == nil {
		err = ctx.Err()
	}
	return vs, err
}

func withPDFAConfig(o pdfaConfig, mk func([]pdfaViolation) error) SaveOption {
	return saveOptionFunc(func(c *saveConfig) { c.pdfa, c.pdfaErr = &o, mk })
}

// withCheckedPDFAConfig is withPDFAConfig for a caller that has just run the repairs and the check on the
// document as it stands, with the same flavour and encryption choice: the save then does not repeat them.
func withCheckedPDFAConfig(o pdfaConfig, mk func([]pdfaViolation) error) SaveOption {
	return saveOptionFunc(func(c *saveConfig) { c.pdfa, c.pdfaErr, c.pdfaDone = &o, mk, true })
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
	if !cfg.pdfaDone {
		vs, err := d.pdfaRun(ctx, o, true, cfg.encAction == encRemove, true)
		if err != nil {
			return err
		}
		if len(vs) > 0 {
			return cfg.pdfaErr(vs)
		}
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
	if cfg.pdfa != nil && cfg.ua != nil && cfg.ua.Part.norm() == uaPart2 {
		// PDF/A-2 and -3 are PDF 1.7 formats; PDF/UA-2 output is PDF 2.0.
		return cfg.pdfaErr([]pdfaViolation{{Clause: "6.1.2", Object: -1, Page: -1, Message: "PDF/UA-2 output is PDF 2.0, which PDF/A-2 and PDF/A-3 do not allow"}})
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
				return cfg.pdfaErr(vs)
			}
		}
	}
	return nil
}
