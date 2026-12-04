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
	if av := math.Abs(v); av < 1e5 {
		// Fast path: scale to ten-thousandths and round. The product is within 1e-7 of
		// the exact value here, so unless the scaled value sits within 1e-6 of a tie
		// the rounding is the one strconv would make.
		x := float64(v * 1e4)
		r := math.Round(x)
		if d := math.Abs(x - r); d < 0.499999 {
			n := int64(r)
			if n < 0 {
				dst = append(dst, '-')
				n = -n
			}
			ip, fp := n/10000, n%10000
			switch {
			case ip < 10:
				dst = append(dst, byte('0'+ip))
			case ip < 100:
				dst = append(dst, byte('0'+ip/10), byte('0'+ip%10))
			case ip < 1000:
				dst = append(dst, byte('0'+ip/100), byte('0'+ip/10%10), byte('0'+ip%10))
			default:
				dst = strconv.AppendInt(dst, ip, 10)
			}
			if fp != 0 {
				dst = append(dst, '.', byte('0'+fp/1000), byte('0'+fp/100%10), byte('0'+fp/10%10), byte('0'+fp%10))
				for dst[len(dst)-1] == '0' {
					dst = dst[:len(dst)-1]
				}
			}
			return dst
		}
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
	w.buf = writer.AppendString(w.buf, b)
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
		// x-x is zero for every finite x and NaN for NaN and both infinities.
		if x-x != 0 {
			return false
		}
	}
	return true
}

// contentHalf is v/2. The explicit conversion stops the compiler fusing the
// halving into a following addition (a fused multiply-add rounds once, so the
// result would differ between architectures).
func contentHalf(v float64) float64 { return float64(v * 0.5) }
