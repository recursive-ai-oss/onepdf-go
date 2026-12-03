package onepdf

import (
	"recursiveai.org/go/onepdf/device"
	"recursiveai.org/go/onepdf/internal/cmap"
	"recursiveai.org/go/onepdf/internal/fontdata"
)

// type3Font is a Type 3 font: glyphs are content streams (ISO 32000-2 9.6.5).
type type3Font struct {
	enc    [256]string
	procs  *Dict
	matrix device.Matrix
	res    *Dict
	first  int
	widths []float64
	toUni  *cmap.CMap
}

func loadType3Font(d *Document, font *Dict) (textFont, error) {
	f := &type3Font{matrix: device.Matrix{A: 0.001, D: 0.001}}
	f.procs = font.Dict("CharProcs")
	f.res = font.Dict("Resources")
	if m := font.Array("FontMatrix"); m != nil && m.Len() >= 6 {
		f.matrix = device.Matrix{A: m.Real(0, 0.001), B: m.Real(1, 0), C: m.Real(2, 0), D: m.Real(3, 0.001), E: m.Real(4, 0), F: m.Real(5, 0)}
	}
	switch e := font.Get("Encoding").(type) {
	case Name:
		if b := baseEncodingByName(string(e)); b != nil {
			f.enc = *b
		}
	case *Dict:
		if n, ok := e.Name("BaseEncoding"); ok {
			if b := baseEncodingByName(string(n)); b != nil {
				f.enc = *b
			}
		}
		if diffs := e.Array("Differences"); diffs != nil {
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
	if w := font.Array("Widths"); w != nil {
		f.first = int(font.IntOr("FirstChar", 0))
		f.widths = make([]float64, min(w.Len(), 512))
		for i := range f.widths {
			f.widths[i] = w.Real(i, 0)
		}
	}
	f.toUni = toUnicodeMap(font)
	return f, nil
}

func (f *type3Font) nextCode(s []byte) (uint32, int) {
	if len(s) == 0 {
		return 0, 0
	}
	return uint32(s[0]), 1
}

func (f *type3Font) vertical() bool                       { return false }
func (f *type3Font) verticalOrigin(uint32) (x, y float64) { return 0, 0 }
func (f *type3Font) isWordSpace(code uint32, n int) bool  { return n == 1 && code == 32 }

// advance is the glyph-space width taken through the font matrix, so it is
// in text space units for font size 1.
func (f *type3Font) advance(code uint32) (float64, float64) {
	if i := int(code) - f.first; i >= 0 && i < len(f.widths) {
		return float64(f.widths[i] * f.matrix.A), 0
	}
	return 0, 0
}

func (f *type3Font) glyph(code uint32) device.Glyph {
	g := device.Glyph{Code: code}
	g.Width, _ = f.advance(code)
	if code < 256 {
		g.Unicode = toUnicodeText(f.toUni, code)
		if g.Unicode == "" && f.enc[code] != "" {
			g.Unicode = fontdata.GlyphToUnicode(f.enc[code])
		}
	}
	return g
}

func (f *type3Font) type3(code uint32) (*Stream, device.Matrix, *Dict, bool) {
	if code > 255 || f.procs == nil || f.enc[code] == "" {
		return nil, device.Matrix{}, nil, false
	}
	s := f.procs.Stream(f.enc[code])
	if s == nil {
		return nil, device.Matrix{}, nil, false
	}
	return s, f.matrix, f.res, true
}
