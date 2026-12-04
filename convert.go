package onepdf

import (
	"context"
	"fmt"
	"io"

	"recursiveai.org/go/onepdf/internal/conform"
)

type (
	pdfaChangeKind = conform.ChangeKind
	pdfaChange     = conform.Change
	pdfaConversion = conform.Conversion
)

// The kinds of change a conversion reports.
const (
	changeEncryptionRemoved         = conform.EncryptionRemoved
	changeActionsRemoved            = conform.ActionsRemoved
	changeAnnotationsRemoved        = conform.AnnotationsRemoved
	changeEmbeddedFilesRemoved      = conform.EmbeddedFilesRemoved
	changeEmbeddedFilesCompleted    = conform.EmbeddedFilesCompleted
	changeExternalReferencesRemoved = conform.ExternalReferencesRemoved
	changeStreamsRecompressed       = conform.StreamsRecompressed
	changeFontsEmbedded             = conform.FontsEmbedded
	changeFontsRepaired             = conform.FontsRepaired
	changeOutputIntentAdded         = conform.OutputIntentAdded
	changeColourSpacesAdded         = conform.ColourSpacesAdded
	changeForbiddenEntriesRemoved   = conform.ForbiddenEntriesRemoved
	changeMetadataWritten           = conform.MetadataWritten
	changeMetadataRemoved           = conform.MetadataRemoved
)

type convertConfig struct {
	opts       pdfaConfig
	provider   FontProvider
	substitute bool
	unknown    bool
	removeForb bool
	id         []byte
	// mk builds the error of a refused conversion from its violations.
	mk func([]pdfaViolation) error
}

func convertFromConform(o conform.Convert, mk func([]pdfaViolation) error) convertConfig {
	c := convertConfig{opts: pdfaFromConform(o.PDFA), substitute: o.Substitute, unknown: o.Unknown, removeForb: o.RemoveForb, id: o.ID, mk: mk}
	c.provider, _ = o.Provider.(FontProvider)
	return c
}

// convertCheck refuses what a conversion cannot do for any input.
func convertCheck(o conform.Convert) error {
	if o.PDFA.Conformance == int(pdfaConformanceA) {
		return argErr("level A needs a logical structure the converter does not invent: tag the file first")
	}
	return nil
}

// converter holds the state of one conversion.
type converter struct {
	d     *Document
	ctx   context.Context
	cfg   convertConfig
	kinds map[pdfaChangeKind]*pdfaChange
	order []pdfaChangeKind
	warns []string
	ctxOf map[int][2]string
	nums  []int
}

func (cv *converter) change(k pdfaChangeKind, n int, desc string) {
	if n <= 0 {
		return
	}
	if c := cv.kinds[k]; c != nil {
		c.Count += n
		return
	}
	cv.kinds[k] = &pdfaChange{Kind: k, Count: n, Description: desc}
	cv.order = append(cv.order, k)
}

func (cv *converter) warn(format string, args ...any) {
	cv.warns = append(cv.warns, fmt.Sprintf(format, args...))
}

func (d *Document) convertPDFA(ctx context.Context, w io.Writer, cfg convertConfig) (*pdfaConversion, error) {
	if !d.Editable() {
		return nil, ErrNotEditable
	}
	o := cfg.opts
	cv := &converter{d: d, ctx: ctx, cfg: cfg, kinds: map[pdfaChangeKind]*pdfaChange{}}
	if d.Catalog() == nil {
		return nil, formatErr(-1, -1, "the file has no catalog")
	}
	ck := &pdfaCheck{d: d, ctx: ctx, o: o, kinds: map[string]int{}, seenObj: map[int]bool{}, seenAct: map[*Dict]bool{}, refCtx: map[int][2]string{}}
	cv.nums = ck.reach()
	cv.ctxOf = ck.refCtx
	enc := d.Encrypted()
	if enc {
		cv.change(changeEncryptionRemoved, 1, "the encryption was removed (PDF/A forbids it)")
	}
	if cfg.removeForb {
		if err := cv.forbidden(o); err != nil {
			return nil, err
		}
	}
	if err := cv.syntax(); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := cv.appearances(o); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := cv.fonts(o); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := cv.colour(o); err != nil {
		return nil, err
	}
	if err := cv.metadata(o); err != nil {
		return nil, err
	}
	// The generic repairs (the intent and packet are already in), then the check: nothing that fails it is written.
	po := pdfaConfig{Part: o.Part, Conformance: o.Conformance, Language: o.Language, NoLibraryFonts: true}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	vs, err := d.pdfaRun(ctx, po, true, enc, true)
	if err == nil {
		err = ctx.Err() // a cancelled check lists only part of the findings
	}
	if err != nil {
		return nil, err
	}
	if len(vs) > 0 {
		return nil, cv.cfg.mk(vs)
	}
	so := []SaveOption{withCheckedPDFAConfig(pdfaConfig{Part: o.Part, Conformance: o.Conformance, Language: o.Language, NoLibraryFonts: true}, cfg.mk)}
	if enc {
		so = append(so, WithoutEncryption())
	}
	if len(cfg.id) > 0 {
		so = append(so, WithDocumentID(cfg.id))
	}
	if err := d.Save(w, so...); err != nil {
		return nil, err
	}
	res := &pdfaConversion{Warnings: cv.warns, Profile: o.name()}
	for _, k := range cv.order {
		res.Changes = append(res.Changes, *cv.kinds[k])
	}
	return res, nil
}
