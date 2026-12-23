// Package lex splits PDF syntax (ISO 32000-2 7.2) into tokens.
//
// The lexer works on a byte slice and allocates nothing per token: names and
// strings without escapes are returned as sub-slices of the input, and the rest
// are decoded into a scratch buffer that the next call to Next reuses. A
// token's Bytes are therefore valid only until the next call.
//
// The lexer is lenient about what a strict reader would refuse (a lone sign, a
// bad "#" escape, a non-hexadecimal digit inside <...>) and never fails: input
// it cannot make sense of becomes a Keyword or Error token and scanning goes on.
package lex

import (
	"math"
	"strconv"
)

// Kind says what a token is.
type Kind uint8

// Token kinds.
const (
	// EOF is the end of the input.
	EOF Kind = iota
	// Int is an integer; Token.Int holds it, clamped to the 64-bit range.
	Int
	// Real is a number with a decimal point; Token.Real holds it.
	Real
	// String is a literal or hexadecimal string; Token.Bytes holds the decoded bytes.
	String
	// Name is a name without its slash, "#xx" escapes decoded.
	Name
	// Keyword is any other run of regular characters: true, obj, R, an operator.
	Keyword
	// ArrayOpen is "[".
	ArrayOpen
	// ArrayClose is "]".
	ArrayClose
	// DictOpen is "<<".
	DictOpen
	// DictClose is ">>".
	DictClose
	// BraceOpen is "{" (PostScript calculator functions).
	BraceOpen
	// BraceClose is "}".
	BraceClose
	// Error is a byte that starts no token: a stray ")" or a lone ">".
	Error
)

// Token is one lexical element. Start and End are byte offsets into the input.
type Token struct {
	Kind       Kind
	Start, End int
	Int        int64
	Real       float64
	Bytes      []byte
}

// Lexer scans one byte slice.
type Lexer struct {
	buf     []byte
	pos     int
	scratch []byte
	ranOff  bool
}

// New returns a lexer over buf, positioned at 0.
func New(buf []byte) *Lexer { return &Lexer{buf: buf} }

// Reset points the lexer at buf and position 0, keeping its scratch space.
func (l *Lexer) Reset(buf []byte) {
	l.buf, l.pos, l.ranOff = buf, 0, false
}

// Pos returns the offset of the next unread byte.
func (l *Lexer) Pos() int { return l.pos }

// SetPos moves the lexer; an offset outside the input is clamped.
func (l *Lexer) SetPos(p int) {
	if p < 0 {
		p = 0
	}
	if p > len(l.buf) {
		p = len(l.buf)
	}
	l.pos = p
}

// Buf returns the input.
func (l *Lexer) Buf() []byte { return l.buf }

// RanOff reports whether scanning has stopped at the end of the input since
// the last ClearRanOff: the last token may have been cut short, or whitespace
// ran to the end. A reader that feeds the lexer a window of a larger file uses
// it to know it must read more.
func (l *Lexer) RanOff() bool { return l.ranOff }

// ClearRanOff clears the flag RanOff reports.
func (l *Lexer) ClearRanOff() { l.ranOff = false }

// PlainNumber reports a number written as ISO 32000-2 7.3.3 allows: a sign,
// digits and one point. Readers differ on what anything else says.
func PlainNumber(b []byte) bool {
	if len(b) > 0 && (b[0] == '+' || b[0] == '-') {
		b = b[1:]
	}
	digits, points := 0, 0
	for _, c := range b {
		switch {
		case c >= '0' && c <= '9':
			digits++
		case c == '.':
			points++
		default:
			return false
		}
	}
	return digits > 0 && points <= 1
}

// IsSpace reports whether c is PDF white space (ISO 32000-2 7.2.3, Table 1).
func IsSpace(c byte) bool {
	return c == ' ' || c == '\n' || c == '\r' || c == '\t' || c == 0 || c == '\f'
}

// IsDelim reports whether c is a PDF delimiter (7.2.3, Table 2).
func IsDelim(c byte) bool {
	switch c {
	case '(', ')', '<', '>', '[', ']', '{', '}', '/', '%':
		return true
	}
	return false
}

// IsRegular reports whether c is a regular character: neither white space nor a delimiter.
func IsRegular(c byte) bool { return !IsSpace(c) && !IsDelim(c) }

// SkipSpace advances past white space and comments (7.2.4).
func (l *Lexer) SkipSpace() {
	b := l.buf
	p := l.pos
	for p < len(b) {
		c := b[p]
		if IsSpace(c) {
			p++
			continue
		}
		if c == '%' {
			for p < len(b) && b[p] != '\n' && b[p] != '\r' {
				p++
			}
			continue
		}
		break
	}
	if p >= len(b) {
		l.ranOff = true
	}
	l.pos = p
}

// Next returns the next token.
func (l *Lexer) Next() Token {
	var t Token
	l.NextInto(&t)
	return t
}

// NextInto scans the next token into t, replacing all of it. It is Next for
// hot loops: the token is written once, where it is used, instead of being
// copied out through each call.
func (l *Lexer) NextInto(t *Token) {
	b := l.buf
	p := l.pos
	// Most tokens follow one plain separator; step over it here and leave
	// anything else (runs, comments, the end) to SkipSpace.
	if p < len(b) && (b[p] == ' ' || b[p] == '\n') {
		p++
	}
	if p >= len(b) || !(b[p] > ' ' && b[p] != '%') {
		l.pos = p
		l.SkipSpace()
		p = l.pos
	} else {
		l.pos = p
	}
	if p >= len(b) {
		*t = Token{Kind: EOF, Start: len(b), End: len(b)}
		return
	}
	c := b[p]
	switch c {
	case '[':
		l.pos = p + 1
		*t = Token{Kind: ArrayOpen, Start: p, End: p + 1}
	case ']':
		l.pos = p + 1
		*t = Token{Kind: ArrayClose, Start: p, End: p + 1}
	case '{':
		l.pos = p + 1
		*t = Token{Kind: BraceOpen, Start: p, End: p + 1}
	case '}':
		l.pos = p + 1
		*t = Token{Kind: BraceClose, Start: p, End: p + 1}
	case '<':
		if p+1 < len(b) && b[p+1] == '<' {
			l.pos = p + 2
			*t = Token{Kind: DictOpen, Start: p, End: p + 2}
			return
		}
		if p+1 >= len(b) {
			l.ranOff = true
		}
		*t = l.hexString(p)
	case '>':
		if p+1 < len(b) && b[p+1] == '>' {
			l.pos = p + 2
			*t = Token{Kind: DictClose, Start: p, End: p + 2}
			return
		}
		if p+1 >= len(b) {
			l.ranOff = true
		}
		l.pos = p + 1
		*t = Token{Kind: Error, Start: p, End: p + 1}
	case '(':
		*t = l.litString(p)
	case ')':
		l.pos = p + 1
		*t = Token{Kind: Error, Start: p, End: p + 1}
	case '/':
		*t = l.name(p)
	case '-', '+', '.', '0', '1', '2', '3', '4', '5', '6', '7', '8', '9':
		if end, ok := fastNumber(b, p, t); ok {
			l.pos = end
			if end >= len(b) {
				l.ranOff = true
			}
			return
		}
		l.regular(p, t)
	default:
		l.regular(p, t)
	}
}

func hexVal(c byte) int {
	switch {
	case c >= '0' && c <= '9':
		return int(c - '0')
	case c >= 'a' && c <= 'f':
		return int(c-'a') + 10
	case c >= 'A' && c <= 'F':
		return int(c-'A') + 10
	}
	return -1
}

func (l *Lexer) name(start int) Token {
	b := l.buf
	p := start + 1
	q := p
	plain := true
	for q < len(b) && regularTable[b[q]] {
		if b[q] == '#' {
			plain = false
		}
		q++
	}
	if q >= len(b) {
		l.ranOff = true
	}
	l.pos = q
	if plain {
		return Token{Kind: Name, Start: start, End: q, Bytes: b[p:q]}
	}
	s := l.scratch[:0]
	for i := p; i < q; i++ {
		c := b[i]
		// ISO 32000-2 7.3.5: "#" is followed by two hexadecimal digits. A "#" without them is kept as it is.
		if c == '#' && i+2 < q {
			h, lo := hexVal(b[i+1]), hexVal(b[i+2])
			if h >= 0 && lo >= 0 {
				s = append(s, byte(h<<4|lo))
				i += 2
				continue
			}
		}
		s = append(s, c)
	}
	l.scratch = s
	return Token{Kind: Name, Start: start, End: q, Bytes: s}
}

func (l *Lexer) litString(start int) Token {
	b := l.buf
	p := start + 1
	// Fast path: no escapes, no carriage returns, balanced parentheses.
	depth := 1
	q := p
	for q < len(b) {
		c := b[q]
		if c == '\\' || c == '\r' {
			break
		}
		if c == '(' {
			depth++
		} else if c == ')' {
			depth--
			if depth == 0 {
				l.pos = q + 1
				return Token{Kind: String, Start: start, End: q + 1, Bytes: b[p:q]}
			}
		}
		q++
	}
	// Slow path from the beginning, so one loop owns all the rules (7.3.4.2).
	s := l.scratch[:0]
	depth = 1
	q = p
	for q < len(b) {
		c := b[q]
		switch c {
		case '(':
			depth++
			s = append(s, c)
			q++
		case ')':
			depth--
			if depth == 0 {
				l.pos = q + 1
				l.scratch = s
				return Token{Kind: String, Start: start, End: q + 1, Bytes: s}
			}
			s = append(s, c)
			q++
		case '\r':
			// An end-of-line marker inside a string reads as a single line feed.
			s = append(s, '\n')
			q++
			if q < len(b) && b[q] == '\n' {
				q++
			}
		case '\\':
			q++
			if q >= len(b) {
				l.ranOff = true
				continue
			}
			e := b[q]
			switch e {
			case 'n':
				s = append(s, '\n')
				q++
			case 'r':
				s = append(s, '\r')
				q++
			case 't':
				s = append(s, '\t')
				q++
			case 'b':
				s = append(s, '\b')
				q++
			case 'f':
				s = append(s, '\f')
				q++
			case '\n':
				q++
			case '\r':
				q++
				if q < len(b) && b[q] == '\n' {
					q++
				}
			case '0', '1', '2', '3', '4', '5', '6', '7':
				v := 0
				n := 0
				for n < 3 && q < len(b) && b[q] >= '0' && b[q] <= '7' {
					v = v<<3 | int(b[q]-'0')
					q++
					n++
				}
				s = append(s, byte(v))
			default:
				s = append(s, e)
				q++
			}
		default:
			s = append(s, c)
			q++
		}
	}
	// Unterminated: the string runs to the end of the input.
	l.ranOff = true
	l.pos = len(b)
	l.scratch = s
	return Token{Kind: String, Start: start, End: len(b), Bytes: s}
}

func (l *Lexer) hexString(start int) Token {
	b := l.buf
	s := l.scratch[:0]
	hi := -1
	q := start + 1
	closed := false
	for q < len(b) {
		c := b[q]
		q++
		if c == '>' {
			closed = true
			break
		}
		v := hexVal(c)
		if v < 0 {
			// White space is ignored (7.3.4.3); any other byte is dropped as well.
			continue
		}
		if hi < 0 {
			hi = v
		} else {
			s = append(s, byte(hi<<4|v))
			hi = -1
		}
	}
	if hi >= 0 {
		// An odd number of digits is read as if the last were followed by 0.
		s = append(s, byte(hi<<4))
	}
	if !closed {
		l.ranOff = true
	}
	l.pos = q
	l.scratch = s
	return Token{Kind: String, Start: start, End: q, Bytes: s}
}

// regularTable is IsRegular for every byte, so the scan loops index instead of branching.
var regularTable = func() (t [256]bool) {
	for i := range t {
		t[i] = IsRegular(byte(i))
	}
	return
}()

// fastNumber reads the common shapes, [+-]digits and [+-]digits.digits of at
// most 18 digits ending at a non-regular byte, in one pass. It reports false
// for anything else and the caller falls back to the general reader, which
// gives the same value for every shape this accepts.
func fastNumber(b []byte, start int, t *Token) (int, bool) {
	q := start
	neg := false
	if c := b[q]; c == '-' || c == '+' {
		neg = c == '-'
		q++
	}
	// Two plain digit loops, one per side of the point. An accumulator that
	// wraps on a long run is harmless: such a run is refused below by its
	// digit count before the value is used.
	var m uint64
	i0 := q
	for q < len(b) && b[q]-'0' <= 9 {
		m = m*10 + uint64(b[q]-'0')
		q++
	}
	digits, frac := q-i0, 0
	isReal := false
	if q < len(b) && b[q] == '.' {
		isReal = true
		q++
		f0 := q
		for q < len(b) && b[q]-'0' <= 9 {
			m = m*10 + uint64(b[q]-'0')
			q++
		}
		frac = q - f0
		digits += frac
	}
	if digits == 0 || digits > 18 || (q < len(b) && regularTable[b[q]]) {
		return 0, false
	}
	if !isReal {
		if neg {
			*t = Token{Kind: Int, Start: start, End: q, Int: -int64(m)}
			return q, true
		}
		*t = Token{Kind: Int, Start: start, End: q, Int: int64(m)}
		return q, true
	}
	if m >= 1<<53 {
		return 0, false
	}
	f := float64(m) / pow10[frac]
	if neg {
		f = -f
	}
	*t = Token{Kind: Real, Start: start, End: q, Real: f}
	return q, true
}

var pow10 = [...]float64{1, 1e1, 1e2, 1e3, 1e4, 1e5, 1e6, 1e7, 1e8, 1e9, 1e10, 1e11, 1e12, 1e13, 1e14, 1e15, 1e16, 1e17, 1e18, 1e19, 1e20, 1e21, 1e22}

// regular scans a run of regular characters and classifies it as a number or a keyword.
func (l *Lexer) regular(start int, t *Token) {
	b := l.buf
	if end, ok := fastNumber(b, start, t); ok {
		l.pos = end
		if end >= len(b) {
			l.ranOff = true
		}
		return
	}
	q := start
	for q < len(b) && regularTable[b[q]] {
		q++
	}
	if q >= len(b) {
		l.ranOff = true
	}
	l.pos = q
	run := b[start:q]
	if c := run[0]; !(c >= '0' && c <= '9') && c != '+' && c != '-' && c != '.' {
		// Operators and names of values never start a number, not even a damaged one.
		*t = Token{Kind: Keyword, Start: start, End: q, Bytes: run}
		return
	}
	if tok, ok := number(run); ok {
		tok.Start, tok.End = start, q
		*t = tok
		return
	}
	if tok, ok := damagedNumber(run); ok {
		tok.Start, tok.End = start, q
		*t = tok
		return
	}
	*t = Token{Kind: Keyword, Start: start, End: q, Bytes: run}
}

// number reads t as an integer or a real (7.3.3). It reports false when t has
// anything else in it, so "1e5" and "12abc" stay keywords.
func number(t []byte) (Token, bool) {
	i := 0
	neg := false
	if i < len(t) && (t[i] == '+' || t[i] == '-') {
		neg = t[i] == '-'
		i++
	}
	var m uint64
	digits := 0
	over := false
	intStart := i
	for i < len(t) && t[i] >= '0' && t[i] <= '9' {
		d := uint64(t[i] - '0')
		if m > (1<<63)/10 || (m == (1<<63)/10 && d > (1<<63)%10) {
			over = true
		} else {
			m = m*10 + d
		}
		digits++
		i++
	}
	if i == len(t) {
		if digits == 0 {
			return Token{}, false
		}
		if over {
			// An integer beyond 64 bits is read as a real.
			return Token{Kind: Real, Real: slowFloat(t)}, true
		}
		if neg {
			return Token{Kind: Int, Int: -int64(m)}, true
		}
		if m > 1<<63-1 {
			return Token{Kind: Real, Real: slowFloat(t)}, true
		}
		return Token{Kind: Int, Int: int64(m)}, true
	}
	if t[i] != '.' {
		return Token{}, false
	}
	// Real: the rest must be digits. Up to 18 significant digits are gathered
	// exactly; further integer digits only scale the value.
	for j := i + 1; j < len(t); j++ {
		if t[j] < '0' || t[j] > '9' {
			return Token{}, false
		}
	}
	if digits == 0 && i+1 == len(t) {
		return Token{}, false // a lone "." has no digit at all
	}
	var mant uint64
	nd, shift := 0, 0
	for j := intStart; j < len(t); j++ {
		c := t[j]
		if c == '.' {
			continue
		}
		frac := j > i
		if nd < 18 {
			mant = mant*10 + uint64(c-'0')
			if mant != 0 {
				nd++
			}
			if frac {
				shift--
			}
		} else if !frac {
			shift++
		}
	}
	var f float64
	switch {
	case mant >= 1<<53 || shift < -22 || shift > 22:
		f = slowFloat(t)
	case shift < 0:
		f = float64(mant) / pow10[-shift]
	default:
		f = float64(mant) * pow10[shift]
	}
	if neg {
		f = -f
	}
	return Token{Kind: Real, Real: f}, true
}

// damagedNumber reads the number a damaged token starts with: repeated signs
// count once (--5 is -5), and the number ends where its syntax does (1.2.3 is
// 1.2, 5-3 is 5, 1e5 is 1, 16#FF is 16). ISO 32000-2 7.3.3 allows none of
// these; the reading is the one the family's repair rules fix. A token with
// no digit in front is not a number.
func damagedNumber(t []byte) (Token, bool) {
	i := 0
	neg := false
	if i < len(t) && (t[i] == '+' || t[i] == '-') {
		neg = t[i] == '-'
		for i < len(t) && (t[i] == '+' || t[i] == '-') {
			i++
		}
	}
	start := i
	for i < len(t) && t[i] >= '0' && t[i] <= '9' {
		i++
	}
	if i < len(t) && t[i] == '.' {
		i++
		for i < len(t) && t[i] >= '0' && t[i] <= '9' {
			i++
		}
	}
	norm := make([]byte, 0, i-start+1)
	if neg {
		norm = append(norm, '-')
	}
	norm = append(norm, t[start:i]...)
	return number(norm)
}

// slowFloat reads the rare number the fast path cannot.
func slowFloat(t []byte) float64 {
	f, err := strconv.ParseFloat(string(t), 64)
	if err != nil && !math.IsInf(f, 0) {
		return 0
	}
	// A value too large for float64 is clamped, so a number is never infinite.
	if math.IsInf(f, 1) {
		return math.MaxFloat64
	}
	if math.IsInf(f, -1) {
		return -math.MaxFloat64
	}
	return f
}
