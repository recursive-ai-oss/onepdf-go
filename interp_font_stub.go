package onepdf

import (
	"errors"
	"math"

	"recursiveai.org/go/onepdf/device"
)

// A stand-in font until the font programs are in: it knows /Widths, the
// width of Courier, Type 3 procedures and single-byte Latin text. It carries
// no outlines.

func init() { loadTextFont = loadStubFont }

type stubFont struct {
	dict    *Dict
	first   int
	widths  []float64
	missing float64
	courier bool
	type0   bool
	t3      bool
	fm      device.Matrix
	procs   *Dict
	res     *Dict
	enc     [256]string
}

func loadStubFont(d *Document, fd *Dict) (textFont, error) {
	if fd == nil {
		return nil, errors.New("no font dictionary")
	}
	f := &stubFont{dict: fd, missing: 0.5, fm: device.Matrix{A: 0.001, D: 0.001}}
	sub, _ := fd.Name("Subtype")
	base, _ := fd.Name("BaseFont")
	f.courier = len(base) >= 7 && string(base[:7]) == "Courier"
	f.first = int(fd.Int("FirstChar", 0))
	f.widths = numberList(fd.Array("Widths"))
	switch sub {
	case "Type0":
		f.type0 = true
	case "Type3":
		f.t3 = true
		if m := numberList(fd.Array("FontMatrix")); len(m) == 6 {
			f.fm = device.Matrix{A: m[0], B: m[1], C: m[2], D: m[3], E: m[4], F: m[5]}
		}
		f.procs = fd.Dict("CharProcs")
		f.res = fd.Dict("Resources")
	}
	return f, nil
}

func (f *stubFont) nextCode(s []byte) (uint32, int) {
	if f.type0 && len(s) >= 2 {
		return uint32(s[0])<<8 | uint32(s[1]), 2
	}
	return uint32(s[0]), 1
}

func (f *stubFont) advance(code uint32) (float64, float64) {
	w := f.missing
	switch {
	case f.t3:
		w = 0
		if i := int(code) - f.first; i >= 0 && i < len(f.widths) {
			w = float64(f.widths[i] * f.fm.A)
		}
	case f.type0:
		w = 1
	case f.courier:
		w = 0.6
	default:
		if i := int(code) - f.first; i >= 0 && i < len(f.widths) {
			w = f.widths[i] / 1000
		}
	}
	return w, -1
}

func (f *stubFont) vertical() bool                           { return false }
func (f *stubFont) verticalOrigin(uint32) (float64, float64) { return 0, 0 }
func (f *stubFont) isWordSpace(code uint32, n int) bool      { return n == 1 && code == 32 }

func (f *stubFont) glyph(code uint32) device.Glyph {
	g := device.Glyph{Code: code}
	if code < 0x10000 && !f.t3 && !f.type0 {
		g.Unicode = string(rune(code))
	}
	return g
}

func (f *stubFont) type3(code uint32) (*Stream, device.Matrix, *Dict, bool) {
	if !f.t3 || f.procs == nil {
		return nil, device.Matrix{}, nil, false
	}
	name := type3GlyphName(f.dict, code)
	if name == "" {
		return nil, device.Matrix{}, nil, false
	}
	s := f.procs.Stream(name)
	if s == nil {
		return nil, device.Matrix{}, nil, false
	}
	return s, f.fm, f.res, true
}

var _ = math.Pi
