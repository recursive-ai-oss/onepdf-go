// Package subset writes TrueType font programs for embedding in a PDF: a
// subset that keeps only the glyphs a document shows, and a copy of a whole
// font whose horizontal advances were changed.
//
// Subsets follow ISO 32000-2 9.9 (TrueType font programs): the tables a PDF
// reader needs (head, hhea, maxp, hmtx, loca, glyf, cmap, post and the
// hinting tables), no name table, and glyph indexes renumbered densely from
// zero so that a /CIDToGIDMap or a (3,0) or (3,1) cmap addresses them.
package subset

import (
	"errors"
	"sort"

	"recursiveai.org/go/onepdf/internal/truetype"
)

// Errors.
var (
	// ErrUnsupported is returned for a font without TrueType outlines.
	ErrUnsupported = errors.New("subset: font has no TrueType outlines")
	// ErrFormat is returned for a font whose tables are inconsistent.
	ErrFormat = errors.New("subset: malformed font")
)

const (
	maxGlyphs     = 65535
	maxCompositeN = 1 << 16 // glyph records visited while following components
)

// CmapEntry maps a character code to a glyph of the source font.
type CmapEntry struct {
	Code uint32
	GID  int
}

// Options controls Subset.
type Options struct {
	// Advances overrides advance widths, in font units, by source glyph.
	Advances map[int]int
	// Unicode becomes a format 4 subtable for platform 3, encoding 1, which
	// a non-symbolic simple font reads (ISO 32000-2 9.6.5.4).
	Unicode []CmapEntry
	// Symbol becomes a format 4 subtable for platform 3, encoding 0, which a
	// symbolic font reads.
	Symbol []CmapEntry
}

// Result is a subset program and the numbering it uses.
type Result struct {
	Data []byte
	// GID maps a source glyph to its glyph in Data.
	GID map[int]int
}

type outTable struct {
	tag  string
	data []byte
}

func put16(b []byte, o, v int) { b[o], b[o+1] = byte(v>>8), byte(v) }
func put32(b []byte, o int, v uint32) {
	b[o], b[o+1], b[o+2], b[o+3] = byte(v>>24), byte(v>>16), byte(v>>8), byte(v)
}
func get16(b []byte, o int) int {
	if o < 0 || o+2 > len(b) {
		return 0
	}
	return int(b[o])<<8 | int(b[o+1])
}

// checksum is the table checksum of OpenType: the sum of big-endian words,
// the tail padded with zeros.
func checksum(b []byte) uint32 {
	var s uint32
	i := 0
	for ; i+4 <= len(b); i += 4 {
		s += uint32(b[i])<<24 | uint32(b[i+1])<<16 | uint32(b[i+2])<<8 | uint32(b[i+3])
	}
	if i < len(b) {
		var w [4]byte
		copy(w[:], b[i:])
		s += uint32(w[0])<<24 | uint32(w[1])<<16 | uint32(w[2])<<8 | uint32(w[3])
	}
	return s
}

// assemble writes the sfnt: directory sorted by tag, tables padded to four
// bytes, and head.checkSumAdjustment set (OpenType, head table).
func assemble(version uint32, tables []outTable) []byte {
	sort.Slice(tables, func(i, j int) bool { return tables[i].tag < tables[j].tag })
	n := len(tables)
	size := 12 + 16*n
	for _, t := range tables {
		size += (len(t.data) + 3) &^ 3
	}
	out := make([]byte, size)
	put32(out, 0, version)
	put16(out, 4, n)
	pow, log := 1, 0
	for pow*2 <= n {
		pow *= 2
		log++
	}
	put16(out, 6, pow*16)
	put16(out, 8, log)
	put16(out, 10, n*16-pow*16)
	off := 12 + 16*n
	headAt := -1
	for i, t := range tables {
		e := 12 + 16*i
		copy(out[e:], t.tag)
		put32(out, e+4, checksum(t.data))
		put32(out, e+8, uint32(off))
		put32(out, e+12, uint32(len(t.data)))
		copy(out[off:], t.data)
		if t.tag == "head" {
			headAt = off
		}
		off += (len(t.data) + 3) &^ 3
	}
	if headAt >= 0 && headAt+12 <= len(out) {
		put32(out, headAt+8, 0)
		put32(out, headAt+8, 0xB1B0AFBA-checksum(out))
	}
	return out
}

// compositeParts calls each with the component glyph ids of a composite
// record and a function that rewrites them. It returns false when the
// record is cut short.
func compositeParts(g []byte, visit func(at, gid int)) bool {
	if len(g) < 10 || int16(get16(g, 0)) >= 0 {
		return true
	}
	p := 10
	for n := 0; n < 1024; n++ {
		if p+4 > len(g) {
			return false
		}
		flags, gid := get16(g, p), get16(g, p+2)
		visit(p+2, gid)
		p += 4
		if flags&1 != 0 {
			p += 4
		} else {
			p += 2
		}
		switch {
		case flags&8 != 0:
			p += 2
		case flags&0x40 != 0:
			p += 4
		case flags&0x80 != 0:
			p += 8
		}
		if flags&0x20 == 0 {
			return p <= len(g)
		}
	}
	return false
}

func hmtxOf(f *truetype.Font, gid int) (adv, lsb int) {
	hm := f.Table("hmtx")
	n := f.NumHMetrics()
	if n == 0 || len(hm) < 4 {
		return 0, 0
	}
	if gid < n {
		if gid*4+4 > len(hm) {
			return 0, 0
		}
		return get16(hm, gid*4), int(int16(get16(hm, gid*4+2)))
	}
	adv = get16(hm, (n-1)*4)
	if o := n*4 + (gid-n)*2; o+2 <= len(hm) {
		lsb = int(int16(get16(hm, o)))
	}
	return adv, lsb
}

// Subset keeps the listed glyphs of f, plus glyph 0 and every component of a
// composite among them.
func Subset(f *truetype.Font, glyphs []int, o Options) (*Result, error) {
	if f.IsCFF || !f.HasTable("glyf") || !f.HasTable("loca") || !f.HasTable("head") {
		return nil, ErrUnsupported
	}
	keep := map[int]bool{0: true}
	stack := make([]int, 0, len(glyphs)+1)
	push := func(g int) {
		if g >= 0 && g < f.NumGlyphs && !keep[g] {
			keep[g] = true
			stack = append(stack, g)
		}
	}
	for _, g := range glyphs {
		push(g)
	}
	stack = append(stack, 0)
	for visited := 0; len(stack) > 0; visited++ {
		if visited > maxCompositeN {
			return nil, ErrFormat
		}
		g := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		compositeParts(f.GlyphData(g), func(_, c int) { push(c) })
	}
	order := make([]int, 0, len(keep))
	for g := range keep {
		order = append(order, g)
	}
	sort.Ints(order)
	if len(order) > maxGlyphs {
		return nil, ErrFormat
	}
	newGID := make(map[int]int, len(order))
	for i, g := range order {
		newGID[g] = i
	}

	// glyf and loca
	var glyf []byte
	offs := make([]int, len(order)+1)
	for i, g := range order {
		offs[i] = len(glyf)
		rec := append([]byte(nil), f.GlyphData(g)...)
		compositeParts(rec, func(at, c int) {
			if at+2 <= len(rec) {
				put16(rec, at, newGID[c])
			}
		})
		glyf = append(glyf, rec...)
		for len(glyf)%4 != 0 {
			glyf = append(glyf, 0)
		}
	}
	offs[len(order)] = len(glyf)
	long := len(glyf) >= 0x20000
	var loca []byte
	if long {
		loca = make([]byte, 4*len(offs))
		for i, v := range offs {
			put32(loca, i*4, uint32(v))
		}
	} else {
		loca = make([]byte, 2*len(offs))
		for i, v := range offs {
			put16(loca, i*2, v/2)
		}
	}

	// hmtx: every glyph gets a full record; the advance may be overridden
	hmtx := make([]byte, 4*len(order))
	for i, g := range order {
		adv, lsb := hmtxOf(f, g)
		if v, ok := o.Advances[g]; ok {
			adv = clamp16(v)
		}
		put16(hmtx, i*4, adv)
		put16(hmtx, i*4+2, lsb&0xFFFF)
	}

	head := append([]byte(nil), f.Table("head")...)
	if len(head) < 54 {
		return nil, ErrFormat
	}
	put32(head, 8, 0)
	if long {
		put16(head, 50, 1)
	} else {
		put16(head, 50, 0)
	}
	hhea := append([]byte(nil), f.Table("hhea")...)
	if len(hhea) < 36 {
		return nil, ErrFormat
	}
	put16(hhea, 34, len(order))
	maxp := append([]byte(nil), f.Table("maxp")...)
	if len(maxp) < 6 {
		return nil, ErrFormat
	}
	put16(maxp, 4, len(order))

	tables := []outTable{
		{"head", head}, {"hhea", hhea}, {"maxp", maxp}, {"hmtx", hmtx},
		{"loca", loca}, {"glyf", glyf}, {"post", postV3(f.Table("post"))},
	}
	for _, tag := range []string{"cvt ", "fpgm", "prep"} {
		if t := f.Table(tag); t != nil {
			tables = append(tables, outTable{tag, append([]byte(nil), t...)})
		}
	}
	mapped := func(in []CmapEntry) []CmapEntry {
		out := make([]CmapEntry, 0, len(in))
		for _, e := range in {
			if g, ok := newGID[e.GID]; ok && e.Code <= 0xFFFF {
				out = append(out, CmapEntry{e.Code, g})
			}
		}
		return out
	}
	var subs []cmapSub
	if len(o.Unicode) > 0 {
		subs = append(subs, cmapSub{3, 1, mapped(o.Unicode)})
	}
	if len(o.Symbol) > 0 {
		subs = append(subs, cmapSub{3, 0, mapped(o.Symbol)})
	}
	if len(subs) > 0 {
		tables = append(tables, outTable{"cmap", cmapTable(subs)})
	}
	return &Result{Data: assemble(0x00010000, tables), GID: newGID}, nil
}

func clamp16(v int) int {
	if v < 0 {
		return 0
	}
	if v > 0xFFFF {
		return 0xFFFF
	}
	return v
}

// postV3 keeps the metrics of a post table and drops its glyph names
// (post format 3.0 names no glyph).
func postV3(old []byte) []byte {
	p := make([]byte, 32)
	copy(p, old)
	put32(p, 0, 0x00030000)
	for i := 16; i < 32; i++ { // memory hints are meaningless without names
		p[i] = 0
	}
	return p
}

type cmapSub struct {
	platform, encoding int
	entries            []CmapEntry
}

// cmapTable writes a cmap with one format 4 subtable per entry of subs.
func cmapTable(subs []cmapSub) []byte {
	t := make([]byte, 4+8*len(subs))
	put16(t, 2, len(subs))
	for i, s := range subs {
		sub := cmapFormat4(s.entries)
		e := 4 + 8*i
		put16(t, e, s.platform)
		put16(t, e+2, s.encoding)
		put32(t, e+4, uint32(len(t)))
		t = append(t, sub...)
	}
	return t
}

// cmapFormat4 writes a format 4 subtable (OpenType cmap).
func cmapFormat4(entries []CmapEntry) []byte {
	sort.SliceStable(entries, func(i, j int) bool { return entries[i].Code < entries[j].Code })
	// Runs of consecutive codes on consecutive glyphs share one delta.
	type seg struct{ start, end, gid int }
	var segs []seg
	for _, e := range entries {
		c, g := int(e.Code), e.GID
		if n := len(segs); n > 0 {
			l := &segs[n-1]
			if c == l.end { // duplicate code: the first wins
				continue
			}
			if c == l.end+1 && g == l.gid+(c-l.start) {
				l.end = c
				continue
			}
		}
		segs = append(segs, seg{c, c, g})
	}
	segs = append(segs, seg{0xFFFF, 0xFFFF, 0})
	sc := len(segs)
	sub := make([]byte, 16+sc*8)
	put16(sub, 0, 4)
	put16(sub, 2, len(sub))
	put16(sub, 6, sc*2)
	pow, log := 1, 0
	for pow*2 <= sc {
		pow *= 2
		log++
	}
	put16(sub, 8, pow*2)
	put16(sub, 10, log)
	put16(sub, 12, sc*2-pow*2)
	for i, s := range segs {
		put16(sub, 14+i*2, s.end)
		put16(sub, 16+sc*2+i*2, s.start)
		put16(sub, 16+sc*4+i*2, (s.gid-s.start)&0xFFFF)
	}
	return sub
}

// SetAdvances copies f with the horizontal advances of some glyphs
// replaced (font units, by glyph). Every other table stays as it was, except
// the name table, which is left out (a font program inside a PDF names
// nothing, and the face's name need not travel with a document).
func SetAdvances(f *truetype.Font, adv map[int]int) ([]byte, error) {
	hm, hhea := f.Table("hmtx"), f.Table("hhea")
	if len(hhea) < 36 || f.NumHMetrics() == 0 {
		return nil, ErrFormat
	}
	n := f.NumHMetrics()
	grow := false
	for g := range adv {
		if g >= n {
			grow = true
		}
	}
	var newHmtx []byte
	newHhea := append([]byte(nil), hhea...)
	if grow {
		total := max(f.NumGlyphs, n)
		newHmtx = make([]byte, 4*total)
		for g := 0; g < total; g++ {
			a, l := hmtxOf(f, g)
			if v, ok := adv[g]; ok {
				a = clamp16(v)
			}
			put16(newHmtx, g*4, a)
			put16(newHmtx, g*4+2, l&0xFFFF)
		}
		put16(newHhea, 34, total)
	} else {
		newHmtx = append([]byte(nil), hm...)
		for g, v := range adv {
			if g >= 0 && g*4+2 <= len(newHmtx) {
				put16(newHmtx, g*4, clamp16(v))
			}
		}
	}
	var tables []outTable
	for _, tag := range tableTags(f) {
		switch tag {
		case "name":
			continue // a program inside a PDF names nothing: the font dictionary does
		case "hmtx":
			tables = append(tables, outTable{tag, newHmtx})
		case "hhea":
			tables = append(tables, outTable{tag, newHhea})
		case "head":
			h := append([]byte(nil), f.Table("head")...)
			if len(h) >= 12 {
				put32(h, 8, 0)
			}
			tables = append(tables, outTable{tag, h})
		default:
			tables = append(tables, outTable{tag, f.Table(tag)})
		}
	}
	version := uint32(0x00010000)
	if f.IsCFF {
		version = 0x4F54544F
	}
	return assemble(version, tables), nil
}

func tableTags(f *truetype.Font) []string { return f.Tags() }
