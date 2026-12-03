package onepdf

import (
	"math"
	"sort"

	"recursiveai.org/go/onepdf/internal/cff"
	"recursiveai.org/go/onepdf/internal/subset"
)

// cffWidthDiff measures, for the codes a page shows, how far the widths a font states are from the advances
// of its embedded bare CFF program, in thousandths of an em (ISO 19005-2 6.2.11.5). ok is false when the font
// has no such program or the program cannot be read plainly (a width reached through a subroutine, an odd
// font matrix); nothing is claimed then.
func (d *Document) cffWidthDiff(f *Dict, shown map[int]bool) (max float64, ok bool) {
	host := f
	if st, _ := f.Name("Subtype"); st == "Type0" {
		arr := f.Array("DescendantFonts")
		if arr == nil || arr.Len() != 1 {
			return 0, false
		}
		if host, _ = arr.Get(0).(*Dict); host == nil {
			return 0, false
		}
	}
	desc := host.Dict("FontDescriptor")
	if desc == nil {
		return 0, false
	}
	file := desc.Stream("FontFile3")
	if file == nil {
		return 0, false
	}
	if sub, _ := file.Dict().Name("Subtype"); sub != "Type1C" && sub != "CIDFontType0C" {
		return 0, false
	}
	data, err := file.Decode()
	if err != nil || len(data) == 0 || len(data) > maxFontProgram {
		return 0, false
	}
	prog, err := cff.Parse(data)
	if err != nil {
		return 0, false
	}
	tf, err := loadTextFont(d, f)
	if err != nil || tf == nil {
		return 0, false
	}
	m0 := prog.Matrix[0]
	if !prog.HasTopMatrix() {
		if m, has := prog.FDMatrix(0); has && m[0] > 0 {
			m0 = m[0]
		}
	}
	if !(m0 > 0) {
		return 0, false
	}
	unit := 1000 * m0
	codes := make([]int, 0, len(shown))
	for c := range shown {
		codes = append(codes, c)
	}
	sort.Ints(codes)
	for _, code := range codes {
		g := tf.glyph(uint32(code))
		if !g.HasGID || int(g.GID) >= prog.NumGlyphs {
			continue
		}
		w0, _ := tf.advance(uint32(code))
		cur, err := subset.GlyphWidth(prog, int(g.GID))
		if err != nil {
			return 0, false
		}
		max = math.Max(max, math.Abs(float64(w0*1000)-float64(cur*unit)))
	}
	return max, true
}
