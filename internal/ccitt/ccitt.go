// Package ccitt decodes CCITTFaxDecode data: ITU-T T.4 Group 3 (one- and
// two-dimensional) and T.6 Group 4, with the options of ISO 32000-2 7.4.6.
package ccitt

import (
	"errors"
	"fmt"
)

// Errors a decode reports. Both come with the rows decoded before the problem.
var (
	// ErrFormat means the data is damaged.
	ErrFormat = errors.New("ccitt: damaged data")
	// ErrLimit means the output would exceed the size limit.
	ErrLimit = errors.New("ccitt: output limit exceeded")
)

// Params are the filter's decode parameters (ISO 32000-2 Table 11).
type Params struct {
	// K selects the coding: below 0 is Group 4, 0 is Group 3 one-dimensional,
	// above 0 is Group 3 mixed (one one-dimensional row then up to K-1
	// two-dimensional rows).
	K int
	// Columns is the row width in pixels; the PDF default of 1728 applies
	// when the caller passes 0.
	Columns int
	// Rows is the image height, or 0 when unknown: decoding then runs to the
	// end of the data. When set, no more rows are decoded.
	Rows int
	// EndOfLine says EOL codes are expected before rows. They are accepted
	// and skipped whether or not this is set.
	EndOfLine bool
	// EncodedByteAlign says each row begins on a byte boundary.
	EncodedByteAlign bool
	// BlackIs1 makes 1 bits black in the output; the default is 0 for black.
	BlackIs1 bool
	// NoEndOfBlock says the data has no EOFB or RTC marker (the PDF default
	// is that it does; the marker is honoured either way when present).
	NoEndOfBlock bool
	// DamagedRowsBeforeError is how many damaged rows are tolerated before
	// decoding stops with ErrFormat. A damaged row is only skippable in
	// Group 3 data that has EOL codes to resynchronise on.
	DamagedRowsBeforeError int
}

// maxColumns bounds the row width so a row buffer stays reasonable.
const maxColumns = 1 << 26

// Decode returns the packed rows, MSB first, each padded to a byte boundary,
// 0 for black unless p.BlackIs1. Output beyond maxOutput bytes (0 means none)
// stops with ErrLimit. On damage the complete rows decoded so far come back
// with an error wrapping ErrFormat.
func Decode(data []byte, p Params, maxOutput int64) ([]byte, error) {
	cols := p.Columns
	if cols == 0 {
		cols = 1728
	}
	if cols < 0 || cols > maxColumns {
		return nil, fmt.Errorf("%w: %d columns", ErrFormat, cols)
	}
	rowBytes := (cols + 7) / 8
	if maxOutput > 0 && int64(rowBytes) > maxOutput {
		return nil, ErrLimit
	}
	d := decoder{p: p, data: data, cols: cols, rowBytes: rowBytes}
	d.ref = d.pad(d.ref[:0])
	d.cur = make([]int, 0, 64)
	white := byte(0xFF)
	if p.BlackIs1 {
		white = 0
	}
	row := make([]byte, rowBytes)
	var out []byte
	damaged := 0
	for p.Rows == 0 || len(out)/rowBytes < p.Rows {
		if maxOutput > 0 && int64(len(out)+rowBytes) > maxOutput {
			return out, ErrLimit
		}
		status := d.startRow()
		if status == rowEnd {
			break
		}
		d.cur = d.cur[:0]
		ok := d.decodeRow()
		if !ok {
			damaged++
			if damaged > p.DamagedRowsBeforeError || p.K < 0 {
				return out, fmt.Errorf("%w: bad code at bit %d", ErrFormat, d.pos)
			}
			// Group 3 resynchronises at the next EOL; the damaged row is kept
			// as far as it decoded, finished white.
			if !d.seekEOL() {
				return out, fmt.Errorf("%w: bad code at bit %d", ErrFormat, d.pos)
			}
		}
		for i := range row {
			row[i] = white
		}
		paint(row, d.cur, cols, p.BlackIs1)
		out = append(out, row...)
		d.ref, d.cur = d.pad(d.cur), d.ref[:0]
	}
	return out, nil
}

// paint draws the black runs between change positions 0-1, 2-3, ... into row.
func paint(row []byte, changes []int, cols int, blackIs1 bool) {
	for i := 0; i < len(changes); i += 2 {
		from := changes[i]
		to := cols
		if i+1 < len(changes) {
			to = changes[i+1]
		}
		if to > cols {
			to = cols
		}
		if from >= to {
			continue
		}
		fillBits(row, from, to, blackIs1)
	}
}

// fillBits sets (or clears) the bits [from, to).
func fillBits(row []byte, from, to int, set bool) {
	fb, tb := from>>3, (to-1)>>3
	first := byte(0xFF) >> uint(from&7)
	last := byte(0xFF) << uint(7-(to-1)&7)
	apply := func(i int, mask byte) {
		if set {
			row[i] |= mask
		} else {
			row[i] &^= mask
		}
	}
	if fb == tb {
		apply(fb, first&last)
		return
	}
	apply(fb, first)
	for i := fb + 1; i < tb; i++ {
		if set {
			row[i] = 0xFF
		} else {
			row[i] = 0
		}
	}
	apply(tb, last)
}

type rowStatus int

const (
	rowGo rowStatus = iota
	rowEnd
)

type decoder struct {
	p        Params
	data     []byte
	cols     int
	rowBytes int
	pos      int // bit position
	ref, cur []int
	tag1D    bool // the current row is one-dimensional (Group 3 mixed)
	sawEOL   bool
}

// pad gives a change list the four sentinels at the column count that make
// the b1 and b2 searches terminate; an empty list is an all-white row.
func (d *decoder) pad(s []int) []int { return append(s, d.cols, d.cols, d.cols, d.cols) }

func (d *decoder) bitsLeft() int { return len(d.data)*8 - d.pos }

// peek returns the next n (at most 24) bits, zeros beyond the end.
func (d *decoder) peek(n uint) uint32 {
	i := d.pos >> 3
	var v uint32
	for k := 0; k < 4; k++ {
		v <<= 8
		if i+k < len(d.data) {
			v |= uint32(d.data[i+k])
		}
	}
	return (v << uint(d.pos&7)) >> (32 - n)
}

func (d *decoder) bit() int {
	b := int(d.peek(1))
	d.pos++
	return b
}

// anyOnes reports whether a 1 bit remains.
func (d *decoder) anyOnes() bool {
	i := d.pos >> 3
	if i >= len(d.data) {
		return false
	}
	if d.data[i]<<uint(d.pos&7) != 0 {
		return true
	}
	for _, b := range d.data[i+1:] {
		if b != 0 {
			return true
		}
	}
	return false
}

// skipEOL consumes EOL codes (11 or more zeros and a 1; T.4 4.1.3 allows fill
// bits before the 1), and the tag bit after each in mixed coding. It returns
// how many it consumed. With boundary set only an EOL that ends on a byte
// boundary counts.
func (d *decoder) skipEOL(boundary bool) int {
	n := 0
	for {
		start := d.pos
		z := 0
		for d.pos < len(d.data)*8 && d.peek(1) == 0 {
			d.pos++
			z++
		}
		if z < 11 || d.pos >= len(d.data)*8 {
			d.pos = start
			return n
		}
		d.pos++ // the 1
		if boundary && d.pos&7 != 0 {
			// Fill bits make a byte-aligned EOL end on a byte boundary; one that
			// does not is more likely the start of a row's own leading zeros.
			d.pos = start
			return n
		}
		n++
		if d.p.K > 0 {
			d.tag1D = d.bit() == 1
		}
	}
}

// startRow positions the reader at the next row's first code, or reports the end of data.
func (d *decoder) startRow() rowStatus {
	if d.p.K < 0 {
		if d.p.EncodedByteAlign {
			d.pos = (d.pos + 7) &^ 7
		}
		if d.bitsLeft() <= 0 || !d.anyOnes() || d.peek(12) == 1 {
			return rowEnd
		}
		return rowGo
	}
	eols := 0
	if d.p.EncodedByteAlign {
		if d.p.EndOfLine || d.p.K > 0 || d.sawEOL {
			eols = d.skipEOL(false)
		} else {
			eols = d.skipEOL(true)
		}
		if eols == 0 {
			d.pos = (d.pos + 7) &^ 7
			eols = d.skipEOL(false)
		}
	} else {
		eols = d.skipEOL(false)
	}
	if eols > 0 {
		d.sawEOL = true
	}
	if eols >= 2 && !d.p.NoEndOfBlock {
		return rowEnd
	}
	if d.bitsLeft() <= 0 || !d.anyOnes() {
		return rowEnd
	}
	if d.p.K > 0 && eols == 0 {
		d.tag1D = d.bit() == 1
	}
	return rowGo
}

// seekEOL moves to just before the next EOL, for resynchronising after damage.
func (d *decoder) seekEOL() bool {
	z := 0
	for d.pos < len(d.data)*8 {
		if d.peek(1) == 0 {
			z++
		} else {
			if z >= 11 {
				d.pos -= z
				return true
			}
			z = 0
		}
		d.pos++
	}
	return false
}

// decodeRow reads one row into d.cur as change positions and reports whether it was well formed.
func (d *decoder) decodeRow() bool {
	if d.p.K == 0 || (d.p.K > 0 && d.tag1D) {
		return d.row1D()
	}
	return d.row2D()
}

// run reads one complete run length (make-up codes then a terminating code)
// of the given colour (0 white, 1 black); -1 on a bad code.
func (d *decoder) run(black bool) int {
	total := 0
	t := &whiteTable
	if black {
		t = &blackTable
	}
	for {
		e := t[d.peek(13)]
		n := int(e & 15)
		if n == 0 {
			return -1
		}
		d.pos += n
		r := int(e >> 4)
		total += r
		if total > d.cols+2560 {
			return -1
		}
		if r < 64 {
			return total
		}
	}
}

func (d *decoder) row1D() bool {
	x := 0
	black := false
	for x < d.cols {
		r := d.run(black)
		if r < 0 || x+r > d.cols {
			return false
		}
		x += r
		d.cur = append(d.cur, x)
		black = !black
	}
	// The end of each run is where the colour changes, so d.cur is already a change list.
	return true
}

func (d *decoder) row2D() bool {
	a0 := -1
	black := false
	bi := 0
	ref := d.ref
	for a0 < d.cols {
		// b1: first changing element on the reference line right of a0 whose
		// colour is opposite to the current one; even indices change to black.
		par := 0
		if black {
			par = 1
		}
		for bi > 0 && ref[bi-1] > a0 {
			bi--
		}
		if bi&1 != par {
			bi++
		}
		for ref[bi] <= a0 && ref[bi] < d.cols {
			bi += 2
		}
		if bi+1 >= len(ref) { // the sentinels make this unreachable; never index past the end
			bi = len(ref) - 2
		}
		b1, b2 := ref[bi], ref[bi+1]
		switch v := d.peek(7); {
		case v>>6 == 1: // V0
			d.pos++
			if !d.vertical(&a0, &black, b1, 0) {
				return false
			}
		case v>>4 == 0b011:
			d.pos += 3
			if !d.vertical(&a0, &black, b1, 1) {
				return false
			}
		case v>>4 == 0b010:
			d.pos += 3
			if !d.vertical(&a0, &black, b1, -1) {
				return false
			}
		case v>>4 == 0b001: // horizontal
			d.pos += 3
			s := a0
			if s < 0 {
				s = 0
			}
			r1 := d.run(black)
			if r1 < 0 {
				return false
			}
			r2 := d.run(!black)
			if r2 < 0 || s+r1+r2 > d.cols {
				return false
			}
			d.cur = append(d.cur, s+r1, s+r1+r2)
			a0 = s + r1 + r2
			if a0 >= d.cols {
				return true
			}
		case v>>3 == 0b0001: // pass
			d.pos += 4
			a0 = b2
		case v>>1 == 0b000011:
			d.pos += 6
			if !d.vertical(&a0, &black, b1, 2) {
				return false
			}
		case v>>1 == 0b000010:
			d.pos += 6
			if !d.vertical(&a0, &black, b1, -2) {
				return false
			}
		case v == 0b0000011:
			d.pos += 7
			if !d.vertical(&a0, &black, b1, 3) {
				return false
			}
		case v == 0b0000010:
			d.pos += 7
			if !d.vertical(&a0, &black, b1, -3) {
				return false
			}
		default:
			// An EOL, the uncompressed-mode extension (0000001111, not part of
			// the PDF filter) or a code that is none of the modes.
			return false
		}
	}
	return true
}

func (d *decoder) vertical(a0 *int, black *bool, b1, delta int) bool {
	a1 := b1 + delta
	lo := *a0
	if lo < 0 {
		lo = 0
		if a1 < 0 {
			return false
		}
	} else if a1 <= lo {
		return false
	}
	if a1 > d.cols {
		return false
	}
	d.cur = append(d.cur, a1)
	*a0 = a1
	*black = !*black
	return true
}

var whiteTable, blackTable [1 << 13]uint16

func init() {
	build := func(t *[1 << 13]uint16, codes []code) {
		for _, c := range codes {
			shift := 13 - uint(c.n)
			base := int(c.bits) << shift
			for i := 0; i < 1<<shift; i++ {
				t[base+i] = c.run<<4 | uint16(c.n)
			}
		}
	}
	build(&whiteTable, whiteCodes[:])
	build(&blackTable, blackCodes[:])
}
