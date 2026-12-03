package subset

import (
	"bytes"
	"errors"
	"math"

	"recursiveai.org/go/onepdf/internal/cff"
)

// Rewriting the widths of a CFF program: the width of a glyph is the first
// operand of its charstring when it differs from the font's defaultWidthX,
// stored relative to nominalWidthX (Adobe Technical Note 5177, section 3.1).

// ErrWidthViaSubr is returned when a glyph's width cannot be read or changed
// without following a subroutine call.
var ErrWidthViaSubr = errors.New("subset: a charstring reaches its width through a subroutine")

// csNumber reads one charstring number at b[0]; it returns its value and
// length, or length 0 when b[0] starts no number.
func csNumber(b []byte) (float64, int) {
	if len(b) == 0 {
		return 0, 0
	}
	v := int(b[0])
	switch {
	case v == 28 && len(b) >= 3:
		return float64(int16(int(b[1])<<8 | int(b[2]))), 3
	case v >= 32 && v <= 246:
		return float64(v - 139), 1
	case v >= 247 && v <= 250 && len(b) >= 2:
		return float64((v-247)*256 + int(b[1]) + 108), 2
	case v >= 251 && v <= 254 && len(b) >= 2:
		return float64(-(v-251)*256 - int(b[1]) - 108), 2
	case v == 255 && len(b) >= 5:
		return float64(int32(uint32(b[1])<<24|uint32(b[2])<<16|uint32(b[3])<<8|uint32(b[4]))) / 65536, 5
	}
	return 0, 0
}

// csAppendNumber writes a charstring number in its shortest form.
func csAppendNumber(dst []byte, v float64) []byte {
	if r := math.Round(v); math.Abs(v-r) < 1.0/131072 {
		n := int(r)
		switch {
		case n >= -107 && n <= 107:
			return append(dst, byte(n+139))
		case n >= 108 && n <= 1131:
			n -= 108
			return append(dst, byte(247+n>>8), byte(n))
		case n >= -1131 && n <= -108:
			n = -n - 108
			return append(dst, byte(251+n>>8), byte(n))
		case n >= -32768 && n <= 32767:
			return append(dst, 28, byte(n>>8), byte(n))
		}
	}
	f := int32(math.Round(v * 65536))
	return append(dst, 255, byte(f>>24), byte(f>>16), byte(f>>8), byte(f))
}

// csWidth finds the width operand of a charstring: whether there is one (it
// is then the first token, n bytes long) and its value. The operand count at
// the first stack-clearing operator decides (Technical Note 5177, 3.1): an
// odd count before a stem or mask operator, more than two before rmoveto,
// more than one before hmoveto and vmoveto, one or five before endchar.
func csWidth(cs []byte) (has bool, n int, val float64, err error) {
	var args, first int
	for p := 0; p < len(cs); {
		if v, l := csNumber(cs[p:]); l > 0 {
			if args == 0 {
				val, first = v, l
			}
			args++
			p += l
			continue
		}
		switch cs[p] {
		case 1, 3, 18, 23, 19, 20: // hstem vstem hstemhm vstemhm hintmask cntrmask
			has = args%2 == 1
		case 21: // rmoveto
			has = args > 2
		case 22, 4: // hmoveto vmoveto
			has = args > 1
		case 14: // endchar
			has = args == 1 || args == 5
		case 10, 29: // callsubr callgsubr
			return false, 0, 0, ErrWidthViaSubr
		default:
			return false, 0, 0, ErrFormat
		}
		if has {
			return true, first, val, nil
		}
		return false, 0, 0, nil
	}
	return false, 0, 0, ErrFormat
}

// GlyphWidth returns the advance of glyph gid in font units.
func GlyphWidth(f *cff.Font, gid int) (float64, error) {
	cs := f.CharString(gid)
	if cs == nil {
		return 0, ErrFormat
	}
	def, nom := f.Widths(f.FDOf(gid))
	has, _, v, err := csWidth(cs)
	if err != nil {
		return 0, err
	}
	if has {
		return nom + v, nil
	}
	return def, nil
}

// csWithWidth returns cs with its width operand set so that, against nominal
// and def, the glyph advances w.
func csWithWidth(cs []byte, w, def, nom float64) ([]byte, error) {
	has, n, _, err := csWidth(cs)
	if err != nil {
		return nil, err
	}
	rest := cs
	if has {
		rest = cs[n:]
	}
	if w == def {
		return append([]byte(nil), rest...), nil
	}
	out := csAppendNumber(make([]byte, 0, len(rest)+5), w-nom)
	return append(out, rest...), nil
}

// stripWidth returns a charstring without its width operand, nil if unreadable.
func stripWidth(cs []byte) []byte {
	has, n, _, err := csWidth(cs)
	if err != nil {
		if errors.Is(err, ErrWidthViaSubr) {
			return cs
		}
		return nil
	}
	if has {
		return cs[n:]
	}
	return cs
}

// ---- DICT and INDEX access that keeps operands as they were written -----------------------------

type dictEntry struct {
	op       int // 12 xx is 1200+xx
	operands []byte
	nums     []float64
}

func dictNumber(b []byte) (float64, int) {
	if len(b) == 0 {
		return 0, 0
	}
	v := int(b[0])
	switch {
	case v == 28 && len(b) >= 3:
		return float64(int16(int(b[1])<<8 | int(b[2]))), 3
	case v == 29 && len(b) >= 5:
		return float64(int32(uint32(b[1])<<24 | uint32(b[2])<<16 | uint32(b[3])<<8 | uint32(b[4]))), 5
	case v == 30:
		for i := 1; i < len(b); i++ {
			if b[i]&0xf == 0xf || b[i]>>4 == 0xf {
				return 0, i + 1 // a real: its value is not needed here
			}
		}
		return 0, 0
	case v >= 32 && v <= 246:
		return float64(v - 139), 1
	case v >= 247 && v <= 250 && len(b) >= 2:
		return float64((v-247)*256 + int(b[1]) + 108), 2
	case v >= 251 && v <= 254 && len(b) >= 2:
		return float64(-(v-251)*256 - int(b[1]) - 108), 2
	}
	return 0, 0
}

func parseDictEntries(b []byte) ([]dictEntry, error) {
	var out []dictEntry
	start := 0
	var nums []float64
	for p := 0; p < len(b); {
		if b[p] <= 21 {
			op, l := int(b[p]), 1
			if b[p] == 12 {
				if p+1 >= len(b) {
					return nil, ErrFormat
				}
				op, l = 1200+int(b[p+1]), 2
			}
			out = append(out, dictEntry{op: op, operands: b[start:p], nums: nums})
			p += l
			start, nums = p, nil
			continue
		}
		v, l := dictNumber(b[p:])
		if l == 0 {
			return nil, ErrFormat
		}
		nums = append(nums, v)
		p += l
		if len(out) > 1<<12 || len(nums) > 64 {
			return nil, ErrFormat
		}
	}
	if start != len(b) {
		return nil, ErrFormat
	}
	return out, nil
}

func opBytes(op int) []byte {
	if op >= 1200 {
		return []byte{12, byte(op - 1200)}
	}
	return []byte{byte(op)}
}

func (e dictEntry) bytes() []byte {
	return append(append([]byte(nil), e.operands...), opBytes(e.op)...)
}

// cffIndex is a parsed INDEX: item i is data[starts[i]:starts[i+1]], end is the offset after it.
type cffIndex struct {
	starts []int
	end    int
}

func readCFFIndex(data []byte, off int) (cffIndex, error) {
	if off < 0 || off+2 > len(data) {
		return cffIndex{}, ErrFormat
	}
	n := int(data[off])<<8 | int(data[off+1])
	if n == 0 {
		return cffIndex{end: off + 2}, nil
	}
	if off+3 > len(data) {
		return cffIndex{}, ErrFormat
	}
	osz := int(data[off+2])
	if osz < 1 || osz > 4 || off+3+(n+1)*osz > len(data) {
		return cffIndex{}, ErrFormat
	}
	base := off + 3 + (n+1)*osz - 1
	starts := make([]int, n+1)
	prev := 1
	for i := 0; i <= n; i++ {
		v := 0
		for k := 0; k < osz; k++ {
			v = v<<8 | int(data[off+3+i*osz+k])
		}
		if v < prev || base+v > len(data) {
			return cffIndex{}, ErrFormat
		}
		prev = v
		starts[i] = base + v
	}
	return cffIndex{starts: starts, end: starts[n]}, nil
}

func (x cffIndex) count() int { return max(0, len(x.starts)-1) }

func fixed5(v int) []byte { return appendInt5(nil, v) }

// privExtent lists the byte ranges a Private DICT and its Subrs occupy.
func privExtent(data []byte, off, size int) [][2]int {
	r := [][2]int{{off, off + size}}
	es, err := parseDictEntries(data[off : off+size])
	if err != nil {
		return r
	}
	for _, e := range es {
		if e.op == 19 && len(e.nums) == 1 {
			if si, err := readCFFIndex(data, off+int(e.nums[0])); err == nil {
				r = append(r, [2]int{off + int(e.nums[0]), si.end})
			}
		}
	}
	return r
}

// movesWithTail reports whether a Top DICT entry points at data that stays
// where it was in the tail of the file (and so shifts with the Top DICT).
func movesWithTail(e dictEntry) bool {
	if len(e.nums) != 1 {
		return false
	}
	switch e.op {
	case 15: // charset: 0, 1 and 2 are predefined
		return e.nums[0] > 2
	case 16: // Encoding: 0 and 1 are predefined
		return e.nums[0] > 1
	case 1237: // FDSelect
		return true
	}
	return false
}

// ---- the rewrite --------------------------------------------------------------------------------

type rewidthPriv struct {
	block []byte // the new Private DICT followed by its Subrs
	size  int    // the DICT's own size
}

// RewidthCFF returns the CFF program data (parsed as f) with the advance of
// each glyph in want set to the given width in font units. defaultWidthX and
// nominalWidthX of every font DICT become whole numbers; the glyphs of a DICT
// whose defaults had a fraction are written again against the new defaults
// and keep their widths. Outlines, glyph names, charset, encoding and
// subroutines are copied unchanged, and the result is read back and compared
// glyph by glyph with the original. It returns ErrWidthViaSubr when a glyph
// that has to be written again reaches its width through a call.
func RewidthCFF(data []byte, f *cff.Font, want map[int]float64) ([]byte, error) {
	if len(data) < 4 || data[0] != 1 {
		return nil, ErrFormat
	}
	nameIdx, err := readCFFIndex(data, int(data[2]))
	if err != nil {
		return nil, err
	}
	topIdx, err := readCFFIndex(data, nameIdx.end)
	if err != nil || topIdx.count() != 1 {
		return nil, ErrFormat
	}
	top, err := parseDictEntries(data[topIdx.starts[0]:topIdx.starts[1]])
	if err != nil {
		return nil, err
	}
	find := func(es []dictEntry, op int) (dictEntry, bool) {
		for _, e := range es {
			if e.op == op {
				return e, true
			}
		}
		return dictEntry{}, false
	}
	cse, ok := find(top, 17)
	if !ok || len(cse.nums) != 1 {
		return nil, ErrFormat
	}
	csOff := int(cse.nums[0])
	csIdx, err := readCFFIndex(data, csOff)
	if err != nil {
		return nil, err
	}
	nGlyph := csIdx.count()
	if nGlyph != f.NumGlyphs {
		return nil, ErrFormat
	}

	// New charstrings.
	nfd := f.NumFDs()
	newDef, newNom := make([]float64, nfd), make([]float64, nfd)
	redo := make([]bool, nfd)
	for fd := 0; fd < nfd; fd++ {
		d, n := f.Widths(fd)
		newDef[fd], newNom[fd] = math.Round(d), math.Round(n)
		redo[fd] = newDef[fd] != d || newNom[fd] != n
	}
	cs := make([][]byte, nGlyph)
	for g := 0; g < nGlyph; g++ {
		old := data[csIdx.starts[g]:csIdx.starts[g+1]]
		fd := f.FDOf(g)
		w, wanted := want[g]
		if !wanted && !redo[fd] {
			cs[g] = old
			continue
		}
		if !wanted {
			if w, err = GlyphWidth(f, g); err != nil {
				return nil, err
			}
		}
		if cs[g], err = csWithWidth(old, w, newDef[fd], newNom[fd]); err != nil {
			return nil, err
		}
	}

	// Private DICTs: the top-level one for a name-keyed font, one per font DICT otherwise.
	zero := [][2]int{{csOff, csIdx.end}}
	buildPriv := func(off, size, fd int) (*rewidthPriv, error) {
		if off < 0 || size < 0 || off+size > len(data) || fd >= nfd {
			return nil, ErrFormat
		}
		es, err := parseDictEntries(data[off : off+size])
		if err != nil {
			return nil, err
		}
		var d []byte
		subrsAt, hasSubrs := 0, false
		for _, e := range es {
			switch e.op {
			case 20, 21: // written again below
			case 19:
				if len(e.nums) == 1 {
					subrsAt, hasSubrs = int(e.nums[0]), true
				}
			default:
				d = append(d, e.bytes()...)
			}
		}
		d = append(d, fixed5(int(newDef[fd]))...)
		d = append(d, 20)
		d = append(d, fixed5(int(newNom[fd]))...)
		d = append(d, 21)
		var subrs []byte
		if hasSubrs {
			si, err := readCFFIndex(data, off+subrsAt)
			if err != nil {
				return nil, err
			}
			subrs = data[off+subrsAt : si.end]
			// The Subrs offset is relative to the Private DICT: its own size.
			d = append(d, fixed5(len(d)+6)...)
			d = append(d, 19)
		}
		zero = append(zero, privExtent(data, off, size)...)
		return &rewidthPriv{block: append(d[:len(d):len(d)], subrs...), size: len(d)}, nil
	}
	var fdDicts [][]dictEntry
	var privs []*rewidthPriv
	fae, isCID := find(top, 1236)
	if isCID {
		if len(fae.nums) != 1 {
			return nil, ErrFormat
		}
		fi, err := readCFFIndex(data, int(fae.nums[0]))
		if err != nil {
			return nil, err
		}
		zero = append(zero, [2]int{int(fae.nums[0]), fi.end})
		for i := 0; i < fi.count(); i++ {
			es, err := parseDictEntries(data[fi.starts[i]:fi.starts[i+1]])
			if err != nil {
				return nil, err
			}
			pe, ok := find(es, 18)
			if !ok || len(pe.nums) != 2 {
				return nil, ErrFormat
			}
			p, err := buildPriv(int(pe.nums[1]), int(pe.nums[0]), i)
			if err != nil {
				return nil, err
			}
			fdDicts = append(fdDicts, es)
			privs = append(privs, p)
		}
	} else if pe, ok := find(top, 18); ok && len(pe.nums) == 2 {
		p, err := buildPriv(int(pe.nums[1]), int(pe.nums[0]), 0)
		if err != nil {
			return nil, err
		}
		privs = append(privs, p)
	}

	// The new Top DICT: entries that stay, then those whose offsets changed,
	// all with five-byte operands so the size is known before the offsets are.
	var keep []byte
	var moved []dictEntry
	size := 0
	for _, e := range top {
		switch {
		case e.op == 17 || e.op == 18 || e.op == 1236:
		case movesWithTail(e):
			moved = append(moved, e)
			size += 5 + len(opBytes(e.op))
		default:
			keep = append(keep, e.bytes()...)
		}
	}
	size += 6 // CharStrings
	switch {
	case isCID:
		size += 7
	case len(privs) > 0:
		size += 11
	}
	topLen := len(keep) + size
	delta := len(writeIndex([][]byte{make([]byte, topLen)})) - (topIdx.end - nameIdx.end)

	tail := append([]byte(nil), data[topIdx.end:]...)
	for _, z := range zero {
		if a, b := z[0]-topIdx.end, z[1]-topIdx.end; a >= 0 && a <= b && b <= len(tail) {
			clear(tail[a:b])
		}
	}
	end := topIdx.end + delta + len(tail)
	var blocks []byte
	add := func(b []byte) int {
		off := end + len(blocks)
		blocks = append(blocks, b...)
		return off
	}
	csNew := add(writeIndex(cs))
	privAt := make([]int, len(privs))
	for i, p := range privs {
		privAt[i] = add(p.block)
	}
	fdArrNew := 0
	if isCID {
		fds := make([][]byte, len(fdDicts))
		for i, es := range fdDicts {
			var d []byte
			for _, e := range es {
				if e.op != 18 {
					d = append(d, e.bytes()...)
				}
			}
			d = append(d, fixed5(privs[i].size)...)
			d = append(d, fixed5(privAt[i])...)
			d = append(d, 18)
			fds[i] = d
		}
		fdArrNew = add(writeIndex(fds))
	}
	td := append([]byte(nil), keep...)
	for _, e := range moved {
		td = append(td, fixed5(int(e.nums[0])+delta)...)
		td = append(td, opBytes(e.op)...)
	}
	td = append(td, fixed5(csNew)...)
	td = append(td, 17)
	switch {
	case isCID:
		td = append(td, fixed5(fdArrNew)...)
		td = append(td, 12, 36)
	case len(privs) > 0:
		td = append(td, fixed5(privs[0].size)...)
		td = append(td, fixed5(privAt[0])...)
		td = append(td, 18)
	}
	if len(td) != topLen {
		return nil, ErrFormat
	}
	out := append([]byte(nil), data[:nameIdx.end]...)
	out = append(out, writeIndex([][]byte{td})...)
	out = append(out, tail...)
	out = append(out, blocks...)

	// Read it back: the same glyphs and names, outlines equal up to the width
	// operand, and every width as asked for or as before.
	g, err := cff.Parse(out)
	if err != nil || g.NumGlyphs != f.NumGlyphs {
		return nil, ErrFormat
	}
	for i := 0; i < nGlyph; i++ {
		if f.GlyphName(i) != g.GlyphName(i) || f.CIDOf(i) != g.CIDOf(i) {
			return nil, ErrFormat
		}
		a, b := stripWidth(f.CharString(i)), stripWidth(g.CharString(i))
		if a == nil || !bytes.Equal(a, b) {
			return nil, ErrFormat
		}
		wantW, werr := GlyphWidth(f, i)
		if w, ok := want[i]; ok {
			wantW, werr = w, nil
		}
		if werr == nil {
			if got, err := GlyphWidth(g, i); err != nil || math.Abs(got-wantW) > 1.0/65536 {
				return nil, ErrFormat
			}
		}
	}
	return out, nil
}
