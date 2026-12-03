package onepdf

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

// PDFAChangeKind says what kind of repair a conversion made.
type PDFAChangeKind int

// The kinds of change a conversion reports.
const (
	ChangeEncryptionRemoved PDFAChangeKind = iota + 1
	ChangeActionsRemoved
	ChangeAnnotationsRemoved
	ChangeEmbeddedFilesRemoved
	ChangeEmbeddedFilesCompleted
	ChangeExternalReferencesRemoved
	ChangeStreamsRecompressed
	ChangeFontsEmbedded
	ChangeFontsRepaired
	ChangeOutputIntentAdded
	ChangeColourSpacesAdded
	ChangeForbiddenEntriesRemoved
	ChangeMetadataWritten
	ChangeMetadataRemoved
)

var pdfaChangeNames = [...]string{"", "EncryptionRemoved", "ActionsRemoved", "AnnotationsRemoved", "EmbeddedFilesRemoved",
	"EmbeddedFilesCompleted", "ExternalReferencesRemoved", "StreamsRecompressed", "FontsEmbedded", "FontsRepaired",
	"OutputIntentAdded", "ColourSpacesAdded", "ForbiddenEntriesRemoved", "MetadataWritten", "MetadataRemoved"}

// String returns the kind's name, such as "FontsEmbedded".
func (k PDFAChangeKind) String() string {
	if k > 0 && int(k) < len(pdfaChangeNames) {
		return pdfaChangeNames[k]
	}
	return "Unknown"
}

// PDFAChange is one kind of repair and how often it was made.
type PDFAChange struct {
	Kind PDFAChangeKind
	// Count is the number of objects or entries changed.
	Count int
	// Description says what was done in words.
	Description string
}

// PDFAConversion is what a conversion did.
type PDFAConversion struct {
	// Changes lists the repairs by kind, in the order the kinds first occurred. A file that needed none has none.
	Changes []PDFAChange
	// Warnings lists changes a reader may notice: a stand-in font, a removed signature, a private-use mapping.
	Warnings []string
	// Profile names the flavour written, such as "PDF/A-2b".
	Profile string
}

// ConvertOption configures a conversion.
type ConvertOption interface {
	applyConvert(*convertConfig)
}

type convertOpt func(*convertConfig)

func (f convertOpt) applyConvert(c *convertConfig) { f(c) }

type convertConfig struct {
	opts        pdfaConfig
	provider    FontProvider
	substitute  bool
	unknown     bool
	removeForb  bool
	id          []byte
	password    string
	hasPassword bool
}

func newConvertConfig(opts []ConvertOption) convertConfig {
	c := convertConfig{substitute: true, unknown: true, removeForb: true}
	for _, o := range opts {
		if o != nil {
			o.applyConvert(&c)
		}
	}
	return c
}

// WithConvertTo sets the flavour: part 2 (the default) or 3, and level B (the default) or U. Level A is refused
// with ErrArgument: it needs a logical structure the converter does not invent, so tag the file first.
func WithConvertTo(part PDFAPart, level PDFAConformance) ConvertOption {
	return convertOpt(func(c *convertConfig) { c.opts.Part, c.opts.Conformance = part, level })
}

// WithConvertLanguage sets the /Lang written when the file has none.
func WithConvertLanguage(lang string) ConvertOption {
	return convertOpt(func(c *convertConfig) { c.opts.Language = lang })
}

// WithConvertPassword supplies the password of an encrypted input.
func WithConvertPassword(pw string) ConvertOption {
	return convertOpt(func(c *convertConfig) { c.password, c.hasPassword = pw, true })
}

// WithConvertFontProvider sets the provider the substitute fonts come from, instead of the document's or the
// registered ones.
func WithConvertFontProvider(p FontProvider) ConvertOption {
	return convertOpt(func(c *convertConfig) { c.provider = p })
}

// WithConvertSubstituteFonts says whether fonts without a program get a provider subset. The default is true.
func WithConvertSubstituteFonts(on bool) ConvertOption {
	return convertOpt(func(c *convertConfig) { c.substitute = on })
}

// WithConvertUnknownFonts says whether a non-symbolic font the provider does not know gets a sans, serif or
// monospace stand-in chosen by its descriptor flags. The default is true; it needs WithConvertSubstituteFonts.
func WithConvertUnknownFonts(on bool) ConvertOption {
	return convertOpt(func(c *convertConfig) { c.unknown = on })
}

// WithConvertRemoveForbidden says whether features PDF/A forbids (JavaScript and other actions, sound and movie
// annotations, hidden annotations, embedded files in part 2, transfer functions and the like) are removed.
// The default is true. When false they stay and the conversion is refused for them.
func WithConvertRemoveForbidden(on bool) ConvertOption {
	return convertOpt(func(c *convertConfig) { c.removeForb = on })
}

// WithConvertDocumentID sets the file identifier written, both strings. By default the file's own is kept, or a
// hash of the output is used for a file that had none.
func WithConvertDocumentID(id []byte) ConvertOption {
	return convertOpt(func(c *convertConfig) { c.id = append([]byte(nil), id...) })
}

// ConvertPDFA converts the PDF in src to PDF/A-2b (or what WithConvertTo says) and writes it to w. It repairs
// what it can without changing how the pages look (see PDFAConversion.Changes) and refuses the rest with a
// *PDFAError listing every reason, in which case nothing is written to w. An encrypted input needs
// WithConvertPassword unless its user password is empty. The converted file is checked with CheckPDFA, so the
// converter never writes a file that claims PDF/A and fails the library's own check; the library is still
// not a validator.
func ConvertPDFA(w io.Writer, src []byte, opts ...ConvertOption) (*PDFAConversion, error) {
	return ConvertPDFAContext(context.Background(), w, src, opts...)
}

// ConvertPDFAContext is ConvertPDFA with cancellation, checked between fonts, pages and objects. A cancelled
// conversion returns the context's error and writes nothing to w.
func ConvertPDFAContext(ctx context.Context, w io.Writer, src []byte, opts ...ConvertOption) (*PDFAConversion, error) {
	cfg, oo, err := convertSetup(opts)
	if err != nil {
		return nil, err
	}
	d, err := OpenBytes(src, oo...)
	if err != nil {
		return nil, err
	}
	defer d.Close()
	return d.convertPDFA(ctx, w, cfg)
}

// ConvertPDFAReader is ConvertPDFA reading from r, which has size bytes.
func ConvertPDFAReader(w io.Writer, r io.ReaderAt, size int64, opts ...ConvertOption) (*PDFAConversion, error) {
	return ConvertPDFAReaderContext(context.Background(), w, r, size, opts...)
}

// ConvertPDFAReaderContext is ConvertPDFAReader with cancellation, as ConvertPDFAContext has it.
func ConvertPDFAReaderContext(ctx context.Context, w io.Writer, r io.ReaderAt, size int64, opts ...ConvertOption) (*PDFAConversion, error) {
	cfg, oo, err := convertSetup(opts)
	if err != nil {
		return nil, err
	}
	d, err := Open(r, size, oo...)
	if err != nil {
		return nil, err
	}
	defer d.Close()
	return d.convertPDFA(ctx, w, cfg)
}

// convertSetup reads the options and the open options a conversion of a file needs.
func convertSetup(opts []ConvertOption) (convertConfig, []Option, error) {
	cfg := newConvertConfig(opts)
	if cfg.opts.Conformance == PDFAConformanceA {
		return cfg, nil, argErr("level A needs a logical structure the converter does not invent: tag the file first")
	}
	oo := []Option{WithEditing()}
	if cfg.hasPassword {
		oo = append(oo, WithPassword(cfg.password))
	}
	return cfg, oo, nil
}

// ConvertPDFAFile converts the file at src into dst. The output goes to a temporary file beside dst and is
// moved into place only when the conversion succeeded, so a refusal leaves an existing dst untouched.
func ConvertPDFAFile(dst, src string, opts ...ConvertOption) (*PDFAConversion, error) {
	return ConvertPDFAFileContext(context.Background(), dst, src, opts...)
}

// ConvertPDFAFileContext is ConvertPDFAFile with cancellation, as ConvertPDFAContext has it; a cancelled
// conversion leaves dst untouched.
func ConvertPDFAFileContext(ctx context.Context, dst, src string, opts ...ConvertOption) (*PDFAConversion, error) {
	data, err := os.ReadFile(src)
	if err != nil {
		return nil, err
	}
	return convertToFile(dst, func(w io.Writer) (*PDFAConversion, error) { return ConvertPDFAContext(ctx, w, data, opts...) })
}

func convertToFile(dst string, run func(io.Writer) (*PDFAConversion, error)) (*PDFAConversion, error) {
	tmp, err := os.CreateTemp(filepath.Dir(dst), ".pdfa-*")
	if err != nil {
		return nil, err
	}
	name := tmp.Name()
	res, err := run(tmp)
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(name)
		return nil, err
	}
	if err := os.Rename(name, dst); err != nil {
		os.Remove(name)
		return nil, err
	}
	return res, nil
}

// ConvertToPDFA converts this document, which must be editable (ErrNotEditable otherwise), and writes the
// result to w. The document is changed in memory by the repairs, as PreparePDFA changes it. See ConvertPDFA.
func (d *Document) ConvertToPDFA(w io.Writer, opts ...ConvertOption) (*PDFAConversion, error) {
	return d.ConvertToPDFAContext(context.Background(), w, opts...)
}

// ConvertToPDFAContext is ConvertToPDFA with cancellation, as ConvertPDFAContext has it. The repairs made
// before a cancellation stay in the document.
func (d *Document) ConvertToPDFAContext(ctx context.Context, w io.Writer, opts ...ConvertOption) (*PDFAConversion, error) {
	cfg := newConvertConfig(opts)
	if cfg.opts.Conformance == PDFAConformanceA {
		return nil, argErr("level A needs a logical structure the converter does not invent: tag the file first")
	}
	return d.convertPDFA(ctx, w, cfg)
}

// ConvertToPDFAFile is ConvertToPDFA writing to the file at path, through a temporary file as ConvertPDFAFile does.
func (d *Document) ConvertToPDFAFile(path string, opts ...ConvertOption) (*PDFAConversion, error) {
	return d.ConvertToPDFAFileContext(context.Background(), path, opts...)
}

// ConvertToPDFAFileContext is ConvertToPDFAFile with cancellation, as ConvertPDFAContext has it.
func (d *Document) ConvertToPDFAFileContext(ctx context.Context, path string, opts ...ConvertOption) (*PDFAConversion, error) {
	return convertToFile(path, func(w io.Writer) (*PDFAConversion, error) { return d.ConvertToPDFAContext(ctx, w, opts...) })
}

// converter holds the state of one conversion.
type converter struct {
	d     *Document
	ctx   context.Context
	cfg   convertConfig
	kinds map[PDFAChangeKind]*PDFAChange
	order []PDFAChangeKind
	warns []string
	ctxOf map[int][2]string
	nums  []int
}

func (cv *converter) change(k PDFAChangeKind, n int, desc string) {
	if n <= 0 {
		return
	}
	if c := cv.kinds[k]; c != nil {
		c.Count += n
		return
	}
	cv.kinds[k] = &PDFAChange{Kind: k, Count: n, Description: desc}
	cv.order = append(cv.order, k)
}

func (cv *converter) warn(format string, args ...any) {
	cv.warns = append(cv.warns, fmt.Sprintf(format, args...))
}

func (d *Document) convertPDFA(ctx context.Context, w io.Writer, cfg convertConfig) (*PDFAConversion, error) {
	if !d.Editable() {
		return nil, ErrNotEditable
	}
	o := cfg.opts
	cv := &converter{d: d, ctx: ctx, cfg: cfg, kinds: map[PDFAChangeKind]*PDFAChange{}}
	if d.Catalog() == nil {
		return nil, formatErr(-1, -1, "the file has no catalog")
	}
	ck := &pdfaCheck{d: d, ctx: ctx, o: o, kinds: map[string]int{}, seenObj: map[int]bool{}, seenAct: map[*Dict]bool{}, refCtx: map[int][2]string{}}
	cv.nums = ck.reach()
	cv.ctxOf = ck.refCtx
	enc := d.Encrypted()
	if enc {
		cv.change(ChangeEncryptionRemoved, 1, "the encryption was removed (PDF/A forbids it)")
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
		return nil, &PDFAError{Violations: vs}
	}
	so := []SaveOption{withPDFAConfig(pdfaConfig{Part: o.Part, Conformance: o.Conformance, Language: o.Language, NoLibraryFonts: true})}
	if enc {
		so = append(so, WithoutEncryption())
	}
	if len(cfg.id) > 0 {
		so = append(so, WithDocumentID(cfg.id))
	}
	if err := d.Save(w, so...); err != nil {
		return nil, err
	}
	res := &PDFAConversion{Warnings: cv.warns, Profile: o.name()}
	for _, k := range cv.order {
		res.Changes = append(res.Changes, *cv.kinds[k])
	}
	return res, nil
}
