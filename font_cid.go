package onepdf

import (
	"sync"

	"recursiveai.org/go/onepdf/device"
	"recursiveai.org/go/onepdf/internal/cmap"
	"recursiveai.org/go/onepdf/internal/fontdata"
)

// cidFont is a Type 0 font with its one descendant CIDFont (ISO 32000-2 9.7).
type cidFont struct {
	doc  *Document
	base string
	cm   *cmap.CMap

	dw       float64
	w        []widthRange
	dw2      [2]float64
	w2       []vertRange
	vert     bool
	prog     *fontProgram
	subst    bool
	cidToGID []byte
	hasMap   bool // /CIDToGIDMap is a stream
	toUni    *cmap.CMap
	ordering string
	cidUni   []uint32
	cache    glyphCache

	revCache map[int]uint32
	revDone  bool
}

const maxCIDToGID = 128 << 10

func loadCIDFont(d *Document, font *Dict) (textFont, error) {
	f := &cidFont{doc: d, dw: 1000, dw2: [2]float64{880, -1000}}
	base, _ := font.Name("BaseFont")
	f.base = string(base)
	switch e := font.Get("Encoding").(type) {
	case Name:
		f.cm = cmap.Predefined(string(e))
		if f.cm == nil {
			d.note(DiagWarning, -1, -1, "font %s: unknown CMap %s; using Identity-H", f.base, string(e))
			f.cm = cmap.Identity(false)
		}
	case *Stream:
		data, _ := e.Decode()
		if len(data) > 8<<20 {
			data = nil
		}
		f.cm = cmap.Parse(data, nil)
		if wm := e.Dict().IntOr("WMode", -1); wm >= 0 {
			f.cm.WMode = int(wm)
		}
		if u, ok := e.Dict().Get("UseCMap").(Name); ok && f.cm.Use == nil {
			f.cm.Use = cmap.Predefined(string(u))
		}
		f.cm.Prepare()
	default:
		f.cm = cmap.Identity(false)
	}
	f.vert = f.cm.WMode == 1
	f.toUni = toUnicodeMap(font)

	var desc *Dict
	var df *Dict
	if arr := font.Array("DescendantFonts"); arr != nil {
		df, _ = arr.Get(0).(*Dict)
	}
	if df != nil {
		desc = df.Dict("FontDescriptor")
		f.dw = df.RealOr("DW", 1000)
		f.w = parseW(df.Array("W"))
		if a := df.Array("DW2"); a != nil && a.Len() >= 2 {
			f.dw2 = [2]float64{a.Real(0, 880), a.Real(1, -1000)}
		}
		f.w2 = parseW2(df.Array("W2"))
		if csi := df.Dict("CIDSystemInfo"); csi != nil {
			if s, ok := csi.Text("Ordering"); ok {
				f.ordering = string(s)
			}
		}
		if s := df.Stream("CIDToGIDMap"); s != nil {
			if data, _ := s.Decode(); len(data) <= maxCIDToGID {
				f.cidToGID, f.hasMap = data, true
			}
		}
		if f.base == "" {
			bn, _ := df.Name("BaseFont")
			f.base = string(bn)
		}
	}
	f.prog = descriptorProgram(d, desc, f.base)
	if f.ordering == "" {
		f.ordering = orderingOfCMap(f.cm.Name)
	}
	f.cidUni = fontdata.CIDToUnicode(f.ordering)
	if f.prog == nil {
		req := FontRequest{Name: stripSubsetTag(f.base), Ordering: f.ordering, Vertical: f.vert}
		if desc != nil {
			fl := desc.IntOr("Flags", 0)
			req.Serif, req.FixedPitch, req.Symbolic = fl&2 != 0, fl&1 != 0, fl&4 != 0
			req.Italic = fl&64 != 0
		}
		if p := findSubstitute(d, req); p != nil {
			f.prog, f.subst = p, true
		}
	}
	return f, nil
}

// orderingOfCMap guesses the character collection from a predefined CMap name.
func orderingOfCMap(name string) string {
	for _, p := range [...]struct{ frag, ord string }{
		{"JIS", "Japan1"}, {"RKSJ", "Japan1"}, {"EUC-H", "Japan1"}, {"GB", "GB1"}, {"CNS", "CNS1"}, {"B5", "CNS1"}, {"ETen", "CNS1"},
		{"KSC", "Korea1"}, {"UniKS", "Korea1"}, {"AKR", "KR"},
	} {
		for i := 0; i+len(p.frag) <= len(name); i++ {
			if name[i:i+len(p.frag)] == p.frag {
				return p.ord
			}
		}
	}
	return ""
}

func (f *cidFont) nextCode(s []byte) (uint32, int) { return f.cm.NextCode(s) }
func (f *cidFont) vertical() bool                  { return f.vert }
func (f *cidFont) isWordSpace(code uint32, n int) bool {
	return n == 1 && code == 32
}

func (f *cidFont) type3(uint32) (*Stream, device.Matrix, *Dict, bool) {
	return nil, device.Matrix{}, nil, false
}

func (f *cidFont) cidOf(code uint32) uint32 {
	cid, _ := f.cm.CID(code, f.cm.CodeLen(code))
	return cid
}

func (f *cidFont) width(cid uint32) float64 {
	if w, ok := findWidth(f.w, cid); ok {
		return w
	}
	return f.dw
}

func (f *cidFont) advance(code uint32) (float64, float64) {
	cid := f.cidOf(code)
	w0 := f.width(cid) / 1000
	if !f.vert {
		return w0, 0
	}
	return w0, f.vertMetrics(cid).w1 / 1000
}

type vmetrics struct{ w1, vx, vy float64 }

func (f *cidFont) vertMetrics(cid uint32) vmetrics {
	for i := len(f.w2) - 1; i >= 0; i-- {
		if cid >= f.w2[i].lo && cid <= f.w2[i].hi {
			return vmetrics{f.w2[i].w1, f.w2[i].vx, f.w2[i].vy}
		}
	}
	return vmetrics{f.dw2[1], f.width(cid) / 2, f.dw2[0]}
}

func (f *cidFont) verticalOrigin(code uint32) (float64, float64) {
	m := f.vertMetrics(f.cidOf(code))
	return m.vx / 1000, m.vy / 1000
}

func (f *cidFont) glyph(code uint32) device.Glyph {
	g := f.cache.get(code, func() *cachedGlyph { return f.build(code) })
	out := g.g
	out.Width = f.width(f.cidOf(code)) / 1000
	if f.vert {
		m := f.vertMetrics(f.cidOf(code))
		out.VX, out.VY, out.W1 = m.vx/1000, m.vy/1000, m.w1/1000
	}
	return out
}

func (f *cidFont) reverseUnicode(gid int) string {
	tt := f.prog.tt
	if tt == nil {
		return ""
	}
	if !f.revDone {
		f.revDone = true
		f.revCache = reverseUnicodeMap(tt)
	}
	if u, ok := f.revCache[gid]; ok && u != 0 {
		return string(rune(u))
	}
	return ""
}

// gidOf returns the program glyph for a CID, -1 if none.
func (f *cidFont) gidOf(cid uint32) int {
	switch {
	case f.prog == nil:
		return -1
	case f.prog.tt != nil && !f.prog.tt.IsCFF:
		if f.hasMap {
			if int(cid)*2+1 < len(f.cidToGID) {
				return int(f.cidToGID[cid*2])<<8 | int(f.cidToGID[cid*2+1])
			}
			return 0
		}
		return int(cid)
	case f.prog.cf != nil:
		g, ok := f.prog.cf.GIDByCID(int(cid))
		if !ok {
			return -1
		}
		return g
	case f.prog.tt != nil:
		g, ok := f.prog.tt.CFF.GIDByCID(int(cid))
		if !ok {
			return -1
		}
		return g
	}
	return -1
}

func (f *cidFont) unicodeOf(code uint32, cid uint32, gid int) string {
	if s := toUnicodeText(f.toUni, code); s != "" {
		return s
	}
	n := f.cm.CodeLen(code)
	if f.cm.IsUnicodeCoded() {
		switch n {
		case 2:
			return string(rune(code))
		case 4:
			hi, lo := code>>16, code&0xFFFF
			if hi >= 0xD800 && hi < 0xDC00 && lo >= 0xDC00 && lo < 0xE000 {
				return string(rune(0x10000 + (hi-0xD800)<<10 + (lo - 0xDC00)))
			}
		}
	}
	if gid > 0 && f.prog != nil && f.prog.tt != nil && !f.subst {
		if s := f.reverseUnicode(gid); s != "" {
			return s
		}
	}
	if f.prog != nil && f.prog.cf != nil && !f.prog.cf.IsCID && gid >= 0 {
		if s := fontdata.GlyphToUnicode(f.prog.cf.GlyphName(gid)); s != "" {
			return s
		}
	}
	if int(cid) < len(f.cidUni) && f.cidUni[cid] != 0 {
		return string(rune(f.cidUni[cid]))
	}
	// CIDs the collection table leaves out: vertical variants and half-width
	// forms, read back from the -V and half-width CMaps.
	if r, ok := collectionExtras(f.ordering)[cid]; ok {
		return string(rune(r))
	}
	// The one-byte range of a legacy CMap is ASCII (half-width katakana in Shift-JIS).
	if n == 1 && !f.cm.IsUnicodeCoded() {
		switch {
		case code >= 0x20 && code < 0x7F:
			return string(rune(code))
		case code >= 0xA1 && code <= 0xDF && f.ordering == "Japan1":
			return string(rune(0xFF61 + code - 0xA1))
		}
	}
	return ""
}

var (
	extrasMu sync.Mutex
	extras   = map[string]map[uint32]uint32{}
)

// collectionExtras reads the vertical and half-width Unicode CMaps of a
// character collection backwards, giving CID to code point for CIDs the
// plain CID-to-Unicode table lacks. The lowest code wins.
func collectionExtras(ordering string) map[uint32]uint32 {
	extrasMu.Lock()
	defer extrasMu.Unlock()
	if m, ok := extras[ordering]; ok {
		return m
	}
	m := map[uint32]uint32{}
	extras[ordering] = m
	var names []string
	switch ordering {
	case "Japan1":
		names = []string{"UniJIS-UCS2-HW-H", "UniJIS-UCS2-HW-V", "UniJIS-UCS2-V", "UniJIS-UTF16-V"}
	case "GB1":
		names = []string{"UniGB-UCS2-V", "UniGB-UTF16-V"}
	case "CNS1":
		names = []string{"UniCNS-UCS2-V", "UniCNS-UTF16-V"}
	case "Korea1":
		names = []string{"UniKS-UCS2-V", "UniKS-UTF16-V"}
	case "KR":
		names = []string{"UniAKR-UTF16-V"}
	}
	for _, name := range names {
		c := cmap.Predefined(name)
		if c == nil {
			continue
		}
		c.EachRange(2, func(lo, hi, cid uint32) bool {
			if hi-lo > 0xFFFF {
				return true
			}
			for code := lo; code <= hi; code++ {
				k := cid + (code - lo)
				if old, ok := m[k]; !ok || code < old {
					m[k] = code
				}
			}
			return true
		})
	}
	return m
}

func (f *cidFont) build(code uint32) *cachedGlyph {
	cg := &cachedGlyph{g: device.Glyph{Code: code}}
	cid := f.cidOf(code)
	gid := f.gidOf(cid)
	cg.g.Unicode = f.unicodeOf(code, cid, gid)
	if f.subst {
		if r := firstRune(cg.g.Unicode); r >= 0 {
			if tt := f.prog.tt; tt != nil {
				if c := tt.UnicodeCMap(); c != nil {
					if g := c.Lookup(uint32(r)); g != 0 {
						if o, ok := f.prog.outlineByGID(g); ok && o.path != nil && !o.path.Empty() {
							cg.g.Outline = scaledPath(o.path, substituteScale(f.width(cid)/1000, o.advance))
						}
					}
				}
			}
		}
		return cg
	}
	if gid >= 0 {
		if o, ok := f.prog.outlineByGID(gid); ok {
			cg.g.HasGID, cg.g.GID = true, uint32(gid)
			if o.path != nil && !o.path.Empty() {
				cg.g.Outline = o.path
			}
		}
	}
	return cg
}
