package layout

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"math"
	"sync"
	"unicode/utf8"

	"recursiveai.org/go/onepdf"
	"recursiveai.org/go/onepdf/device"
	"recursiveai.org/go/onepdf/tag"
)

// PDFOption configures [Document.WritePDF] and [NewPDFTarget].
type PDFOption func(*pdfConfig)

type pdfConfig struct {
	title, author, subject, keywords, creator string
	language                                  string
	tagged                                    bool
	prefs                                     *onepdf.ViewerPreferences
	writer                                    []onepdf.WriterOption
	save                                      []onepdf.SaveOption
	saving                                    bool
}

func newPDFConfig(opts []PDFOption) pdfConfig {
	c := pdfConfig{tagged: true}
	for _, o := range opts {
		o(&c)
	}
	return c
}

// WithTitle sets the document title (/Info /Title). It is also what a PDF/UA
// save needs, and it makes the viewer show the title when the writer is given
// onepdf.WithWriterDisplayTitle.
func WithTitle(s string) PDFOption { return func(c *pdfConfig) { c.title = s } }

// WithAuthor sets /Info /Author.
func WithAuthor(s string) PDFOption { return func(c *pdfConfig) { c.author = s } }

// WithSubject sets /Info /Subject.
func WithSubject(s string) PDFOption { return func(c *pdfConfig) { c.subject = s } }

// WithKeywords sets /Info /Keywords.
func WithKeywords(s string) PDFOption { return func(c *pdfConfig) { c.keywords = s } }

// WithCreator sets /Info /Creator.
func WithCreator(s string) PDFOption { return func(c *pdfConfig) { c.creator = s } }

// WithLanguage sets the document language, a BCP 47 tag, written as the
// catalog's /Lang.
func WithLanguage(tag string) PDFOption { return func(c *pdfConfig) { c.language = tag } }

// WithViewerPreferences sets the catalog's viewer preferences. Preferences
// given through [WithWriterOptions] replace these. Print page ranges are
// checked against the page count when the file is finished. When the
// document has a title and the preferences do not say otherwise, the viewer
// is asked to show the title (/DisplayDocTitle), as ISO 14289-1 7.1 requires
// of tagged documents.
func WithViewerPreferences(p onepdf.ViewerPreferences) PDFOption {
	return func(c *pdfConfig) { c.prefs = &p }
}

// WithSaveOptions writes the document through the core library's save, so
// the options of [onepdf.Document.Save] apply to layout output: a PDF/A
// conformance save (pdfa.WithPDFA from package onepdf/pdfa), a PDF/UA one
// (pdfua.WithPDFUA from onepdf/pdfua), encryption ([onepdf.WithEncryption]),
// object streams and the version. A PDF/A or PDF/UA save needs the document to
// conform: give it a title with [WithTitle] and a language with [WithLanguage],
// alternate text for images, and embedded fonts (the layout fonts always are).
// The pages are laid out into memory first, opened as an editable
// [onepdf.Document] and saved with the options; the whole file is in memory
// while that happens, where a plain [Document.WritePDF] streams. A save that
// finds the document does not conform returns the core library's error and
// writes nothing. Calling it with no options still takes this route.
func WithSaveOptions(o ...onepdf.SaveOption) PDFOption {
	return func(c *pdfConfig) {
		c.saving = true
		c.save = append(c.save, o...)
	}
}

// WithWriterOptions passes options to the underlying [onepdf.DocumentWriter]:
// the document ID, compression, the cross-reference format, viewer
// preferences and limits.
func WithWriterOptions(o ...onepdf.WriterOption) PDFOption {
	return func(c *pdfConfig) { c.writer = append(c.writer, o...) }
}

// RasterImage is an uncompressed picture an [Image] element can carry as its
// Source. Samples are 8 bits per component, rows top to bottom, Alpha is one
// byte per pixel or nil.
type RasterImage struct {
	Width, Height int
	Color         onepdf.ImageColor
	Samples       []byte
	Alpha         []byte
}

// WritePDF lays the document out and writes it as a PDF to out. Each page is
// written as soon as it is laid out, so memory does not grow with the page
// count beyond the per-page bookkeeping (the page tree, outline and structure
// tree); a page that shows the document's page count is held back until the
// count is known.
//
// Fonts registered in [Document.Fonts] are embedded as subsets, shaped glyph
// by glyph, with /ToUnicode maps and /ActualText where a cluster cannot be
// expressed as a map. A font whose licence forbids embedding is an error.
// Image sources are []byte holding a JPEG or PNG file, [*onepdf.CreatedImage]
// or [RasterImage]. The returned diagnostics are the layout's notes, with the
// writer's.
//
// The output is the same bytes for the same document and options. The writer
// derives its document ID from the content unless onepdf.WithDocumentID
// is passed through [WithWriterOptions].
func (d *Document) WritePDF(out io.Writer, opts ...PDFOption) ([]Diagnostic, error) {
	return d.WritePDFContext(context.Background(), out, opts...)
}

// WritePDFContext is [Document.WritePDF] that stops when ctx is done: between
// pages and every few elements within one. It returns an error wrapping
// ctx.Err() and what was already written to out is not a complete file.
func (d *Document) WritePDFContext(ctx context.Context, out io.Writer, opts ...PDFOption) ([]Diagnostic, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	cfg := newPDFConfig(opts)
	if cfg.saving {
		doc, diags, err := d.PDFContext(ctx, opts...)
		if err != nil {
			return diags, err
		}
		return diags, doc.Save(out, cfg.save...)
	}
	w := onepdf.NewDocumentWriter(out, pdfWriterOptions(cfg)...)
	diags, err := d.RenderPDFContext(ctx, w, opts...)
	if err != nil {
		return diags, err
	}
	if err := w.Finish(); err != nil {
		return diags, err
	}
	return diags, nil
}

func pdfWriterOptions(cfg pdfConfig) []onepdf.WriterOption {
	var o []onepdf.WriterOption
	if cfg.language != "" {
		o = append(o, onepdf.WithWriterLanguage(cfg.language))
	}
	if cfg.title != "" {
		o = append(o, onepdf.WithWriterDisplayTitle())
	}
	if cfg.prefs != nil {
		o = append(o, onepdf.WithWriterViewerPreferences(*cfg.prefs))
	}
	return append(o, cfg.writer...)
}

// RenderPDF lays the document out and draws its pages on an open writer, so a
// caller can add pages of its own, images made by the writer or a bookmark
// tree around them. It does not call Finish.
func (d *Document) RenderPDF(w *onepdf.DocumentWriter, opts ...PDFOption) ([]Diagnostic, error) {
	return d.RenderPDFContext(context.Background(), w, opts...)
}

// RenderPDFContext is [Document.RenderPDF] that stops when ctx is done.
func (d *Document) RenderPDFContext(ctx context.Context, w *onepdf.DocumentWriter, opts ...PDFOption) ([]Diagnostic, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	cfg := newPDFConfig(opts)
	if d.Options.Untagged {
		cfg.tagged = false
	}
	t := NewPDFTarget(w, opts...)
	t.tagged = cfg.tagged
	diags, err := d.RenderContext(ctx, t)
	if err == nil {
		err = t.Close()
	}
	return diags, err
}

// PDFTarget is a [Target] that draws pages on a [onepdf.DocumentWriter].
// Make one with [NewPDFTarget], pass it to [Document.Render] and call Close
// when the last page is drawn.
type PDFTarget struct {
	w      *onepdf.DocumentWriter
	cfg    pdfConfig
	tagged bool
	err    error

	fonts  map[*FontFace]onepdf.CreatedFont
	images map[[32]byte]*onepdf.CreatedImage

	page   *onepdf.StreamPage
	height float64
	index  int
	canvas *pdfCanvas

	root   *onepdf.StructNode
	opened []openNode
	info   bool
	prevBM int
	bmLvl  int
	dests  map[string]bool

	// forms holds the drawings of page counts, one form for each distinct
	// drawing, filled when the counts are known.
	forms     map[string]*deferredForm
	formOrder []*deferredForm
}

// deferredForm is a form reserved for a drawing that shows a page count.
type deferredForm struct {
	form  *onepdf.FormXObject
	w, h  float64
	paint func(cv Canvas, total int, sections []int)
}

// NewPDFTarget returns a target that draws on w. The options set the
// document information and the language; the writer's own options are given
// to [onepdf.NewDocumentWriter].
func NewPDFTarget(w *onepdf.DocumentWriter, opts ...PDFOption) *PDFTarget {
	cfg := newPDFConfig(opts)
	return &PDFTarget{w: w, cfg: cfg, tagged: cfg.tagged,
		fonts: map[*FontFace]onepdf.CreatedFont{}, images: map[[32]byte]*onepdf.CreatedImage{},
		dests: map[string]bool{}}
}

func (t *PDFTarget) fail(err error) {
	if err != nil && t.err == nil {
		t.err = err
	}
}

func (t *PDFTarget) setInfo() {
	if t.info {
		return
	}
	t.info = true
	for _, kv := range [][2]string{{"Title", t.cfg.title}, {"Author", t.cfg.author}, {"Subject", t.cfg.subject},
		{"Keywords", t.cfg.keywords}, {"Creator", t.cfg.creator}} {
		if kv[1] != "" {
			t.fail(t.w.SetInfo(kv[0], kv[1]))
		}
	}
}

// BeginPage implements [Target].
func (t *PDFTarget) BeginPage(p PageInfo) Canvas {
	t.setInfo()
	if t.err != nil {
		return CanvasBase{}
	}
	var sp *onepdf.StreamPage
	var err error
	ox, oy := 0.0, 0.0
	if pr := p.Print; pr != nil {
		sp, ox, oy, err = t.printPage(p, pr)
	} else {
		sp, err = t.w.BeginPage(p.Width, p.Height, 0)
	}
	if err != nil {
		t.fail(err)
		return CanvasBase{}
	}
	t.page, t.height, t.index = sp, p.Height, p.Index
	if p.LabelStart || p.Index == 0 && (p.NumberStyle != Decimal || p.LabelPrefix != "" || p.StartNumber > 1) {
		st := onepdf.LabelDecimal
		switch p.NumberStyle {
		case LowerAlpha:
			st = onepdf.LabelLowerAlpha
		case UpperAlpha:
			st = onepdf.LabelUpperAlpha
		case LowerRoman:
			st = onepdf.LabelLowerRoman
		case UpperRoman:
			st = onepdf.LabelUpperRoman
		}
		start := p.StartNumber
		if start < 1 {
			start = p.Number
		}
		t.fail(t.w.AddPageLabelRange(p.Index, st, p.LabelPrefix, start))
	}
	t.canvas = &pdfCanvas{t: t, p: sp, h: p.Height, ox: ox, oy: oy}
	if ox != 0 || oy != 0 {
		// Everything is drawn relative to the trim box.
		sp.Save()
		sp.Transform(device.Matrix{A: 1, D: 1, E: ox, F: oy})
	}
	return t.canvas
}

// EndPage implements [Target].
func (t *PDFTarget) EndPage() error {
	if t.page == nil {
		return t.err
	}
	t.canvas.closeContent()
	if t.canvas.ox != 0 || t.canvas.oy != 0 {
		t.canvas.p.Restore()
	}
	if err := t.canvas.p.Err(); err != nil {
		t.fail(err)
	}
	if t.err == nil {
		t.fail(t.page.Commit())
	}
	t.page, t.canvas = nil, nil
	return t.err
}

// SetCounts implements [DeferredTarget]: it fills the forms that were reserved
// for page counts, drawing each with the counts of the finished document. Call
// it, or draw through [Document.Render], before Close and before finishing the
// writer.
func (t *PDFTarget) SetCounts(total int, sections []int) error {
	for _, df := range t.formOrder {
		fc, err := t.w.BeginReservedForm(df.form)
		if err != nil {
			t.fail(err)
			continue
		}
		cv := &formCanvas{t: t, b: fc.ContentBuilder, h: df.h}
		df.paint(cv, total, sections)
		if _, err := fc.Commit(); err != nil {
			t.fail(err)
		}
	}
	t.forms, t.formOrder = nil, nil
	return t.err
}

// formCanvas draws the text of a deferred drawing into a form: glyph runs and
// the state around them are all a page count needs.
type formCanvas struct {
	CanvasBase
	t *PDFTarget
	b *onepdf.ContentBuilder
	h float64
}

func (c *formCanvas) GlyphRun(r *GlyphRun) {
	if len(r.Glyphs) == 0 || r.Size <= 0 || r.Font == nil {
		return
	}
	f, err := c.t.font(r.Font)
	if err != nil {
		c.t.fail(err)
		return
	}
	showGlyphRun(c.b, c.h, r, f)
}

func (c *formCanvas) Save()    { c.b.Save() }
func (c *formCanvas) Restore() { c.b.Restore() }
func (c *formCanvas) Concat(m device.Matrix) {
	flip := device.Matrix{A: 1, D: -1, F: c.h}
	n := flip.Mul(m).Mul(flip)
	c.b.Transform(n)
}

// Deferred implements [DeferredCanvas]: the box shows a form that is filled
// by [PDFTarget.SetCounts], shared by every box with the same key.
func (c *pdfCanvas) Deferred(key string, r Frame, paint func(cv Canvas, total int, sections []int)) {
	df := c.t.forms[key]
	if df == nil {
		form, err := c.t.w.ReserveForm(onepdf.Rect{X1: r.W, Y1: r.H})
		if err != nil {
			c.t.fail(err)
			return
		}
		df = &deferredForm{form: form, w: r.W, h: r.H, paint: paint}
		if c.t.forms == nil {
			c.t.forms = map[string]*deferredForm{}
		}
		c.t.forms[key] = df
		c.t.formOrder = append(c.t.formOrder, df)
	}
	c.ensure()
	c.p.Save()
	c.p.Transform(device.Matrix{A: 1, D: 1, E: r.X, F: c.y(r.Y + r.H)})
	c.p.DrawForm(df.form)
	c.p.Restore()
}

// openNode is a structure element begun and not yet written. A tag finds its
// own through Tag.slot, so no map is searched per tag.
type openNode struct {
	n    *onepdf.StructNode
	done bool
}

// endNode writes a finished structure element.
func (t *PDFTarget) endNode(tag *Tag, n *onepdf.StructNode) {
	if tag.owner != t || tag.slot == 0 {
		return
	}
	o := &t.opened[tag.slot-1]
	if o.n != n || o.done {
		return
	}
	o.done = true
	tag.slot = 0
	t.fail(t.w.EndStructureElementFor(n))
}

// Close ends the structure elements still open. Call it after the last page
// and before finishing the writer.
func (t *PDFTarget) Close() error {
	for i := range t.opened {
		if t.opened[i].done {
			continue
		}
		if err := t.w.EndStructureElementFor(t.opened[i].n); err != nil {
			t.fail(err)
		}
	}
	t.opened = nil
	if t.root != nil {
		t.fail(t.w.EndStructureElementFor(t.root))
		t.root = nil
	}
	return t.err
}

// font returns the writer's font for a face, embedding it on first use.
func (t *PDFTarget) font(f *FontFace) (onepdf.CreatedFont, error) {
	if cf, ok := t.fonts[f]; ok {
		return cf, nil
	}
	if f.Standard != "" {
		sf, err := onepdf.ParseStandardFont(f.Standard)
		if err != nil {
			return nil, err
		}
		cf, err := t.w.AddStandardFont(sf)
		if err != nil {
			return nil, err
		}
		t.fonts[f] = cf
		return cf, nil
	}
	file, err := onepdf.OpenFontFile(f.Data, f.Index)
	if err != nil {
		return nil, err
	}
	cf, err := t.w.AddFont(file)
	if err != nil {
		return nil, err
	}
	t.fonts[f] = cf
	return cf, nil
}

func (t *PDFTarget) image(src any) (*onepdf.CreatedImage, error) {
	switch s := src.(type) {
	case *onepdf.CreatedImage:
		return s, nil
	case RasterImage:
		return t.w.AddRawImage(s.Width, s.Height, s.Color, s.Samples, s.Alpha)
	case []byte:
		key := sha256.Sum256(s)
		if im, ok := t.images[key]; ok {
			return im, nil
		}
		var im *onepdf.CreatedImage
		var err error
		switch {
		case len(s) > 8 && string(s[1:4]) == "PNG":
			im, err = t.w.AddPNGImage(s)
		default:
			im, err = t.w.AddJPEGImage(s)
		}
		if err != nil {
			return nil, err
		}
		t.images[key] = im
		return im, nil
	}
	return nil, fmt.Errorf("%w: image source of type %T", ErrInvalid, src)
}

// structNode returns the element of a tag, creating it under the element of
// the enclosing tag on first use.
func (t *PDFTarget) structNode(tg *Tag, parent *onepdf.StructNode) *onepdf.StructNode {
	if tg.owner == t && tg.slot > 0 {
		if o := &t.opened[tg.slot-1]; !o.done {
			return o.n
		}
	}
	if t.root == nil {
		r, err := t.w.BeginStructureElement("Document", onepdf.StructureOptions{})
		if err != nil {
			t.fail(err)
			return nil
		}
		t.root = r
	}
	if parent == nil {
		parent = t.root
	}
	o := onepdf.StructureOptions{Alt: tg.Alt, Lang: tg.Lang}
	if o.Lang == t.cfg.language {
		o.Lang = "" // inherited from the catalog
	}
	switch tg.Role {
	case tag.TH:
		o.Attributes = onepdf.TableHeaderAttributes(tg.Scope, tg.ColSpan, tg.RowSpan)
	case tag.L:
		if tg.ListNumbering != "" {
			o.Attributes = onepdf.ListAttributes(tg.ListNumbering)
		}
	case tag.TD:
		if tg.ColSpan > 1 || tg.RowSpan > 1 {
			o.Attributes = onepdf.TableAttributes(tg.ColSpan, tg.RowSpan)
		}
	}
	n, err := t.w.BeginStructureElementUnder(parent, tg.Role.String(), o)
	if err != nil {
		t.fail(err)
		return nil
	}
	t.opened = append(t.opened, openNode{n: n})
	tg.owner, tg.slot = t, len(t.opened)
	return n
}

// ---- the canvas ------------------------------------------------------------------------------------------

type mcKind uint8

const (
	mcNone mcKind = iota
	mcArtifact
	mcTag
)

type pdfCanvas struct {
	t *PDFTarget
	p *onepdf.StreamPage
	h float64
	// ox and oy are where the trim box starts in the media box, for what is
	// not drawn through the content stream (links, destinations).
	ox, oy float64

	tags   []*Tag
	nodes  []*onepdf.StructNode
	art    []ArtifactKind
	open   mcKind
	openAK ArtifactKind
	openN  *onepdf.StructNode
	depth  int
	// final is set by the node being drawn: its tag has no content on a later page.
	final bool
}

func (c *pdfCanvas) y(v float64) float64 { return c.h - v }

// closeContent ends the open marked-content sequence.
func (c *pdfCanvas) closeContent() {
	if c.open != mcNone {
		c.p.EndMarkedContent()
		c.open = mcNone
		c.openN = nil
	}
}

// ensure opens the marked-content sequence the next painting belongs to: the
// innermost tag's, or an artifact's.
func (c *pdfCanvas) ensure() {
	if !c.t.tagged {
		return
	}
	var want mcKind
	var ak ArtifactKind
	var node *onepdf.StructNode
	switch {
	case len(c.art) > 0:
		want, ak = mcArtifact, c.art[len(c.art)-1]
	case len(c.nodes) > 0 && c.nodes[len(c.nodes)-1] != nil:
		want, node = mcTag, c.nodes[len(c.nodes)-1]
	default:
		want = mcArtifact
	}
	if c.open == want && c.openAK == ak && c.openN == node {
		return
	}
	c.closeContent()
	switch want {
	case mcArtifact:
		kind := onepdf.ArtifactLayout
		sub := onepdf.ArtifactSubtypeNone
		switch ak {
		case ArtifactPagination:
			kind = onepdf.ArtifactPagination
		case ArtifactBackground:
			kind = onepdf.ArtifactBackground
		}
		c.p.BeginArtifact(kind, sub, nil)
	case mcTag:
		if _, err := c.p.BeginTaggedContent(node, ""); err != nil {
			c.t.fail(err)
		}
	}
	c.open, c.openAK, c.openN = want, ak, node
}

// GlyphRun implements [Canvas].
func (c *pdfCanvas) GlyphRun(r *GlyphRun) {
	if len(r.Glyphs) == 0 || r.Size <= 0 || r.Font == nil {
		return
	}
	f, err := c.t.font(r.Font)
	if err != nil {
		c.t.fail(err)
		return
	}
	c.ensure()
	showGlyphRun(c.p.ContentBuilder, c.h, r, f)
}

// plainRun draws a line simpleText placed: ASCII text, one glyph for each byte, no offsets,
// no standard font. It writes what GlyphRun would for the same line, without building the
// glyph and cluster records that carry the same facts to showGlyphRun.
func (c *pdfCanvas) plainRun(s *simpleLine, x, y float64) {
	f, err := c.t.font(s.face)
	if err != nil {
		c.t.fail(err)
		return
	}
	c.ensure()
	sc := showPool.Get().(*showScratch)
	n := len(s.glyphs)
	if cap(sc.gl) < n {
		sc.gl = make([]onepdf.ShapedGlyph, n, n+n/4)
	}
	gl := sc.gl[:n]
	k := 1000 / s.size
	for i := range s.glyphs {
		g := &s.glyphs[i]
		// The pen of a simple line is the running sum of the advances, so every offset is zero.
		gl[i] = onepdf.ShapedGlyph{GID: int(g.id), Cluster: i, Advance: float64(g.adv) * k}
	}
	p := c.p.ContentBuilder
	p.SetFont(f, s.size)
	p.SetFillRGB(unit(s.color.R), unit(s.color.G), unit(s.color.B))
	p.ShowGlyphRun(x, (c.h - y), gl, s.text)
	showPool.Put(sc)
}

// showScratch holds the glyph and offset arrays a run is converted through; the writer
// keeps neither, so one set serves every run.
type showScratch struct {
	gl  []onepdf.ShapedGlyph
	u16 []int
}

var showPool = sync.Pool{New: func() any { return new(showScratch) }}

// showGlyphRun shows a run of glyphs on a content builder whose page is h
// points high (the engine's coordinates have y down).
func showGlyphRun(p *onepdf.ContentBuilder, h float64, r *GlyphRun, f onepdf.CreatedFont) {
	if r.Font.Standard != "" {
		standardRun(p, h, r, f)
		return
	}
	sc := showPool.Get().(*showScratch)
	defer showPool.Put(sc)
	if cap(sc.gl) < len(r.Glyphs) {
		sc.gl = make([]onepdf.ShapedGlyph, len(r.Glyphs), len(r.Glyphs)+len(r.Glyphs)/4)
	}
	gl := sc.gl[:len(r.Glyphs)]
	for i, g := range r.Glyphs {
		gl[i] = onepdf.ShapedGlyph{GID: int(g.ID)}
	}
	// Cluster indexes are UTF-16 offsets into the text. In ASCII text, the usual case, a
	// byte offset is already one.
	ascii := true
	for i := 0; i < len(r.Text); i++ {
		if r.Text[i] >= 0x80 {
			ascii = false
			break
		}
	}
	var u16 []int
	n := len(r.Text)
	if !ascii {
		if cap(sc.u16) < len(r.Text)+1 {
			sc.u16 = make([]int, len(r.Text)+1, len(r.Text)+1+len(r.Text)/4)
		}
		u16 = sc.u16[:len(r.Text)+1]
		n = 0
		for i, ch := range r.Text {
			u16[i] = n
			if ch >= 0x10000 {
				n += 2
			} else {
				n++
			}
			for j := i + 1; j < len(r.Text) && !utf8.RuneStart(r.Text[j]); j++ {
				u16[j] = n
			}
		}
		u16[len(r.Text)] = n
	}
	for _, cl := range r.Clusters {
		start := 0
		if cl.TextStart >= 0 && cl.TextStart <= len(r.Text) {
			start = cl.TextStart
			if !ascii {
				start = u16[cl.TextStart]
			}
		}
		if n > 0 && start >= n {
			start = n - 1
		}
		for k := cl.GlyphStart; k < cl.GlyphEnd && k < len(gl); k++ {
			gl[k].Cluster = start
		}
	}
	k := 1000 / r.Size
	pen := r.Glyphs[0].X
	for i, g := range r.Glyphs {
		gl[i].DX = float64(g.X-pen) * k
		gl[i].DY = -float64(g.Y) * k
		gl[i].Advance = float64(g.Advance) * k
		pen += g.Advance
	}
	p.SetFont(f, r.Size)
	p.SetFillRGB(unit(r.Color.R), unit(r.Color.G), unit(r.Color.B))
	if r.Layer {
		// A further colour layer repeats glyphs already shown; it adds no text.
		p.BeginSpan(onepdf.SpanOptions{NoText: true})
		defer p.EndMarkedContent()
	}
	p.ShowGlyphRun(r.Glyphs[0].X, (h - r.Y), gl, r.Text)
}

func unit(v uint8) float64 { return float64(v) / 255 }

func (c *pdfCanvas) rect(r Frame) {
	c.p.Rectangle(r.X, c.y(r.Y+r.H), r.W, r.H)
}

const kappa = 0.5522847498307936

// roundedPath builds a rounded rectangle in PDF coordinates on the page.
func (c *pdfCanvas) roundedPath(r Frame, rad float64) {
	rad = max(0, min(rad, min(r.W, r.H)/2))
	if rad == 0 {
		c.rect(r)
		return
	}
	x0, x1 := r.X, r.X+r.W
	y0, y1 := c.y(r.Y+r.H), c.y(r.Y)
	k := float64(rad * kappa)
	c.p.MoveTo(x0+rad, y0)
	c.p.LineTo(x1-rad, y0)
	c.p.CurveTo(x1-rad+k, y0, x1, y0+rad-k, x1, y0+rad)
	c.p.LineTo(x1, y1-rad)
	c.p.CurveTo(x1, y1-rad+k, x1-rad+k, y1, x1-rad, y1)
	c.p.LineTo(x0+rad, y1)
	c.p.CurveTo(x0+rad-k, y1, x0, y1-rad+k, x0, y1-rad)
	c.p.LineTo(x0, y0+rad)
	c.p.CurveTo(x0, y0+rad-k, x0+rad-k, y0, x0+rad, y0)
	c.p.ClosePath()
}

func (c *pdfCanvas) fillColor(col Color) {
	c.p.SetFillRGB(unit(col.R), unit(col.G), unit(col.B))
}

func (c *pdfCanvas) strokeColor(col Color) {
	c.p.SetStrokeRGB(unit(col.R), unit(col.G), unit(col.B))
}

// FillRect implements [Canvas].
func (c *pdfCanvas) FillRect(r Frame, col Color) {
	c.ensure()
	c.fillColor(col)
	c.rect(r)
	c.p.Fill(device.NonZero)
}

// FillRoundedRect implements [Canvas].
func (c *pdfCanvas) FillRoundedRect(r Frame, rad float64, col Color) {
	c.ensure()
	c.fillColor(col)
	c.roundedPath(r, rad)
	c.p.Fill(device.NonZero)
}

// StrokeRoundedRect implements [Canvas].
func (c *pdfCanvas) StrokeRoundedRect(r Frame, rad, width float64, col Color) {
	c.ensure()
	c.strokeColor(col)
	c.p.SetLineWidth(width)
	hw := float64(width / 2)
	in := Frame{X: r.X + hw, Y: r.Y + hw, W: r.W - width, H: r.H - width}
	if in.W <= 0 || in.H <= 0 {
		return
	}
	c.roundedPath(in, max(0, rad-hw))
	c.p.Stroke()
}

// FillGradient implements [Canvas].
func (c *pdfCanvas) FillGradient(r Frame, rad float64, g *Gradient) {
	if err := g.Validate(); err != nil {
		c.t.fail(err)
		return
	}
	stops := make([]onepdf.GradientStop, len(g.Stops))
	for i, s := range g.Stops {
		col := onepdf.RGBColor(unit(s.Color.R), unit(s.Color.G), unit(s.Color.B))
		switch {
		case s.Gray != nil:
			col = onepdf.GrayColor(*s.Gray)
		case s.CMYK != nil:
			col = onepdf.CMYKColor(s.CMYK[0], s.CMYK[1], s.CMYK[2], s.CMYK[3])
		}
		stops[i] = onepdf.GradientStop{Position: s.Pos, Color: col}
	}
	var pg *onepdf.Gradient
	var err error
	ext := onepdf.WithGradientExtend(true, true)
	x0, y0, x1, y1 := g.Axis(r.W, r.H)
	if g.Kind == GradientRadial {
		px, py := r.X+x0, r.Y+y0
		pg, err = onepdf.NewRadialGradient(px, c.y(py), 0, px, c.y(py), x1, stops, ext)
	} else {
		pg, err = onepdf.NewAxialGradient(r.X+x0, c.y(r.Y+y0), r.X+x1, c.y(r.Y+y1), stops, ext)
	}
	if err != nil {
		c.t.fail(err)
		return
	}
	c.ensure()
	c.p.Save()
	c.roundedPath(r, rad)
	c.p.Clip(device.NonZero)
	c.p.PaintGradient(pg)
	c.p.Restore()
}

// DrawPath implements [Canvas].
func (c *pdfCanvas) DrawPath(p *device.Path, s *PathStyle) {
	if p == nil || s == nil || len(p.Verbs) == 0 || (s.Fill == nil && s.Stroke == nil) {
		return
	}
	c.ensure()
	if s.Fill != nil {
		c.fillColor(*s.Fill)
	}
	if s.Stroke != nil {
		c.strokeColor(*s.Stroke)
		c.p.SetLineWidth(s.Width)
		c.p.SetLineCap(s.Cap)
		c.p.SetLineJoin(s.Join)
		if s.MiterLimit > 0 {
			c.p.SetMiterLimit(s.MiterLimit)
		}
		if len(s.Dash) > 0 {
			c.p.SetDash(s.Dash, s.DashPhase)
		}
	}
	c.pathOps(p)
	switch {
	case s.Fill != nil && s.Stroke != nil && s.EvenOdd:
		c.p.FillStroke(device.EvenOdd)
	case s.Fill != nil && s.Stroke != nil:
		c.p.FillStroke(device.NonZero)
	case s.Fill != nil && s.EvenOdd:
		c.p.Fill(device.EvenOdd)
	case s.Fill != nil:
		c.p.Fill(device.NonZero)
	default:
		c.p.Stroke()
	}
}

func (c *pdfCanvas) pathOps(p *device.Path) {
	pi := 0
	for _, v := range p.Verbs {
		if pi+v.Points() > len(p.Points) {
			return // a hand-built path with too few points
		}
		switch v {
		case device.VerbMove:
			c.p.MoveTo(p.Points[pi].X, c.y(p.Points[pi].Y))
		case device.VerbLine:
			c.p.LineTo(p.Points[pi].X, c.y(p.Points[pi].Y))
		case device.VerbCubic:
			c.p.CurveTo(p.Points[pi].X, c.y(p.Points[pi].Y), p.Points[pi+1].X, c.y(p.Points[pi+1].Y), p.Points[pi+2].X, c.y(p.Points[pi+2].Y))
		case device.VerbClose:
			c.p.ClosePath()
		}
		pi += v.Points()
	}
}

// ClipPath implements [Canvas].
func (c *pdfCanvas) ClipPath(p *device.Path, evenOdd bool) {
	if p == nil || len(p.Verbs) == 0 {
		return
	}
	c.closeContent()
	c.pathOps(p)
	if evenOdd {
		c.p.Clip(device.EvenOdd)
	} else {
		c.p.Clip(device.NonZero)
	}
}

// Line implements [Canvas].
func (c *pdfCanvas) Line(x0, y0, x1, y1, width float64, col Color, style LineStyle) {
	c.ensure()
	c.strokeColor(col)
	c.p.SetLineWidth(width)
	c.p.SetLineCap(onepdf.CapButt)
	switch style {
	case Dashed:
		c.p.SetDash([]float64{float64(3 * width), float64(3 * width)}, 0)
	case Dotted:
		c.p.SetDash([]float64{width, float64(2 * width)}, 0)
	default:
		c.p.SetDash(nil, 0)
	}
	c.p.MoveTo(x0, c.y(y0))
	c.p.LineTo(x1, c.y(y1))
	c.p.Stroke()
}

// Image implements [Canvas].
func (c *pdfCanvas) Image(src any, r Frame) {
	im, err := c.t.image(src)
	if err != nil {
		c.t.fail(err)
		return
	}
	c.ensure()
	c.p.DrawImage(im, r.X, c.y(r.Y+r.H), r.W, r.H)
}

// Save implements [Canvas].
func (c *pdfCanvas) Save() {
	c.closeContent()
	c.p.Save()
	c.depth++
}

// Restore implements [Canvas].
func (c *pdfCanvas) Restore() {
	c.closeContent()
	if c.depth > 0 {
		c.p.Restore()
		c.depth--
	}
}

// Concat implements [Canvas]. The matrix is in the engine's y-down page
// coordinates; the content stream has y up, so it is conjugated with the flip.
func (c *pdfCanvas) Concat(m device.Matrix) {
	c.closeContent()
	flip := device.Matrix{A: 1, D: -1, F: c.h}
	n := flip.Mul(m).Mul(flip)
	c.p.Transform(n)
}

// ClipRect implements [Canvas].
func (c *pdfCanvas) ClipRect(r Frame) {
	c.closeContent()
	c.rect(r)
	c.p.Clip(device.NonZero)
}

// ClipRoundedRect implements [Canvas].
func (c *pdfCanvas) ClipRoundedRect(r Frame, rad float64) {
	c.closeContent()
	c.roundedPath(r, rad)
	c.p.Clip(device.NonZero)
}

// SetOpacity implements [Canvas].
func (c *pdfCanvas) SetOpacity(a float64) {
	c.closeContent()
	c.p.SetOpacity(a)
}

// BeginTag implements [Canvas].
func (c *pdfCanvas) BeginTag(t *Tag) {
	if !c.t.tagged {
		return
	}
	c.closeContent()
	var parent *onepdf.StructNode
	for i := len(c.nodes) - 1; i >= 0; i-- {
		if c.nodes[i] != nil {
			parent = c.nodes[i]
			break
		}
	}
	c.tags = append(c.tags, t)
	c.nodes = append(c.nodes, c.t.structNode(t, parent))
}

// EndTag implements [Canvas].
func (c *pdfCanvas) EndTag() {
	if !c.t.tagged || len(c.tags) == 0 {
		return
	}
	c.closeContent()
	tag, node := c.tags[len(c.tags)-1], c.nodes[len(c.nodes)-1]
	c.tags = c.tags[:len(c.tags)-1]
	c.nodes = c.nodes[:len(c.nodes)-1]
	final := c.final
	c.final = false
	if final && node != nil {
		// No later page has content of this element: write it now, so the
		// writer does not hold the tree of the whole document.
		c.t.endNode(tag, node)
	}
}

// BeginArtifact implements [Canvas].
func (c *pdfCanvas) BeginArtifact(k ArtifactKind) {
	if !c.t.tagged {
		return
	}
	c.closeContent()
	c.art = append(c.art, k)
}

// EndArtifact implements [Canvas].
func (c *pdfCanvas) EndArtifact() {
	if !c.t.tagged || len(c.art) == 0 {
		return
	}
	c.closeContent()
	c.art = c.art[:len(c.art)-1]
}

// Link implements [Canvas]. A tagged link gets a Link structure element with
// an object reference to the annotation (ISO 32000-2 14.7.4.3), under the
// element the link lies in.
func (c *pdfCanvas) Link(r Frame, l Link) {
	area := onepdf.NewRect(r.X+c.ox, c.y(r.Y+r.H)+c.oy, r.X+r.W+c.ox, c.y(r.Y)+c.oy)
	var elem *onepdf.StructNode
	if c.t.tagged && len(c.art) == 0 {
		if n := len(c.tags); n > 0 && c.tags[n-1].Role == tag.Link && c.nodes[n-1] != nil {
			// A Linked element made this Link; the annotation joins it.
			elem = c.nodes[n-1]
		}
		var parent *onepdf.StructNode
		for i := len(c.nodes) - 1; i >= 0; i-- {
			if c.nodes[i] != nil {
				parent = c.nodes[i]
				break
			}
		}
		if parent == nil {
			parent = c.t.root
		}
		if parent != nil && elem == nil {
			n, err := c.t.w.BeginStructureElementUnder(parent, "Link", onepdf.StructureOptions{})
			if err == nil {
				elem = n
				c.t.opened = append(c.t.opened, openNode{n: n})
			}
		}
	}
	var err error
	if l.URI != "" {
		err = c.p.AddLink(area, encodeURI(l.URI), elem, l.Contents)
	} else {
		err = c.p.AddLinkToDestination(area, l.Anchor, elem, l.Contents)
	}
	c.t.fail(err)
}

// Anchor implements [Canvas]. A name used twice keeps its first place.
func (c *pdfCanvas) Anchor(name string, x, y float64) {
	if c.t.dests[name] || name == "" {
		return
	}
	c.t.dests[name] = true
	c.t.fail(c.t.w.AddNamedDestination(name, c.t.index, max(c.y(y)+c.oy, 0.01)))
}

// Bookmark implements [Canvas]. Levels start at 1 and may rise by one at a
// time; a deeper entry is placed one level below the one before it.
func (c *pdfCanvas) Bookmark(title string, level int, x, y float64) {
	lvl := max(level-1, 0)
	if c.t.prevBM == 0 {
		lvl = 0
	} else if lvl > c.t.bmLvl+1 {
		lvl = c.t.bmLvl + 1
	}
	if err := c.t.w.AddBookmark(title, lvl, c.t.index, max(c.y(y)+c.oy, 0.01)); err != nil && !errors.Is(err, onepdf.ErrArgument) {
		c.t.fail(err)
		return
	}
	if c.t.tagged {
		// A heading's outline entry also names its structure element, which
		// PDF/UA-2 turns into a structure destination (ISO 14289-2 8.8).
		for i := len(c.nodes) - 1; i >= 0; i-- {
			if c.nodes[i] != nil {
				c.t.fail(c.t.w.SetBookmarkElement(c.t.prevBM, c.nodes[i]))
				break
			}
		}
	}
	c.t.prevBM++
	c.t.bmLvl = lvl
}

// standardRun shows a run set in a standard font. The font is not embedded,
// so the text itself is shown, at the glyph positions of the layout: as one
// string when the font's own widths agree with them, otherwise cluster by
// cluster.
func standardRun(p *onepdf.ContentBuilder, h float64, r *GlyphRun, f onepdf.CreatedFont) {
	p.SetFont(f, r.Size)
	p.SetFillRGB(unit(r.Color.R), unit(r.Color.G), unit(r.Color.B))
	if r.Layer || r.Text == "" {
		return
	}
	last := r.Glyphs[len(r.Glyphs)-1]
	if math.Abs(f.MeasureText(r.Text, r.Size)-(last.X+last.Advance-r.Glyphs[0].X)) < 0.02 {
		p.DrawText(r.Text, r.Glyphs[0].X, (h - r.Y))
		return
	}
	for _, cl := range r.Clusters {
		if cl.GlyphStart < len(r.Glyphs) && cl.TextStart <= cl.TextEnd && cl.TextEnd <= len(r.Text) {
			p.DrawText(r.Text[cl.TextStart:cl.TextEnd], r.Glyphs[cl.GlyphStart].X, (h - r.Y))
		}
	}
}

// printPage begins a page with bleed, slug, marks and the boxes of pr, and
// returns where the trim box starts in the media box.
func (t *PDFTarget) printPage(p PageInfo, pr *Print) (sp *onepdf.StreamPage, ox, oy float64, err error) {
	bleed := onepdf.PrintMargins{Left: pr.Bleed.Left, Bottom: pr.Bleed.Bottom, Right: pr.Bleed.Right, Top: pr.Bleed.Top}
	slug := onepdf.PrintMargins{Left: pr.Slug.Left, Bottom: pr.Slug.Bottom, Right: pr.Slug.Right, Top: pr.Slug.Top}
	sp, err = t.w.BeginPrintPage(p.Width, p.Height, onepdf.PrintSetup{Bleed: bleed, Slug: slug, Marks: pr.Marks})
	if err != nil {
		return nil, 0, 0, err
	}
	ox, oy = slug.Left+bleed.Left, slug.Bottom+bleed.Bottom
	box := func(r *onepdf.Rect, set func(onepdf.Rect) error) {
		if r != nil && err == nil {
			err = set(onepdf.Rect{X0: r.X0 + ox, Y0: r.Y0 + oy, X1: r.X1 + ox, Y1: r.Y1 + oy})
		}
	}
	box(pr.CropBox, sp.SetCropBox)
	box(pr.ArtBox, sp.SetArtBox)
	for _, bc := range []struct {
		c   *onepdf.BoxColor
		box onepdf.PageBox
	}{{pr.CropColor, onepdf.CropBox}, {pr.BleedColor, onepdf.BleedBox}, {pr.TrimColor, onepdf.TrimBox}, {pr.ArtColor, onepdf.ArtBox}} {
		if bc.c == nil || err != nil {
			continue
		}
		w := bc.c.LineWidth
		if w == 0 {
			w = 1
		}
		c := *bc.c
		c.R, c.G, c.B, c.LineWidth = min(max(c.R, 0), 1), min(max(c.G, 0), 1), min(max(c.B, 0), 1), w
		if len(c.Dash) > 0 {
			c.Style = onepdf.BoxDashed
		}
		err = sp.SetBoxColor(bc.box, c)
	}
	return sp, ox, oy, err
}

// PDF lays the document out and returns it as an editable core document, for
// what only the core can do to a finished file: signing, a conformance save,
// encryption, page operations. It is the same file [Document.WritePDF] writes.
func (d *Document) PDF(opts ...PDFOption) (*onepdf.Document, []Diagnostic, error) {
	return d.PDFContext(context.Background(), opts...)
}

// PDFContext is [Document.PDF] that stops when ctx is done.
func (d *Document) PDFContext(ctx context.Context, opts ...PDFOption) (*onepdf.Document, []Diagnostic, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	cfg := newPDFConfig(opts)
	var buf bytes.Buffer
	w := onepdf.NewDocumentWriter(&buf, pdfWriterOptions(cfg)...)
	diags, err := d.RenderPDFContext(ctx, w, opts...)
	if err == nil {
		err = w.Finish()
	}
	if err != nil {
		return nil, diags, err
	}
	doc, err := onepdf.OpenBytes(buf.Bytes(), onepdf.WithEditing())
	return doc, diags, err
}

// AppendToDocument lays the document out and adds its pages to the end of an
// existing editable document. The pages come in as an import does: fonts and
// images are copied and the target's own viewer preferences and metadata
// are left alone. The pages are not tagged: the target has no structure tree
// of the document's to extend.
func (d *Document) AppendToDocument(target *onepdf.Document, opts ...PDFOption) ([]Diagnostic, error) {
	src, diags, err := d.PDF(append(opts[:len(opts):len(opts)], untagged)...)
	if err != nil {
		return diags, err
	}
	n := src.PageCount()
	idx := make([]int, n)
	for i := range idx {
		idx[i] = i
	}
	return diags, target.ImportPages(src, idx)
}

// encodeURI percent-encodes what a URI may not hold: bytes of non-ASCII
// characters (as UTF-8), spaces and control characters. Everything else,
// including existing escapes, is kept (RFC 3986 2.1; ISO 32000-2 12.6.4.7
// asks for 7-bit ASCII).
func encodeURI(u string) string {
	clean := true
	for i := 0; i < len(u); i++ {
		if c := u[i]; c <= ' ' || c >= 0x7f {
			clean = false
			break
		}
	}
	if clean {
		return u
	}
	const hex = "0123456789ABCDEF"
	b := make([]byte, 0, len(u)+8)
	for i := 0; i < len(u); i++ {
		if c := u[i]; c <= ' ' || c >= 0x7f {
			b = append(b, '%', hex[c>>4], hex[c&15])
		} else {
			b = append(b, c)
		}
	}
	return string(b)
}

// untagged is the option AppendToDocument adds: pages imported into another
// document carry no structure tree of their own.
func untagged(c *pdfConfig) { c.tagged = false }
