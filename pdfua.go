package onepdf

import (
	"context"

	"recursiveai.org/go/onepdf/internal/conform"
)

// uaPart selects the part of ISO 14289 a check or a conformance save follows.
type uaPart int

const (
	uaPart1 uaPart = 1
	uaPart2 uaPart = 2
)

func (p uaPart) norm() uaPart {
	if p == uaPart2 {
		return uaPart2
	}
	return uaPart1
}

type uaViolation = conform.UAViolation

func uaFromConform(o conform.UA) uaConfig {
	c := uaConfig{Part: uaPart(o.Part), Language: o.Language, LeaveStandardFontsUnembedded: o.LeaveStandardFontsUnembedded,
		EmbedSubstituteFonts: o.EmbedSubstituteFonts, RemoveInvisibleNotdef: o.RemoveInvisibleNotdef}
	c.Part = c.Part.norm()
	return c
}

// uaConfig is what the PDF/UA options set. The zero value means PDF/UA-1, no language fallback and
// nothing removed.
type uaConfig struct {
	Part uaPart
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

// uaCheckContext checks the document against the requirements of the given part that the library can verify.
func (d *Document) uaCheckContext(ctx context.Context, part uaPart) ([]uaViolation, error) {
	c := newUAChecker(d, part.norm(), ctx)
	c.run()
	return c.out, c.err
}

// uaPrepareContext makes the repairs that need no judgement, in memory, and returns what is still wrong.
func (d *Document) uaPrepareContext(ctx context.Context, opts uaConfig) ([]uaViolation, error) {
	if err := d.editCheck(d.newest); err != nil {
		return nil, err
	}
	if err := d.uaPrepare(ctx, opts); err != nil {
		return nil, err
	}
	c := newUAChecker(d, opts.Part, ctx)
	c.willWrite2 = true // a save writes the version
	c.run()
	return c.out, c.err
}

func withUAConfig(opts uaConfig, mk func([]uaViolation) error) SaveOption {
	return saveOptionFunc(func(c *saveConfig) { c.ua, c.uaErr = &opts, mk })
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
		return cfg.uaErr(c.out)
	}
	if o.Part == uaPart2 {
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
