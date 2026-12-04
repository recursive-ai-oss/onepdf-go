package onepdf

import (
	"sync"
	"sync/atomic"

	"recursiveai.org/go/onepdf/device"
	"recursiveai.org/go/onepdf/internal/cmap"
	"recursiveai.org/go/onepdf/internal/fontdata"
)

// simpleFont is a Type 1, MMType1 or TrueType font (ISO 32000-2 9.6).
type simpleFont struct {
	doc      *Document
	base     string
	enc      [256]string
	hasEnc   bool // an /Encoding entry names the glyphs
	symbolic bool

	first     int
	widths    []float64
	hasWidths bool
	missing   float64
	std       *fontdata.Core14
	stdName   string

	toUni *cmap.CMap
	prog  *fontProgram
	subst bool // prog is a provider's stand-in
	cache glyphCache
	fast  [256]atomic.Pointer[cachedGlyph] // lock-free reads of what cache holds for the one-byte codes

	revCache map[int]uint32
	revDone  bool

	// widthTab holds width for the 256 one-byte codes, filled on first use:
	// the standard-font path looks glyph names up in a map for every character.
	widthOnce sync.Once
	widthTab  [256]float64
}

func loadSimpleFont(d *Document, font *Dict, subtype string) (textFont, error) {
	f := &simpleFont{doc: d}
	base, _ := font.Name("BaseFont")
	f.base = string(base)
	desc := font.Dict("FontDescriptor")
	flags := int64(0)
	if desc != nil {
		flags = desc.IntOr("Flags", 0)
		f.missing = desc.RealOr("MissingWidth", 0)
	}
	f.symbolic = flags&4 != 0 && flags&32 == 0
	f.prog = descriptorProgram(d, desc, f.base)
	f.toUni = toUnicodeMap(font)
	f.stdName = standard14Name(f.base)
	if f.stdName != "" && f.prog == nil {
		f.std = fontdata.Core14Face(f.stdName)
		if f.stdName == "Symbol" || f.stdName == "ZapfDingbats" {
			f.symbolic = true
		}
	}

	if w := font.Array("Widths"); w != nil {
		f.hasWidths = true
		f.first = int(font.IntOr("FirstChar", 0))
		f.widths = make([]float64, min(w.Len(), 512))
		for i := range f.widths {
			f.widths[i] = w.Real(i, 0)
		}
	}

	f.buildEncoding(font)

	if f.prog == nil {
		req := FontRequest{
			Name: stripSubsetTag(f.base), Standard14: f.stdName,
			Bold:   containsFold(f.base, "bold"),
			Italic: flags&64 != 0 || containsFold(f.base, "italic") || containsFold(f.base, "oblique"),
			Serif:  flags&2 != 0, FixedPitch: flags&1 != 0, Symbolic: flags&4 != 0,
		}
		if p := findSubstitute(d, req); p != nil {
			f.prog, f.subst = p, true
		}
	}
	return f, nil
}

func containsFold(s, sub string) bool {
	s, sub = asciiLower(s), asciiLower(sub)
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}

// buildEncoding follows ISO 32000-2 9.6.5: the base encoding, then /Differences.
func (f *simpleFont) buildEncoding(font *Dict) {
	var base *[256]string
	var diffs *Array
	switch e := font.Get("Encoding").(type) {
	case Name:
		base = baseEncodingByName(string(e))
		f.hasEnc = base != nil
	case *Dict:
		f.hasEnc = true
		if n, ok := e.Name("BaseEncoding"); ok {
			base = baseEncodingByName(string(n))
		}
		diffs = e.Array("Differences")
	}
	if base == nil {
		// No named base: the program's own encoding, else the standard face's
		// built-in encoding, else StandardEncoding.
		switch {
		case f.prog != nil && f.prog.hasBuiltinEncoding():
			for c := 0; c < 256; c++ {
				f.enc[c] = f.prog.builtinName(c)
			}
		case f.stdName == "Symbol" || f.stdName == "ZapfDingbats":
			f.enc = *fontdata.Encoding(f.stdName)
		case f.symbolic && f.prog != nil && f.prog.tt != nil:
			// symbolic TrueType: codes go straight to the font's cmap
		default:
			f.enc = fontdata.StandardEncoding
		}
	} else {
		f.enc = *base
	}
	if diffs != nil {
		code := 0
		for i := 0; i < diffs.Len(); i++ {
			switch v := diffs.Get(i).(type) {
			case Int:
				code = int(v)
			case Real:
				code = int(v)
			case Name:
				if code >= 0 && code < 256 {
					f.enc[code] = string(v)
				}
				code++
			}
		}
	}
}

func (f *simpleFont) nextCode(s []byte) (uint32, int) {
	if len(s) == 0 {
		return 0, 0
	}
	return uint32(s[0]), 1
}

func (f *simpleFont) vertical() bool                       { return false }
func (f *simpleFont) verticalOrigin(uint32) (x, y float64) { return 0, 0 }
func (f *simpleFont) isWordSpace(code uint32, n int) bool  { return n == 1 && code == 32 }

func (f *simpleFont) type3(uint32) (*Stream, device.Matrix, *Dict, bool) {
	return nil, device.Matrix{}, nil, false
}

// width returns the advance of a code in thousandths of an em, or -1 when
// the font program decides.
func (f *simpleFont) width(code uint32) float64 {
	if code < 256 {
		f.widthOnce.Do(func() {
			for c := range f.widthTab {
				f.widthTab[c] = f.widthOf(uint32(c))
			}
		})
		return f.widthTab[code]
	}
	return f.widthOf(code)
}

func (f *simpleFont) widthOf(code uint32) float64 {
	if f.hasWidths {
		if i := int(code) - int(f.first); i >= 0 && i < len(f.widths) {
			return f.widths[i]
		}
		return f.missing
	}
	if f.std != nil && code < 256 {
		if name := f.enc[code]; name != "" {
			if w, ok := f.std.ByName[name]; ok {
				return w
			}
		}
		if f.std.HasCode[code] && !f.hasEnc {
			return f.std.ByCode[code]
		}
		return f.missing
	}
	return -1
}

func (f *simpleFont) advance(code uint32) (float64, float64) {
	if code > 255 {
		return 0, 0
	}
	if w := f.width(code); w >= 0 {
		return w / 1000, 0
	}
	return f.entry(code).w, 0
}

func (f *simpleFont) glyph(code uint32) device.Glyph {
	if code > 255 {
		return device.Glyph{Code: code}
	}
	g := f.entry(code)
	out := g.g
	if w := f.width(code); w >= 0 {
		out.Width = w / 1000
	} else {
		out.Width = g.w
	}
	return out
}

func (f *simpleFont) entry(code uint32) *cachedGlyph {
	if code < 256 {
		if g := f.fast[code].Load(); g != nil {
			return g
		}
	}
	g := f.cache.get(code, func() *cachedGlyph { return f.build(code) })
	if code < 256 {
		f.fast[code].Store(g)
	}
	return g
}

// reverseUnicode returns the code point the program's cmap read backwards
// gives a glyph (the lowest code wins).
func (f *simpleFont) reverseUnicode(gid int) string {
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

func (f *simpleFont) build(code uint32) *cachedGlyph {
	cg := &cachedGlyph{g: device.Glyph{Code: code}}
	name := f.enc[code]
	text := toUnicodeText(f.toUni, code)
	if text == "" && name != "" {
		text = fontdata.GlyphToUnicode(name)
	}
	var out glyphOutline
	found := false
	switch {
	case f.prog == nil:
	case f.prog.tt != nil && !f.prog.tt.IsCFF && !f.subst:
		gid := f.ttGID(code, name)
		out, found = f.prog.outlineByGID(gid)
		if text == "" && gid > 0 {
			text = f.reverseUnicode(gid)
		}
		cg.g.HasGID, cg.g.GID = found, uint32(max(gid, 0))
	default:
		var gid int
		gid, out, found = f.nameGlyph(code, name, &text)
		if found && gid >= 0 {
			cg.g.HasGID, cg.g.GID = true, uint32(gid)
		}
	}
	cg.g.Unicode = text
	if found {
		cg.w = out.advance
		path := out.path
		if f.subst {
			path = scaledPath(path, substituteScale(f.widthOr(code, out.advance), out.advance))
		}
		if path != nil && !path.Empty() {
			cg.g.Outline = path
		}
	}
	return cg
}

func (f *simpleFont) widthOr(code uint32, def float64) float64 {
	if w := f.width(code); w >= 0 {
		return w / 1000
	}
	return def
}

// nameGlyph finds a glyph in a Type 1 or CFF program (or a stand-in) by the
// encoding's name, then the name before a period, the program's own
// encoding and a uniXXXX name.
func (f *simpleFont) nameGlyph(code uint32, name string, text *string) (int, glyphOutline, bool) {
	try := func(n string) (int, glyphOutline, bool) {
		if n == "" {
			return -1, glyphOutline{}, false
		}
		return f.prog.outlineByName(n)
	}
	if gid, g, ok := try(name); ok {
		return gid, g, true
	}
	for i := 1; i < len(name); i++ {
		if name[i] == '.' {
			if gid, g, ok := try(name[:i]); ok {
				return gid, g, true
			}
			break
		}
	}
	if !f.subst {
		if bn := f.prog.builtinName(int(code)); bn != "" && (name == "" || !f.hasEnc) {
			if gid, g, ok := try(bn); ok {
				if *text == "" {
					*text = fontdata.GlyphToUnicode(bn)
				}
				return gid, g, true
			}
		}
	}
	if r := firstRune(*text); r >= 0 {
		if gid, g, ok := try(uniName(r)); ok {
			return gid, g, true
		}
		if f.subst {
			return f.substByUnicode(r)
		}
	}
	return -1, glyphOutline{}, false
}

func uniName(r int) string {
	const hex = "0123456789ABCDEF"
	if r > 0xFFFF {
		return ""
	}
	return "uni" + string([]byte{hex[r>>12&15], hex[r>>8&15], hex[r>>4&15], hex[r&15]})
}

func (f *simpleFont) substByUnicode(r int) (int, glyphOutline, bool) {
	return f.prog.byUnicode(r)
}

// ttGID selects the glyph of an embedded TrueType font by the rules of
// ISO 32000-2 9.6.5.4, trying each only if the previous found glyph 0.
func (f *simpleFont) ttGID(code uint32, name string) int {
	tt := f.prog.tt
	if len(tt.CMaps()) == 0 {
		// A subset with no usable cmap: codes are glyph indices.
		if int(code) < tt.NumGlyphs {
			return int(code)
		}
		return 0
	}
	gid := 0
	if f.hasEnc && !f.symbolic && name != "" {
		if r := firstRune(fontdata.GlyphToUnicode(name)); r >= 0 {
			if c := tt.FindCMap(3, 1); c != nil {
				gid = c.Lookup(uint32(r))
			} else if c := tt.UnicodeCMap(); c != nil {
				gid = c.Lookup(uint32(r))
			}
		}
		if gid == 0 {
			if mc, ok := macRomanCode(name); ok {
				if c := tt.FindCMap(1, 0); c != nil {
					gid = c.Lookup(uint32(mc))
				}
			}
		}
		if gid == 0 {
			if g, ok := tt.GIDByName(name); ok {
				gid = g
			}
		}
	}
	if gid == 0 {
		if c := tt.FindCMap(3, 0); c != nil {
			for _, off := range [...]uint32{0, 0xF000, 0xF100, 0xF200} {
				if gid = c.Lookup(code | off); gid != 0 {
					break
				}
			}
		}
	}
	if gid == 0 {
		if c := tt.FindCMap(1, 0); c != nil {
			gid = c.Lookup(code)
		}
	}
	if gid == 0 {
		if c := tt.UnicodeCMap(); c != nil {
			if wn := fontdata.WinAnsiEncoding[code]; wn != "" {
				if r := firstRune(fontdata.GlyphToUnicode(wn)); r >= 0 {
					gid = c.Lookup(uint32(r))
				}
			}
			if gid == 0 {
				gid = c.Lookup(code)
			}
		}
	}
	return gid
}
