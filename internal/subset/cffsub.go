package subset

import (
	"math"
	"sort"

	"recursiveai.org/go/onepdf/internal/cff"
)

// CFFResult is a CID-keyed CFF program holding some glyphs of a font.
type CFFResult struct {
	Data []byte
	// GID maps a source glyph to its glyph index in Data.
	GID map[int]int
}

// CFF keeps the listed glyphs of f (and glyph 0) as a CID-keyed CFF program
// (Technical Note 5176). The CID of a glyph is its glyph index in f, so the
// PDF font needs no /CIDToGIDMap and keeps the codes callers already use. Subroutines are copied whole, so every
// charstring keeps its meaning; width operands stay valid because each font
// DICT keeps its defaultWidthX and nominalWidthX.
func CFF(f *cff.Font, glyphs []int, name string) (*CFFResult, error) {
	keep := map[int]bool{0: true}
	for _, g := range glyphs {
		if g >= 0 && g < f.NumGlyphs {
			keep[g] = true
		}
	}
	order := make([]int, 0, len(keep))
	for g := range keep {
		order = append(order, g)
	}
	sort.Ints(order)
	if len(order) > maxGlyphs {
		return nil, ErrFormat
	}
	gid := make(map[int]int, len(order))
	for i, g := range order {
		gid[g] = i
	}
	n := len(order)

	charStrings := make([][]byte, n)
	fdOf := make([]int, n)
	for i, g := range order {
		charStrings[i] = f.CharString(g)
		fdOf[i] = f.FDOf(g)
	}

	header := []byte{1, 0, 4, 4}
	nameIdx := writeIndex([][]byte{[]byte(name)})
	strIdx := writeIndex([][]byte{[]byte("Adobe"), []byte("Identity")})
	gsubrIdx := writeIndex(f.GlobalSubrs())
	csIdx := writeIndex(charStrings)

	// charset format 0: the CID of each glyph after .notdef is its glyph
	// index in the source, so a PDF keeps showing the glyph indexes it was
	// given. A charset in a CID-keyed font names CIDs, not strings.
	charset := []byte{0}
	for _, g := range order[1:] {
		charset = append(charset, byte(g>>8), byte(g))
	}
	cidCount := order[n-1] + 1
	// FDSelect format 3: ranges of equal font DICT.
	var ranges [][2]int
	for i := 0; i < n; i++ {
		if i == 0 || fdOf[i] != fdOf[i-1] {
			ranges = append(ranges, [2]int{i, fdOf[i]})
		}
	}
	fdSel := []byte{3, byte(len(ranges) >> 8), byte(len(ranges))}
	for _, r := range ranges {
		fdSel = append(fdSel, byte(r[0]>>8), byte(r[0]), byte(r[1]))
	}
	fdSel = append(fdSel, byte(n>>8), byte(n))

	nfd := f.NumFDs()
	privs := make([][]byte, nfd) // private DICT followed by its local subrs
	privSize := make([]int, nfd)
	for fd := 0; fd < nfd; fd++ {
		def, nom := f.Widths(fd)
		subrs := f.LocalSubrs(fd)
		var d []byte
		d = appendNum(d, def)
		d = append(d, 20)
		d = appendNum(d, nom)
		d = append(d, 21)
		if len(subrs) > 0 {
			// The Subrs offset is relative to the Private DICT, so it is the
			// DICT's own size: this operand (five bytes) and its operator.
			d = appendInt5(d, len(d)+5+1)
			d = append(d, 19)
		}
		privSize[fd] = len(d)
		if len(subrs) > 0 {
			d = append(d, writeIndex(subrs)...)
		}
		privs[fd] = d
	}

	topDict := func(charsetOff, fdSelOff, csOff, fdArrOff int) []byte {
		var d []byte
		d = appendInt5(d, 391)
		d = appendInt5(d, 392)
		d = appendInt5(d, 0)
		d = append(d, 12, 30)
		d = appendInt5(d, cidCount)
		d = append(d, 12, 34)
		if f.HasTopMatrix() {
			for _, v := range f.Matrix {
				d = appendNum(d, v)
			}
			d = append(d, 12, 7)
		}
		d = appendInt5(d, charsetOff)
		d = append(d, 15)
		d = appendInt5(d, fdSelOff)
		d = append(d, 12, 37)
		d = appendInt5(d, csOff)
		d = append(d, 17)
		d = appendInt5(d, fdArrOff)
		d = append(d, 12, 36)
		return d
	}
	fontDict := func(size, off int, fd int) []byte {
		var d []byte
		if m, ok := f.FDMatrix(fd); ok {
			for _, v := range m {
				d = appendNum(d, v)
			}
			d = append(d, 12, 7)
		}
		d = appendInt5(d, size)
		d = appendInt5(d, off)
		d = append(d, 18)
		return d
	}

	// Layout: header, name, top DICT, strings, global subrs, charset,
	// FDSelect, charstrings, FDArray, then the private DICTs.
	topLen := len(writeIndex([][]byte{topDict(0, 0, 0, 0)}))
	off := len(header) + len(nameIdx) + topLen + len(strIdx) + len(gsubrIdx)
	charsetOff := off
	off += len(charset)
	fdSelOff := off
	off += len(fdSel)
	csOff := off
	off += len(csIdx)
	fdArrOff := off
	fdDicts := make([][]byte, nfd)
	for fd := range fdDicts {
		fdDicts[fd] = fontDict(0, 0, fd)
	}
	fdArrLen := len(writeIndex(fdDicts)) // operands are fixed width, so the size is final
	privOff := fdArrOff + fdArrLen
	for fd := 0; fd < nfd; fd++ {
		fdDicts[fd] = fontDict(privSize[fd], privOff, fd)
		privOff += len(privs[fd])
	}

	out := append([]byte(nil), header...)
	out = append(out, nameIdx...)
	out = append(out, writeIndex([][]byte{topDict(charsetOff, fdSelOff, csOff, fdArrOff)})...)
	out = append(out, strIdx...)
	out = append(out, gsubrIdx...)
	out = append(out, charset...)
	out = append(out, fdSel...)
	out = append(out, csIdx...)
	out = append(out, writeIndex(fdDicts)...)
	for _, p := range privs {
		out = append(out, p...)
	}
	return &CFFResult{Data: out, GID: gid}, nil
}

// writeIndex writes a CFF INDEX (Technical Note 5176, section 5).
func writeIndex(items [][]byte) []byte {
	if len(items) == 0 {
		return []byte{0, 0}
	}
	total := 1
	for _, it := range items {
		total += len(it)
	}
	osz := 1
	for osz < 4 && total >= 1<<(8*osz) {
		osz++
	}
	out := make([]byte, 0, 3+osz*(len(items)+1)+total)
	out = append(out, byte(len(items)>>8), byte(len(items)), byte(osz))
	put := func(v int) {
		for i := osz - 1; i >= 0; i-- {
			out = append(out, byte(v>>(8*i)))
		}
	}
	p := 1
	put(p)
	for _, it := range items {
		p += len(it)
		put(p)
	}
	for _, it := range items {
		out = append(out, it...)
	}
	return out
}

// appendInt5 writes an integer operand in its five-byte form (operator 29),
// which keeps a DICT's size independent of the values in it.
func appendInt5(d []byte, v int) []byte {
	return append(d, 29, byte(v>>24), byte(v>>16), byte(v>>8), byte(v))
}

// appendNum writes a DICT operand: a five-byte integer when v is whole, else
// a real in packed decimal form.
func appendNum(d []byte, v float64) []byte {
	if v == math.Trunc(v) && math.Abs(v) < 1<<30 {
		return appendInt5(d, int(v))
	}
	s := formatReal(v)
	d = append(d, 30)
	var nib []byte
	for i := 0; i < len(s); i++ {
		switch c := s[i]; {
		case c >= '0' && c <= '9':
			nib = append(nib, c-'0')
		case c == '.':
			nib = append(nib, 0xa)
		case c == '-':
			nib = append(nib, 0xe)
		case c == 'E':
			nib = append(nib, 0xc) // "E-": the only exponent formatReal writes
			i++
		}
	}
	nib = append(nib, 0xf)
	if len(nib)%2 == 1 {
		nib = append(nib, 0xf)
	}
	for i := 0; i < len(nib); i += 2 {
		d = append(d, nib[i]<<4|nib[i+1])
	}
	return d
}

// formatReal writes v with up to nine fraction digits; a tiny value gets an
// E- exponent so the digits stay significant.
func formatReal(v float64) string {
	neg := v < 0
	if neg {
		v = -v
	}
	exp := 0
	for v != 0 && v < 1e-5 && exp < 30 {
		v *= 10
		exp++
	}
	whole := math.Floor(v)
	frac := v - whole
	s := itoa(int(whole))
	if frac > 0 {
		s += "."
		for i := 0; i < 9 && frac > 1e-9; i++ {
			frac = float64(frac * 10)
			d := int(frac)
			s += string(rune('0' + d))
			frac -= float64(d)
		}
	}
	if exp > 0 {
		s += "E-" + itoa(exp)
	}
	if neg {
		s = "-" + s
	}
	return s
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b []byte
	for n > 0 {
		b = append([]byte{byte('0' + n%10)}, b...)
		n /= 10
	}
	return string(b)
}
