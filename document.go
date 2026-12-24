package onepdf

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"sync"
	"sync/atomic"
)

// Document is an open PDF. It is safe for concurrent reading: any number of
// goroutines may read objects, pages and streams, interpret, extract text and
// save at the same time. Objects load lazily from the cross-reference data and
// are cached. The mutators (Dict.Set and Dict.Delete, the Array and Stream
// mutators, AddObject, SetObject, RemoveObject, SetInfo, SetXMP, the page
// operations, form filling and the content-creation calls) are not safe while
// another goroutine reads or saves the same document, Save included.
//
// A Document built from OpenFile holds the file open until Close.
type Document struct {
	fontProvider FontProvider // see SetFontProvider

	src    source
	cfg    config
	limits Limits

	hdrOff  int64  // offset of "%PDF-" in the source
	base    int64  // added to every offset the file states (junk before the header)
	hdrVer  string // version from the header, "" when absent
	objects int    // object count: the larger of /Size and the highest entry number plus one

	// sections are the cross-reference sections, oldest first. A hybrid
	// section's /XRefStm entries are already merged into it.
	sections []*xrefSection
	merged   *xrefMap // newest view: object number to entry
	newest   int      // index of the newest section
	trailer  *Dict

	sec securityHandler // nil unless the document is encrypted
	ed  *editState      // nil unless the document was opened with WithEditing

	mu         sync.Mutex
	cache      objCache     // loaded objects, object streams and decoded stream data, within the cache budget
	latinNames map[int]bool // objects that held a name read as Latin-1 (guarded by mu)
	diags      []Diagnostic
	// damage counts warnings and errors, including those past the list's bound.
	damage  atomic.Int64
	unclean atomic.Pointer[flaw]
	// checked counts the bytes gone through to check object streams.
	checked     atomic.Int64
	version     string
	verOnce     sync.Once
	pages       map[int]int // page count per revision
	rep         repairState
	closed      bool
	strictErr   error
	pageTab     pageTable    // the page tree, flattened on first use
	model       modelCache   // lazily read catalog data (labels, names, outlines)
	create      *createState // content creation: shared streams and work to finish before a save
	redacted    bool         // Redact or ApplyRedactAnnotations changed the document
	structTree  *structTree  // the structure tree as last read, until the catalog's root changes or it is made stale
	structEpoch uint64       // bumped whenever the document's tree is replaced or edited
	structExt   any          // the tag package's reading of the tree
}

// Diagnostic records something unusual the reader worked around.
type Diagnostic struct {
	// Severity is DiagInfo for a note that needs no action, DiagWarning for a
	// repair of damage, or DiagError for data that could not be used.
	Severity DiagSeverity
	// Object is the object number concerned, or -1.
	Object int
	// Offset is a byte offset in the source, or -1.
	Offset int64
	// Message describes the problem in plain words.
	Message string
}

// DiagSeverity ranks a Diagnostic.
type DiagSeverity int

// Diagnostic severities.
const (
	// DiagInfo notes something unusual that is not damage, such as bytes before the header.
	DiagInfo DiagSeverity = iota
	// DiagWarning marks damage that was repaired. With WithStrict it becomes an error.
	DiagWarning
	// DiagError marks data that could not be used and reads as null.
	DiagError
)

// String returns "info", "warning" or "error".
func (s DiagSeverity) String() string {
	switch s {
	case DiagInfo:
		return "info"
	case DiagWarning:
		return "warning"
	}
	return "error"
}

// maxDiagnostics bounds the list so that a hostile file cannot grow it without end.
const maxDiagnostics = 1000

func (d *Document) note(sev DiagSeverity, obj int, off int64, format string, args ...any) {
	if sev != DiagInfo {
		d.damage.Add(1)
		d.flawed(obj, format, args...)
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if len(d.diags) < maxDiagnostics {
		d.diags = append(d.diags, Diagnostic{Severity: sev, Object: obj, Offset: off, Message: sprintf(format, args...)})
	}
}

// softWarn records damage met by a call that cannot return an error. In
// strict mode the first one is kept for StrictErr.
func (d *Document) softWarn(obj int, format string, args ...any) {
	d.note(DiagWarning, obj, -1, format, args...)
	if d.cfg.strict {
		d.mu.Lock()
		if d.strictErr == nil {
			d.strictErr = formatErr(obj, -1, format, args...)
		}
		d.mu.Unlock()
	}
}

// StrictError returns, for a document opened WithStrict, the first damage that
// a call without an error result (Resolve, for one) met; nil otherwise. Calls
// that can return an error return the damage themselves.
func (d *Document) StrictError() error {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.strictErr
}

// warn records a repair of damage. In strict mode it returns the damage as an
// error for the caller to pass on, and records nothing: the document is refused.
func (d *Document) warn(obj int, off int64, format string, args ...any) error {
	if d.cfg.strict {
		return formatErr(obj, off, format, args...)
	}
	d.note(DiagWarning, obj, off, format, args...)
	return nil
}

// Diagnostics returns what the reader noticed and worked around, in the order found.
func (d *Document) Diagnostics() []Diagnostic {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]Diagnostic(nil), d.diags...)
}

// Open reads the document in r, which holds size bytes. The Document reads
// from r on demand and keeps it until it is garbage; r must stay readable and
// unchanged. A read that finds r shorter than size fails with ErrSourceChanged.
//
// Open reads the cross-reference data, not the objects: a large file opens fast.
// The returned error matches ErrFormat, ErrLimit, ErrPassword or ErrEncryption
// (errors.Is), or comes from r.
func Open(r io.ReaderAt, size int64, opts ...Option) (*Document, error) {
	return OpenContext(context.Background(), r, size, opts...)
}

// OpenContext is Open that stops when ctx is done: reading the structure, and
// above all rebuilding a large damaged file, checks ctx between reads and then
// returns ctx's error. Once Open returns, ctx no longer matters.
func OpenContext(ctx context.Context, r io.ReaderAt, size int64, opts ...Option) (*Document, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if size < 0 {
		return nil, formatErr(-1, -1, "negative size")
	}
	return openSourceContext(ctx, &readerSource{r: r, n: size}, newConfig(opts))
}

// OpenBytes reads the document in data. The Document refers to data without
// copying it, so the caller must not modify it while the Document is in use.
func OpenBytes(data []byte, opts ...Option) (*Document, error) {
	return OpenBytesContext(context.Background(), data, opts...)
}

// OpenBytesContext is OpenBytes that stops when ctx is done, as OpenContext does.
func OpenBytesContext(ctx context.Context, data []byte, opts ...Option) (*Document, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	return openSourceContext(ctx, &memSource{data: data}, newConfig(opts))
}

// OpenReader reads all of r into memory and opens it. Use it for a stream that
// cannot seek. Reading stops with ErrLimit at 2 GiB.
func OpenReader(r io.Reader, opts ...Option) (*Document, error) {
	return OpenReaderContext(context.Background(), r, opts...)
}

// OpenReaderContext is OpenReader that stops when ctx is done, both while
// reading r and while opening the data. It returns ctx's error then.
func OpenReaderContext(ctx context.Context, r io.Reader, opts ...Option) (*Document, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	const maxRead = 2 << 30
	data, err := io.ReadAll(io.LimitReader(ctxReader{ctx, r}, maxRead+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxRead {
		return nil, limitErr("input size", maxRead)
	}
	return OpenBytesContext(ctx, data, opts...)
}

// ctxReader fails a read once ctx is done.
type ctxReader struct {
	ctx context.Context
	r   io.Reader
}

func (c ctxReader) Read(p []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	return c.r.Read(p)
}

// OpenFile opens the file at path. The file stays open until Close. If the
// file's length changes while the Document is open, reads fail with ErrSourceChanged.
func OpenFile(path string, opts ...Option) (*Document, error) {
	return OpenFileContext(context.Background(), path, opts...)
}

// OpenFileContext is OpenFile that stops when ctx is done, as OpenContext does.
// The file's modification time is compared with the one seen at open at most
// every 100 ms, besides its length on every read; a change gives ErrSourceChanged.
func OpenFileContext(ctx context.Context, path string, opts ...Option) (*Document, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	src, err := fileSource(f)
	if err != nil {
		f.Close()
		return nil, err
	}
	doc, err := openSourceContext(ctx, src, newConfig(opts))
	if err != nil {
		f.Close()
		return nil, err
	}
	return doc, nil
}

// Close releases the file a Document from OpenFile holds. It is safe to call
// more than once and on any Document; the Document must not be used after.
func (d *Document) Close() error {
	d.mu.Lock()
	if d.closed {
		d.mu.Unlock()
		return nil
	}
	d.closed = true
	d.mu.Unlock()
	return d.src.close()
}

func openSourceContext(ctx context.Context, src source, cfg config) (doc *Document, err error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	orig := src
	if ctx.Done() != nil {
		src = ctxSource{src, ctx}
	}
	d := &Document{src: src, cfg: cfg, limits: cfg.limits}
	d.cache.budget = cfg.cacheBytes
	d.cache.keepLarge = cfg.shared != nil
	// Nothing below should panic on any input. If something does, it is a bug
	// in this package; report it as damage rather than take the caller down.
	defer func() {
		if r := recover(); r != nil {
			doc, err = nil, formatErr(-1, -1, "internal error while opening: %v", r)
		}
		// A read refused because ctx is done can surface as damage further up; say what happened.
		if err != nil && ctx.Err() != nil {
			doc, err = nil, ctx.Err()
		}
	}()
	if src.size() == 0 {
		return nil, formatErr(-1, -1, "empty file")
	}
	if err := d.readHeader(); err != nil {
		return nil, err
	}
	if err := d.readStructure(); err != nil {
		if cerr := ctx.Err(); cerr != nil {
			return nil, cerr
		}
		if d.meter().Spent() {
			return nil, errSpent
		}
		if rerr := d.repairStructure(err); rerr != nil {
			return nil, rerr
		}
	}
	if err := d.setupSecurity(); err != nil {
		return nil, err
	}
	if err := d.ensureCatalog(); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	d.src = orig
	if cfg.editing {
		d.ed = newEditState(d)
		editSetOwner(d.trailer, trailerOwner, d, d.newest)
	}
	return d, nil
}

// readHeader finds "%PDF-x.y" in the first 1024 bytes (ISO 32000-2 7.5.2). A
// file may begin with junk; offsets in the file then count either from the
// start of the file or from the header, which readStructure settles.
func (d *Document) readHeader() error {
	n := 1024 + 8
	buf, err := d.src.window(0, n)
	if err != nil {
		return err
	}
	i := bytes.Index(buf, []byte("%PDF-"))
	if i < 0 {
		// No header; the structure may still be readable.
		return d.warn(-1, -1, "no %%PDF- header in the first 1024 bytes")
	}
	d.hdrOff = int64(i)
	if i > 0 {
		d.note(DiagInfo, -1, 0, "%d bytes before the %%PDF- header are ignored", i)
	}
	v := buf[i+5:]
	if len(v) > 3 {
		v = v[:3]
	}
	if len(v) == 3 && v[0] >= '0' && v[0] <= '9' && v[1] == '.' && v[2] >= '0' && v[2] <= '9' {
		d.hdrVer = string(v)
	} else if len(v) >= 1 && v[0] >= '0' && v[0] <= '9' {
		// "%PDF-1" or a version cut short: keep the digits that are there.
		j := 0
		for j < len(v) && (v[j] >= '0' && v[j] <= '9' || v[j] == '.') {
			j++
		}
		d.hdrVer = string(v[:j])
	}
	return nil
}

// Version returns the document's PDF version such as 1.7 or 2.0: the
// header's, raised to the catalog's /Version entry when that is later
// (ISO 32000-2 7.2.2, Table 29). It is the zero Version for a file with
// neither, and for one whose version is not a digit, a dot and a digit.
func (d *Document) Version() Version {
	return versionOf(d.versionString())
}

func (d *Document) versionString() string {
	d.verOnce.Do(func() {
		v := d.hdrVer
		if cat := d.Catalog(); cat != nil {
			if n, ok := cat.Name("Version"); ok && versionLess(v, string(n)) {
				v = string(n)
			}
		}
		d.version = v
	})
	return d.version
}

// versionLess reports whether version a is earlier than b; either may be empty or malformed.
func versionLess(a, b string) bool {
	pa, oka := parseVersion(a)
	pb, okb := parseVersion(b)
	if !okb {
		return false
	}
	return !oka || pa < pb
}

func parseVersion(s string) (int, bool) {
	if len(s) != 3 || s[1] != '.' || s[0] < '0' || s[0] > '9' || s[2] < '0' || s[2] > '9' {
		return 0, false
	}
	return int(s[0]-'0')*10 + int(s[2]-'0'), true
}

// Trailer returns the newest trailer dictionary (ISO 32000-2 7.5.5): the
// trailer of the last cross-reference section, or the cross-reference stream's
// dictionary. It is never nil.
func (d *Document) Trailer() *Dict { return d.trailer }

// Catalog returns the document catalog the trailer's /Root names, or nil if it is not a dictionary.
func (d *Document) Catalog() *Dict { return d.trailer.Dict("Root") }

// ObjectCount returns the number of object numbers the file allots: the larger
// of the trailer's /Size and the highest number in the cross-reference data plus one.
func (d *Document) ObjectCount() int { return d.objects }

// Encrypted reports whether the trailer has an /Encrypt entry.
func (d *Document) Encrypted() bool { return d.trailer.Has("Encrypt") }

// Resolve follows references until it reaches a value that is not one, using
// the newest revision. A reference to a missing, free or null object, and a
// chain that loops, give nil. Objects that cannot be read give nil too; Object
// reports why.
func (d *Document) Resolve(o Object) Object { return d.resolveAt(o, d.newest) }

func (d *Document) resolveAt(o Object, rev int) Object {
	r, ok := o.(Ref)
	if !ok {
		return o
	}
	if d == nil {
		return nil
	}
	// ISO 32000-2 7.3.10: a reference leads to an object, and the object may itself be a
	// reference only in a damaged file. A chain longer than MaxRecursion, or a loop, reads as null.
	limit := int(bound(int64(d.limits.MaxRecursion)))
	if limit == 0 || limit > 1<<16 {
		limit = 1 << 16
	}
	for hops := 0; ; hops++ {
		if hops > limit {
			d.softWarn(r.Number, "a chain of references is longer than the limit (%d) or loops; it reads as null", limit)
			return nil
		}
		o, _ = d.loadObject(r.Number, rev, 0)
		next, ok := o.(Ref)
		if !ok {
			return o
		}
		r = next
	}
}

// Object returns object number num as the newest revision has it. A number
// that is free, absent or null gives nil with no error; an object that exists
// but cannot be read gives an error matching ErrFormat or ErrLimit.
func (d *Document) Object(num int) (Object, error) { return d.loadObject(num, d.newest, 0) }

// XRef returns the cross-reference entry for object number num in the newest revision.
func (d *Document) XRef(num int) (XRefEntry, bool) { return d.lookupAt(num, d.newest) }

func sprintf(format string, args ...any) string {
	return fmt.Sprintf(format, args...)
}

// Source returns a reader over the bytes the document was opened from,
// exactly as they are in the file: edits to the document never change them.
// It reads from the document's source, so it fails with ErrSourceChanged if a
// file changed after open.
func (d *Document) Source() io.Reader {
	return io.NewSectionReader(sourceReaderAt{d.src}, 0, d.src.size())
}

type sourceReaderAt struct{ s source }

func (r sourceReaderAt) ReadAt(p []byte, off int64) (int, error) {
	buf, err := r.s.window(off, len(p))
	n := copy(p, buf)
	if err != nil {
		return n, err
	}
	if n < len(p) {
		return n, io.EOF
	}
	return n, nil
}
