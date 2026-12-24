package onepdf

import (
	"bytes"
	"math"

	"recursiveai.org/go/onepdf/internal/lex"
)

// parseTable reads the subsections of a cross-reference table (7.5.4) and the
// trailer after them. pos is just past the "xref" keyword in buf, which starts
// at winOff in the source.
func (d *Document) parseTable(buf []byte, pos int, winOff int64, atEnd bool) (*xrefSection, bool, error) {
	lx := lex.New(buf)
	lx.SetPos(pos)
	var recs []xrefRec
	maxObj := int64(math.MaxInt32)
	if lim := d.limits.MaxObjects; lim > 0 {
		maxObj = int64(lim)
	}
	short := func(what string) (*xrefSection, bool, error) {
		if !atEnd {
			return nil, true, nil
		}
		return nil, false, formatErr(-1, winOff+int64(lx.Pos()), "cross-reference table: %s", what)
	}
	for {
		t := lx.Next()
		if t.Kind == lex.Keyword && string(t.Bytes) == "trailer" {
			break
		}
		if t.Kind == lex.EOF {
			return short("no trailer")
		}
		if t.Kind != lex.Int {
			return short("expected a subsection header")
		}
		first := t.Int
		t2 := lx.Next()
		if t2.Kind != lex.Int {
			return short("subsection header lacks a count")
		}
		count := t2.Int
		if first < 0 || count < 0 || first+count > maxObj || len(recs)+int(count) > int(maxObj) {
			if first >= 0 && count >= 0 && d.limits.MaxObjects > 0 {
				return nil, false, limitErr("MaxObjects", maxObj)
			}
			return nil, false, formatErr(-1, winOff+int64(t.Start), "cross-reference subsection %d %d is out of range", first, count)
		}
		// Every entry takes at least 5 bytes, so a count the data cannot hold is known before reading it.
		if int64(len(buf)-lx.Pos())/5+1 < count {
			if !atEnd {
				return nil, true, nil
			}
			return nil, false, formatErr(-1, winOff+int64(t.Start), "cross-reference subsection of %d entries runs past the end of the file", count)
		}
		if recs == nil {
			recs = make([]xrefRec, 0, count)
		}
		for i := int64(0); i < count; i++ {
			var off, gen int64
			var typ byte
			if o, g, ty, end, ok := xrefFixedEntry(buf, lx.Pos()); ok {
				off, gen, typ = o, g, ty
				lx.SetPos(end)
			} else {
				a, b, c := lx.Next(), lx.Next(), lx.Next()
				if a.Kind != lex.Int || b.Kind != lex.Int || c.Kind != lex.Keyword || len(c.Bytes) != 1 || (c.Bytes[0] != 'n' && c.Bytes[0] != 'f') {
					return short("malformed entry")
				}
				off, gen, typ = a.Int, b.Int, c.Bytes[0]
			}
			e := xrefEntry{b: int32(clampGen(gen))}
			if typ == 'n' && off > 0 {
				e.kind, e.a = 1, off
			} else if typ == 'f' {
				e.a = off // a free entry's first field is the next free object: an incremental save chains onto it
			}
			recs = append(recs, xrefRec{int(first + i), e})
		}
	}
	p := newParser(buf, d, 0)
	defer p.release()
	p.lx.SetPos(lx.Pos())
	obj, _, err := p.next()
	if err != nil && err != errEnd {
		return nil, false, err
	}
	if p.lx.RanOff() && !atEnd {
		return nil, true, nil
	}
	if p.noting && p.unsure() {
		d.flawed(-1, "a trailer is not written in the standard form")
	}
	tr, ok := obj.(*Dict)
	if !ok {
		return nil, false, formatErr(-1, winOff+int64(lx.Pos()), "trailer is not a dictionary")
	}
	sec := &xrefSection{entries: newXrefRecs(recs), trailer: tr, endScan: winOff + int64(p.lx.Pos())}
	return sec, false, nil
}

// xrefFixedEntry reads an entry in the form ISO 32000-2 7.5.4 prescribes, ten
// digits, a space, five digits, a space and n or f, starting after any white
// space at pos. It spares the lexer three tokens per entry; anything else
// (and an entry cut off by the end of the window) returns ok false and the
// caller lexes it.
func xrefFixedEntry(buf []byte, pos int) (off, gen int64, typ byte, end int, ok bool) {
	p := pos
	for p < len(buf) && (buf[p] == ' ' || buf[p] == '\n' || buf[p] == '\r') {
		p++
	}
	if p+19 > len(buf) {
		return 0, 0, 0, 0, false
	}
	b := buf[p : p+19]
	if b[10] != ' ' || b[16] != ' ' || (b[17] != 'n' && b[17] != 'f') || pcClass[b[18]] == pcRegularClass {
		return 0, 0, 0, 0, false
	}
	for i := 0; i < 10; i++ {
		if b[i] < '0' || b[i] > '9' {
			return 0, 0, 0, 0, false
		}
		off = off*10 + int64(b[i]-'0')
	}
	for i := 11; i < 16; i++ {
		if b[i] < '0' || b[i] > '9' {
			return 0, 0, 0, 0, false
		}
		gen = gen*10 + int64(b[i]-'0')
	}
	return off, gen, b[17], p + 18, true
}

func clampGen(g int64) int64 {
	if g < 0 {
		return 0
	}
	if g > math.MaxInt32 {
		return math.MaxInt32
	}
	return g
}

// readStreamSection reads a cross-reference stream (7.5.8) at the absolute offset abs.
func (d *Document) readStreamSection(abs int64) (*xrefSection, error) {
	obj, _, err := d.readIndirectAt(abs, -1, 0, 0)
	if err != nil {
		return nil, err
	}
	s, ok := obj.(*Stream)
	if !ok {
		return nil, formatErr(-1, abs, "cross-reference section is neither a table nor a stream")
	}
	recs, err := d.xrefStreamRecs(s)
	if err != nil {
		return nil, err
	}
	sec := &xrefSection{entries: newXrefRecs(recs), trailer: s.dict, stream: true, endScan: s.off + s.n}
	return sec, nil
}

// xrefStreamRecs decodes the entries of a cross-reference stream (7.5.8.2, 7.5.8.3).
func (d *Document) xrefStreamRecs(s *Stream) ([]xrefRec, error) {
	dict := s.dict
	w := dict.Array("W")
	if w.Len() != 3 {
		return nil, formatErr(s.ref.Number, s.off, "cross-reference stream has no usable /W")
	}
	var width [3]int
	for i := range width {
		v := w.Int(i, -1)
		if v < 0 || v > 8 {
			return nil, formatErr(s.ref.Number, s.off, "cross-reference stream /W field width %d", v)
		}
		width[i] = int(v)
	}
	rowLen := width[0] + width[1] + width[2]
	if rowLen == 0 {
		return nil, formatErr(s.ref.Number, s.off, "cross-reference stream /W is all zero")
	}
	data, err := s.Decode()
	if err != nil {
		return nil, err
	}
	var index []int64
	if ix := dict.Array("Index"); ix != nil {
		for i := 0; i < ix.Len(); i++ {
			index = append(index, ix.Int(i, -1))
		}
		if len(index)%2 == 1 {
			index = index[:len(index)-1]
		}
	} else {
		index = []int64{0, dict.IntOr("Size", 0)}
	}
	maxObj := int64(math.MaxInt32)
	if lim := d.limits.MaxObjects; lim > 0 {
		maxObj = int64(lim)
	}
	var recs []xrefRec
	pos := 0
	for i := 0; i+1 < len(index); i += 2 {
		first, count := index[i], index[i+1]
		if first < 0 || count < 0 || first+count > maxObj {
			if first >= 0 && count >= 0 && d.limits.MaxObjects > 0 {
				return nil, limitErr("MaxObjects", maxObj)
			}
			return nil, formatErr(s.ref.Number, s.off, "cross-reference stream /Index %d %d is out of range", first, count)
		}
		avail := int64(len(data)-pos) / int64(rowLen)
		if count > avail {
			return nil, formatErr(s.ref.Number, s.off, "cross-reference stream holds %d entries, /Index asks for %d", avail, count)
		}
		if recs == nil {
			recs = make([]xrefRec, 0, count)
		}
		for j := int64(0); j < count; j++ {
			row := data[pos : pos+rowLen]
			pos += rowLen
			typ := int64(1) // a zero-width type field means 1 (Table 17)
			if width[0] > 0 {
				typ = beUint(row[:width[0]])
			}
			f2 := beUint(row[width[0] : width[0]+width[1]])
			f3 := beUint(row[width[0]+width[1]:])
			var e xrefEntry
			switch typ {
			case 0:
				e = xrefEntry{a: f2, b: int32(clampGen(f3))}
			case 1:
				e = xrefEntry{kind: 1, a: f2, b: int32(clampGen(f3))}
				if f2 <= 0 {
					e.kind = 0
				}
			case 2:
				e = xrefEntry{kind: 2, a: f2, b: int32(clampGen(f3))}
			default:
				continue // unknown types are references to the null object (Table 17)
			}
			recs = append(recs, xrefRec{int(first + j), e})
		}
	}
	return recs, nil
}

// beUint reads big-endian bytes, clamped to the int64 range.
func beUint(b []byte) int64 {
	var v uint64
	for _, c := range b {
		v = v<<8 | uint64(c)
	}
	if v > math.MaxInt64 {
		return math.MaxInt64
	}
	return int64(v)
}

// mergeHybrid adds the entries of a hybrid-reference file's /XRefStm stream to
// sec (7.5.8.4). They take effect for objects the section's own table leaves
// out or marks free, which is how a table hides compressed objects from older readers.
func (d *Document) mergeHybrid(sec *xrefSection, xo int64) error {
	abs := xo + d.base
	if !d.plausibleSection(abs) {
		return formatErr(-1, abs, "/XRefStm does not point at a cross-reference stream")
	}
	obj, _, err := d.readIndirectAt(abs, -1, 0, 0)
	if err != nil {
		return err
	}
	s, ok := obj.(*Stream)
	if !ok {
		return formatErr(-1, abs, "/XRefStm does not point at a cross-reference stream")
	}
	recs, err := d.xrefStreamRecs(s)
	if err != nil {
		return err
	}
	for _, r := range recs {
		if cur, ok := sec.entries.get(r.num); !ok || cur.kind == 0 {
			sec.entries.set(r.num, r.e)
		}
	}
	return nil
}

// findEOF returns the offset just past the first %%EOF at or after from, or the end of the source.
func (d *Document) findEOF(from int64) int64 {
	size := d.src.size()
	const chunk = 4096
	pat := []byte("%%EOF")
	for from < size {
		buf, err := d.src.window(from, chunk+len(pat))
		if err != nil || len(buf) == 0 {
			break
		}
		if i := bytes.Index(buf, pat); i >= 0 {
			return from + int64(i) + int64(len(pat))
		}
		if int64(len(buf)) < chunk {
			break
		}
		from += chunk
	}
	return size
}
