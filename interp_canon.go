package onepdf

import (
	"math"
	"slices"
	"strconv"
	"strings"
)

// canonDepth is how many levels of arrays and dictionaries the canonical
// object form prints before it writes "...".
const canonDepth = 8

// canonObject writes o in the canonical object form that display-list text
// uses for dictionaries and arrays: dictionary keys sorted by ordinal, names
// with irregular bytes written as #xx, strings as hexadecimal, references as
// "n g R" (never followed), a stream as stream<<dict>>, and reals rounded to
// four decimals.
func canonObject(o Object) string {
	var sb strings.Builder
	canonWrite(&sb, o, 0)
	return sb.String()
}

func canonWrite(sb *strings.Builder, o Object, depth int) {
	switch v := o.(type) {
	case nil:
		sb.WriteString("null")
	case Bool:
		if v {
			sb.WriteString("true")
		} else {
			sb.WriteString("false")
		}
	case Int:
		sb.WriteString(strconv.FormatInt(int64(v), 10))
	case Real:
		sb.WriteString(canonNumber(float64(v)))
	case String:
		sb.WriteByte('<')
		const hex = "0123456789abcdef"
		for i := 0; i < len(v); i++ {
			sb.WriteByte(hex[v[i]>>4])
			sb.WriteByte(hex[v[i]&15])
		}
		sb.WriteByte('>')
	case Name:
		canonName(sb, string(v))
	case Ref:
		sb.WriteString(strconv.Itoa(v.Number) + " " + strconv.Itoa(v.Generation) + " R")
	case *Array:
		if depth >= canonDepth {
			sb.WriteString("...")
			return
		}
		sb.WriteByte('[')
		for i := 0; i < v.Len(); i++ {
			if i > 0 {
				sb.WriteByte(' ')
			}
			canonWrite(sb, v.Raw(i), depth+1)
		}
		sb.WriteByte(']')
	case *Dict:
		if depth >= canonDepth {
			sb.WriteString("...")
			return
		}
		sb.WriteString("<<")
		keys := v.Keys()
		slices.Sort(keys)
		for i, k := range keys {
			if i > 0 {
				sb.WriteByte(' ')
			}
			canonName(sb, k)
			sb.WriteByte(' ')
			canonWrite(sb, v.Raw(k), depth+1)
		}
		sb.WriteString(">>")
	case *Stream:
		sb.WriteString("stream")
		canonWrite(sb, v.Dict(), depth)
	default:
		sb.WriteString("null")
	}
}

func canonName(sb *strings.Builder, s string) {
	sb.WriteByte('/')
	const hex = "0123456789abcdef"
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c <= 32 || c >= 127 || c == '#' || c == '/' || c == '(' || c == ')' || c == '<' || c == '>' ||
			c == '[' || c == ']' || c == '{' || c == '}' || c == '%' {
			sb.WriteByte('#')
			sb.WriteByte(hex[c>>4])
			sb.WriteByte(hex[c&15])
			continue
		}
		sb.WriteByte(c)
	}
}

// canonNumber prints a real rounded to four decimals without exponent,
// trailing zeros or negative zero.
func canonNumber(f float64) string {
	switch {
	case math.IsNaN(f):
		return "nan"
	case math.IsInf(f, 1):
		return "inf"
	case math.IsInf(f, -1):
		return "-inf"
	case math.Abs(f) >= 1e14:
		if f < 0 {
			return "-huge"
		}
		return "huge"
	}
	r := math.RoundToEven(f*1e4) / 1e4
	if r == 0 {
		return "0"
	}
	return strconv.FormatFloat(r, 'f', -1, 64)
}
