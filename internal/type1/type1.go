// Package type1 reads Adobe Type 1 font programs (PFA, PFB and the bare form
// embedded in PDF) and produces glyph outlines.
//
// The reader is bounded: the decrypted program, the number of charstrings,
// the charstring call depth and the operator count are all limited, and no
// function recurses on input depth.
package type1

import (
	"bytes"
	"errors"
	"strconv"

	"recursiveai.org/go/onepdf/device"
	"recursiveai.org/go/onepdf/internal/fontdata"
)

// Errors.
var (
	ErrFormat = errors.New("type1: not a Type 1 font program")
	ErrLimit  = errors.New("type1: limit exceeded")
)

const (
	maxProgram     = 32 << 20
	maxGlyphs      = 1 << 16
	maxSubrs       = 1 << 16
	maxCallDepth   = 10
	maxCharOps     = 1 << 20
	eexecKey       = 55665
	charstringKey  = 4330
	defaultLenIV   = 4
	maxPSStack     = 24
	flexPointCount = 7
)

// Font is a parsed Type 1 program.
type Font struct {
	// Name is /FontName, "" if absent.
	Name string
	// Matrix is /FontMatrix, 0.001 scaling by default.
	Matrix [6]float64
	// Encoding is the built-in encoding: glyph names by code. StandardEncoding
	// is expanded, so the array is always filled in.
	Encoding [256]string
	// CustomEncoding is true if the program defines its own encoding.
	CustomEncoding bool

	glyphs map[string][]byte
	subrs  [][]byte
	order  []string
}

// GlyphNames returns the glyph names in file order.
func (f *Font) GlyphNames() []string { return f.order }

// Has reports whether the font has a glyph of that name.
func (f *Font) Has(name string) bool { _, ok := f.glyphs[name]; return ok }

// Parse reads a font program. Length1/2/3 of the PDF stream are not needed:
// the boundaries are found in the data.
func Parse(data []byte) (*Font, error) {
	if len(data) > maxProgram {
		return nil, ErrLimit
	}
	data = unwrapPFB(data)
	i := bytes.Index(data, []byte("eexec"))
	if i < 0 {
		return nil, ErrFormat
	}
	clear := data[:i]
	enc := data[i+5:]
	// One whitespace character (or CR LF) follows eexec (Type 1 Font Format
	// 7.2); the hexadecimal form may have more before its digits.
	if len(enc) > 0 {
		if enc[0] == '\r' && len(enc) > 1 && enc[1] == '\n' {
			enc = enc[2:]
		} else if enc[0] == ' ' || enc[0] == '\t' || enc[0] == '\r' || enc[0] == '\n' {
			enc = enc[1:]
		}
	}
	var priv []byte
	if isHexRun(enc) {
		priv = decodeHex(enc)
	} else {
		priv = append([]byte(nil), enc...)
	}
	decrypt(priv, eexecKey, 4)
	if len(priv) < 4 {
		return nil, ErrFormat
	}
	priv = priv[4:]
	f := &Font{Matrix: [6]float64{0.001, 0, 0, 0.001, 0, 0}, glyphs: map[string][]byte{}}
	f.parseClear(clear)
	if err := f.parsePrivate(priv); err != nil {
		return nil, err
	}
	if len(f.glyphs) == 0 {
		// Some fonts keep everything in cleartext.
		if err := f.parsePrivate(clear); err != nil || len(f.glyphs) == 0 {
			return nil, ErrFormat
		}
	}
	return f, nil
}

func isHexDigit(c byte) bool {
	return c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F'
}

// isHexRun reports whether the first four non-space bytes are hex digits,
// which is how the PostScript form is told from the binary form (Type 1
// Font Format 7.2).
func isHexRun(b []byte) bool {
	n := 0
	for _, c := range b {
		if c == ' ' || c == '\t' || c == '\r' || c == '\n' {
			continue
		}
		if !isHexDigit(c) {
			return false
		}
		n++
		if n == 4 {
			return true
		}
	}
	return false
}

func decodeHex(b []byte) []byte {
	out := make([]byte, 0, len(b)/2)
	hi, have := byte(0), false
	for _, c := range b {
		var v byte
		switch {
		case c >= '0' && c <= '9':
			v = c - '0'
		case c >= 'a' && c <= 'f':
			v = c - 'a' + 10
		case c >= 'A' && c <= 'F':
			v = c - 'A' + 10
		default:
			continue
		}
		if have {
			out = append(out, hi<<4|v)
			have = false
		} else {
			hi, have = v, true
		}
	}
	return out
}

// decrypt runs the Type 1 cipher in place (Type 1 Font Format 7.2).
func decrypt(b []byte, r uint16, _ int) {
	const c1, c2 = 52845, 22719
	for i, c := range b {
		b[i] = c ^ byte(r>>8)
		r = (uint16(c)+r)*c1 + c2
	}
}

// unwrapPFB removes the segment headers of a PFB file (0x80 type length).
func unwrapPFB(d []byte) []byte {
	if len(d) < 6 || d[0] != 0x80 {
		return d
	}
	var out []byte
	for len(d) >= 6 && d[0] == 0x80 {
		t := d[1]
		if t == 3 {
			break
		}
		n := int(d[2]) | int(d[3])<<8 | int(d[4])<<16 | int(d[5])<<24
		d = d[6:]
		if n < 0 || n > len(d) {
			n = len(d)
		}
		out = append(out, d[:n]...)
		d = d[n:]
	}
	return out
}

// tokenizer over PostScript text.
type psTok struct {
	b   []byte
	pos int
}

// next returns the next token and its kind: 'n' name (without the slash),
// 'k' keyword or number, '[', ']', '{', '}', 's' string/other, 0 at the end.
func (t *psTok) next() (string, byte) {
	b := t.b
	for t.pos < len(b) {
		c := b[t.pos]
		switch {
		case c == ' ' || c == '\t' || c == '\r' || c == '\n' || c == 0 || c == '\f':
			t.pos++
		case c == '%':
			for t.pos < len(b) && b[t.pos] != '\r' && b[t.pos] != '\n' {
				t.pos++
			}
		case c == '/':
			t.pos++
			s := t.pos
			for t.pos < len(b) && !isDelim(b[t.pos]) {
				t.pos++
			}
			return string(b[s:t.pos]), 'n'
		case c == '(':
			depth := 0
			s := t.pos
			for t.pos < len(b) {
				switch b[t.pos] {
				case '\\':
					t.pos++
				case '(':
					depth++
				case ')':
					depth--
				}
				t.pos++
				if depth == 0 {
					break
				}
			}
			if t.pos > len(b) {
				t.pos = len(b)
			}
			return string(b[s:t.pos]), 's'
		case c == '[' || c == ']' || c == '{' || c == '}':
			t.pos++
			return string(c), c
		case c == '<' || c == '>':
			t.pos++
			if t.pos < len(b) && b[t.pos] == c {
				t.pos++
			}
			return string(c), 's'
		default:
			s := t.pos
			for t.pos < len(b) && !isDelim(b[t.pos]) {
				t.pos++
			}
			if t.pos == s {
				t.pos++
			}
			return string(b[s:t.pos]), 'k'
		}
	}
	return "", 0
}

func isDelim(c byte) bool {
	switch c {
	case ' ', '\t', '\r', '\n', 0, '\f', '/', '(', ')', '[', ']', '{', '}', '<', '>', '%':
		return true
	}
	return false
}

func (f *Font) parseClear(b []byte) {
	t := &psTok{b: b}
	for {
		s, k := t.next()
		if k == 0 {
			return
		}
		if k == 'n' {
			switch s {
			case "FontName":
				if n, nk := t.next(); nk == 'n' {
					f.Name = n
				}
			case "FontMatrix":
				if _, k2 := t.next(); k2 == '[' || k2 == '{' {
					var m [6]float64
					ok := true
					for i := 0; i < 6; i++ {
						v, kk := t.next()
						x, err := strconv.ParseFloat(v, 64)
						if kk != 'k' || err != nil {
							ok = false
							break
						}
						m[i] = x
					}
					if ok && (m[0] != 0 || m[1] != 0) && (m[2] != 0 || m[3] != 0) {
						f.Matrix = m
					}
				}
			case "Encoding":
				f.parseEncoding(t)
			}
		}
	}
}

func (f *Font) parseEncoding(t *psTok) {
	s, k := t.next()
	if k == 'k' && s == "StandardEncoding" {
		f.Encoding = fontdata.StandardEncoding
		return
	}
	f.CustomEncoding = true
	// "256 array 0 1 255 {1 index exch /.notdef put} for" then "dup N /name put"
	// lines, then "readonly def".
	n := 0
	for {
		s, k = t.next()
		if k == 0 || n > 4096 {
			return
		}
		if k == 'k' && (s == "def" || s == "readonly") {
			return
		}
		if k == 'k' && s == "dup" {
			cs, ck := t.next()
			ns, nk := t.next()
			if ck == 'k' && nk == 'n' {
				if code, err := parseCode(cs); err == nil && code >= 0 && code < 256 {
					f.Encoding[code] = ns
				}
			}
			n++
		}
	}
}

func parseCode(s string) (int, error) {
	if i := bytes.IndexByte([]byte(s), '#'); i > 0 {
		base, err := strconv.Atoi(s[:i])
		if err != nil {
			return 0, err
		}
		v, err := strconv.ParseInt(s[i+1:], base, 32)
		return int(v), err
	}
	return strconv.Atoi(s)
}

// parsePrivate reads lenIV, Subrs and CharStrings from the decrypted part.
func (f *Font) parsePrivate(b []byte) error {
	t := &psTok{b: b}
	lenIV := defaultLenIV
	var last [3]string
	var lastK [3]byte
	inChars := false
	for {
		s, k := t.next()
		if k == 0 {
			break
		}
		if k == 'n' && s == "lenIV" {
			if v, vk := t.next(); vk == 'k' {
				if n, err := strconv.Atoi(v); err == nil {
					lenIV = n
				}
			}
			continue
		}
		if k == 'n' && s == "CharStrings" {
			inChars = true
		}
		if k == 'k' && (s == "RD" || s == "-|" || (len(s) >= 1 && isRD(s))) && lastK[2] == 'k' {
			n, err := strconv.Atoi(last[2])
			if err == nil && n >= 0 {
				// A single space separates the token from the data.
				start := t.pos + 1
				if start > len(b) || n > len(b)-start {
					return ErrFormat
				}
				data := b[start : start+n]
				t.pos = start + n
				switch {
				case lastK[1] == 'n' && inChars:
					if len(f.glyphs) >= maxGlyphs {
						return ErrLimit
					}
					name := last[1]
					if _, dup := f.glyphs[name]; !dup {
						f.order = append(f.order, name)
					}
					f.glyphs[name] = decryptCS(data, lenIV)
				case lastK[0] == 'k' && last[0] == "dup" && !inChars:
					idx, err2 := strconv.Atoi(last[1])
					_ = idx
					if err2 == nil && idx >= 0 && idx < maxSubrs {
						for len(f.subrs) <= idx {
							f.subrs = append(f.subrs, nil)
						}
						f.subrs[idx] = decryptCS(data, lenIV)
					}
				}
				last = [3]string{}
				lastK = [3]byte{}
				continue
			}
		}
		last[0], last[1], last[2] = last[1], last[2], s
		lastK[0], lastK[1], lastK[2] = lastK[1], lastK[2], k
	}
	return nil
}

// isRD matches the common spellings of the RD procedure.
func isRD(s string) bool { return s == "RD" || s == "-|" }

func decryptCS(b []byte, lenIV int) []byte {
	out := append([]byte(nil), b...)
	if lenIV < 0 {
		return out
	}
	decrypt(out, charstringKey, 0)
	if lenIV > len(out) {
		return nil
	}
	return out[lenIV:]
}

// Glyph is an interpreted charstring.
type Glyph struct {
	// Path is the outline in em space.
	Path *device.Path
	// Width is the horizontal advance in em.
	Width float64
}

// Outline interprets the glyph and returns its outline in em space and
// advance. ok is false when the font has no such glyph.
func (f *Font) Outline(name string) (g Glyph, ok bool) {
	cs, found := f.glyphs[name]
	if !found {
		return Glyph{}, false
	}
	in := &interp{f: f}
	in.run(cs)
	return in.finish(), true
}
