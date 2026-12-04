package onepdf

import (
	"context"
	"crypto/sha256"
	"hash"
	"io"
	"slices"
	"strconv"

	"recursiveai.org/go/onepdf/internal/deflate"
	"recursiveai.org/go/onepdf/internal/writer"
)

// WriterOption configures a DocumentWriter.
type WriterOption interface {
	applyWriter(*writerConfig)
}

type writerOpt func(*writerConfig)

func (f writerOpt) applyWriter(c *writerConfig) { f(c) }

type writerConfig struct {
	language     string
	version      string
	displayTitle bool
	compress     bool
	closeOut     bool
	xref         XRefFormat
	id           []byte
	prefs        ViewerPreferences
	limits       Limits
}

// WithWriterLanguage sets the document's natural language, a tag such as
// "en-US", written as the catalog's /Lang (ISO 32000-2 14.9.2).
func WithWriterLanguage(tag string) WriterOption {
	return writerOpt(func(c *writerConfig) { c.language = tag })
}

// WithWriterDisplayTitle asks viewers to show the document title instead of
// the file name (/DisplayDocTitle).
func WithWriterDisplayTitle() WriterOption {
	return writerOpt(func(c *writerConfig) { c.displayTitle = true })
}

// WithWriterCompression says whether content streams are Flate-compressed
// (default true).
func WithWriterCompression(on bool) WriterOption {
	return writerOpt(func(c *writerConfig) { c.compress = on })
}

// WithWriterCloseOutput makes Finish close the output when it is an
// io.Closer. By default the output is the caller's and stays open.
func WithWriterCloseOutput() WriterOption {
	return writerOpt(func(c *writerConfig) { c.closeOut = true })
}

// WithWriterXRef chooses the cross-reference form: XRefStream, XRefTable, or
// XRefAuto, the default, which is a stream from version 1.5 on.
func WithWriterXRef(f XRefFormat) WriterOption {
	return writerOpt(func(c *writerConfig) { c.xref = f })
}

// WithWriterViewerPreferences sets the viewer preferences (ISO 32000-2 12.2).
func WithWriterViewerPreferences(p ViewerPreferences) WriterOption {
	return writerOpt(func(c *writerConfig) { c.prefs = p })
}

// DocumentWriter writes a PDF file to an io.Writer as the calls come in,
// holding no more than one page, the cross-reference data and the outline in
// memory: a thousand-page document costs about what ten pages do. Objects are
// written as they become final; pages are written when committed.
//
// Make one with NewDocumentWriter, add fonts and images, begin a page, draw
// on it, commit it, repeat, then Finish. The output is reproducible: a fixed
// document ID and the same calls give the same bytes. It has no encryption;
// save through a Document for that.
//
// A DocumentWriter is not safe for concurrent use. After a call fails with
// ErrLimit or an I/O error the writer is unusable.
type DocumentWriter struct {
	out    io.Writer
	cfg    writerConfig
	err    error // the first I/O error
	n      int64
	sum    hash.Hash
	offs   []int64 // offset of each written object, by number; 0 = not written
	next   int
	max    int
	header bool
	done   bool

	catalog, root, info Ref
	infoKeys            []infoPair
	diags               []Diagnostic

	pageRefs  []Ref
	pageObjs  []float64 // height of each page, for bookmark destinations
	leaf      Ref
	leafKids  *Array
	leaves    []Ref
	leafCount []int
	open      *StreamPage
	last      *StreamPage

	// pending are committed pages whose content is still being compressed, oldest first.
	pending []*pendingPage

	reserved map[int]bool // reserved forms not yet filled

	fontFinishers []func() error // embedded fonts, written at Finish once their glyphs are known

	outline []bookmark
	dests   []namedDest
	labels  []labelRange
	structW structState
	nextSP  int
	parent  map[int]Object // StructParents key to element (annotations) or array (pages)
	spOrder []int
	roleMap [][2]string
}

type infoPair struct{ key, value string }

// NewDocumentWriter starts a document that writes to out. Nothing is written
// until the first page or object.
func NewDocumentWriter(out io.Writer, opts ...WriterOption) *DocumentWriter {
	w := &DocumentWriter{out: out, sum: sha256.New(), next: 1, parent: map[int]Object{}, reserved: map[int]bool{}}
	w.cfg.version, w.cfg.compress, w.cfg.limits = "1.7", true, DefaultLimits()
	for _, o := range opts {
		if o != nil {
			o.applyWriter(&w.cfg)
		}
	}
	if len(w.cfg.id) > 0 {
		w.sum = nil // the file's ID is given, so nothing needs the hash of its bytes
	}
	if w.cfg.limits.MaxObjects > 0 {
		w.max = w.cfg.limits.MaxObjects
	} else if w.cfg.limits.MaxObjects == 0 {
		w.max = DefaultLimits().MaxObjects
	}
	if w.cfg.xref == XRefStream && versionLess(w.cfg.version, "1.5") {
		w.cfg.version = "1.5"
	}
	if w.cfg.xref == XRefAuto {
		if versionLess(w.cfg.version, "1.5") {
			w.cfg.xref = XRefTable
		} else {
			w.cfg.xref = XRefStream
		}
	}
	// The catalog, the page tree root and the information dictionary have
	// fixed numbers, so objects written early can refer to them.
	w.catalog, _ = w.alloc()
	w.root, _ = w.alloc()
	w.info, _ = w.alloc()
	return w
}

// alloc takes the next object number, or fails at the object limit.
func (w *DocumentWriter) alloc() (Ref, error) {
	if w.max > 0 && w.next > w.max {
		return Ref{}, limitErr("MaxObjects", int64(w.max))
	}
	r := Ref{Number: w.next}
	w.next++
	w.offs = append(w.offs, 0)
	return r, nil
}

// check refuses a call on a writer that has finished or failed.
func (w *DocumentWriter) check() error {
	if w.err != nil {
		return w.err
	}
	if w.done {
		return builderErr("the writer has finished")
	}
	return nil
}

func (w *DocumentWriter) write(p []byte) {
	w.drain()
	w.writeNow(p)
}

func (w *DocumentWriter) writeNow(p []byte) {
	if w.err != nil {
		return
	}
	if !w.header {
		w.header = true
		h := writer.Header(w.cfg.version)
		w.rawNow(h)
	}
	w.rawNow(p)
}

func (w *DocumentWriter) raw(p []byte) {
	w.drain()
	w.rawNow(p)
}

// rawNow writes to the output with no regard to pages still being compressed; drain
// is the one caller that must not wait for them.
func (w *DocumentWriter) rawNow(p []byte) {
	if w.err != nil || len(p) == 0 {
		return
	}
	n, err := w.out.Write(p)
	w.n += int64(n)
	if w.sum != nil {
		w.sum.Write(p[:n])
	}
	if err != nil {
		w.err = err
	}
}

// writeObject writes object num: "n 0 obj ... endobj". A stream is written
// with its dictionary's /Length set to the stored bytes.
func (w *DocumentWriter) writeObject(ref Ref, o Object) error {
	w.drain()
	return w.writeObjectNow(ref, o)
}

func (w *DocumentWriter) writeObjectNow(ref Ref, o Object) error {
	if w.err != nil {
		return w.err
	}
	if !w.header {
		w.writeNow(nil)
	}
	e := objEncoder{maxDepth: 64}
	e.buf = strconv.AppendInt(e.buf, int64(ref.Number), 10)
	e.buf = append(e.buf, " 0 obj\n"...)
	var body []byte
	switch v := o.(type) {
	case *Stream:
		d := cloneShallow(v.dict)
		d.set("Length", Int(len(v.data)))
		if err := e.encode(d); err != nil {
			return err
		}
		e.buf = append(e.buf, "\nstream\n"...)
		body = v.data
	default:
		if err := e.encode(o); err != nil {
			return err
		}
	}
	w.offs[ref.Number-1] = w.n
	w.rawNow(e.buf)
	if body != nil || isStream(o) {
		w.rawNow(body)
		w.rawNow([]byte("\nendstream\nendobj\n"))
	} else {
		w.rawNow([]byte("\nendobj\n"))
	}
	return w.err
}

func isStream(o Object) bool { _, ok := o.(*Stream); return ok }

// emit allocates a number and writes o there.
func (w *DocumentWriter) emit(o Object) (Ref, error) {
	if err := w.check(); err != nil {
		return Ref{}, err
	}
	ref, err := w.alloc()
	if err != nil {
		return Ref{}, err
	}
	return ref, w.writeObject(ref, o)
}

// contentStream makes the stream of a content or form body, compressed when asked.
func (w *DocumentWriter) contentStream(d *Dict, data []byte) *Stream {
	if w.cfg.compress && len(data) > 0 {
		d.set("Filter", Name("FlateDecode"))
		data = deflate.Zlib(data)
	}
	return &Stream{dict: d, data: data}
}

// ---- builderHost ---------------------------------------------------------------------------------------

type writerHost struct{ w *DocumentWriter }

func (h writerHost) hostOwner() any { return h.w }

func (h writerHost) hostAddObject(o Object) (Ref, error) { return h.w.emit(o) }

func (h writerHost) hostNote(msg string) {
	if len(h.w.diags) >= maxDiagnostics {
		return
	}
	h.w.diags = append(h.w.diags, Diagnostic{Severity: DiagWarning, Object: -1, Offset: -1, Message: msg})
}

func (h writerHost) hostTaken(string, string) bool { return false }

// Diagnostics returns the notes made so far, in order: a character a font
// could not show, a damaged PNG chunk that was dropped.
func (w *DocumentWriter) Diagnostics() []Diagnostic { return slices.Clone(w.diags) }

// BytesWritten is the number of bytes handed to the output so far.
func (w *DocumentWriter) BytesWritten() int64 {
	w.drain()
	return w.n
}

// PageCount is the number of pages begun so far.
func (w *DocumentWriter) PageCount() int { return len(w.pageRefs) }

// BookmarkCount is the number of bookmarks added so far.
func (w *DocumentWriter) BookmarkCount() int { return len(w.outline) }

// ---- fonts, images, forms -------------------------------------------------------------------------------

// AddStandardFont adds a standard font; see Document.AddStandardFont.
func (w *DocumentWriter) AddStandardFont(font StandardFont) (CreatedFont, error) {
	if err := w.check(); err != nil {
		return nil, err
	}
	f, err := newStdFont(w, font)
	if err != nil {
		return nil, err
	}
	if f.ref, err = w.emit(f.fontDict()); err != nil {
		return nil, err
	}
	return f, nil
}

// AddJPEGImage adds a JPEG file as an image; see Document.AddJPEGImage.
func (w *DocumentWriter) AddJPEGImage(data []byte) (*CreatedImage, error) {
	if err := w.check(); err != nil {
		return nil, err
	}
	s, err := newJPEGImage(data, w.cfg.limits.MaxImagePixels)
	if err != nil {
		return nil, err
	}
	return addImage(writerHost{w}, s)
}

// AddRawImage adds an image from 8-bit samples; see Document.AddRawImage.
func (w *DocumentWriter) AddRawImage(width, height int, color ImageColor, samples, alpha []byte) (*CreatedImage, error) {
	if err := w.check(); err != nil {
		return nil, err
	}
	s, err := newRawImage(width, height, color, samples, alpha, w.cfg.limits.MaxImagePixels)
	if err != nil {
		return nil, err
	}
	return addImage(writerHost{w}, s)
}

// AddPNGImage adds a PNG file as an image; see Document.AddPNGImage.
func (w *DocumentWriter) AddPNGImage(data []byte) (*CreatedImage, error) {
	if err := w.check(); err != nil {
		return nil, err
	}
	h := writerHost{w}
	s, err := newPNGImage(data, w.cfg.limits.MaxImagePixels, w.cfg.limits.MaxDecodedStream, h.hostNote)
	if err != nil {
		return nil, err
	}
	return addImage(h, s)
}

// BeginForm starts a new form with the given bounding box; Commit writes it.
func (w *DocumentWriter) BeginForm(bbox Rect) (*FormContent, error) {
	if err := w.check(); err != nil {
		return nil, err
	}
	if !bbox.IsFinite() || rectNoArea(bbox) {
		return nil, argErr("a form needs a finite bounding box with an area")
	}
	fc := &FormContent{ContentBuilder: newContentBuilder(writerHost{w}), bbox: bbox}
	fc.commit = func(f *FormContent) (*FormXObject, error) {
		ref, err := w.alloc()
		if err != nil {
			return nil, err
		}
		if err := w.writeObject(ref, w.formObject(f)); err != nil {
			return nil, err
		}
		return &FormXObject{owner: w, ref: ref, bbox: f.bbox}, nil
	}
	return fc, nil
}

// formObject is the form's stream with the writer's compression applied.
func (w *DocumentWriter) formObject(f *FormContent) *Stream {
	st := f.formStream()
	return w.contentStream(st.dict, st.data)
}

// ReserveForm gives a form its reference now so pages can draw it before it
// is filled; fill it with BeginReservedForm before Finish.
func (w *DocumentWriter) ReserveForm(bbox Rect) (*FormXObject, error) {
	if err := w.check(); err != nil {
		return nil, err
	}
	if !bbox.IsFinite() || rectNoArea(bbox) {
		return nil, argErr("a form needs a finite bounding box with an area")
	}
	ref, err := w.alloc()
	if err != nil {
		return nil, err
	}
	w.reserved[ref.Number] = true
	return &FormXObject{owner: w, ref: ref, bbox: bbox}, nil
}

// BeginReservedForm starts the content of a form made with ReserveForm; its
// Commit writes the form under the reserved reference. A form of another
// writer, or one already filled, is an error.
func (w *DocumentWriter) BeginReservedForm(f *FormXObject) (*FormContent, error) {
	if err := w.check(); err != nil {
		return nil, err
	}
	if f == nil || f.owner != w {
		return nil, argErr("the form was reserved by another writer")
	}
	if !w.reserved[f.ref.Number] {
		return nil, builderErr("the form is already filled")
	}
	fc := &FormContent{ContentBuilder: newContentBuilder(writerHost{w}), bbox: f.bbox}
	fc.commit = func(c *FormContent) (*FormXObject, error) {
		if err := w.writeObject(f.ref, w.formObject(c)); err != nil {
			return nil, err
		}
		delete(w.reserved, f.ref.Number)
		return f, nil
	}
	return fc, nil
}

// SetInfo sets an entry of the document information dictionary (ISO 32000-2
// 14.3.3), such as Title, Author, Subject, Keywords or Creator. The dictionary
// is written at Finish. An empty key is ErrArgument.
func (w *DocumentWriter) SetInfo(key, value string) error {
	if err := w.check(); err != nil {
		return err
	}
	if key == "" {
		return argErr("an information key cannot be empty")
	}
	for i := range w.infoKeys {
		if w.infoKeys[i].key == key {
			w.infoKeys[i].value = value
			return nil
		}
	}
	w.infoKeys = append(w.infoKeys, infoPair{key, value})
	return nil
}

// ---- finishing -----------------------------------------------------------------------------------------

// Finish closes the document: it writes the outline, destinations, page
// labels, structure tree, page tree, catalog, information dictionary and the
// cross-reference data, and closes the output if WithWriterCloseOutput was
// given. A page, structure element or reserved form still open is
// ErrNotEditable and the writer stays usable; so is a second Finish.
func (w *DocumentWriter) Finish() error { return w.FinishContext(context.Background()) }

// FinishContext is Finish that stops when ctx is done. The context is checked
// before the fonts are finished and before the document structure is written,
// which is where the work is. A writer that stopped for ctx is failed: its
// output is incomplete, later calls return ctx's error, and the caller should
// discard what was written.
func (w *DocumentWriter) FinishContext(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if w.done {
		return builderErr("the writer has already finished")
	}
	if w.err != nil {
		return w.err
	}
	if w.open != nil {
		return builderErr("a page is still open")
	}
	if w.structW.openCount > 0 {
		return builderErr("a structure element is still open")
	}
	if len(w.reserved) > 0 {
		return builderErr("a reserved form was never filled")
	}
	for _, f := range w.fontFinishers {
		if err := ctx.Err(); err != nil {
			w.err = err
			return err
		}
		if err := f(); err != nil {
			return err
		}
	}
	if err := ctx.Err(); err != nil {
		w.err = err
		return err
	}
	if err := w.finishBody(); err != nil {
		return err
	}
	w.done = true
	if w.cfg.closeOut {
		if c, ok := w.out.(io.Closer); ok {
			if err := c.Close(); err != nil {
				return err
			}
		}
	}
	return w.err
}

func (w *DocumentWriter) finishBody() error {
	w.write(nil)
	if err := w.flushLeaf(); err != nil {
		return err
	}
	if err := w.cfg.prefs.check(len(w.pageRefs)); err != nil {
		return err
	}
	cat := NewDict()
	cat.set("Type", Name("Catalog"))
	cat.set("Pages", w.root)
	if w.cfg.language != "" {
		cat.set("Lang", TextString(w.cfg.language))
	}
	if vp := w.cfg.prefs.dict(w.cfg.displayTitle); vp != nil {
		cat.set("ViewerPreferences", vp)
	}
	if err := w.finishOutline(cat); err != nil {
		return err
	}
	if err := w.finishDests(cat); err != nil {
		return err
	}
	w.finishLabels(cat)
	if err := w.finishStructure(cat); err != nil {
		return err
	}
	// The page tree root.
	kids := NewArray()
	count := 0
	for i, l := range w.leaves {
		kids.push(l)
		count += w.leafCount[i]
	}
	rd := NewDict()
	rd.set("Type", Name("Pages"))
	rd.set("Kids", kids)
	rd.set("Count", Int(count))
	if err := w.writeObject(w.root, rd); err != nil {
		return err
	}
	if err := w.writeObject(w.catalog, cat); err != nil {
		return err
	}
	inf := NewDict()
	for _, p := range w.infoKeys {
		inf.set(p.key, TextString(p.value))
	}
	if err := w.writeObject(w.info, inf); err != nil {
		return err
	}
	return w.writeXRef()
}

// check refuses preferences the file cannot hold: fewer than one copy, an unknown name, or print page ranges
// that are empty, outside the pages, descending or overlapping (ISO 32000-2 Table 147).
func (p ViewerPreferences) check(pages int) error {
	if p.NumCopies.Valid && p.NumCopies.Value < 1 {
		return argErr("NumCopies must be at least 1, got %d", p.NumCopies.Value)
	}
	if s := p.PrintScaling; s.Valid && s.Value != PrintScalingNone && s.Value != PrintScalingAppDefault {
		return argErr("unknown PrintScaling %q", s.Value)
	}
	if s := p.Duplex; s.Valid && s.Value != DuplexSimplex && s.Value != DuplexFlipShortEdge && s.Value != DuplexFlipLongEdge {
		return argErr("unknown Duplex %q", s.Value)
	}
	prev := 0
	for _, r := range p.PrintPageRange {
		if r[0] < 1 || r[1] < r[0] || r[1] > pages {
			return argErr("print page range %d-%d is empty or outside the %d pages", r[0], r[1], pages)
		}
		if r[0] <= prev {
			return argErr("print page ranges must ascend and not overlap")
		}
		prev = r[1]
	}
	return nil
}

func (p ViewerPreferences) dict(displayTitle bool) *Dict {
	d := NewDict()
	bo := func(k string, v Opt[bool]) {
		if v.Valid {
			d.set(k, Bool(v.Value))
		}
	}
	bo("HideToolbar", p.HideToolbar)
	bo("HideMenubar", p.HideMenubar)
	bo("HideWindowUI", p.HideWindowUI)
	bo("FitWindow", p.FitWindow)
	bo("CenterWindow", p.CenterWindow)
	bo("PickTrayByPDFSize", p.PickTrayByPDFSize)
	if p.DisplayDocTitle.Valid {
		bo("DisplayDocTitle", p.DisplayDocTitle)
	} else if displayTitle {
		d.set("DisplayDocTitle", Bool(true))
	}
	if p.PrintScaling.Valid {
		d.set("PrintScaling", Name(p.PrintScaling.Value.String()))
	}
	if p.Duplex.Valid {
		d.set("Duplex", Name(p.Duplex.Value.String()))
	}
	if p.NumCopies.Valid && p.NumCopies.Value > 0 {
		d.set("NumCopies", Int(p.NumCopies.Value))
	}
	if len(p.PrintPageRange) > 0 {
		a := NewArray()
		for _, r := range p.PrintPageRange {
			a.Append(Int(r[0]))
			a.Append(Int(r[1]))
		}
		d.Set("PrintPageRange", a)
	}
	for _, e := range []struct {
		k string
		v Opt[PageBox]
	}{{"ViewArea", p.ViewArea}, {"ViewClip", p.ViewClip}, {"PrintArea", p.PrintArea}, {"PrintClip", p.PrintClip}} {
		if e.v.Valid {
			d.set(e.k, Name(e.v.Value.String()))
		}
	}
	if d.Len() == 0 {
		return nil
	}
	return d
}

// writeXRef writes the cross-reference table or stream and the trailer.
func (w *DocumentWriter) writeXRef() error {
	w.drain()
	id := w.cfg.id
	if len(id) == 0 {
		id = w.sum.Sum(nil)[:16]
	}
	idArr := NewArray(String(id), String(id))
	size := w.next
	if w.cfg.xref == XRefStream {
		xr, err := w.alloc()
		if err != nil {
			return err
		}
		size = w.next
		start := w.n
		w.offs[xr.Number-1] = start
		entries := make([]writer.StreamEntry, 0, size)
		entries = append(entries, writer.StreamEntry{Number: 0, Type: 0, A: 0, B: 65535})
		for num := 1; num < size; num++ {
			if off := w.offs[num-1]; off > 0 {
				entries = append(entries, writer.StreamEntry{Number: num, Type: 1, A: off})
			} else {
				entries = append(entries, writer.StreamEntry{Number: num, Type: 0, A: 0, B: 0})
			}
		}
		data, wd, idx := writer.StreamRows(entries)
		d := NewDict()
		d.set("Type", Name("XRef"))
		d.set("Size", Int(size))
		ix := NewArray()
		for _, p := range idx {
			ix.push(Int(p[0]))
			ix.push(Int(p[1]))
		}
		d.set("Index", ix)
		d.set("W", NewArray(Int(wd[0]), Int(wd[1]), Int(wd[2])))
		d.set("Root", w.catalog)
		d.set("Info", w.info)
		d.set("ID", idArr)
		d.set("Filter", Name("FlateDecode"))
		pr := NewDict()
		pr.set("Predictor", Int(12))
		pr.set("Columns", Int(wd[0]+wd[1]+wd[2]))
		d.set("DecodeParms", pr)
		st := &Stream{dict: d, data: deflate.ZlibChunked(data, 64<<10)}
		if err := w.writeObject(xr, st); err != nil {
			return err
		}
		w.offs[xr.Number-1] = start
		w.raw(append(append([]byte("startxref\n"), strconv.FormatInt(start, 10)...), "\n%%EOF\n"...))
		return w.err
	}
	start := w.n
	var ents []writer.TableEntry
	var free []int
	for num := 1; num < size; num++ {
		if w.offs[num-1] == 0 {
			free = append(free, num)
		}
	}
	nextFree := func(i int) int64 {
		if i+1 < len(free) {
			return int64(free[i+1])
		}
		return 0
	}
	head := int64(0)
	if len(free) > 0 {
		head = int64(free[0])
	}
	ents = append(ents, writer.TableEntry{Number: 0, Free: true, Value: head, Generation: 65535})
	fi := 0
	for num := 1; num < size; num++ {
		if off := w.offs[num-1]; off > 0 {
			ents = append(ents, writer.TableEntry{Number: num, Value: off})
		} else {
			ents = append(ents, writer.TableEntry{Number: num, Free: true, Value: nextFree(fi), Generation: 0})
			fi++
		}
	}
	buf := writer.AppendTable(nil, ents)
	td := NewDict()
	td.set("Size", Int(size))
	td.set("Root", w.catalog)
	td.set("Info", w.info)
	td.set("ID", idArr)
	e := objEncoder{maxDepth: 8}
	_ = e.encode(td)
	buf = append(buf, "trailer\n"...)
	buf = append(buf, e.buf...)
	buf = append(buf, "\nstartxref\n"...)
	buf = strconv.AppendInt(buf, start, 10)
	buf = append(buf, "\n%%EOF\n"...)
	w.raw(buf)
	return w.err
}

// A page's content is compressed on another goroutine while the next page is laid out.
// The page is written, content stream first and then its dictionary, exactly where a
// writer that compressed in place would have written it: every other write waits for the
// pending pages (see drain), so the output does not depend on timing.
type pendingPage struct {
	cref   Ref
	dict   *Dict
	data   chan []byte
	page   Ref
	pageDc *Dict
}

// maxPendingPages bounds the pages held back, and with them the memory they pin.
const maxPendingPages = 16

// drain writes every pending page to the output, waiting for its compression.
func (w *DocumentWriter) drain() {
	for len(w.pending) > 0 {
		w.drainOne()
	}
	w.pending = nil
}

// drainOne writes the oldest pending page.
func (w *DocumentWriter) drainOne() {
	p := w.pending[0]
	w.pending = w.pending[1:]
	data := <-p.data
	_ = w.writeObjectNow(p.cref, &Stream{dict: p.dict, data: data})
	_ = w.writeObjectNow(p.page, p.pageDc)
}
