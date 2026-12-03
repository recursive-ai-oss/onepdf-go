package onepdf

import (
	"bytes"
	"sync"

	"recursiveai.org/go/onepdf/device"
	"recursiveai.org/go/onepdf/internal/cff"
	"recursiveai.org/go/onepdf/internal/fontdata"
	"recursiveai.org/go/onepdf/internal/truetype"
	"recursiveai.org/go/onepdf/internal/type1"
)

// maxFontProgram bounds an embedded font program (ISO 32000-2 9.9).
const maxFontProgram = 64 << 20

// fontProgram is a parsed embedded or substitute font program of any kind.
type fontProgram struct {
	t1 *type1.Font
	cf *cff.Font
	tt *truetype.Font

	// A stand-in from a provider may name more faces for characters it lacks
	// and a mapping applied to Unicode values before its character map.
	mapCP     func(int) int
	fbSubs    []*Substitute
	fbOnce    sync.Once
	fallbacks []*fontProgram
}

// parseFontProgram reads a program by looking at its bytes, not at what the
// PDF says it is: producers mislabel them often.
func parseFontProgram(data []byte) (*fontProgram, error) { return parseFontProgramFace(data, 0) }

// parseFontProgramFace reads font number face of a collection.
func parseFontProgramFace(data []byte, face int) (*fontProgram, error) {
	switch {
	case len(data) >= 4 && (string(data[:4]) == "OTTO" || string(data[:4]) == "true" || string(data[:4]) == "ttcf" ||
		string(data[:4]) == "\x00\x01\x00\x00" || string(data[:4]) == "typ1"):
		tt, err := truetype.ParseFace(data, face)
		if err != nil {
			return nil, err
		}
		return &fontProgram{tt: tt}, nil
	case len(data) >= 4 && data[0] == 1 && data[1] == 0 && data[2] >= 4 && data[3] >= 1 && data[3] <= 4:
		cf, err := cff.Parse(data)
		if err != nil {
			return nil, err
		}
		return &fontProgram{cf: cf}, nil
	case len(data) >= 2 && (data[0] == 0x80 || bytes.HasPrefix(data, []byte("%!"))) || bytes.Contains(data[:min(len(data), 1024)], []byte("FontType")):
		t1, err := type1.Parse(data)
		if err != nil {
			return nil, err
		}
		return &fontProgram{t1: t1}, nil
	}
	if t1, err := type1.Parse(data); err == nil {
		return &fontProgram{t1: t1}, nil
	}
	return nil, truetype.ErrFormat
}

// glyphOutline is one glyph's outline and the advance the program gives it.
type glyphOutline struct {
	path    *device.Path
	advance float64 // em; 0 and !hasAdv when the program has none
	hasAdv  bool
}

// outlineByGID reads an outline of a TrueType or CFF program by glyph index.
func (p *fontProgram) outlineByGID(gid int) (glyphOutline, bool) {
	switch {
	case p.tt != nil:
		path, err := p.tt.Outline(gid)
		if err != nil {
			return glyphOutline{}, false
		}
		g := glyphOutline{path: path}
		if p.tt.HasMetrics() {
			g.advance, g.hasAdv = p.tt.Advance(gid), true
		}
		return g, true
	case p.cf != nil:
		g, err := p.cf.Outline(gid)
		if err != nil {
			return glyphOutline{}, false
		}
		return glyphOutline{path: g.Path, advance: g.Width, hasAdv: true}, true
	}
	return glyphOutline{}, false
}

// outlineByName reads an outline by glyph name (Type 1 and name-keyed CFF).
func (p *fontProgram) outlineByName(name string) (gid int, g glyphOutline, ok bool) {
	switch {
	case p.t1 != nil:
		o, found := p.t1.Outline(name)
		if !found {
			return -1, glyphOutline{}, false
		}
		return -1, glyphOutline{path: o.Path, advance: o.Width, hasAdv: true}, true
	case p.cf != nil && !p.cf.IsCID:
		id, found := p.cf.GIDByName(name)
		if !found {
			return -1, glyphOutline{}, false
		}
		g, ok = p.outlineByGID(id)
		return id, g, ok
	case p.tt != nil && p.tt.IsCFF && !p.tt.CFF.IsCID:
		id, found := p.tt.CFF.GIDByName(name)
		if !found {
			return -1, glyphOutline{}, false
		}
		g, ok = p.outlineByGID(id)
		return id, g, ok
	case p.tt != nil:
		id, found := p.tt.GIDByName(name)
		if !found {
			return -1, glyphOutline{}, false
		}
		g, ok = p.outlineByGID(id)
		return id, g, ok
	}
	return -1, glyphOutline{}, false
}

// builtinName returns the glyph name the program's own encoding gives a code.
func (p *fontProgram) builtinName(code int) string {
	switch {
	case p.t1 != nil:
		if code >= 0 && code < 256 {
			return p.t1.Encoding[code]
		}
	case p.cf != nil && !p.cf.IsCID:
		return p.cf.GlyphName(p.cf.CodeToGID(code))
	case p.tt != nil && p.tt.IsCFF && !p.tt.CFF.IsCID:
		return p.tt.CFF.GlyphName(p.tt.CFF.CodeToGID(code))
	}
	return ""
}

// hasBuiltinEncoding reports whether the program carries an encoding of its own.
func (p *fontProgram) hasBuiltinEncoding() bool {
	switch {
	case p.t1 != nil:
		return true
	case p.cf != nil:
		return p.cf.HasEncoding()
	case p.tt != nil && p.tt.IsCFF:
		return p.tt.CFF.HasEncoding()
	}
	return false
}

// glyphCache keeps outlines per glyph key for one font; outlines are shared
// between runs and never modified.
type glyphCache struct {
	mu sync.Mutex
	m  map[uint32]*cachedGlyph
}

type cachedGlyph struct {
	g device.Glyph
	w float64 // advance in em
}

func (c *glyphCache) get(code uint32, build func() *cachedGlyph) *cachedGlyph {
	c.mu.Lock()
	defer c.mu.Unlock()
	if g, ok := c.m[code]; ok {
		return g
	}
	if c.m == nil || len(c.m) >= 1<<18 {
		c.m = map[uint32]*cachedGlyph{}
	}
	g := build()
	c.m[code] = g
	return g
}

// reverseUnicodeMap reads a TrueType program's character map backwards into
// glyph to code point (the lowest code wins): a Unicode cmap if there is
// one, else a (3,0) symbol cmap with its 0xF000 offset removed, else a
// Macintosh (1,0) cmap through MacRomanEncoding.
func reverseUnicodeMap(tt *truetype.Font) map[int]uint32 {
	if c := tt.UnicodeCMap(); c != nil {
		return c.ReverseUnicode(tt.NumGlyphs)
	}
	out := map[int]uint32{}
	if c := tt.FindCMap(3, 0); c != nil {
		for g, code := range c.ReverseUnicode(tt.NumGlyphs) {
			if code >= 0xF000 && code <= 0xF0FF {
				code -= 0xF000
			}
			if code < 0x100 {
				out[g] = code
			}
		}
		return out
	}
	if c := tt.FindCMap(1, 0); c != nil {
		for g, code := range c.ReverseUnicode(tt.NumGlyphs) {
			if code < 256 {
				if r := firstRune(fontdata.GlyphToUnicode(fontdata.MacRomanEncoding[code])); r >= 0 {
					out[g] = uint32(r)
				}
			}
		}
	}
	return out
}

// byUnicode finds the glyph a stand-in has for a character: the provider's
// mapping is applied first, then the face's own Unicode map, then each
// fallback face in order. The glyph index is the primary face's, or -1 for
// a glyph of a fallback face.
func (p *fontProgram) byUnicode(r int) (int, glyphOutline, bool) {
	if p.mapCP != nil {
		r = p.mapCP(r)
	}
	if gid, g, ok := p.unicodeGlyph(r); ok {
		return gid, g, true
	}
	p.fbOnce.Do(func() {
		for _, s := range p.fbSubs {
			if s == nil || len(s.Data) == 0 {
				continue
			}
			if fp, err := parseFontProgramFace(s.Data, s.FaceIndex); err == nil {
				p.fallbacks = append(p.fallbacks, fp)
			}
		}
	})
	for _, fb := range p.fallbacks {
		if _, g, ok := fb.unicodeGlyph(r); ok {
			return -1, g, true
		}
	}
	return -1, glyphOutline{}, false
}

func (p *fontProgram) unicodeGlyph(r int) (int, glyphOutline, bool) {
	if p.tt == nil {
		return -1, glyphOutline{}, false
	}
	c := p.tt.UnicodeCMap()
	if c == nil {
		return -1, glyphOutline{}, false
	}
	gid := c.Lookup(uint32(r))
	if gid == 0 {
		return -1, glyphOutline{}, false
	}
	g, ok := p.outlineByGID(gid)
	return gid, g, ok
}
