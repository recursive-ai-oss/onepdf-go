package layout

// QR Code, ISO/IEC 18004. Tables are indexed by level (L, M, Q, H) and
// version 1 to 40.

var qrECCPerBlock = [4][40]int{
	{7, 10, 15, 20, 26, 18, 20, 24, 30, 18, 20, 24, 26, 30, 22, 24, 28, 30, 28, 28, 28, 28, 30, 30, 26, 28, 30, 30, 30, 30, 30, 30, 30, 30, 30, 30, 30, 30, 30, 30},
	{10, 16, 26, 18, 24, 16, 18, 22, 22, 26, 30, 22, 22, 24, 24, 28, 28, 26, 26, 26, 26, 28, 28, 28, 28, 28, 28, 28, 28, 28, 28, 28, 28, 28, 28, 28, 28, 28, 28, 28},
	{13, 22, 18, 26, 18, 24, 18, 22, 20, 24, 28, 26, 24, 20, 30, 24, 28, 28, 26, 30, 28, 30, 30, 30, 30, 28, 30, 30, 30, 30, 30, 30, 30, 30, 30, 30, 30, 30, 30, 30},
	{17, 28, 22, 16, 22, 28, 26, 26, 24, 28, 24, 28, 22, 24, 24, 30, 28, 28, 26, 28, 30, 24, 30, 30, 30, 30, 30, 30, 30, 30, 30, 30, 30, 30, 30, 30, 30, 30, 30, 30},
}

var qrBlocks = [4][40]int{
	{1, 1, 1, 1, 1, 2, 2, 2, 2, 4, 4, 4, 4, 4, 6, 6, 6, 6, 7, 8, 8, 9, 9, 10, 12, 12, 12, 13, 14, 15, 16, 17, 18, 19, 19, 20, 21, 22, 24, 25},
	{1, 1, 1, 2, 2, 4, 4, 4, 5, 5, 5, 8, 9, 9, 10, 10, 11, 13, 14, 16, 17, 17, 18, 20, 21, 23, 25, 26, 28, 29, 31, 33, 35, 37, 38, 40, 43, 45, 47, 49},
	{1, 1, 2, 2, 4, 4, 6, 6, 8, 8, 8, 10, 12, 16, 12, 17, 16, 18, 21, 20, 23, 23, 25, 27, 29, 34, 34, 35, 38, 40, 43, 45, 48, 51, 53, 56, 59, 62, 65, 68},
	{1, 1, 2, 4, 4, 4, 5, 6, 8, 8, 11, 11, 16, 16, 18, 16, 19, 21, 25, 25, 25, 34, 30, 32, 35, 37, 40, 42, 45, 48, 51, 54, 57, 60, 63, 66, 70, 74, 77, 81},
}

// qrLevelIndex maps a [QRLevel] to the row of the tables (L, M, Q, H).
func qrLevelIndex(l QRLevel) int {
	switch l {
	case QRLow:
		return 0
	case QRQuartile:
		return 2
	case QRHigh:
		return 3
	}
	return 1
}

// qrFormatBits are the two level bits of the format information.
var qrFormatBits = [4]int{1, 0, 3, 2}

func qrRawModules(ver int) int {
	r := (16*ver+128)*ver + 64
	if ver >= 2 {
		na := ver/7 + 2
		r -= (25*na-10)*na - 55
		if ver >= 7 {
			r -= 36
		}
	}
	return r
}

func qrDataCodewords(ver, li int) int {
	return qrRawModules(ver)/8 - qrECCPerBlock[li][ver-1]*qrBlocks[li][ver-1]
}

const qrAlnum = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZ $%*+-./:"

type bitBuf []bool

func (b *bitBuf) add(v uint32, n int) {
	for i := n - 1; i >= 0; i-- {
		*b = append(*b, v>>uint(i)&1 == 1)
	}
}

func qrCountBits(mode, ver int) int {
	// mode: 0 numeric, 1 alphanumeric, 2 byte
	k := 0
	switch {
	case ver >= 27:
		k = 2
	case ver >= 10:
		k = 1
	}
	return [3][3]int{{10, 12, 14}, {9, 11, 13}, {8, 16, 16}}[mode][k]
}

// QRCharset is how a QR Code writes characters that are not plain ASCII.
type QRCharset uint8

// QR character sets; the zero value is UTF-8 without an ECI header.
const (
	// QRUTF8 writes UTF-8 bytes and announces nothing, which most readers
	// take as UTF-8 or as ISO 8859-1 by their own guess.
	QRUTF8 QRCharset = iota
	// QRLatin1 writes ISO 8859-1 bytes; a character above U+00FF is an error.
	QRLatin1
	// QRUTF8WithECI writes UTF-8 bytes after an ECI header for UTF-8 (ECI
	// 26), which costs 12 bits.
	QRUTF8WithECI
)

// qrOptions are the settings of the QR encoder.
type qrOptions struct {
	Level                  QRLevel
	MinVersion, MaxVersion int // 0 means 1 and 40
	Charset                QRCharset
}

type qrSegment struct {
	mode  int // 0 numeric, 1 alphanumeric, 2 byte
	start int // byte offsets
	end   int
}

// qrSegments splits data into numeric, alphanumeric and byte segments of the
// fewest bits for the version tier (0: versions 1-9, 1: 10-26, 2: 27-40),
// by dynamic programming over the bytes in sixths of a bit.
func qrSegments(data []byte, tier int) []qrSegment {
	n := len(data)
	if n == 0 {
		return []qrSegment{{mode: 2}}
	}
	const inf = 1 << 60
	charCost := [3]int{20, 33, 48}
	allowed := func(i, m int) bool {
		c := data[i]
		switch m {
		case 0:
			return c >= '0' && c <= '9'
		case 1:
			return containsByte(qrAlnum, c)
		}
		return true
	}
	hdr := func(m int) int {
		ver := [3]int{1, 10, 27}[tier]
		return (4 + qrCountBits(m, ver)) * 6
	}
	cost := make([][3]int, n+1)
	from := make([][3]int8, n+1) // previous mode, or -1 when the segment continues
	for i := range cost {
		cost[i] = [3]int{inf, inf, inf}
	}
	for i := 0; i < n; i++ {
		for m := 0; m < 3; m++ {
			if !allowed(i, m) {
				continue
			}
			// Start a segment here, after the best segment ending at i.
			best, bp := inf, int8(-1)
			if i == 0 {
				best, bp = 0, -2
			} else {
				for pm := 0; pm < 3; pm++ {
					if cost[i][pm] < best {
						best, bp = cost[i][pm], int8(pm)
					}
				}
			}
			startCost := inf
			if best < inf {
				startCost = best + hdr(m) + charCost[m]
			}
			cont := inf
			if cost[i][m] < inf {
				cont = cost[i][m] + charCost[m]
			}
			if cont <= startCost {
				cost[i+1][m], from[i+1][m] = cont, -1
			} else {
				cost[i+1][m], from[i+1][m] = startCost, bp
			}
		}
	}
	m, best := 0, inf
	for k := 0; k < 3; k++ {
		if cost[n][k] < best {
			m, best = k, cost[n][k]
		}
	}
	var rev []qrSegment
	end := n
	for i := n; i > 0; i-- {
		if from[i][m] != -1 {
			rev = append(rev, qrSegment{mode: m, start: i - 1, end: end})
			end = i - 1
			if from[i][m] >= 0 {
				m = int(from[i][m])
			}
		}
	}
	out := make([]qrSegment, len(rev))
	for i := range rev {
		out[len(rev)-1-i] = rev[i]
	}
	return out
}

// qrBits writes the segments for a version.
func qrBits(data []byte, segs []qrSegment, ver int, eci bool) bitBuf {
	var b bitBuf
	if eci {
		b.add(7, 4)
		b.add(26, 8)
	}
	for _, sg := range segs {
		part := data[sg.start:sg.end]
		b.add([]uint32{1, 2, 4}[sg.mode], 4)
		b.add(uint32(len(part)), qrCountBits(sg.mode, ver))
		switch sg.mode {
		case 0:
			for i := 0; i < len(part); i += 3 {
				k := min(3, len(part)-i)
				v := uint32(0)
				for _, c := range part[i : i+k] {
					v = v*10 + uint32(c-'0')
				}
				b.add(v, []int{0, 4, 7, 10}[k])
			}
		case 1:
			for i := 0; i < len(part); i += 2 {
				if i+1 < len(part) {
					b.add(uint32(indexByte(qrAlnum, part[i])*45+indexByte(qrAlnum, part[i+1])), 11)
				} else {
					b.add(uint32(indexByte(qrAlnum, part[i])), 6)
				}
			}
		default:
			for _, c := range part {
				b.add(uint32(c), 8)
			}
		}
	}
	return b
}

func encodeQR(value string, level QRLevel) (*Symbol, error) {
	return encodeQRWith(value, qrOptions{Level: level})
}

func encodeQRWith(value string, o qrOptions) (*Symbol, error) {
	li := qrLevelIndex(o.Level)
	var raw []byte
	if o.Charset == QRLatin1 {
		for _, r := range value {
			if r > 0xFF {
				return nil, barcodeErr("U+%04X cannot be written in ISO 8859-1", r)
			}
			raw = append(raw, byte(r))
		}
	} else {
		raw = []byte(value)
	}
	lo, hi := o.MinVersion, o.MaxVersion
	if lo < 1 {
		lo = 1
	}
	if hi < 1 || hi > 40 {
		hi = 40
	}
	if lo > 40 || lo > hi {
		return nil, barcodeErr("QR version range %d to %d", o.MinVersion, o.MaxVersion)
	}
	eci := o.Charset == QRUTF8WithECI
	var segTier [3][]qrSegment
	for t := range segTier {
		segTier[t] = qrSegments(raw, t)
	}
	ver := 0
	var bits bitBuf
	for v := lo; v <= hi; v++ {
		tier := 0
		switch {
		case v >= 27:
			tier = 2
		case v >= 10:
			tier = 1
		}
		b := qrBits(raw, segTier[tier], v, eci)
		if len(b) <= qrDataCodewords(v, li)*8 {
			ver, bits = v, b
			break
		}
	}
	if ver == 0 {
		return nil, barcodeErr("a QR Code of version %d to %d cannot hold %d bytes at this level", lo, hi, len(raw))
	}
	data := bits
	capBits := qrDataCodewords(ver, li) * 8
	data.add(0, min(4, capBits-len(data)))
	for len(data)%8 != 0 {
		data = append(data, false)
	}
	for pad := uint32(0xEC); len(data) < capBits; pad ^= 0xEC ^ 0x11 {
		data.add(pad, 8)
	}
	cw := make([]byte, len(data)/8)
	for i, bit := range data {
		if bit {
			cw[i/8] |= 0x80 >> uint(i%8)
		}
	}
	final := qrInterleave(cw, ver, li)
	size := ver*4 + 17
	m := newQRMatrix(size, ver)
	m.place(final)
	best, bestScore := 0, 1<<30
	for mask := 0; mask < 8; mask++ {
		m.applyMask(mask)
		m.drawFormat(qrFormatBits[li], mask)
		if s := m.penalty(); s < bestScore {
			best, bestScore = mask, s
		}
		m.applyMask(mask) // masks are involutions
	}
	m.applyMask(best)
	m.drawFormat(qrFormatBits[li], best)
	return &Symbol{Symbology: QRCode, Modules: m.mod}, nil
}

func containsByte(s string, c byte) bool { return indexByte(s, c) >= 0 }
func indexByte(s string, c byte) int {
	for i := 0; i < len(s); i++ {
		if s[i] == c {
			return i
		}
	}
	return -1
}

// GF(256) with the QR polynomial 0x11D.
var qrExp, qrLog = func() (e [512]byte, l [256]int) {
	x := 1
	for i := 0; i < 255; i++ {
		e[i] = byte(x)
		l[x] = i
		x <<= 1
		if x >= 256 {
			x ^= 0x11D
		}
	}
	for i := 255; i < 512; i++ {
		e[i] = e[i-255]
	}
	return
}()

func gfMul(a, b byte) byte {
	if a == 0 || b == 0 {
		return 0
	}
	return qrExp[qrLog[a]+qrLog[b]]
}

func qrRSGenerator(deg int) []byte {
	g := []byte{1}
	for i := 0; i < deg; i++ {
		n := make([]byte, len(g)+1)
		for j, c := range g {
			n[j] ^= c
			n[j+1] ^= gfMul(c, qrExp[i])
		}
		g = n
	}
	return g[1:] // highest-degree term (1) is implicit
}

func qrRemainder(data []byte, gen []byte) []byte {
	rem := make([]byte, len(gen))
	for _, d := range data {
		f := d ^ rem[0]
		copy(rem, rem[1:])
		rem[len(rem)-1] = 0
		for i, c := range gen {
			rem[i] ^= gfMul(c, f)
		}
	}
	return rem
}

func qrInterleave(data []byte, ver, li int) []byte {
	nb := qrBlocks[li][ver-1]
	ecc := qrECCPerBlock[li][ver-1]
	raw := qrRawModules(ver) / 8
	short := nb - raw%nb
	shortLen := raw / nb
	gen := qrRSGenerator(ecc)
	blocks := make([][]byte, nb)
	eccs := make([][]byte, nb)
	k := 0
	for i := range blocks {
		n := shortLen - ecc
		if i >= short {
			n++
		}
		blocks[i] = data[k : k+n]
		k += n
		eccs[i] = qrRemainder(blocks[i], gen)
	}
	var out []byte
	for i := 0; i < shortLen-ecc+1; i++ {
		for j := range blocks {
			if i < len(blocks[j]) {
				out = append(out, blocks[j][i])
			}
		}
	}
	for i := 0; i < ecc; i++ {
		for j := range eccs {
			out = append(out, eccs[j][i])
		}
	}
	return out
}

type qrMatrix struct {
	size, ver int
	mod       [][]bool
	fn        [][]bool // function modules
}

func newQRMatrix(size, ver int) *qrMatrix {
	m := &qrMatrix{size: size, ver: ver}
	m.mod = make([][]bool, size)
	m.fn = make([][]bool, size)
	for i := range m.mod {
		m.mod[i] = make([]bool, size)
		m.fn[i] = make([]bool, size)
	}
	set := func(x, y int, dark bool) {
		if x >= 0 && y >= 0 && x < size && y < size {
			m.mod[y][x], m.fn[y][x] = dark, true
		}
	}
	for i := 0; i < size; i++ {
		set(6, i, i%2 == 0)
		set(i, 6, i%2 == 0)
	}
	finder := func(cx, cy int) {
		for dy := -4; dy <= 4; dy++ {
			for dx := -4; dx <= 4; dx++ {
				d := max(absInt(dx), absInt(dy))
				set(cx+dx, cy+dy, d != 2 && d != 4)
			}
		}
	}
	finder(3, 3)
	finder(size-4, 3)
	finder(3, size-4)
	if ver >= 2 {
		pos := qrAlignPositions(ver)
		for i, cy := range pos {
			for j, cx := range pos {
				if (i == 0 && j == 0) || (i == 0 && j == len(pos)-1) || (i == len(pos)-1 && j == 0) {
					continue
				}
				for dy := -2; dy <= 2; dy++ {
					for dx := -2; dx <= 2; dx++ {
						set(cx+dx, cy+dy, max(absInt(dx), absInt(dy)) != 1)
					}
				}
			}
		}
	}
	// Reserve the format information; drawn for real by drawFormat.
	m.drawFormat(0, 0)
	if ver >= 7 {
		rem := ver
		for i := 0; i < 12; i++ {
			rem = rem<<1 ^ (rem>>11)*0x1F25
		}
		bits := ver<<12 | rem
		for i := 0; i < 18; i++ {
			bit := bits>>uint(i)&1 == 1
			a, b := size-11+i%3, i/3
			set(a, b, bit)
			set(b, a, bit)
		}
	}
	return m
}

func qrAlignPositions(ver int) []int {
	n := ver/7 + 2
	step := 26
	if ver != 32 {
		step = (ver*4 + n*2 + 1) / (n*2 - 2) * 2
	}
	pos := make([]int, n)
	pos[0] = 6
	for i, p := n-1, ver*4+10; i >= 1; i, p = i-1, p-step {
		pos[i] = p
	}
	return pos
}

func (m *qrMatrix) drawFormat(lvl, mask int) {
	bits := lvl<<3 | mask
	rem := bits
	for i := 0; i < 10; i++ {
		rem = rem<<1 ^ (rem>>9)*0x537
	}
	bits = (bits<<10 | rem) ^ 0x5412
	set := func(x, y int, dark bool) { m.mod[y][x], m.fn[y][x] = dark, true }
	bit := func(i int) bool { return bits>>uint(i)&1 == 1 }
	for i := 0; i <= 5; i++ {
		set(8, i, bit(i))
	}
	set(8, 7, bit(6))
	set(8, 8, bit(7))
	set(7, 8, bit(8))
	for i := 9; i < 15; i++ {
		set(14-i, 8, bit(i))
	}
	for i := 0; i < 8; i++ {
		set(m.size-1-i, 8, bit(i))
	}
	for i := 8; i < 15; i++ {
		set(8, m.size-15+i, bit(i))
	}
	set(8, m.size-8, true)
}

func (m *qrMatrix) place(cw []byte) {
	i := 0
	for right := m.size - 1; right >= 1; right -= 2 {
		if right == 6 {
			right = 5
		}
		for vert := 0; vert < m.size; vert++ {
			for j := 0; j < 2; j++ {
				x := right - j
				y := vert
				if (right+1)&2 == 0 {
					y = m.size - 1 - vert
				}
				if !m.fn[y][x] && i < len(cw)*8 {
					m.mod[y][x] = cw[i/8]>>uint(7-i%8)&1 == 1
					i++
				}
			}
		}
	}
}

func qrMaskBit(mask, x, y int) bool {
	switch mask {
	case 0:
		return (x+y)%2 == 0
	case 1:
		return y%2 == 0
	case 2:
		return x%3 == 0
	case 3:
		return (x+y)%3 == 0
	case 4:
		return (x/3+y/2)%2 == 0
	case 5:
		return x*y%2+x*y%3 == 0
	case 6:
		return (x*y%2+x*y%3)%2 == 0
	}
	return ((x+y)%2+x*y%3)%2 == 0
}

func (m *qrMatrix) applyMask(mask int) {
	for y := 0; y < m.size; y++ {
		for x := 0; x < m.size; x++ {
			if !m.fn[y][x] && qrMaskBit(mask, x, y) {
				m.mod[y][x] = !m.mod[y][x]
			}
		}
	}
}

// penalty scores a masked matrix by the four rules of ISO/IEC 18004 7.8.3.
func (m *qrMatrix) penalty() int {
	n := m.size
	score := 0
	line := func(get func(i int) bool) {
		// Rule 1: runs of five or more; rule 3: 1:1:3:1:1 with four light
		// modules before or after, in 11-module windows.
		run := 1
		var win uint32
		for i := 0; i < n; i++ {
			if i > 0 {
				if get(i) == get(i-1) {
					run++
				} else {
					if run >= 5 {
						score += 3 + run - 5
					}
					run = 1
				}
			}
			win = win << 1 & 0x7FF
			if get(i) {
				win |= 1
			}
			if i >= 10 && (win == 0b10111010000 || win == 0b00001011101) {
				score += 40
			}
		}
		if run >= 5 {
			score += 3 + run - 5
		}
	}
	for y := 0; y < n; y++ {
		yy := y
		line(func(i int) bool { return m.mod[yy][i] })
	}
	for x := 0; x < n; x++ {
		xx := x
		line(func(i int) bool { return m.mod[i][xx] })
	}
	// Rule 2: 2 x 2 blocks of one colour; rule 4: the share of dark modules.
	dark := 0
	for y := 0; y < n; y++ {
		for x := 0; x < n; x++ {
			if m.mod[y][x] {
				dark++
			}
			if x+1 < n && y+1 < n && m.mod[y][x] == m.mod[y][x+1] && m.mod[y][x] == m.mod[y+1][x] && m.mod[y][x] == m.mod[y+1][x+1] {
				score += 3
			}
		}
	}
	total := n * n
	k := absInt(dark*100-50*total) / (5 * total)
	return score + k*10
}
