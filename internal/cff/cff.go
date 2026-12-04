// Package cff reads Compact Font Format programs (Adobe Technical Note 5176),
// bare or inside an OpenType wrapper, and interprets their Type 2 charstrings
// (Technical Note 5177).
//
// All offsets and counts are checked, glyph programs run under an operator
// budget with an explicit call stack, and nothing recurses on input depth.
package cff

import (
	"errors"

	"recursiveai.org/go/onepdf/device"
	"recursiveai.org/go/onepdf/internal/fontdata"
)

// Errors.
var (
	ErrFormat = errors.New("cff: malformed font program")
	ErrLimit  = errors.New("cff: limit exceeded")
)

const (
	maxGlyphs   = 1 << 16
	maxDictSize = 1 << 16
	maxStrings  = 1 << 16
)

// Font is a parsed CFF font (the first font of the set).
type Font struct {
	Name string
	// Matrix is the FontMatrix of the top DICT (0.001 scaling by default).
	Matrix [6]float64
	// IsCID is true for a CID-keyed font; Registry, Ordering and Supplement then hold the ROS.
	IsCID              bool
	Registry, Ordering string
	Supplement         int
	NumGlyphs          int

	data      []byte
	gsubrs    index
	charStr   index
	strings   index
	charset   []uint16    // per GID: SID, or CID in a CID-keyed font
	encoding  [256]uint16 // code to GID (0 = none)
	hasEnc    bool
	fds       []privateDict
	fdSelect  []uint8 // per GID, nil: all FD 0
	hasMatrix bool
	nameToGID map[string]int
	cidToGID  map[uint16]int
}

type privateDict struct {
	subrs        index
	defaultWidth float64
	nominalWidth float64
	matrix       [6]float64
	hasMatrix    bool
}

// index is a parsed INDEX: object i is data[offs[i]:offs[i+1]].
type index struct {
	data []byte
	offs []uint32
}

func (x index) count() int { return max(0, len(x.offs)-1) }

func (x index) get(i int) []byte {
	if i < 0 || i+1 >= len(x.offs) {
		return nil
	}
	return x.data[x.offs[i]:x.offs[i+1]]
}

// readIndex parses an INDEX at off and returns it with the offset after it.
func readIndex(d []byte, off int) (index, int, error) {
	if off < 0 || off+2 > len(d) {
		return index{}, off, ErrFormat
	}
	count := int(d[off])<<8 | int(d[off+1])
	if count == 0 {
		return index{}, off + 2, nil
	}
	if off+3 > len(d) {
		return index{}, off, ErrFormat
	}
	osz := int(d[off+2])
	if osz < 1 || osz > 4 {
		return index{}, off, ErrFormat
	}
	p := off + 3
	if p+(count+1)*osz > len(d) {
		return index{}, off, ErrFormat
	}
	offs := make([]uint32, count+1)
	for i := range offs {
		var v uint32
		for j := 0; j < osz; j++ {
			v = v<<8 | uint32(d[p])
			p++
		}
		offs[i] = v - 1
	}
	base := p
	size := len(d) - base
	prev := uint32(0)
	for _, o := range offs {
		if o < prev || int(o) > size {
			return index{}, off, ErrFormat
		}
		prev = o
	}
	end := base + int(offs[count])
	return index{data: d[base:end], offs: offs}, end, nil
}

// dict is a parsed DICT: operator to operands. Operators of the escape form
// are 0x0C00 | second byte.
type dict map[int][]float64

func parseDict(b []byte) (dict, error) {
	if len(b) > maxDictSize {
		return nil, ErrLimit
	}
	d := dict{}
	var ops []float64
	for i := 0; i < len(b); {
		c := b[i]
		i++
		switch {
		case c <= 21:
			op := int(c)
			if c == 12 {
				if i >= len(b) {
					return nil, ErrFormat
				}
				op = 0x0C00 | int(b[i])
				i++
			}
			d[op] = ops
			ops = nil
		case c == 28:
			if i+2 > len(b) {
				return nil, ErrFormat
			}
			ops = append(ops, float64(int16(uint16(b[i])<<8|uint16(b[i+1]))))
			i += 2
		case c == 29:
			if i+4 > len(b) {
				return nil, ErrFormat
			}
			ops = append(ops, float64(int32(uint32(b[i])<<24|uint32(b[i+1])<<16|uint32(b[i+2])<<8|uint32(b[i+3]))))
			i += 4
		case c == 30: // real number, nibbles
			var s []byte
			done := false
			for !done && i < len(b) {
				v := b[i]
				i++
				for _, nb := range [2]byte{v >> 4, v & 15} {
					switch {
					case nb <= 9:
						s = append(s, '0'+nb)
					case nb == 10:
						s = append(s, '.')
					case nb == 11:
						s = append(s, 'E')
					case nb == 12:
						s = append(s, 'E', '-')
					case nb == 14:
						s = append(s, '-')
					case nb == 15:
						done = true
					}
					if done {
						break
					}
				}
			}
			ops = append(ops, parseReal(s))
		case c >= 32 && c <= 246:
			ops = append(ops, float64(int(c)-139))
		case c >= 247 && c <= 250:
			if i >= len(b) {
				return nil, ErrFormat
			}
			ops = append(ops, float64((int(c)-247)*256+int(b[i])+108))
			i++
		case c >= 251 && c <= 254:
			if i >= len(b) {
				return nil, ErrFormat
			}
			ops = append(ops, float64(-(int(c)-251)*256-int(b[i])-108))
			i++
		default:
			return nil, ErrFormat
		}
		if len(ops) > 64 {
			return nil, ErrFormat
		}
	}
	return d, nil
}

// parseReal reads a decimal number with an optional exponent from the bytes
// a DICT real decodes to.
func parseReal(s []byte) float64 {
	var mant float64
	neg, eneg := false, false
	frac := 0.0
	exp := 0
	state := 0 // 0 integer part, 1 fraction, 2 exponent
	seenE := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c == '-':
			if state == 2 && !seenE {
				eneg = true
			} else {
				neg = true
			}
		case c == '.':
			state = 1
			frac = 0.1
		case c == 'E':
			state = 2
			seenE = false
			if i+1 < len(s) && s[i+1] == '-' {
				eneg = true
				i++
			}
		case c >= '0' && c <= '9':
			v := float64(c - '0')
			switch state {
			case 0:
				mant = float64(mant*10) + v
			case 1:
				mant += float64(v * frac)
				frac /= 10
			default:
				if exp < 1000 {
					exp = exp*10 + int(c-'0')
				}
				seenE = true
			}
		}
	}
	if neg {
		mant = -mant
	}
	if exp > 0 {
		if exp > 300 {
			exp = 300
		}
		p := 1.0
		for i := 0; i < exp; i++ {
			p *= 10
		}
		if eneg {
			mant /= p
		} else {
			mant *= p
		}
	}
	return mant
}

func u16(d []byte, off int) int {
	if off < 0 || off+2 > len(d) {
		return -1
	}
	return int(d[off])<<8 | int(d[off+1])
}

// Parse reads the first font of a CFF font set.
func Parse(data []byte) (*Font, error) {
	if len(data) < 4 || data[0] != 1 {
		return nil, ErrFormat
	}
	hdr := int(data[2])
	names, p, err := readIndex(data, hdr)
	if err != nil {
		return nil, err
	}
	tops, p, err := readIndex(data, p)
	if err != nil {
		return nil, err
	}
	f := &Font{data: data, Matrix: [6]float64{0.001, 0, 0, 0.001, 0, 0}}
	f.strings, p, err = readIndex(data, p)
	if err != nil {
		return nil, err
	}
	if f.strings.count() > maxStrings {
		return nil, ErrLimit
	}
	f.gsubrs, _, err = readIndex(data, p)
	if err != nil {
		return nil, err
	}
	if tops.count() < 1 {
		return nil, ErrFormat
	}
	f.Name = string(names.get(0))
	top, err := parseDict(tops.get(0))
	if err != nil {
		return nil, err
	}
	if v := top[0x0C07]; len(v) == 6 {
		f.Matrix = [6]float64{v[0], v[1], v[2], v[3], v[4], v[5]}
		f.hasMatrix = true
	}
	if v := top[0x0C06]; len(v) == 1 && v[0] != 2 {
		return nil, ErrFormat // CharstringType 1 is not CFF
	}
	cso := intOp(top, 17)
	if cso <= 0 {
		return nil, ErrFormat
	}
	f.charStr, _, err = readIndex(data, cso)
	if err != nil {
		return nil, err
	}
	f.NumGlyphs = f.charStr.count()
	if f.NumGlyphs == 0 || f.NumGlyphs > maxGlyphs {
		return nil, ErrLimit
	}
	if ros := top[0x0C1E]; len(ros) == 3 {
		f.IsCID = true
		f.Registry, f.Ordering, f.Supplement = f.sidString(int(ros[0])), f.sidString(int(ros[1])), int(ros[2])
	}
	if err := f.readPrivates(top); err != nil {
		return nil, err
	}
	f.readCharset(intOp(top, 15))
	if !f.IsCID {
		f.readEncoding(intOp(top, 16))
	}
	return f, nil
}

func intOp(d dict, op int) int {
	if v := d[op]; len(v) >= 1 && v[0] >= 0 && v[0] < 1<<30 {
		return int(v[0])
	}
	return 0
}

func (f *Font) readPrivates(top dict) error {
	readPriv := func(d dict, pd *privateDict) error {
		v := d[18]
		if len(v) != 2 || v[0] < 0 || v[1] < 0 {
			return nil
		}
		size, off := int(v[0]), int(v[1])
		if off > len(f.data) || size > len(f.data)-off {
			return ErrFormat
		}
		pdict, err := parseDict(f.data[off : off+size])
		if err != nil {
			return err
		}
		if x := pdict[20]; len(x) == 1 {
			pd.defaultWidth = x[0]
		}
		if x := pdict[21]; len(x) == 1 {
			pd.nominalWidth = x[0]
		}
		if so := intOp(pdict, 19); so > 0 {
			idx, _, err := readIndex(f.data, off+so)
			if err != nil {
				return err
			}
			pd.subrs = idx
		}
		return nil
	}
	if !f.IsCID {
		var pd privateDict
		if err := readPriv(top, &pd); err != nil {
			return err
		}
		f.fds = []privateDict{pd}
		return nil
	}
	fa := intOp(top, 0x0C24)
	if fa == 0 {
		return ErrFormat
	}
	fdIdx, _, err := readIndex(f.data, fa)
	if err != nil {
		return err
	}
	if fdIdx.count() == 0 || fdIdx.count() > 256 {
		return ErrFormat
	}
	for i := 0; i < fdIdx.count(); i++ {
		d, err := parseDict(fdIdx.get(i))
		if err != nil {
			return err
		}
		var pd privateDict
		if err := readPriv(d, &pd); err != nil {
			return err
		}
		if v := d[0x0C07]; len(v) == 6 {
			pd.matrix = [6]float64{v[0], v[1], v[2], v[3], v[4], v[5]}
			pd.hasMatrix = true
		}
		f.fds = append(f.fds, pd)
	}
	fso := intOp(top, 0x0C25)
	if fso > 0 {
		sel := make([]uint8, f.NumGlyphs)
		d := f.data
		if fso >= len(d) {
			return ErrFormat
		}
		switch d[fso] {
		case 0:
			if fso+1+f.NumGlyphs > len(d) {
				return ErrFormat
			}
			copy(sel, d[fso+1:])
		case 3:
			n := u16(d, fso+1)
			if n < 0 {
				return ErrFormat
			}
			p := fso + 3
			if p+n*3+2 > len(d) {
				return ErrFormat
			}
			for i := 0; i < n; i++ {
				first := u16(d, p+i*3)
				fd := d[p+i*3+2]
				next := u16(d, p+i*3+3)
				for g := first; g < next && g < f.NumGlyphs; g++ {
					sel[g] = fd
				}
			}
		default:
			return ErrFormat
		}
		f.fdSelect = sel
	}
	return nil
}

func (f *Font) sidString(sid int) string {
	if sid < 0 {
		return "" // a ROS operand is a number from the file and may be negative
	}
	if sid < len(fontdata.CFFStandardStrings) {
		return fontdata.CFFStandardStrings[sid]
	}
	return string(f.strings.get(sid - len(fontdata.CFFStandardStrings)))
}

func (f *Font) readCharset(off int) {
	n := f.NumGlyphs
	cs := make([]uint16, n)
	switch {
	case off == 0 && !f.IsCID, off == 1 && !f.IsCID, off == 2 && !f.IsCID:
		var list []uint16
		switch off {
		case 1:
			list = fontdata.CFFExpertCharset
		case 2:
			list = fontdata.CFFExpertSubsetCharset
		}
		for g := 1; g < n; g++ {
			if off == 0 {
				cs[g] = uint16(g)
			} else if g-1 < len(list) {
				cs[g] = list[g-1]
			}
		}
	case off < 3:
		for g := range cs { // CID font with a predefined charset: identity
			cs[g] = uint16(g)
		}
	default:
		d := f.data
		if off >= len(d) {
			break
		}
		p := off + 1
		g := 1
		switch d[off] {
		case 0:
			for ; g < n && p+2 <= len(d); g++ {
				cs[g] = uint16(u16(d, p))
				p += 2
			}
		case 1, 2:
			for g < n && p+3 <= len(d) {
				first := u16(d, p)
				var left int
				if d[off] == 1 {
					left = int(d[p+2])
					p += 3
				} else {
					if p+4 > len(d) {
						break
					}
					left = u16(d, p+2)
					p += 4
				}
				for k := 0; k <= left && g < n; k++ {
					cs[g] = uint16(first + k)
					g++
				}
			}
		}
	}
	f.charset = cs
	if f.IsCID {
		f.cidToGID = make(map[uint16]int, n)
		for g := n - 1; g >= 0; g-- {
			f.cidToGID[cs[g]] = g
		}
	} else {
		f.nameToGID = make(map[string]int, n)
		for g := n - 1; g >= 0; g-- {
			f.nameToGID[f.sidString(int(cs[g]))] = g
		}
	}
}

func (f *Font) readEncoding(off int) {
	sidToGID := make(map[uint16]int, f.NumGlyphs)
	for g := f.NumGlyphs - 1; g >= 0; g-- {
		sidToGID[f.charset[g]] = g
	}
	switch off {
	case 0, 1:
		tab := &fontdata.CFFStandardEncoding
		if off == 1 {
			tab = &fontdata.CFFExpertEncoding
		}
		for c, sid := range tab {
			if sid != 0 {
				f.encoding[c] = uint16(sidToGID[sid])
			}
		}
		f.hasEnc = true
		return
	}
	d := f.data
	if off >= len(d) {
		return
	}
	f.hasEnc = true
	format := d[off]
	p := off + 1
	switch format & 0x7F {
	case 0:
		if p >= len(d) {
			return
		}
		n := int(d[p])
		p++
		for i := 0; i < n && p < len(d); i++ {
			if i+1 < f.NumGlyphs {
				f.encoding[d[p]] = uint16(i + 1)
			}
			p++
		}
	case 1:
		if p >= len(d) {
			return
		}
		n := int(d[p])
		p++
		g := 1
		for i := 0; i < n && p+2 <= len(d); i++ {
			first, left := int(d[p]), int(d[p+1])
			p += 2
			for k := 0; k <= left; k++ {
				if first+k < 256 && g < f.NumGlyphs {
					f.encoding[first+k] = uint16(g)
				}
				g++
			}
		}
	}
	if format&0x80 != 0 && p < len(d) { // supplements
		n := int(d[p])
		p++
		for i := 0; i < n && p+3 <= len(d); i++ {
			code, sid := d[p], uint16(u16(d, p+1))
			p += 3
			if g, ok := sidToGID[sid]; ok {
				f.encoding[code] = uint16(g)
			}
		}
	}
}

// HasEncoding reports whether a simple (non-CID) font carries an encoding.
func (f *Font) HasEncoding() bool { return f.hasEnc }

// CodeToGID returns the glyph the font's built-in encoding gives a code, 0
// if none.
func (f *Font) CodeToGID(code int) int {
	if code < 0 || code > 255 {
		return 0
	}
	return int(f.encoding[code])
}

// GlyphName returns the name of a glyph of a non-CID font.
func (f *Font) GlyphName(gid int) string {
	if f.IsCID || gid < 0 || gid >= f.NumGlyphs {
		return ""
	}
	return f.sidString(int(f.charset[gid]))
}

// GIDByName finds a glyph by name in a non-CID font.
func (f *Font) GIDByName(name string) (int, bool) {
	g, ok := f.nameToGID[name]
	return g, ok
}

// GIDByCID maps a CID to a glyph in a CID-keyed font. For a font that is not
// CID-keyed the CID is the glyph index (ISO 32000-2 9.7.4.2).
func (f *Font) GIDByCID(cid int) (int, bool) {
	if !f.IsCID {
		return cid, cid >= 0 && cid < f.NumGlyphs
	}
	if cid < 0 || cid > 0xFFFF {
		return 0, false
	}
	g, ok := f.cidToGID[uint16(cid)]
	return g, ok
}

// Glyph is an interpreted charstring.
type Glyph struct {
	// Path is the outline in em space.
	Path *device.Path
	// Width is the advance in em.
	Width float64
}

// Outline interprets glyph gid.
func (f *Font) Outline(gid int) (Glyph, error) {
	if gid < 0 || gid >= f.NumGlyphs {
		return Glyph{}, ErrFormat
	}
	fd := 0
	if f.fdSelect != nil {
		fd = int(f.fdSelect[gid])
	}
	if fd >= len(f.fds) {
		fd = 0
	}
	pd := &f.fds[fd]
	in := &t2{f: f, pd: pd, width: pd.defaultWidth}
	in.run(f.charStr.get(gid))
	if in.open {
		in.path.Close()
	}
	m := f.Matrix
	if pd.hasMatrix {
		if f.hasMatrix {
			m = mul(pd.matrix, f.Matrix)
		} else {
			m = pd.matrix
		}
	}
	for i, pt := range in.path.Points {
		in.path.Points[i] = device.Point{
			X: float64(m[0]*pt.X) + float64(m[2]*pt.Y) + m[4],
			Y: float64(m[1]*pt.X) + float64(m[3]*pt.Y) + m[5],
		}
	}
	return Glyph{Path: &in.path, Width: float64(m[0] * in.width)}, nil
}

func mul(a, b [6]float64) [6]float64 {
	return [6]float64{
		float64(a[0]*b[0]) + float64(a[1]*b[2]), float64(a[0]*b[1]) + float64(a[1]*b[3]),
		float64(a[2]*b[0]) + float64(a[3]*b[2]), float64(a[2]*b[1]) + float64(a[3]*b[3]),
		float64(a[4]*b[0]) + float64(a[5]*b[2]) + b[4], float64(a[4]*b[1]) + float64(a[5]*b[3]) + b[5],
	}
}
