// Package truetype reads TrueType and OpenType font programs: the sfnt
// table directory, character maps, metrics, glyf outlines (with composites)
// and, for OpenType-CFF, the CFF table through package cff.
//
// All table offsets and lengths are checked before use, composite glyphs
// are bounded in depth and component count, and nothing recurses on input
// depth beyond a small fixed counter.
package truetype

import (
	"errors"
	"sort"

	"recursiveai.org/go/onepdf/device"
	"recursiveai.org/go/onepdf/internal/cff"
)

// Errors.
var (
	ErrFormat = errors.New("truetype: malformed font program")
	ErrLimit  = errors.New("truetype: limit exceeded")
)

const (
	maxTables     = 256
	maxCompDepth  = 8
	maxComponents = 1024
	maxPoints     = 1 << 16
)

type table struct{ off, length int }

// Font is a parsed sfnt font.
type Font struct {
	data       []byte
	tables     map[string]table
	UnitsPerEm int
	NumGlyphs  int
	// IsCFF is true for OpenType with a CFF table.
	IsCFF bool
	// CFF is the font program of an OpenType-CFF font.
	CFF *cff.Font

	locaLong    bool
	numHMetrics int
	cmaps       []CMap
	post        *postNames // set when the post table has glyph names; loadGlyphNames reads them
	glyphNames  []string
	nameToGID   map[string]int
	tricky      bool
	hintFailed  bool
	warned      bool
	hinter      *hinter
	names       []nameRecord
	// Warn is called once when a glyph program fails and the plain outline is used.
	Warn func(msg string)
}

// HasTable reports whether the font has the table.
func (f *Font) HasTable(tag string) bool { _, ok := f.tables[tag]; return ok }

func (f *Font) tab(tag string) []byte {
	t, ok := f.tables[tag]
	if !ok {
		return nil
	}
	return f.data[t.off : t.off+t.length]
}

func be16(b []byte, o int) int {
	if o < 0 || o+2 > len(b) {
		return 0
	}
	return int(b[o])<<8 | int(b[o+1])
}

func be16s(b []byte, o int) int { return int(int16(be16(b, o))) }

func be32(b []byte, o int) int {
	if o < 0 || o+4 > len(b) {
		return 0
	}
	return int(uint32(b[o])<<24 | uint32(b[o+1])<<16 | uint32(b[o+2])<<8 | uint32(b[o+3]))
}

// Parse reads an sfnt (or the first font of a collection).
func Parse(data []byte) (*Font, error) { return ParseFace(data, 0) }

// NumFaces returns the number of fonts in a collection, 1 for a plain sfnt.
func NumFaces(data []byte) int {
	if len(data) >= 16 && string(data[:4]) == "ttcf" {
		return min(be32(data, 8), 1024)
	}
	return 1
}

// Table returns the raw bytes of a table, nil when the font has none. The
// slice aliases the font data.
func (f *Font) Table(tag string) []byte { return f.tab(tag) }

// Tags returns the tags of the font's tables in alphabetical order.
func (f *Font) Tags() []string {
	out := make([]string, 0, len(f.tables))
	for t := range f.tables {
		out = append(out, t)
	}
	sort.Strings(out)
	return out
}

// GlyphData returns the raw glyf record of a glyph, nil for an empty or
// out-of-range glyph. The slice aliases the font data.
func (f *Font) GlyphData(gid int) []byte {
	if gid < 0 || gid >= f.NumGlyphs {
		return nil
	}
	return f.glyphData(gid)
}

// NumHMetrics returns the number of full entries in the hmtx table.
func (f *Font) NumHMetrics() int { return f.numHMetrics }

// ParseFace reads font number face of a collection; a plain sfnt has only
// face 0.
func ParseFace(data []byte, face int) (*Font, error) {
	if len(data) < 12 || face < 0 {
		return nil, ErrFormat
	}
	base := 0
	if string(data[:4]) == "ttcf" {
		if face >= NumFaces(data) || 12+face*4+4 > len(data) {
			return nil, ErrFormat
		}
		base = be32(data, 12+face*4)
		if base <= 0 || base+12 > len(data) {
			return nil, ErrFormat
		}
	} else if face != 0 {
		return nil, ErrFormat
	}
	switch string(data[base : base+4]) {
	case "\x00\x01\x00\x00", "true", "OTTO", "typ1":
	default:
		return nil, ErrFormat
	}
	n := be16(data, base+4)
	if n == 0 || n > maxTables || base+12+n*16 > len(data) {
		return nil, ErrFormat
	}
	f := &Font{data: data, tables: make(map[string]table, n)}
	for i := 0; i < n; i++ {
		e := base + 12 + i*16
		off, ln := be32(data, e+8), be32(data, e+12)
		if off < 0 || ln < 0 || off > len(data) {
			continue
		}
		if ln > len(data)-off { // a truncated table keeps what is there
			ln = len(data) - off
		}
		t := string(data[e : e+4])
		if _, dup := f.tables[t]; !dup {
			f.tables[t] = table{off, ln}
		}
	}
	head := f.tab("head")
	if len(head) >= 54 {
		f.UnitsPerEm = be16(head, 18)
		f.locaLong = be16(head, 50) != 0
	}
	if f.UnitsPerEm < 16 || f.UnitsPerEm > 16384 {
		f.UnitsPerEm = 1000
		if f.HasTable("glyf") {
			f.UnitsPerEm = 2048
		}
	}
	if maxp := f.tab("maxp"); len(maxp) >= 6 {
		f.NumGlyphs = be16(maxp, 4)
	}
	if hhea := f.tab("hhea"); len(hhea) >= 36 {
		f.numHMetrics = be16(hhea, 34)
	}
	if ct := f.tab("CFF "); ct != nil {
		c, err := cff.Parse(ct)
		if err != nil {
			return nil, err
		}
		f.CFF, f.IsCFF = c, true
		if f.NumGlyphs == 0 || f.NumGlyphs > c.NumGlyphs {
			f.NumGlyphs = c.NumGlyphs
		}
	} else if f.HasTable("glyf") && f.HasTable("loca") {
		ln := len(f.tab("loca"))
		maxg := ln/2 - 1
		if f.locaLong {
			maxg = ln/4 - 1
		}
		if f.NumGlyphs == 0 || f.NumGlyphs > maxg {
			f.NumGlyphs = max(maxg, 0)
		}
	} else {
		return nil, ErrFormat
	}
	f.readCMaps()
	f.readPost()
	f.readNames()
	f.tricky = f.detectTricky()
	return f, nil
}

// Advance returns the advance width of a glyph in em units.
func (f *Font) Advance(gid int) float64 {
	hm := f.tab("hmtx")
	if f.numHMetrics == 0 || hm == nil {
		return 0
	}
	i := gid
	if i >= f.numHMetrics {
		i = f.numHMetrics - 1
	}
	if i < 0 {
		return 0
	}
	return float64(be16(hm, i*4)) / float64(f.UnitsPerEm)
}

// HasMetrics reports whether the font has horizontal metrics.
func (f *Font) HasMetrics() bool { return f.numHMetrics > 0 && f.tab("hmtx") != nil }

// Outline returns the outline of glyph gid in em space. Glyph programs run
// only for the tricky fonts (see Tricky).
func (f *Font) Outline(gid int) (*device.Path, error) {
	if gid < 0 || gid >= f.NumGlyphs {
		return nil, ErrFormat
	}
	if f.IsCFF {
		g, err := f.CFF.Outline(gid)
		if err != nil {
			return nil, err
		}
		return g.Path, nil
	}
	if f.tricky && !f.hintFailed {
		hp, err := f.hintGlyph(gid)
		if err == nil {
			return pathOf(hp, 1.0/(64*float64(f.UnitsPerEm))), nil
		}
		f.hintFailed = true
		if f.Warn != nil {
			f.Warn("font program failed; using the plain outline: " + err.Error())
		}
	}
	g, err := f.loadGlyph(gid)
	if err != nil {
		return nil, err
	}
	return pathOf(g, 1/float64(f.UnitsPerEm)), nil
}

// pt is a glyph point; coordinates are in font units (26.6 when hinting).
type pt struct {
	x, y int32
	on   bool
}

// outline is a glyph as TrueType stores it.
type outline struct {
	pts   []pt
	ends  []int
	instr []byte
}

func (f *Font) glyphData(gid int) []byte {
	loca, glyf := f.tab("loca"), f.tab("glyf")
	var a, b int
	if f.locaLong {
		if (gid+2)*4 > len(loca) {
			return nil
		}
		a, b = be32(loca, gid*4), be32(loca, gid*4+4)
	} else {
		if (gid+2)*2 > len(loca) {
			return nil
		}
		a, b = be16(loca, gid*2)*2, be16(loca, gid*2+2)*2
	}
	if a < 0 || a >= len(glyf) || b <= a {
		return nil
	}
	if b > len(glyf) {
		b = len(glyf)
	}
	return glyf[a:b]
}

// loader assembles a glyph; when run is set, each simple glyph and the
// composite as a whole is passed through the glyph program.
type loader struct {
	f     *Font
	comps int
	run   func(o *outline, composite bool, gid int) error
}

func (f *Font) loadGlyph(gid int) (*outline, error) {
	l := &loader{f: f}
	return l.load(gid, 0)
}

func (l *loader) load(gid, depth int) (*outline, error) {
	d := l.f.glyphData(gid)
	if len(d) < 10 {
		return &outline{}, nil
	}
	nc := be16s(d, 0)
	var o *outline
	var err error
	if nc >= 0 {
		o, err = l.simple(d, nc)
		if err == nil && l.run != nil { // hinting works in 26.6 pixels at one pixel per unit
			for i := range o.pts {
				o.pts[i].x *= 64
				o.pts[i].y *= 64
			}
		}
	} else {
		if depth >= maxCompDepth {
			return nil, ErrLimit
		}
		o, err = l.composite(d, depth)
	}
	if err == nil && l.run != nil && len(o.instr) > 0 {
		err = l.run(o, nc < 0, gid)
	}
	return o, err
}

func (l *loader) simple(d []byte, nc int) (*outline, error) {
	o := &outline{}
	p := 10
	if nc == 0 {
		return o, nil
	}
	if p+nc*2+2 > len(d) {
		return nil, ErrFormat
	}
	last := -1
	for i := 0; i < nc; i++ {
		e := be16(d, p+i*2)
		if e < last {
			return nil, ErrFormat
		}
		last = e
		o.ends = append(o.ends, e)
	}
	np := last + 1
	if np > maxPoints {
		return nil, ErrLimit
	}
	p += nc * 2
	il := be16(d, p)
	p += 2
	if il > len(d)-p {
		return nil, ErrFormat
	}
	o.instr = d[p : p+il]
	p += il
	flags := make([]byte, np)
	for i := 0; i < np; {
		if p >= len(d) {
			return nil, ErrFormat
		}
		fl := d[p]
		p++
		flags[i] = fl
		i++
		if fl&8 != 0 {
			if p >= len(d) {
				return nil, ErrFormat
			}
			r := int(d[p])
			p++
			for ; r > 0 && i < np; r-- {
				flags[i] = fl
				i++
			}
		}
	}
	o.pts = make([]pt, np)
	read := func(short, same byte, set func(i int, v int32)) error {
		v := int32(0)
		for i := 0; i < np; i++ {
			fl := flags[i]
			switch {
			case fl&short != 0:
				if p >= len(d) {
					return ErrFormat
				}
				dv := int32(d[p])
				p++
				if fl&same == 0 {
					dv = -dv
				}
				v += dv
			case fl&same == 0:
				if p+2 > len(d) {
					return ErrFormat
				}
				v += int32(int16(be16(d, p)))
				p += 2
			}
			set(i, v)
		}
		return nil
	}
	if err := read(2, 16, func(i int, v int32) { o.pts[i].x = v }); err != nil {
		return nil, err
	}
	if err := read(4, 32, func(i int, v int32) { o.pts[i].y = v }); err != nil {
		return nil, err
	}
	for i := range o.pts {
		o.pts[i].on = flags[i]&1 != 0
	}
	return o, nil
}

func (l *loader) composite(d []byte, depth int) (*outline, error) {
	out := &outline{}
	p := 10
	for {
		if p+4 > len(d) {
			return nil, ErrFormat
		}
		fl := be16(d, p)
		gid := be16(d, p+2)
		p += 4
		var a1, a2 int
		if fl&1 != 0 { // ARG_1_AND_2_ARE_WORDS
			if p+4 > len(d) {
				return nil, ErrFormat
			}
			if fl&2 != 0 {
				a1, a2 = be16s(d, p), be16s(d, p+2)
			} else {
				a1, a2 = be16(d, p), be16(d, p+2)
			}
			p += 4
		} else {
			if p+2 > len(d) {
				return nil, ErrFormat
			}
			if fl&2 != 0 {
				a1, a2 = int(int8(d[p])), int(int8(d[p+1]))
			} else {
				a1, a2 = int(d[p]), int(d[p+1])
			}
			p += 2
		}
		xx, yx, xy, yy := 1.0, 0.0, 0.0, 1.0 // x' = xx*x + xy*y ; y' = yx*x + yy*y
		f2 := func(o int) float64 { return float64(be16s(d, o)) / 16384 }
		switch {
		case fl&8 != 0:
			if p+2 > len(d) {
				return nil, ErrFormat
			}
			xx = f2(p)
			yy = xx
			p += 2
		case fl&0x40 != 0:
			if p+4 > len(d) {
				return nil, ErrFormat
			}
			xx, yy = f2(p), f2(p+2)
			p += 4
		case fl&0x80 != 0:
			if p+8 > len(d) {
				return nil, ErrFormat
			}
			xx, yx, xy, yy = f2(p), f2(p+2), f2(p+4), f2(p+6)
			p += 8
		}
		l.comps++
		if l.comps > maxComponents {
			return nil, ErrLimit
		}
		sub, err := l.load(gid, depth+1)
		if err != nil {
			return nil, err
		}
		base := len(out.pts)
		pts := make([]pt, len(sub.pts))
		scaled := xx != 1 || yy != 1 || xy != 0 || yx != 0
		for i, q := range sub.pts {
			x, y := float64(q.x), float64(q.y)
			if scaled {
				x, y = float64(xx*float64(q.x))+float64(xy*float64(q.y)), float64(yx*float64(q.x))+float64(yy*float64(q.y))
			}
			pts[i] = pt{int32(roundHalf(x)), int32(roundHalf(y)), q.on}
		}
		var dx, dy float64
		if fl&2 != 0 { // ARGS_ARE_XY_VALUES
			dx, dy = float64(a1), float64(a2)
			if l.run != nil { // offsets are in 26.6 pixels at one pixel per unit
				dx, dy = dx*64, dy*64
			}
			if fl&0x800 != 0 && scaled { // SCALED_COMPONENT_OFFSET
				dx, dy = float64(xx*dx)+float64(xy*dy), float64(yx*dx)+float64(yy*dy)
			}
		} else if a1 < base && a2 < len(pts) { // point matching: parent point a1 with child point a2
			dx = float64(out.pts[a1].x - pts[a2].x)
			dy = float64(out.pts[a1].y - pts[a2].y)
		}
		for i := range pts {
			pts[i].x += int32(roundHalf(dx))
			pts[i].y += int32(roundHalf(dy))
		}
		for _, e := range sub.ends {
			out.ends = append(out.ends, e+base)
		}
		out.pts = append(out.pts, pts...)
		if len(out.pts) > maxPoints {
			return nil, ErrLimit
		}
		if fl&0x20 == 0 { // no MORE_COMPONENTS
			if fl&0x100 != 0 && p+2 <= len(d) { // WE_HAVE_INSTRUCTIONS
				n := be16(d, p)
				p += 2
				if n <= len(d)-p {
					out.instr = d[p : p+n]
				}
			}
			break
		}
	}
	return out, nil
}

func roundHalf(v float64) float64 {
	if v < 0 {
		return -float64(int64(-v + 0.5))
	}
	return float64(int64(v + 0.5))
}

// pathOf converts a TrueType outline to a path of lines and cubics.
func pathOf(o *outline, scale float64) *device.Path {
	p := &device.Path{}
	start := 0
	for _, e := range o.ends {
		if e < start || e >= len(o.pts) {
			break
		}
		contour(p, o.pts[start:e+1], scale)
		start = e + 1
	}
	return p
}

func contour(p *device.Path, c []pt, s float64) {
	n := len(c)
	if n < 1 {
		return
	}
	P := func(q pt) (float64, float64) { return float64(float64(q.x) * s), float64(float64(q.y) * s) }
	first := -1
	for i, q := range c {
		if q.on {
			first = i
			break
		}
	}
	var sx, sy float64
	var order []pt
	if first >= 0 {
		sx, sy = P(c[first])
		order = append(append(order, c[first+1:]...), c[:first]...)
	} else { // every point off the curve: start at the midpoint of the last and first
		if n < 2 {
			return
		}
		x0, y0 := P(c[0])
		x1, y1 := P(c[n-1])
		sx, sy = (x0+x1)/2, (y0+y1)/2
		order = c
	}
	p.Move(sx, sy)
	var cx, cy float64
	haveCtl := false
	for _, q := range order {
		x, y := P(q)
		if q.on {
			if haveCtl {
				p.Quad(cx, cy, x, y)
				haveCtl = false
			} else {
				p.Line(x, y)
			}
		} else {
			if haveCtl {
				p.Quad(cx, cy, (cx+x)/2, (cy+y)/2)
			}
			cx, cy, haveCtl = x, y, true
		}
	}
	if haveCtl {
		p.Quad(cx, cy, sx, sy)
	}
	p.Close()
}
