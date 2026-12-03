package onepdf

import (
	"fmt"
	"sync"

	"recursiveai.org/go/onepdf/internal/lex"
)

// createState is what a document remembers for content creation.
type createState struct {
	mu        sync.Mutex
	shared    map[string]Ref // streams every page may share: "q" and the runs of "Q"
	finishers []func() error // work to do before a save (embedded fonts are cut down then)
	stdFonts  map[int]bool   // the standard fonts AddStandardFont made, by object number
}

func (d *Document) createState() *createState {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.create == nil {
		d.create = &createState{shared: map[string]Ref{}}
	}
	return d.create
}

// createBeforeSave runs the work content creation put off until the save.
func (d *Document) createBeforeSave() error {
	d.mu.Lock()
	cs := d.create
	d.mu.Unlock()
	if cs == nil {
		return nil
	}
	cs.mu.Lock()
	fs := append([]func() error(nil), cs.finishers...)
	cs.mu.Unlock()
	for _, f := range fs {
		if err := f(); err != nil {
			return err
		}
	}
	return nil
}

// createFinisher registers work to run, every time, before the document is saved.
func (d *Document) createFinisher(f func() error) {
	cs := d.createState()
	cs.mu.Lock()
	cs.finishers = append(cs.finishers, f)
	cs.mu.Unlock()
}

// docHost makes a Document the host of content builders.
type docHost struct {
	d   *Document
	res *Dict // the resources the content will join, for names already taken; nil for a new form
}

func (h *docHost) hostOwner() any { return h.d }

func (h *docHost) hostAddObject(o Object) (Ref, error) { return h.d.AddObject(o) }

func (h *docHost) hostNote(msg string) { h.d.note(DiagWarning, -1, -1, "%s", msg) }

func (h *docHost) hostTaken(kind, name string) bool {
	if h.res == nil {
		return false
	}
	sub := h.res.Dict(kind)
	return sub != nil && sub.Has(name)
}

// ---- fonts and images ---------------------------------------------------------------------------------

// AddStandardFont adds one of the 14 standard fonts, which are not embedded:
// Courier, Helvetica and Times-Roman in four styles each, Symbol and
// ZapfDingbats. ParseStandardFont maps names and the usual aliases (Arial,
// ArialMT, "Arial,Bold", TimesNewRoman, CourierNew, ...) to them. Text is WinAnsi; Symbol and
// ZapfDingbats use their built-in encodings. Widths come from the Adobe Core
// 14 metrics; a viewer draws with its own copy of the font. A character
// outside the encoding is drawn as "?" and noted in Diagnostics.
//
// A value that is not one of the 14 is ErrArgument. The document needs WithEditing.
func (d *Document) AddStandardFont(font StandardFont) (CreatedFont, error) {
	if err := d.editCheck(d.newest); err != nil {
		return nil, err
	}
	f, err := newStdFont(d, font)
	if err != nil {
		return nil, err
	}
	if f.ref, err = d.AddObject(f.fontDict()); err != nil {
		return nil, err
	}
	cs := d.createState()
	cs.mu.Lock()
	if cs.stdFonts == nil {
		cs.stdFonts = map[int]bool{}
	}
	cs.stdFonts[f.ref.Number] = true
	cs.mu.Unlock()
	return f, nil
}

// AddJPEGImage adds a JPEG file as an image, embedded as it is (DCTDecode):
// the size and the 1, 3 or 4 components are read from the header, Adobe CMYK
// gets the inverting /Decode array, and progressive files are fine.
// Arithmetic-coded, lossless and hierarchical files are ErrUnsupported; a
// damaged file is ErrFormat.
func (d *Document) AddJPEGImage(data []byte) (*CreatedImage, error) {
	if err := d.editCheck(d.newest); err != nil {
		return nil, err
	}
	s, err := newJPEGImage(data, d.limits.MaxImagePixels)
	if err != nil {
		return nil, err
	}
	return addImage(&docHost{d: d}, s)
}

// AddRawImage adds an image from 8-bit samples: Gray, RGB or CMYK, interleaved,
// rows top to bottom, with an optional 8-bit alpha plane of width*height bytes
// (stored as a soft mask). The data is Flate-compressed. A size that does not
// match the samples is ErrArgument; more pixels than the limits allow is
// ErrLimit.
func (d *Document) AddRawImage(width, height int, color ImageColor, samples, alpha []byte) (*CreatedImage, error) {
	if err := d.editCheck(d.newest); err != nil {
		return nil, err
	}
	s, err := newRawImage(width, height, color, samples, alpha, d.limits.MaxImagePixels)
	if err != nil {
		return nil, err
	}
	return addImage(&docHost{d: d}, s)
}

// AddPNGImage adds a PNG file as an image. It is a minimal reader, not a
// codec: it reads what a PDF image needs and writes nothing.
//
// Gray (1 to 16 bits), RGB (8, 16) and palette (1 to 8) images without
// interlacing are passed through: the IDAT data goes into a Flate stream
// with PNG predictors (ISO 32000-2 7.4.4.4), byte for byte. Palettes become
// /Indexed over DeviceRGB, padded to 2^bits entries. Adam7 images are
// decoded and stored as plain rows. Gray+alpha and RGB+alpha images are
// decoded; the colour samples are stored as above and alpha becomes a soft
// mask of the same bit depth. A tRNS chunk on gray or RGB becomes a
// colour-key mask; on a palette it becomes one when the transparent entries
// are fully transparent and form one run, and an 8-bit soft mask built from
// the indices otherwise. An iCCP profile of the matching colour space becomes
// an ICCBased space.
//
// Gamma, chromaticity and the other ancillary chunks are ignored and samples
// are used as stored; animation frames are ignored. A CRC mismatch in IHDR,
// PLTE or IDAT is ErrFormat; in tRNS or iCCP the chunk is dropped with a
// warning in Diagnostics. The pixel count and decoded size are checked
// against the limits from the header, before any pixel memory is allocated.
func (d *Document) AddPNGImage(data []byte) (*CreatedImage, error) {
	if err := d.editCheck(d.newest); err != nil {
		return nil, err
	}
	h := &docHost{d: d}
	s, err := newPNGImage(data, d.limits.MaxImagePixels, d.limits.MaxDecodedStream, h.hostNote)
	if err != nil {
		return nil, err
	}
	return addImage(h, s)
}

func unsupportedErr(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrUnsupported, sprintf(format, args...))
}

// ---- forms --------------------------------------------------------------------------------------------

// FormXObject is a Form XObject a document or writer holds: a piece of
// content drawn any number of times, on any pages, with ContentBuilder.DrawForm.
type FormXObject struct {
	owner any
	ref   Ref
	bbox  Rect
}

// Ref is the reference of the form.
func (f *FormXObject) Ref() Ref { return f.ref }

// BoundingBox is the form's /BBox in its own space.
func (f *FormXObject) BoundingBox() Rect { return f.bbox }

// ContentPlacement says where new content goes relative to a page's own.
type ContentPlacement int

// The placements. Over is the default.
const (
	// PlaceOver puts new content after the page's own, so it draws on top.
	PlaceOver ContentPlacement = iota
	// PlaceUnder puts new content before the page's own, so it draws below.
	PlaceUnder
)

// PageContent is a ContentBuilder that writes onto an existing page. Nothing
// reaches the page before Commit; Close discards what was drawn.
type PageContent struct {
	*ContentBuilder
	d         *Document
	page      *Page
	placement ContentPlacement
	host      *docHost
}

// BeginContent starts drawing on page pageIndex. With PlaceOver (the default)
// the page's own content stays byte for byte as it was, but is wrapped in q and
// Q, with one extra Q per q it leaves open (found by a lexical scan), so a
// stray cm, colour, clip or unbalanced q cannot reach what is drawn.
// PlaceUnder puts the new content first, in its own saved state. Either way
// the new content is a new stream added to the page's /Contents array, and
// the shared q and Q streams are made once per document.
//
// Fonts, XObjects, graphics states and shadings the content names go into a
// page-owned copy of the resource dictionary when the page's was inherited or
// shared, so other pages are not touched. Names are OpF1, OpFm1, OpGs1, ...,
// skipping any name already in use.
//
// An index out of range is ErrArgument; a document not opened with
// WithEditing is ErrNotEditable.
func (d *Document) BeginContent(pageIndex int, placement ContentPlacement) (*PageContent, error) {
	if err := d.editCheck(d.newest); err != nil {
		return nil, err
	}
	if placement != PlaceOver && placement != PlaceUnder {
		return nil, argErr("unknown content placement %d", int(placement))
	}
	p, err := d.Page(pageIndex)
	if err != nil {
		return nil, argErr("page index %d out of range 0..%d", pageIndex, d.numPages()-1)
	}
	h := &docHost{d: d, res: p.Resources()}
	return &PageContent{ContentBuilder: newContentBuilder(h), d: d, page: p, placement: placement, host: h}, nil
}

// Commit writes the drawn content onto the page and closes the builder. Open
// Save levels and marked-content sequences are closed first. It returns the
// first error a call recorded, in which case nothing is written; a second
// Commit is ErrNotEditable.
func (c *PageContent) Commit() error {
	if c.done {
		if c.err != nil {
			return c.err
		}
		return builderErr("the content builder is closed")
	}
	if c.err != nil {
		c.done = true
		return c.err
	}
	c.closeOpen()
	c.done = true
	if len(c.w.buf) == 0 {
		return nil
	}
	return c.d.pageAddContent(c)
}

// closeOpen ends the marked-content sequences and saved states left open, innermost first.
func (b *ContentBuilder) closeOpen() {
	for len(b.mcDepth) > 0 || b.qDepth > 0 {
		if n := len(b.mcDepth); n > 0 && b.mcDepth[n-1] == b.qDepth {
			b.w.op("EMC")
			b.mcDepth = b.mcDepth[:n-1]
			continue
		}
		b.w.op("Q")
		b.qDepth--
	}
}

// sharedStream returns the reference of a stream with fixed content, made once per document.
func (d *Document) sharedStream(key, content string) (Ref, error) {
	cs := d.createState()
	cs.mu.Lock()
	r, ok := cs.shared[key]
	cs.mu.Unlock()
	if ok && d.exists(r.Number) {
		return r, nil
	}
	st := NewStream(NewDict(), nil)
	if err := st.SetData([]byte(content), false); err != nil {
		return Ref{}, err
	}
	r, err := d.AddObject(st)
	if err != nil {
		return Ref{}, err
	}
	cs.mu.Lock()
	cs.shared[key] = r
	cs.mu.Unlock()
	return r, nil
}

// pageAddContent stores the builder's content as a new stream on the page.
func (d *Document) pageAddContent(c *PageContent) error {
	pg := c.page.dict
	// The existing content streams, as references, and how many q they leave open.
	entries, err := d.pageContentEntries(pg)
	if err != nil {
		return err
	}
	extra := 0
	if len(entries) > 0 {
		var all []byte
		for _, s := range c.page.Contents() {
			b, derr := s.Decode()
			if derr != nil {
				continue
			}
			all = append(all, b...)
			all = append(all, '\n')
		}
		extra = contentOpenSaves(all)
	}
	body := c.w.buf
	if c.placement == PlaceUnder {
		body = append(append([]byte("q\n"), body...), "Q\n"...)
	}
	st := NewStream(NewDict(), nil)
	if err := st.SetData(body, false); err != nil {
		return err
	}
	if err := d.mergePageResources(c); err != nil {
		return err
	}
	ref, err := d.AddObject(st)
	if err != nil {
		return err
	}
	out := NewArray()
	switch {
	case len(entries) == 0:
		out.push(ref)
	case c.placement == PlaceUnder:
		out.push(ref)
		for _, e := range entries {
			out.push(e)
		}
	default:
		qr, err := d.sharedStream("q", "q\n")
		if err != nil {
			return err
		}
		out.push(qr)
		for _, e := range entries {
			out.push(e)
		}
		cl := ""
		for i := 0; i < extra+1; i++ {
			cl += "Q\n"
		}
		qq, err := d.sharedStream(fmt.Sprintf("Q%d", extra+1), cl)
		if err != nil {
			return err
		}
		out.push(qq)
		out.push(ref)
	}
	return pg.Set("Contents", out)
}

// pageContentEntries returns the page's /Contents as a list of the references of its streams.
func (d *Document) pageContentEntries(pg *Dict) ([]Object, error) {
	raw := pg.Raw("Contents")
	var arr *Array
	switch v := raw.(type) {
	case nil:
		return nil, nil
	case Ref:
		obj, err := d.Object(v.Number)
		if err != nil {
			return nil, nil
		}
		switch o := obj.(type) {
		case *Stream:
			return []Object{v}, nil
		case *Array:
			arr = o
		default:
			return nil, nil
		}
	case *Array:
		arr = v
	case *Stream:
		return []Object{v}, nil
	default:
		return nil, nil
	}
	var out []Object
	for i := 0; i < arr.Len(); i++ {
		switch e := arr.Raw(i).(type) {
		case Ref, *Stream:
			out = append(out, e)
		}
	}
	return out, nil
}

// contentOpenSaves counts the q operators a content stream leaves unmatched.
func contentOpenSaves(data []byte) int {
	lx := lex.New(data)
	depth := 0
	for {
		t := lx.Next()
		switch t.Kind {
		case lex.EOF:
			return depth
		case lex.Keyword:
			switch string(t.Bytes) {
			case "q":
				depth++
			case "Q":
				if depth > 0 {
					depth--
				}
			case "BI":
				skipInlineImage(lx, data)
			}
		}
	}
}

// skipInlineImage moves the lexer past an inline image's data: after the ID
// keyword, up to an EI that stands alone.
func skipInlineImage(lx *lex.Lexer, data []byte) {
	for {
		t := lx.Next()
		if t.Kind == lex.EOF {
			return
		}
		if t.Kind == lex.Keyword && string(t.Bytes) == "ID" {
			break
		}
	}
	for i := lx.Pos() + 1; i+2 <= len(data); i++ {
		if data[i] == 'E' && data[i+1] == 'I' && lex.IsSpace(data[i-1]) && (i+2 == len(data) || lex.IsSpace(data[i+2]) || lex.IsDelim(data[i+2])) {
			lx.SetPos(i + 2)
			return
		}
	}
	lx.SetPos(len(data))
}

// mergePageResources adds the builder's resources to a page-owned resource dictionary.
func (d *Document) mergePageResources(c *PageContent) error {
	if len(c.res.kinds) == 0 {
		return nil
	}
	pg := c.page.dict
	var res *Dict
	if own, ok := pg.Raw("Resources").(*Dict); ok {
		res = own
	} else {
		// Inherited, or indirect and possibly shared: work on a copy of its own.
		cl := NewDict()
		if eff := c.page.Resources(); eff != nil {
			v, err := editClone(eff)
			if err != nil {
				return err
			}
			cl = v.(*Dict)
		}
		if err := pg.Set("Resources", cl); err != nil {
			return err
		}
		res = pg.Raw("Resources").(*Dict)
	}
	for _, kind := range resourceKinds {
		list := c.res.kinds[kind]
		if len(list) == 0 {
			continue
		}
		var sub *Dict
		switch s := res.Raw(kind).(type) {
		case *Dict:
			sub = s
		default:
			// Absent, or an indirect dictionary other pages may share: use a copy.
			sub = NewDict()
			if old := res.Dict(kind); old != nil {
				v, err := editClone(old)
				if err != nil {
					return err
				}
				sub = v.(*Dict)
			}
			if err := res.Set(kind, sub); err != nil {
				return err
			}
			sub = res.Raw(kind).(*Dict)
		}
		for _, e := range list {
			if err := sub.Set(e.name, e.obj); err != nil {
				return err
			}
		}
	}
	return nil
}

// resourceKinds is the order resources are written in.
var resourceKinds = []string{"Font", "XObject", "ExtGState", "Shading", "ColorSpace"}

// resourceDict builds a fresh resource dictionary from the builder's resources.
func (b *ContentBuilder) resourceDict() *Dict {
	res := NewDict()
	for _, kind := range resourceKinds {
		list := b.res.kinds[kind]
		if len(list) == 0 {
			continue
		}
		sub := NewDict()
		for _, e := range list {
			sub.set(e.name, e.obj)
		}
		res.set(kind, sub)
	}
	return res
}

// ---- form builders ------------------------------------------------------------------------------------

// FormContent is a ContentBuilder that makes a Form XObject. Commit stores the
// form and returns it.
type FormContent struct {
	*ContentBuilder
	bbox     Rect
	group    bool
	isolated bool
	knockout bool
	commit   func(*FormContent) (*FormXObject, error)
}

// BeginForm starts a new form with the given bounding box in form space.
// The box must be finite and not empty (ErrArgument otherwise).
func (d *Document) BeginForm(bbox Rect) (*FormContent, error) {
	if err := d.editCheck(d.newest); err != nil {
		return nil, err
	}
	if !bbox.IsFinite() || rectNoArea(bbox) {
		return nil, argErr("a form needs a finite bounding box with an area")
	}
	h := &docHost{d: d}
	fc := &FormContent{ContentBuilder: newContentBuilder(h), bbox: bbox}
	fc.commit = func(f *FormContent) (*FormXObject, error) {
		st := f.formStream()
		ref, err := d.AddObject(st)
		if err != nil {
			return nil, err
		}
		return &FormXObject{owner: d, ref: ref, bbox: f.bbox}, nil
	}
	return fc, nil
}

// SetTransparencyGroup makes the form a transparency group (ISO 32000-2
// 11.6.6): isolated groups do not see what is behind them, knockout groups
// let each object replace the ones before it.
func (f *FormContent) SetTransparencyGroup(isolated, knockout bool) {
	f.group, f.isolated, f.knockout = true, isolated, knockout
}

// formStream builds the form's stream from what was drawn.
func (f *FormContent) formStream() *Stream {
	d := NewDict()
	d.set("Type", Name("XObject"))
	d.set("Subtype", Name("Form"))
	d.set("FormType", Int(1))
	d.set("BBox", NewArray(numObject(f.bbox.X0), numObject(f.bbox.Y0), numObject(f.bbox.X1), numObject(f.bbox.Y1)))
	d.set("Resources", f.resourceDict())
	if f.group {
		g := NewDict()
		g.set("Type", Name("Group"))
		g.set("S", Name("Transparency"))
		if f.isolated {
			g.set("I", Bool(true))
		}
		if f.knockout {
			g.set("K", Bool(true))
		}
		d.set("Group", g)
	}
	st := NewStream(d, nil)
	st.data, st.mem = append([]byte(nil), f.w.buf...), true
	return st
}

// Commit stores the form and closes the builder. It returns the first error a
// call recorded, in which case nothing is stored.
func (f *FormContent) Commit() (*FormXObject, error) {
	if f.done {
		if f.err != nil {
			return nil, f.err
		}
		return nil, builderErr("the content builder is closed")
	}
	if f.err != nil {
		f.done = true
		return nil, f.err
	}
	f.closeOpen()
	f.done = true
	return f.commit(f)
}

// ---- drawing images, forms and masks -------------------------------------------------------------------

// DrawImage places an image in the box with lower left corner (x, y) and the
// given size, in the current coordinates.
func (b *ContentBuilder) DrawImage(img *CreatedImage, x, y, width, height float64) {
	if !b.okNums(x, y, width, height) {
		return
	}
	if img == nil || img.owner != b.host.hostOwner() {
		b.fail(argErr("the image was made by another document"))
		return
	}
	b.placeXObject(img.ref, x, y, width, height)
}

// DrawExistingImage draws again an image XObject that is already in the
// builder's document, for instance one found on a page: the stream must be an
// indirect object of that document with /Subtype /Image. Another document's
// stream, an inline image, or anything else is ErrArgument.
func (b *ContentBuilder) DrawExistingImage(img *Stream, x, y, width, height float64) {
	if !b.okNums(x, y, width, height) {
		return
	}
	doc := b.Document()
	if img == nil || doc == nil || img.doc != doc || img.ref.IsZero() {
		b.fail(argErr("the image is not an image XObject of this document"))
		return
	}
	if st, _ := img.dict.Name("Subtype"); st != "Image" {
		b.fail(argErr("the stream is not an image XObject"))
		return
	}
	b.placeXObject(img.ref, x, y, width, height)
}

func (b *ContentBuilder) placeXObject(ref Ref, x, y, width, height float64) {
	name := b.resource("XObject", ref, "")
	b.w.op("q")
	b.w.nums(width, 0, 0, height, x, y)
	b.w.op("cm")
	b.w.name(name)
	b.w.op("Do")
	b.w.op("Q")
}

// DrawForm draws a form made by this document or writer. It is positioned by
// the current transformation matrix: Translate, Scale and Rotate first.
func (b *ContentBuilder) DrawForm(f *FormXObject) {
	if !b.ok() {
		return
	}
	if f == nil || f.owner != b.host.hostOwner() {
		b.fail(argErr("the form was made by another document"))
		return
	}
	name := b.resource("XObject", f.ref, "")
	b.w.name(name)
	b.w.op("Do")
}

// DrawExistingForm draws a Form XObject that is already in the builder's
// document. Another document's stream, or one that is not a form, is ErrArgument.
func (b *ContentBuilder) DrawExistingForm(form *Stream) {
	if !b.ok() {
		return
	}
	doc := b.Document()
	if form == nil || doc == nil || form.doc != doc || form.ref.IsZero() {
		b.fail(argErr("the stream is not a Form XObject of this document"))
		return
	}
	if st, _ := form.dict.Name("Subtype"); st != "Form" {
		b.fail(argErr("the stream is not a Form XObject"))
		return
	}
	name := b.resource("XObject", form.ref, "")
	b.w.name(name)
	b.w.op("Do")
}

// SoftMaskKind says what a soft mask takes from its form (ISO 32000-2 11.5.2).
type SoftMaskKind int

// The soft mask kinds.
const (
	// MaskAlpha uses the form's alpha.
	MaskAlpha SoftMaskKind = iota
	// MaskLuminosity uses the form's luminosity.
	MaskLuminosity
)

// SetSoftMask sets a soft mask taken from form until ClearSoftMask or the
// matching Restore. The form is drawn in the coordinates current now.
func (b *ContentBuilder) SetSoftMask(form *FormXObject, kind SoftMaskKind) {
	if !b.ok() {
		return
	}
	if form == nil || form.owner != b.host.hostOwner() {
		b.fail(argErr("the form was made by another document"))
		return
	}
	if kind != MaskAlpha && kind != MaskLuminosity {
		b.fail(argErr("unknown soft mask kind %d", int(kind)))
		return
	}
	m := NewDict()
	m.set("Type", Name("Mask"))
	if kind == MaskAlpha {
		m.set("S", Name("Alpha"))
	} else {
		m.set("S", Name("Luminosity"))
	}
	m.set("G", form.ref)
	d := NewDict()
	d.set("SMask", m)
	b.useGState(fmt.Sprintf("SMask:%d:%d:%d", form.ref.Number, form.ref.Generation, int(kind)), d)
}

// ClearSoftMask removes the soft mask.
func (b *ContentBuilder) ClearSoftMask() {
	if !b.ok() {
		return
	}
	d := NewDict()
	d.set("SMask", Name("None"))
	b.useGState("SMask:None", d)
}
