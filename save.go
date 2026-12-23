package onepdf

import (
	"bufio"
	"context"
	"crypto/sha256"
	"hash"
	"io"
	"os"
	"slices"

	"recursiveai.org/go/onepdf/internal/deflate"
	"recursiveai.org/go/onepdf/internal/writer"
)

// XRefFormat selects how a saved file records where its objects are.
type XRefFormat int

// Cross-reference formats.
const (
	// XRefAuto follows the document's newest revision: a table for a table, a stream for a stream.
	XRefAuto XRefFormat = iota
	// XRefTable writes a classic table and no object streams (ISO 32000-2 7.5.4).
	XRefTable
	// XRefStream writes a cross-reference stream and, unless WithObjectStreams(false) says otherwise,
	// object streams (7.5.8, 7.5.7). It needs PDF 1.5.
	XRefStream
)

// SaveOption configures Save and SaveIncremental.
type SaveOption interface {
	applySave(*saveConfig)
}

type saveOptionFunc func(*saveConfig)

func (f saveOptionFunc) applySave(c *saveConfig) { f(c) }

type saveConfig struct {
	xref        XRefFormat
	objStreams  bool
	compress    bool
	minVersion  string
	id          []byte
	encAction   encAction
	encSettings encryptSettings
	// ua is set by pdfua.WithPDFUA; capVersion lowers the header of a conformance save (ISO 14289-1 6.1).
	ua         *uaConfig
	uaErr      func([]uaViolation) error // builds the error of a refused PDF/UA save
	capVersion string
	pdfa       *pdfaConfig // set by pdfa.WithPDFA; combines with ua in one conformance save
	pdfaErr    func([]pdfaViolation) error
	pdfaDone   bool // the PDF/A repairs and check already ran on this document as it is now
}

// WithXRefFormat sets the cross-reference format. The default is XRefAuto.
// An incremental save continues the newest revision's form unless a format is given.
func WithXRefFormat(f XRefFormat) SaveOption {
	return saveOptionFunc(func(c *saveConfig) { c.xref = f })
}

// WithObjectStreams says whether a full save with a cross-reference stream packs small objects into
// object streams of up to 100 objects or 1 MiB. The default is true. It has no effect with a classic table.
// The catalog, streams and the encryption dictionary are never packed (7.5.7).
func WithObjectStreams(on bool) SaveOption {
	return saveOptionFunc(func(c *saveConfig) { c.objStreams = on })
}

// WithCompressedStreams makes the save Flate-compress every stream written that has no filter,
// except metadata and when compression would not make it smaller. The default is false: streams are
// written as they are stored.
func WithCompressedStreams(on bool) SaveOption {
	return saveOptionFunc(func(c *saveConfig) { c.compress = on })
}

// WithMinimumVersion raises the version of a full save to at least v, such as PDF17. It never lowers
// it: the save writes the highest of the document's version, v and what the chosen features need
// (1.5 for a cross-reference stream). An incremental save keeps the header it copies. For
// NewDocumentWriter it sets the header's version (default 1.7, range 1.0 to 2.0); a
// cross-reference stream raises it to 1.5. Open ignores it. A version that is not 0.0 to 9.9 is ignored.
func WithMinimumVersion(v Version) SharedOption {
	return sharedOpt{
		save: func(c *saveConfig) {
			if v.valid() {
				c.minVersion = v.String()
			}
		},
		writer: func(c *writerConfig) {
			if v.valid() && v != (Version{}) {
				c.version = v.String()
			}
		},
	}
}

// WithDocumentID sets the file identifier (14.4): a full save writes it as both strings of /ID; an
// incremental save keeps the first string and writes it as the second. Without it a document that has an
// /ID keeps it, and a new one is derived from a SHA-256 hash of the bytes written, so that saving the same
// document twice gives the same file. NewDocumentWriter takes it too and writes it as both strings
// of /ID (ISO 32000-2 14.4); without it the writer derives one from a SHA-256 hash of the bytes
// written, so the same calls give the same file. Open ignores it.
func WithDocumentID(id []byte) SharedOption {
	id = slices.Clone(id)
	return sharedOpt{
		save:   func(c *saveConfig) { c.id = slices.Clone(id) },
		writer: func(c *writerConfig) { c.id = slices.Clone(id) },
	}
}

func newSaveConfig(opts []SaveOption) saveConfig {
	c := saveConfig{objStreams: true}
	for _, o := range opts {
		if o != nil {
			o.applySave(&c)
		}
	}
	return c
}

// saveOut counts and hashes what is written, and remembers the first error.
type saveOut struct {
	w   *bufio.Writer
	n   int64
	h   hash.Hash
	err error
}

func newSaveOut(w io.Writer) *saveOut {
	return &saveOut{w: bufio.NewWriterSize(w, 1<<16), h: sha256.New()}
}

func (o *saveOut) Write(p []byte) (int, error) {
	if o.err != nil {
		return 0, o.err
	}
	n, err := o.w.Write(p)
	o.n += int64(n)
	o.h.Write(p[:n])
	if err != nil {
		o.err = err
	}
	return n, err
}

// copySource writes the document's original bytes through, in memory when the source is a slice and
// in chunks otherwise. They are not hashed: an incremental save derives the identifier from the update
// alone, so hashing the file being extended was wasted work (a SHA-256 over every byte of it).
func (o *saveOut) copySource(d *Document) (int64, error) {
	if o.err != nil {
		return 0, o.err
	}
	if m, ok := d.src.(*memSource); ok {
		n, err := o.w.Write(m.data)
		o.n += int64(n)
		if err != nil {
			o.err = err
		}
		return int64(n), err
	}
	n, err := io.Copy(o.w, d.Source())
	o.n += n
	if err != nil {
		o.err = err
	}
	return n, err
}

func (o *saveOut) finish() error {
	if o.err != nil {
		return o.err
	}
	return o.w.Flush()
}

// Save writes the document as a new file: the catalog and the Info
// dictionary and everything reachable from them, numbered 1, 2, 3 … in the
// order they are met. Objects nothing refers to, earlier revisions, free
// entries and the damage of a file that needed repair are not written. A
// reference to an object that does not exist is written as null.
//
// Streams keep their filters and stored bytes (see WithCompressedStreams); /Length is always
// direct. The output is the same bytes every time for the same document and options.
//
// Save reads the document as it stands, so it works on a document opened without WithEditing, and
// concurrently with reads but not with edits.
func (d *Document) Save(w io.Writer, opts ...SaveOption) error {
	return d.SaveContext(context.Background(), w, opts...)
}

// SaveContext is Save with cancellation, checked between objects.
func (d *Document) SaveContext(ctx context.Context, w io.Writer, opts ...SaveOption) (err error) {
	if ctx == nil {
		ctx = context.Background()
	}
	defer recoverSave(&err)
	cfg := newSaveConfig(opts)
	if err := d.conformanceBeforeSave(ctx, &cfg); err != nil {
		return err
	}
	out := newSaveOut(w)
	if err := d.saveFull(ctx, out, cfg); err != nil {
		return err
	}
	return out.finish()
}

// SaveFile writes the document to the file at path as Save does, replacing it.
// A failed save removes the partial file.
func (d *Document) SaveFile(path string, opts ...SaveOption) error {
	return d.SaveFileContext(context.Background(), path, opts...)
}

// SaveFileContext is SaveFile that stops with ctx.Err() when ctx is done, as SaveContext does;
// the partial file is removed.
func (d *Document) SaveFileContext(ctx context.Context, path string, opts ...SaveOption) error {
	if ctx == nil {
		ctx = context.Background()
	}
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	if err := d.SaveContext(ctx, f, opts...); err != nil {
		f.Close()
		os.Remove(path)
		return err
	}
	return f.Close()
}

// recoverSave turns a panic inside a save into an error, so that a bug here cannot take the caller down.
func recoverSave(err *error) {
	if r := recover(); r != nil {
		*err = formatErr(-1, -1, "internal error while saving: %v", r)
	}
}

// currentVersion is Version computed from the document as it stands now, edits included.
func (d *Document) currentVersion() string {
	v := d.hdrVer
	if cat := d.Catalog(); cat != nil {
		if n, ok := cat.Name("Version"); ok && versionLess(v, string(n)) {
			v = string(n)
		}
	}
	return v
}

// exists reports whether the newest revision has an object num.
func (d *Document) exists(num int) bool {
	if num <= 0 {
		return false
	}
	if d.ed != nil {
		d.mu.Lock()
		freed := d.ed.freed[num]
		_, pinned := d.ed.pinned[num]
		d.mu.Unlock()
		if freed {
			return false
		}
		if pinned {
			return true
		}
	}
	e, ok := d.entryAt(num, d.newest)
	return ok && e.kind != 0
}

type saveEntry struct {
	typ  uint8 // 1 in use, 2 in an object stream
	a, b int64
}

// saver holds the state of one full save.
type saver struct {
	d    *Document
	ctx  context.Context
	cfg  saveConfig
	out  *saveOut
	enc  objEncoder
	nums map[int]int
	// queue holds the objects still to write: the number in the source, or a value to write for a new number.
	queue []saveItem
	ents  []saveEntry // by new number; index 0 unused
	next  int
	max   int

	packing bool
	pack    objPack
	root    int // the catalog's new number

	wc     *writeCrypto // encryption of what is written, nil for plain output
	encNum int          // the new number of the /Encrypt dictionary, which is never encrypted or packed

	// gens holds the generation numbers to write in an incremental update; a full save writes 0 everywhere.
	gens map[int]int
	// old, set in an incremental update, reads how the file wrote what is replaced.
	old *spellings
}

func (s *saver) gen(num int) int { return s.gens[num] }

// keepSpelling makes the next encode copy what object num did not change from the file.
func (s *saver) keepSpelling(num int) {
	if s.old != nil {
		s.enc.old, s.enc.spelled = s.old.object(num), &s.old.r
	}
}

// stringCipher returns the string transform for object num: none for plain output and for the /Encrypt dictionary.
func (s *saver) stringCipher(num int) func(String) String {
	if s.wc == nil || num == s.encNum {
		return nil
	}
	return s.wc.encString(num, s.gen(num))
}

type saveItem struct {
	old   int
	value Object // set for an item that has no source number (a direct catalog or Info)
	num   int
}

// objPack is the object stream being filled.
type objPack struct {
	num  int
	nums []int
	offs []int
	body []byte
}

const (
	packMaxObjects = 100
	packMaxBytes   = 1 << 20
)

func (s *saver) assign() int {
	n := s.next
	s.next++
	s.ents = append(s.ents, saveEntry{})
	return n
}

func (s *saver) mapRef(r Ref) (Ref, bool) {
	if n, ok := s.nums[r.Number]; ok {
		return Ref{Number: n}, true
	}
	if !s.d.exists(r.Number) {
		return Ref{}, false
	}
	n := s.assign()
	s.nums[r.Number] = n
	s.queue = append(s.queue, saveItem{old: r.Number, num: n})
	return Ref{Number: n}, true
}

// place numbers a trailer entry's value: a reference is mapped, a direct value becomes an object of its own.
func (s *saver) place(v Object) (Ref, bool) {
	switch x := v.(type) {
	case Ref:
		return s.mapRef(x)
	case *Dict, *Array:
		n := s.assign()
		s.queue = append(s.queue, saveItem{value: x, num: n})
		return Ref{Number: n}, true
	}
	return Ref{}, false
}

func (d *Document) saveFull(ctx context.Context, out *saveOut, cfg saveConfig) error {
	if err := d.createBeforeSave(); err != nil {
		return err
	}
	s := &saver{d: d, ctx: ctx, cfg: cfg, out: out, nums: map[int]int{}, next: 1, ents: []saveEntry{{}}}
	s.enc.maxDepth = int(bound(int64(d.limits.MaxNesting)))
	s.enc.ref = s.mapRef
	s.max = d.limits.MaxObjects

	useXS := cfg.xref == XRefStream || (cfg.xref == XRefAuto && d.sections[d.newest].stream)
	s.packing = useXS && cfg.objStreams

	version := d.currentVersion()
	if version == "" {
		version = "1.7"
	}
	if useXS && versionLess(version, "1.5") {
		version = "1.5"
	}
	if cfg.minVersion != "" && versionLess(version, cfg.minVersion) {
		if _, ok := parseVersion(cfg.minVersion); ok {
			version = cfg.minVersion
		}
	}
	if cfg.capVersion != "" && versionLess(cfg.capVersion, version) {
		version = cfg.capVersion
	}
	trailer := d.trailer
	// Encryption is decided before anything is written: it fixes the version and the identifier,
	// which the file key of the older revisions depends on.
	var pre *idPair
	if cfg.encAction == encSet || (cfg.encAction == encKeep && d.sec != nil) {
		p := s.encryptedID(trailer)
		pre = &p
		wc, err := d.newWriteCrypto(cfg, []byte(p.ids[0]))
		if err != nil {
			return err
		}
		s.wc = wc
		if wc != nil && cfg.encAction == encSet {
			need := "1.6"
			if wc.r >= 6 {
				need = "2.0"
			}
			if versionLess(version, need) && (cfg.capVersion == "" || !versionLess(cfg.capVersion, need)) {
				version = need
			}
		}
	}
	out.Write(writer.Header(version))

	rootRef, ok := s.place(trailer.Raw("Root"))
	if !ok {
		return formatErr(-1, -1, "the document has no catalog to write")
	}
	s.root = rootRef.Number
	infoRef, hasInfo := s.place(trailer.Raw("Info"))
	var encRef Ref
	if s.wc != nil && s.wc.dict != nil {
		encRef, _ = s.place(s.wc.dict)
		s.encNum = encRef.Number
	}

	for qi := 0; qi < len(s.queue); qi++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		if s.max > 0 && s.next > s.max {
			return limitErr("MaxObjects", int64(s.max))
		}
		it := s.queue[qi]
		var obj Object
		if it.value != nil {
			obj = it.value
		} else {
			v, err := d.loadObject(it.old, d.newest, 0)
			if err != nil && v == nil && !isFormatOrLimitDamage(err) {
				return err
			}
			obj = v
		}
		if err := s.writeObject(it.num, obj); err != nil {
			return err
		}
	}
	if err := s.flushPack(); err != nil {
		return err
	}

	// The file identifier (14.4).
	p := s.fileID(trailer)
	if pre != nil {
		p = *pre
	}

	tr := NewDict()
	tr.set("Root", rootRef)
	if hasInfo {
		tr.set("Info", infoRef)
	}
	if encRef.Number > 0 {
		tr.set("Encrypt", encRef)
	}
	if !p.omit {
		tr.set("ID", NewArray(String(p.ids[0]), String(p.ids[1])))
	}

	if useXS {
		return s.finishStream(tr)
	}
	return s.finishTable(tr)
}

// isFormatOrLimitDamage reports an error that leaves the object unreadable but the save able to go on.
func isFormatOrLimitDamage(err error) bool { return err != nil && !isLimit(err) }

func isLimit(err error) bool {
	_, ok := err.(*LimitError)
	return ok
}

// idPair is the file identifier to write; omit says to write none.
type idPair struct {
	ids  [2]string
	omit bool
}

func trailerID(trailer *Dict) (ids [2]string, ok bool) {
	if a := trailer.Array("ID"); a.Len() == 2 {
		x, ok1 := a.Get(0).(String)
		y, ok2 := a.Get(1).(String)
		if ok1 && ok2 {
			return [2]string{string(x), string(y)}, true
		}
	}
	return ids, false
}

// fileID returns the identifier of an unencrypted save, once the body is written: the given one,
// the document's own, or a hash of the bytes written.
func (s *saver) fileID(trailer *Dict) idPair {
	if len(s.cfg.id) > 0 {
		return idPair{ids: [2]string{string(s.cfg.id), string(s.cfg.id)}}
	}
	if ids, ok := trailerID(trailer); ok {
		return idPair{ids: ids}
	}
	sum := string(s.out.h.Sum(nil)[:16])
	return idPair{ids: [2]string{sum, sum}}
}

// encryptedID returns the identifier of an encrypted save, which is needed before the body: it is part
// of the file key of revisions 2 to 4, so a kept encryption of those revisions keeps the first string.
func (s *saver) encryptedID(trailer *Dict) idPair {
	have, ok := trailerID(trailer)
	given := string(s.cfg.id)
	keepOld := s.cfg.encAction == encKeep && s.d.sec != nil && s.d.Encrypted()
	if h, isStd := s.d.sec.(*standardHandler); keepOld && isStd && h.info.Revision < 5 {
		switch {
		case !ok:
			return idPair{omit: true}
		case given != "":
			return idPair{ids: [2]string{have[0], given}}
		}
		return idPair{ids: have}
	}
	switch {
	case given != "":
		return idPair{ids: [2]string{given, given}}
	case ok:
		return idPair{ids: have}
	}
	r := string(randomBytes(16))
	return idPair{ids: [2]string{r, r}}
}

// writeObject writes object num: into the open object stream when it may live there, else as itself.
func (s *saver) writeObject(num int, obj Object) error {
	if st, ok := obj.(*Stream); ok {
		return s.writeStream(num, st)
	}
	if s.packing && num != s.root && num != s.encNum {
		return s.packMember(num, obj)
	}
	s.enc.buf = s.enc.buf[:0]
	s.enc.str = sigContentsPlain(obj, s.stringCipher(num))
	s.keepSpelling(num)
	if err := s.enc.encode(obj); err != nil {
		return err
	}
	return s.writePlain(num, s.enc.buf)
}

func objHead(num, gen int) []byte {
	b := writer.AppendInt(nil, int64(num))
	b = append(b, ' ')
	b = writer.AppendInt(b, int64(gen))
	return append(b, " obj\n"...)
}

// writePlain writes "num gen obj body endobj".
func (s *saver) writePlain(num int, body []byte) error {
	s.ents[num] = saveEntry{typ: 1, a: s.out.n, b: int64(s.gen(num))}
	s.out.Write(objHead(num, s.gen(num)))
	s.out.Write(body)
	s.out.Write([]byte("\nendobj\n"))
	return s.out.err
}

func (s *saver) packMember(num int, obj Object) error {
	if s.pack.nums == nil {
		s.pack = objPack{num: s.assign()}
	}
	s.enc.buf = s.enc.buf[:0]
	s.enc.str = nil
	if err := s.enc.encode(obj); err != nil {
		return err
	}
	p := &s.pack
	s.ents[num] = saveEntry{typ: 2, a: int64(p.num), b: int64(len(p.nums))}
	p.nums = append(p.nums, num)
	p.offs = append(p.offs, len(p.body))
	p.body = append(p.body, s.enc.buf...)
	p.body = append(p.body, '\n')
	if len(p.nums) >= packMaxObjects || len(p.body) >= packMaxBytes {
		return s.flushPack()
	}
	return nil
}

// flushPack writes the object stream being filled (7.5.7).
func (s *saver) flushPack() error {
	p := &s.pack
	if len(p.nums) == 0 {
		return nil
	}
	var head []byte
	for i, n := range p.nums {
		head = writer.AppendInt(head, int64(n))
		head = append(head, ' ')
		head = writer.AppendInt(head, int64(p.offs[i]))
		head = append(head, '\n')
	}
	data := append(head, p.body...)
	dict := NewDict()
	dict.set("Type", Name("ObjStm"))
	dict.set("N", Int(len(p.nums)))
	dict.set("First", Int(len(head)))
	dict.set("Filter", Name("FlateDecode"))
	num := p.num
	*p = objPack{}
	return s.writeStreamData(num, dict, deflate.Zlib(data))
}

// writeStream writes a stream object read from the document (or built in it).
func (s *saver) writeStream(num int, st *Stream) error {
	raw, err := st.Raw()
	if err != nil {
		return err
	}
	dict := st.dict
	copied := false
	own := func() {
		if !copied {
			dict = cloneShallow(dict)
			copied = true
		}
	}
	// A /Crypt filter only named the decryption that was just undone (7.4.10).
	if fs := st.Filters(); len(fs) > 0 && fs[0].Name == "Crypt" {
		// In an encrypted output a /Crypt filter that names /Identity still says the stream is stored in the clear.
		if name, _ := cryptFilterName(dict); s.wc == nil || name != "Identity" {
			own()
			dropFirstFilter(dict)
		}
	}
	if s.cfg.compress && s.compressible(dict) {
		if z := deflate.Zlib(raw); len(z) < len(raw) {
			own()
			dict.set("Filter", Name("FlateDecode"))
			dict.del("DecodeParms")
			raw = z
		}
	}
	return s.writeStreamData(num, dict, raw)
}

// compressible reports whether a stream with this dictionary may be Flate-compressed on save.
func (s *saver) compressible(d *Dict) bool {
	if d.Has("Filter") {
		return false
	}
	if t, ok := d.Name("Type"); ok && (t == "Metadata" || t == "XRef" || t == "ObjStm") {
		return false
	}
	return true
}

func cloneShallow(d *Dict) *Dict {
	return &Dict{keys: slices.Clone(d.keys), vals: slices.Clone(d.vals)}
}

// dropFirstFilter removes the first entry of /Filter and of /DecodeParms.
func dropFirstFilter(d *Dict) {
	switch f := d.Raw("Filter").(type) {
	case *Array:
		if f.Len() > 1 {
			d.set("Filter", &Array{items: slices.Clone(f.items[1:])})
		} else {
			d.del("Filter")
		}
		if p, ok := d.Raw("DecodeParms").(*Array); ok && p.Len() > 0 {
			if p.Len() > 1 {
				d.set("DecodeParms", &Array{items: slices.Clone(p.items[1:])})
			} else {
				d.del("DecodeParms")
			}
		} else if d.Has("DecodeParms") && f.Len() <= 1 {
			d.del("DecodeParms")
		}
	default:
		d.del("Filter")
		d.del("DecodeParms")
	}
}

// writeStreamData writes a stream object whose stored bytes are data; /Length is written direct,
// except that an update keeps a reference that still gives the right length.
func (s *saver) writeStreamData(num int, dict *Dict, data []byte) error {
	d2 := cloneShallow(dict)
	if s.wc != nil {
		data = s.wc.streamData(num, s.gen(num), d2, data)
	}
	d2.set("Length", Int(len(data)))
	if r, ok := s.lengthRef(num, len(data)); ok {
		d2.set("Length", r)
	}
	s.enc.buf = s.enc.buf[:0]
	s.enc.str = s.stringCipher(num)
	s.keepSpelling(num)
	if err := s.enc.encode(d2); err != nil {
		return err
	}
	s.ents[num] = saveEntry{typ: 1, a: s.out.n}
	s.out.Write(objHead(num, s.gen(num)))
	s.out.Write(s.enc.buf)
	s.out.Write([]byte("\nstream\n"))
	s.out.Write(data)
	s.out.Write([]byte("\nendstream\nendobj\n"))
	return s.out.err
}

// lengthRef returns the reference the file gave as the /Length of stream num, when
// an update may leave it in place: the object it names still holds length n.
func (s *saver) lengthRef(num, n int) (Ref, bool) {
	if s.old == nil {
		return Ref{}, false
	}
	_, v := s.old.object(num).entry("Length")
	if v == nil || v.kind != spelledRef {
		return Ref{}, false
	}
	r := Ref{Number: int(s.old.r.token(v).Int)}
	length, err := s.d.loadObject(r.Number, s.d.newest, 0)
	return r, s.old.r.readsRef(v, r) && err == nil && length == Object(Int(n))
}

// trailerDict returns a trailer dictionary with /Size first, then the entries of tr.
func trailerDict(tr *Dict, size int) *Dict {
	t := NewDict()
	t.set("Size", Int(size))
	for i, k := range tr.keys {
		t.set(k, tr.vals[i])
	}
	return t
}

// maxTableOffset is the largest offset a classic table's ten digits can hold.
const maxTableOffset = 9_999_999_999

func (s *saver) finishTable(tr *Dict) error {
	if s.out.n > maxTableOffset {
		return limitErr("classic cross-reference table offset", maxTableOffset)
	}
	xrefPos := s.out.n
	ents := make([]writer.TableEntry, 0, s.next)
	ents = append(ents, writer.TableEntry{Number: 0, Free: true, Generation: 65535})
	for n := 1; n < s.next; n++ {
		ents = append(ents, writer.TableEntry{Number: n, Value: s.ents[n].a})
	}
	s.out.Write(writer.AppendTable(nil, ents))
	s.enc.buf = s.enc.buf[:0]
	s.enc.ref, s.enc.str = nil, nil
	if err := s.enc.encode(trailerDict(tr, s.next)); err != nil {
		return err
	}
	s.out.Write([]byte("trailer\n"))
	s.out.Write(s.enc.buf)
	s.out.Write(startxref(xrefPos))
	return nil
}

func startxref(pos int64) []byte {
	b := []byte("\nstartxref\n")
	b = writer.AppendInt(b, pos)
	return append(b, "\n%%EOF\n"...)
}

func (s *saver) finishStream(tr *Dict) error {
	xrefNum := s.assign()
	xrefPos := s.out.n
	s.ents[xrefNum] = saveEntry{typ: 1, a: xrefPos}
	ents := make([]writer.StreamEntry, 0, s.next)
	ents = append(ents, writer.StreamEntry{Number: 0, Type: 0, A: 0, B: 65535})
	for n := 1; n < s.next; n++ {
		e := s.ents[n]
		ents = append(ents, writer.StreamEntry{Number: n, Type: e.typ, A: e.a, B: e.b})
	}
	return s.writeXRefStream(xrefNum, xrefPos, ents, trailerDict(tr, s.next))
}

// writeXRefStream writes the cross-reference stream object num with the given entries and the
// trailer entries in tr, then startxref. startPos is where the stream object begins.
func (s *saver) writeXRefStream(num int, startPos int64, ents []writer.StreamEntry, tr *Dict) error {
	rows, w, index := writer.StreamRows(ents)
	dict := tr
	dict.set("Type", Name("XRef"))
	dict.set("W", NewArray(Int(w[0]), Int(w[1]), Int(w[2])))
	ix := &Array{}
	for _, p := range index {
		ix.items = append(ix.items, Int(p[0]), Int(p[1]))
	}
	dict.set("Index", ix)
	dict.set("Filter", Name("FlateDecode"))
	pr := NewDict()
	pr.set("Predictor", Int(12))
	pr.set("Columns", Int(w[0]+w[1]+w[2]))
	dict.set("DecodeParms", pr)
	data := deflate.Zlib(rows)
	dict.set("Length", Int(len(data)))
	s.enc.buf = s.enc.buf[:0]
	s.enc.ref, s.enc.str = nil, nil
	if s.old != nil {
		s.enc.old, s.enc.spelled = s.old.trailer(), &s.old.r
	}
	if err := s.enc.encode(dict); err != nil {
		return err
	}
	s.out.Write(objHead(num, s.gen(num)))
	s.out.Write(s.enc.buf)
	s.out.Write([]byte("\nstream\n"))
	s.out.Write(data)
	s.out.Write([]byte("\nendstream\nendobj"))
	s.out.Write(startxref(startPos))
	return s.out.err
}
