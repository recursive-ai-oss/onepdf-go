package onepdf

import (
	"math"
	"strconv"

	"recursiveai.org/go/onepdf/internal/writer"
)

// contentWriter assembles a content stream: operands and operators out to
// bytes. Numbers are written rounded to four decimals, with no exponent and
// no trailing zeros, so the same calls give the same bytes on every platform
// (ISO 32000-2 7.3.3). It never fails: callers refuse non-finite numbers
// before they reach it.
type contentWriter struct {
	buf []byte
}

// contentNumber appends v rounded to four decimals without trailing zeros.
func contentNumber(dst []byte, v float64) []byte {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return append(dst, '0')
	}
	start := len(dst)
	dst = strconv.AppendFloat(dst, v, 'f', 4, 64)
	// Trim "0.0000" and "1.2500" to "0" and "1.25"; "-0" becomes "0".
	end := len(dst)
	for end > start && dst[end-1] == '0' {
		end--
	}
	if end > start && dst[end-1] == '.' {
		end--
	}
	dst = dst[:end]
	if len(dst)-start == 2 && dst[start] == '-' && dst[start+1] == '0' {
		dst = append(dst[:start], '0')
	}
	return dst
}

// num writes an operand.
func (w *contentWriter) num(v float64) {
	w.buf = contentNumber(w.buf, v)
	w.buf = append(w.buf, ' ')
}

// nums writes several operands.
func (w *contentWriter) nums(v ...float64) {
	for _, x := range v {
		w.num(x)
	}
}

// name writes a name operand.
func (w *contentWriter) name(n string) {
	w.buf = writer.AppendName(w.buf, n)
	w.buf = append(w.buf, ' ')
}

// str writes a string operand: a literal string when it is printable ASCII,
// else hexadecimal, as AppendString decides.
func (w *contentWriter) str(b []byte) {
	w.buf = writer.AppendString(w.buf, string(b))
}

// op writes an operator and ends the line.
func (w *contentWriter) op(o string) {
	w.buf = append(w.buf, o...)
	w.buf = append(w.buf, '\n')
}

// raw appends text as it is.
func (w *contentWriter) raw(s string) { w.buf = append(w.buf, s...) }

// finite reports whether every value is a finite number.
func contentFinite(v ...float64) bool {
	for _, x := range v {
		if math.IsNaN(x) || math.IsInf(x, 0) {
			return false
		}
	}
	return true
}

// contentHalf is v/2. The explicit conversion stops the compiler fusing the
// halving into a following addition (a fused multiply-add rounds once, so the
// result would differ between architectures).
func contentHalf(v float64) float64 { return float64(v * 0.5) }
