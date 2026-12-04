package truetype

import "sync"

// CMap is one subtable of the cmap table (OpenType cmap).
type CMap struct {
	PlatformID, EncodingID int
	Format                 int
	data                   []byte // the subtable, from its format field
}

// CMaps returns the font's character-map subtables in file order.
func (f *Font) CMaps() []CMap { return f.cmaps }

// FindCMap returns the subtable for a platform and encoding, or nil.
func (f *Font) FindCMap(pid, eid int) *CMap {
	for i := range f.cmaps {
		if f.cmaps[i].PlatformID == pid && f.cmaps[i].EncodingID == eid {
			return &f.cmaps[i]
		}
	}
	return nil
}

// UnicodeCMap returns the best Unicode subtable: (3,10), (0,x), (3,1).
func (f *Font) UnicodeCMap() *CMap {
	if c := f.FindCMap(3, 10); c != nil {
		return c
	}
	for i := range f.cmaps {
		if f.cmaps[i].PlatformID == 0 {
			return &f.cmaps[i]
		}
	}
	return f.FindCMap(3, 1)
}

func (f *Font) readCMaps() {
	t := f.tab("cmap")
	if len(t) < 4 {
		return
	}
	n := be16(t, 2)
	if n > 64 {
		n = 64
	}
	for i := 0; i < n; i++ {
		e := 4 + i*8
		if e+8 > len(t) {
			break
		}
		off := be32(t, e+4)
		if off < 0 || off+4 > len(t) {
			continue
		}
		f.cmaps = append(f.cmaps, CMap{
			PlatformID: be16(t, e), EncodingID: be16(t, e+2),
			Format: be16(t, off), data: t[off:],
		})
	}
}

// Lookup returns the glyph for a character code, 0 if unmapped.
func (c *CMap) Lookup(code uint32) int {
	d := c.data
	switch c.Format {
	case 0:
		if code < 256 && 6+int(code) < len(d) {
			return int(d[6+code])
		}
	case 2:
		return c.lookup2(code)
	case 4:
		return c.lookup4(code)
	case 6:
		first, cnt := be16(d, 6), be16(d, 8)
		if code >= uint32(first) && code < uint32(first+cnt) {
			return be16(d, 10+(int(code)-first)*2)
		}
	case 10:
		first, cnt := be32(d, 12), be32(d, 16)
		if int64(code) >= int64(first) && int64(code) < int64(first)+int64(cnt) {
			return be16(d, 20+(int(code)-first)*2)
		}
	case 12, 13:
		n := be32(d, 12)
		if n < 0 || 16+n*12 > len(d) {
			n = max(0, (len(d)-16)/12)
		}
		lo, hi := 0, n
		for lo < hi {
			m := (lo + hi) / 2
			s, e := uint32(be32(d, 16+m*12)), uint32(be32(d, 20+m*12))
			switch {
			case code < s:
				hi = m
			case code > e:
				lo = m + 1
			default:
				g := be32(d, 24+m*12)
				if c.Format == 12 {
					g += int(code - s)
				}
				return g
			}
		}
	}
	return 0
}

func (c *CMap) lookup4(code uint32) int {
	d := c.data
	if code > 0xFFFF {
		return 0
	}
	sc := be16(d, 6) / 2
	endO := 14
	startO := endO + sc*2 + 2
	deltaO := startO + sc*2
	rangeO := deltaO + sc*2
	if rangeO+sc*2 > len(d) {
		sc = max(0, (len(d)-16)/8)
		endO = 14
		startO = endO + sc*2 + 2
		deltaO = startO + sc*2
		rangeO = deltaO + sc*2
	}
	lo, hi := 0, sc
	for lo < hi {
		m := (lo + hi) / 2
		if uint32(be16(d, endO+m*2)) < code {
			lo = m + 1
		} else {
			hi = m
		}
	}
	if lo >= sc || uint32(be16(d, startO+lo*2)) > code {
		return 0
	}
	start := be16(d, startO+lo*2)
	delta := be16(d, deltaO+lo*2)
	ro := be16(d, rangeO+lo*2)
	if ro == 0 {
		return (int(code) + delta) & 0xFFFF
	}
	p := rangeO + lo*2 + ro + (int(code)-start)*2
	g := be16(d, p)
	if p+2 > len(d) || g == 0 {
		return 0
	}
	return (g + delta) & 0xFFFF
}

func (c *CMap) lookup2(code uint32) int {
	d := c.data
	if code > 0xFFFF {
		return 0
	}
	hi, lo := int(code>>8), int(code&0xFF)
	var k int
	if code < 256 {
		k = be16(d, 6+int(code)*2) / 8
		if k != 0 {
			return 0 // a lead byte, not a one-byte code
		}
		hi, lo = 0, int(code)
	} else {
		k = be16(d, 6+hi*2) / 8
		if k == 0 {
			return 0
		}
	}
	sh := 6 + 512 + k*8
	first, cnt, delta, ro := be16(d, sh), be16(d, sh+2), be16s(d, sh+4), be16(d, sh+6)
	if lo < first || lo >= first+cnt {
		return 0
	}
	p := sh + 6 + ro + (lo-first)*2
	g := be16(d, p)
	if p+2 > len(d) || g == 0 {
		return 0
	}
	return (g + delta) & 0xFFFF
}

// ReverseUnicode builds gid to Unicode from the cmap, the lowest code winning.
func (c *CMap) ReverseUnicode(maxGlyph int) map[int]uint32 {
	out := map[int]uint32{}
	add := func(code uint32, g int) {
		if g == 0 || g >= maxGlyph {
			return
		}
		if old, ok := out[g]; !ok || code < old {
			out[g] = code
		}
	}
	d := c.data
	switch c.Format {
	case 4:
		sc := be16(d, 6) / 2
		for i := 0; i < sc && 16+i*8+8 <= len(d); i++ {
			s, e := be16(d, 16+sc*2+i*2), be16(d, 14+i*2)
			for ch := s; ch <= e && ch < 0xFFFF; ch++ {
				add(uint32(ch), c.lookup4(uint32(ch)))
				if e-s > 0x10000 {
					break
				}
			}
		}
	case 12, 13:
		n := be32(d, 12)
		for i := 0; i < n && 28+i*12 <= len(d); i++ {
			s, e := uint32(be32(d, 16+i*12)), uint32(be32(d, 20+i*12))
			if e < s || e-s > 0x20000 {
				continue
			}
			for ch := s; ch <= e; ch++ {
				add(ch, c.Lookup(ch))
			}
		}
	case 0, 6, 10:
		for ch := uint32(0); ch < 0x10000; ch++ {
			add(ch, c.Lookup(ch))
			if c.Format == 0 && ch == 255 {
				break
			}
		}
	}
	return out
}

// readPost checks the post table and arranges for its glyph names to be read when first asked for: building
// the name list and index of a font with thousands of glyphs costs more than everything else a parse does, and
// most callers never look a glyph up by name.
func (f *Font) readPost() {
	t := f.tab("post")
	if len(t) < 32 {
		return
	}
	switch be32(t, 0) {
	case 0x00010000:
		n := min(f.NumGlyphs, len(macGlyphNames))
		f.post = &postNames{load: func() {
			f.setGlyphNames(func(g int) string {
				if g < n {
					return macGlyphNames[g]
				}
				return ""
			}, n)
		}}
		return
	case 0x00020000:
	default:
		return
	}
	if len(t) < 34 {
		return
	}
	n := be16(t, 32)
	if 34+n*2 > len(t) || n > maxPoints {
		return
	}
	f.post = &postNames{load: func() {
		var custom []string
		for p := 34 + n*2; p < len(t); {
			l := int(t[p])
			p++
			if p+l > len(t) {
				break
			}
			custom = append(custom, string(t[p:p+l]))
			p += l
		}
		f.setGlyphNames(func(g int) string {
			idx := be16(t, 34+g*2)
			switch {
			case idx >= 258 && idx-258 < len(custom):
				return custom[idx-258]
			case idx < 258:
				return macGlyphNames[idx]
			}
			return ""
		}, n)
	}}
}

// postNames is the glyph-name reading of the post table, run once on first use.
type postNames struct {
	once sync.Once
	load func()
}

// loadGlyphNames reads the post table's glyph names if there are any and they have not been read.
func (f *Font) loadGlyphNames() {
	if f.post != nil {
		f.post.once.Do(f.post.load)
	}
}

func (f *Font) setGlyphNames(name func(g int) string, n int) {
	f.glyphNames = make([]string, n)
	f.nameToGID = make(map[string]int, n)
	for g := 0; g < n; g++ {
		nm := name(g)
		f.glyphNames[g] = nm
		if nm != "" {
			if _, dup := f.nameToGID[nm]; !dup {
				f.nameToGID[nm] = g
			}
		}
	}
}

// GIDByName finds a glyph by its post table name.
func (f *Font) GIDByName(name string) (int, bool) {
	f.loadGlyphNames()
	g, ok := f.nameToGID[name]
	return g, ok
}

type nameRecord struct {
	id  int
	str string
}

func (f *Font) readNames() {
	t := f.tab("name")
	if len(t) < 6 {
		return
	}
	n, so := be16(t, 2), be16(t, 4)
	if n > 512 {
		n = 512
	}
	for i := 0; i < n; i++ {
		e := 6 + i*12
		if e+12 > len(t) {
			break
		}
		pid, id, ln, off := be16(t, e), be16(t, e+6), be16(t, e+8), so+be16(t, e+10)
		if id != 1 && id != 4 && id != 6 && id != 16 {
			continue
		}
		if off < 0 || off > len(t) || ln > len(t)-off {
			continue
		}
		raw := t[off : off+ln]
		var s []byte
		if pid == 0 || pid == 3 {
			for j := 0; j+1 < len(raw); j += 2 {
				if raw[j] == 0 {
					s = append(s, raw[j+1])
				}
			}
		} else {
			s = raw
		}
		f.names = append(f.names, nameRecord{id, string(s)})
	}
}

// Names returns the family, full, PostScript and typographic family names.
func (f *Font) Names() []string {
	var out []string
	for _, n := range f.names {
		out = append(out, n.str)
	}
	return out
}

var trickyPrefixes = []string{"mingliu", "pmingliu", "dfkaisb", "dfkaishu"}

// foldName keeps the ASCII letters and digits of a name, lower-cased, after
// dropping a six-letter subset tag and its plus sign.
func foldName(s string) string {
	if len(s) > 7 && s[6] == '+' {
		ok := true
		for i := 0; i < 6; i++ {
			if s[i] < 'A' || s[i] > 'Z' {
				ok = false
			}
		}
		if ok {
			s = s[7:]
		}
	}
	out := make([]byte, 0, len(s))
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= 'A' && c <= 'Z':
			out = append(out, c+32)
		case c >= 'a' && c <= 'z', c >= '0' && c <= '9':
			out = append(out, c)
		}
	}
	return string(out)
}

// Checksums of the font program tables of the fonts that need their glyph
// programs run (the 2001 MingLiU/PMingLiU release and DFKai-SB); subsetting
// copies the tables unchanged, so they identify a font whose names were removed.
var trickySignatures = [][3]uint32{
	{0x28233BF1, 0xA344A1EB, 0x05BCF058},
	{0x5A30CA3B, 0x13A42602, 0x11E5EAD4},
}

func (f *Font) tableChecksum(tag string) (uint32, bool) {
	t, ok := f.tables[tag]
	if !ok {
		return 0, false
	}
	var sum uint32
	d := f.data[t.off : t.off+t.length]
	for i := 0; i < len(d); i += 4 {
		var w uint32
		for j := 0; j < 4; j++ {
			w <<= 8
			if i+j < len(d) {
				w |= uint32(d[i+j])
			}
		}
		sum += w
	}
	return sum, true
}

// Tricky reports whether glyph programs run for this font: a name table
// entry that starts with one of the families whose composites are placed by
// their own instructions, or the table checksums of those fonts.
func (f *Font) Tricky() bool { return f.tricky }

func (f *Font) detectTricky() bool {
	if f.IsCFF || !f.HasTable("glyf") {
		return false
	}
	for _, n := range f.names {
		s := foldName(n.str)
		for _, p := range trickyPrefixes {
			if len(s) >= len(p) && s[:len(p)] == p {
				return true
			}
		}
	}
	a, ok1 := f.tableChecksum("fpgm")
	b, ok2 := f.tableChecksum("prep")
	c, ok3 := f.tableChecksum("cvt ")
	if ok1 && ok2 && ok3 {
		for _, sg := range trickySignatures {
			if sg == [3]uint32{a, b, c} {
				return true
			}
		}
	}
	return false
}
