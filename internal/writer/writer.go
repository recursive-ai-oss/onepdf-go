// Package writer holds the byte-level pieces of writing a PDF file: tokens,
// cross-reference sections and the file's fixed text. The object graph and the
// order objects are written in belong to the caller.
package writer

import (
	"math"
	"strconv"
)

// AppendInt appends v in decimal.
func AppendInt(dst []byte, v int64) []byte { return strconv.AppendInt(dst, v, 10) }

// AppendReal appends v as a PDF real (ISO 32000-2 7.3.3): decimal digits with
// no exponent, always with a decimal point so that it reads back as a real.
// NaN and infinities, which have no PDF form, are written as 0.0.
func AppendReal(dst []byte, v float64) []byte {
	if math.IsNaN(v) || math.IsInf(v, 0) || math.Abs(v) < 1e-12 {
		return append(dst, '0', '.', '0')
	}
	start := len(dst)
	dst = strconv.AppendFloat(dst, v, 'f', -1, 64)
	for _, c := range dst[start:] {
		if c == '.' {
			return dst
		}
	}
	return append(dst, '.', '0')
}

const hexDigits = "0123456789ABCDEF"

// AppendName appends name as a PDF name (7.3.5): a slash, then every byte
// outside the regular printable range, every delimiter and "#" as "#xx".
func AppendName(dst []byte, name string) []byte {
	dst = append(dst, '/')
	for i := 0; i < len(name); i++ {
		c := name[i]
		if c <= 0x20 || c >= 0x7f || isDelim(c) || c == '#' {
			dst = append(dst, '#', hexDigits[c>>4], hexDigits[c&15])
		} else {
			dst = append(dst, c)
		}
	}
	return dst
}

func isDelim(c byte) bool {
	switch c {
	case '(', ')', '<', '>', '[', ']', '{', '}', '/', '%':
		return true
	}
	return false
}

// AppendString appends s as a PDF string (7.3.4). Printable ASCII goes out as
// a literal string with the three characters that need it escaped; anything
// else as a hexadecimal string, which keeps the bytes exact on any transport.
func AppendString[S ~string | ~[]byte](dst []byte, s S) []byte {
	literal := true
	for i := 0; i < len(s); i++ {
		if c := s[i]; c < 0x20 || c >= 0x7f {
			literal = false
			break
		}
	}
	if !literal {
		dst = append(dst, '<')
		for i := 0; i < len(s); i++ {
			dst = append(dst, hexDigits[s[i]>>4], hexDigits[s[i]&15])
		}
		return append(dst, '>')
	}
	dst = append(dst, '(')
	for i := 0; i < len(s); i++ {
		switch c := s[i]; c {
		case '(', ')', '\\':
			dst = append(dst, '\\', c)
		default:
			dst = append(dst, c)
		}
	}
	return append(dst, ')')
}

// Header returns the file header: "%PDF-" and the version, then a comment of
// four bytes above 127 so that transfer tools treat the file as binary (7.5.2).
func Header(version string) []byte {
	return append(append([]byte("%PDF-"), version...), '\n', '%', 0xE2, 0xE3, 0xCF, 0xD3, '\n')
}

// TableEntry is one row of a classic cross-reference table.
type TableEntry struct {
	Number int
	// Free says the entry is free; Value is then the next free object number, otherwise the byte offset.
	Free       bool
	Value      int64
	Generation int
}

// AppendTable appends a cross-reference table (7.5.4) for entries, which must
// be sorted by increasing object number. Each run of consecutive numbers is
// one subsection. Every row is exactly 20 bytes.
func AppendTable(dst []byte, entries []TableEntry) []byte {
	dst = append(dst, "xref\n"...)
	for i := 0; i < len(entries); {
		j := i
		for j+1 < len(entries) && entries[j+1].Number == entries[j].Number+1 {
			j++
		}
		dst = AppendInt(dst, int64(entries[i].Number))
		dst = append(dst, ' ')
		dst = AppendInt(dst, int64(j-i+1))
		dst = append(dst, '\n')
		for _, e := range entries[i : j+1] {
			dst = appendPadded(dst, e.Value, 10)
			dst = append(dst, ' ')
			dst = appendPadded(dst, int64(e.Generation), 5)
			if e.Free {
				dst = append(dst, " f \n"...)
			} else {
				dst = append(dst, " n \n"...)
			}
		}
		i = j + 1
	}
	return dst
}

func appendPadded(dst []byte, v int64, width int) []byte {
	s := strconv.FormatInt(v, 10)
	for i := len(s); i < width; i++ {
		dst = append(dst, '0')
	}
	return append(dst, s...)
}

// StreamEntry is one row of a cross-reference stream (7.5.8.3).
type StreamEntry struct {
	Number int
	// Type is 0 free, 1 in use, 2 compressed.
	Type uint8
	// A is the next free number, the offset, or the object stream's number.
	A int64
	// B is the generation, or the index inside the object stream.
	B int64
}

// StreamRows packs entries, sorted by object number, into the rows of a
// cross-reference stream with the field widths it returns, together with the
// /Index array's pairs. Each row is then prefixed by the "up" PNG predictor
// tag (type 12, ISO 32000-2 7.4.4.4) so that the rows compress well.
func StreamRows(entries []StreamEntry) (data []byte, w [3]int, index [][2]int) {
	var maxA, maxB int64
	for _, e := range entries {
		if e.A > maxA {
			maxA = e.A
		}
		if e.B > maxB {
			maxB = e.B
		}
	}
	w = [3]int{1, byteWidth(maxA), byteWidth(maxB)}
	rowLen := w[0] + w[1] + w[2]
	var raw []byte
	for i := 0; i < len(entries); {
		j := i
		for j+1 < len(entries) && entries[j+1].Number == entries[j].Number+1 {
			j++
		}
		index = append(index, [2]int{entries[i].Number, j - i + 1})
		i = j + 1
	}
	raw = make([]byte, 0, len(entries)*rowLen)
	for _, e := range entries {
		raw = append(raw, e.Type)
		raw = appendBE(raw, e.A, w[1])
		raw = appendBE(raw, e.B, w[2])
	}
	// PNG "Up" prediction: each row is stored as the difference from the row above.
	data = make([]byte, 0, len(entries)*(rowLen+1))
	prev := make([]byte, rowLen)
	for r := 0; r < len(entries); r++ {
		row := raw[r*rowLen : (r+1)*rowLen]
		data = append(data, 2)
		for k, b := range row {
			data = append(data, b-prev[k])
		}
		prev = row
	}
	return data, w, index
}

// StreamRowsOffsets is StreamRows for the usual cross-reference stream of a file written in one
// pass: object 0 is the free-list head, and every other object is in use at its offset, or
// free when its offset is not above zero (offs[i] is the offset of object i+1). The rows are
// built in one pass without an entry for each object.
func StreamRowsOffsets(offs []int64) (data []byte, w [3]int, index [][2]int) {
	var maxA int64
	for _, o := range offs {
		if o > maxA {
			maxA = o
		}
	}
	w = [3]int{1, byteWidth(maxA), byteWidth(65535)}
	rowLen := w[0] + w[1] + w[2]
	n := len(offs) + 1
	index = [][2]int{{0, n}}
	data = make([]byte, 0, n*(rowLen+1))
	prev := make([]byte, rowLen)
	cur := make([]byte, rowLen)
	emit := func() {
		data = append(data, 2)
		for k, b := range cur {
			data = append(data, b-prev[k])
		}
		prev, cur = cur, prev
	}
	// Object 0: type 0, next free object 0, generation 65535.
	cur[0] = 0
	putBE(cur[1:1+w[1]], 0)
	putBE(cur[1+w[1]:], 65535)
	emit()
	for _, o := range offs {
		if o > 0 {
			cur[0] = 1
			putBE(cur[1:1+w[1]], o)
		} else {
			cur[0] = 0
			putBE(cur[1:1+w[1]], 0)
		}
		putBE(cur[1+w[1]:], 0)
		emit()
	}
	return data, w, index
}

func putBE(dst []byte, v int64) {
	for i := len(dst) - 1; i >= 0; i-- {
		dst[i] = byte(v)
		v >>= 8
	}
}

func byteWidth(v int64) int {
	n := 1
	for v > 0xff {
		v >>= 8
		n++
	}
	return n
}

func appendBE(dst []byte, v int64, width int) []byte {
	for i := width - 1; i >= 0; i-- {
		dst = append(dst, byte(v>>(8*uint(i))))
	}
	return dst
}
