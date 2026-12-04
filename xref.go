package onepdf

import (
	"bytes"

	"recursiveai.org/go/onepdf/internal/lex"
)

// EntryKind says what a cross-reference entry holds (ISO 32000-2 7.5.4, 7.5.8.3).
type EntryKind uint8

// Entry kinds.
const (
	// EntryFree is a free object: deleted, or never used.
	EntryFree EntryKind = iota
	// EntryInUse is an object stored in the file at Offset.
	EntryInUse
	// EntryCompressed is an object stored in the object stream Container, at position Index.
	EntryCompressed
)

// XRefEntry is where the file says an object lives.
type XRefEntry struct {
	Kind EntryKind
	// Generation is the generation number from the cross-reference data.
	Generation int
	// Offset is, for EntryInUse, the byte offset in the source of the object's "n g obj" line.
	Offset int64
	// Container is, for EntryCompressed, the number of the object stream that holds the object.
	Container int
	// Index is, for EntryCompressed, the object's position in that object stream.
	Index int
}

// xrefEntry is the compact form kept per object.
type xrefEntry struct {
	kind uint8
	a    int64 // offset (in use) or container number (compressed)
	b    int32 // generation (free, in use) or index (compressed)
}

type xrefRec struct {
	num int
	e   xrefEntry
}

// objKey identifies one loaded object: the same entry read under another revision is a separate value.
type objKey struct {
	num int
	rev int
	e   xrefEntry
}

// xrefSection is one cross-reference section: a revision of the file.
type xrefSection struct {
	entries *xrefMap
	trailer *Dict
	offset  int64 // as stated in startxref or /Prev, relative to the base
	stream  bool
	end     int64 // offset just past the %%EOF that ends the revision
	// endScan is where the search for that %%EOF starts: just past the trailer or stream.
	endScan int64
}

func (d *Document) lookupAt(num, rev int) (XRefEntry, bool) {
	e, ok := d.entryAt(num, rev)
	if !ok {
		return XRefEntry{}, false
	}
	switch e.kind {
	case 1:
		return XRefEntry{Kind: EntryInUse, Generation: int(e.b), Offset: e.a + d.base}, true
	case 2:
		return XRefEntry{Kind: EntryCompressed, Container: int(e.a), Index: int(e.b)}, true
	}
	return XRefEntry{Kind: EntryFree, Generation: int(e.b)}, true
}

// entryAt finds the entry for num as the file looked at the end of revision rev.
func (d *Document) entryAt(num, rev int) (xrefEntry, bool) {
	if rev >= d.newest || rev < 0 {
		return d.merged.get(num)
	}
	for i := rev; i >= 0; i-- {
		if e, ok := d.sections[i].entries.get(num); ok {
			return e, true
		}
	}
	return xrefEntry{}, false
}

const maxSections = 1 << 16

// readStructure finds startxref, follows the /Prev chain and builds the merged view.
func (d *Document) readStructure() error {
	start, err := d.findStartXRef()
	if err != nil {
		return err
	}
	// Offsets count from the start of the file, or from the header when junk comes before it.
	switch {
	case d.plausibleSection(start):
		d.base = 0
	case d.hdrOff > 0 && d.plausibleSection(start+d.hdrOff):
		d.base = d.hdrOff
		d.note(DiagInfo, -1, start+d.hdrOff, "offsets count from the %%PDF- header, not from the start of the file")
	default:
		return formatErr(-1, start, "startxref does not point at a cross-reference section")
	}
	var chain []*xrefSection
	seen := map[int64]bool{}
	off := start
	for off >= 0 {
		if seen[off] {
			return formatErr(-1, off+d.base, "cross-reference sections form a loop")
		}
		seen[off] = true
		if len(chain) >= maxSections {
			return limitErr("cross-reference sections", maxSections)
		}
		sec, prev, err := d.readSection(off)
		if err != nil {
			return err
		}
		chain = append(chain, sec)
		off = prev
	}
	// The chain runs newest to oldest; sections are kept oldest first.
	n := len(chain)
	d.sections = make([]*xrefSection, n)
	for i, s := range chain {
		d.sections[n-1-i] = s
	}
	d.newest = n - 1
	highest := 0
	if n == 1 {
		// One section is the whole view: share it instead of copying every entry.
		d.merged = d.sections[0].entries
		highest = d.merged.highest()
	} else {
		total := 0
		for _, s := range d.sections {
			total += s.entries.len()
			if h := s.entries.highest(); h > highest {
				highest = h
			}
		}
		d.merged = newXrefMap(total, highest)
		for _, s := range d.sections {
			s.entries.each(d.merged.set)
		}
	}
	d.objects = highest + 1
	trailer := d.sections[d.newest].trailer
	if sz := trailer.IntOr("Size", 0); sz > int64(d.objects) && sz <= int64(1<<31) {
		d.objects = int(sz)
	}
	if lim := d.limits.MaxObjects; lim > 0 && d.objects > lim {
		return limitErr("MaxObjects", int64(lim))
	}
	d.trailer = d.mergedTrailer(trailer)
	// Re-bind every section's trailer to its revision so that references inside it resolve as of then.
	for i, s := range d.sections {
		if s.trailer != nil {
			s.trailer.doc, s.trailer.rev = d, i
		}
	}
	return nil
}

// mergedTrailer returns the newest trailer with Root, Info, ID and Encrypt
// taken from older trailers when it lacks them (an incremental update may
// repeat only what it changes). Each revision keeps its own trailer.
func (d *Document) mergedTrailer(newest *Dict) *Dict {
	missing := false
	for _, k := range []string{"Root", "Info", "ID", "Encrypt"} {
		if !newest.Has(k) {
			missing = true
		}
	}
	if !missing || len(d.sections) < 2 {
		return newest
	}
	m := &Dict{doc: d, rev: d.newest}
	for k, v := range newest.All() {
		m.set(k, v)
	}
	for _, k := range []string{"Root", "Info", "ID", "Encrypt"} {
		if m.Has(k) {
			continue
		}
		for i := len(d.sections) - 2; i >= 0; i-- {
			if v := d.sections[i].trailer.Raw(k); v != nil {
				m.set(k, v)
				break
			}
		}
	}
	return m
}

func (d *Document) hasCatalog() bool {
	_, isRef := d.trailer.Raw("Root").(Ref)
	if !isRef {
		_, isDict := d.trailer.Raw("Root").(*Dict)
		return isDict
	}
	return d.Catalog() != nil
}

// findStartXRef returns the offset the last "startxref" in the final 1024 bytes names (7.5.5).
func (d *Document) findStartXRef() (int64, error) {
	size := d.src.size()
	n := int64(8192)
	if n > size {
		n = size
	}
	buf, err := d.src.window(size-n, int(n))
	if err != nil {
		return 0, err
	}
	i := bytes.LastIndex(buf, []byte("startxref"))
	if i < 0 {
		return 0, formatErr(-1, -1, "no startxref in the last %d bytes", n)
	}
	lx := lex.New(buf)
	lx.SetPos(i + len("startxref"))
	t := lx.Next()
	if t.Kind != lex.Int || t.Int < 0 || t.Int >= size {
		return 0, formatErr(-1, size-n+int64(i), "startxref has no usable offset")
	}
	return t.Int, nil
}

// plausibleSection reports whether a cross-reference section could start at off:
// the keyword xref, or an object header "n g obj" for a cross-reference stream.
func (d *Document) plausibleSection(off int64) bool {
	if off < 0 || off >= d.src.size() {
		return false
	}
	buf, err := d.src.window(off, 64)
	if err != nil {
		return false
	}
	lx := lex.New(buf)
	t := lx.Next()
	if t.Kind == lex.Keyword && string(t.Bytes) == "xref" {
		return true
	}
	if t.Kind == lex.Int {
		if t2 := lx.Next(); t2.Kind == lex.Int {
			if t3 := lx.Next(); t3.Kind == lex.Keyword && string(t3.Bytes) == "obj" {
				return true
			}
		}
	}
	return false
}

// withWindow reads from off in growing windows until fn is satisfied. fn
// returns more=true when it ran off the end of the window and needs more bytes
// (it is told when the window already reaches the end of the source).
func (d *Document) withWindow(off int64, first int, fn func(buf []byte, atEnd bool) (more bool, err error)) error {
	size := d.src.size()
	if off < 0 || off > size {
		return formatErr(-1, off, "offset outside the file")
	}
	n := int64(first)
	for {
		atEnd := false
		if n >= size-off {
			n = size - off
			atEnd = true
		}
		if c := int64(d.rep.winCap); c > 0 {
			// The repair scan reads objects through a bounded window: an object that runs past it is
			// cut there, which keeps a file made of unterminated objects from costing quadratic time.
			if n >= c {
				n, atEnd = c, true
			}
			d.rep.winUsed += n
		}
		buf, err := d.src.window(off, int(n))
		if err != nil {
			return err
		}
		more, err := fn(buf, atEnd)
		if err != nil {
			return err
		}
		if !more || atEnd {
			return nil
		}
		n *= 4
	}
}

// readSection reads the cross-reference section at off (relative to the base)
// and returns it with the offset of the previous one, or -1.
func (d *Document) readSection(off int64) (*xrefSection, int64, error) {
	abs := off + d.base
	var sec *xrefSection
	var isTable bool
	err := d.withWindow(abs, 1<<16, func(buf []byte, atEnd bool) (bool, error) {
		lx := lex.New(buf)
		t := lx.Next()
		if t.Kind == lex.Keyword && string(t.Bytes) == "xref" {
			isTable = true
			s, more, err := d.parseTable(buf, lx.Pos(), abs, atEnd)
			sec = s
			return more, err
		}
		return false, nil
	})
	if err != nil {
		return nil, -1, err
	}
	if !isTable {
		s, err := d.readStreamSection(abs)
		if err != nil {
			return nil, -1, err
		}
		sec = s
	}
	sec.offset = off
	sec.end = d.findEOF(sec.endScan)
	prev := int64(-1)
	switch p := sec.trailer.Raw("Prev").(type) {
	case Int:
		prev = int64(p)
	case Real:
		prev = int64(p)
	}
	if prev < 0 || prev >= d.src.size() {
		prev = -1
	}
	if x := sec.trailer.Raw("XRefStm"); x != nil && isTable {
		if xo, ok := x.(Int); ok && xo >= 0 {
			if err := d.mergeHybrid(sec, int64(xo)); err != nil {
				return nil, -1, err
			}
		}
	}
	return sec, prev, nil
}
