package onepdf

import (
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

// pdfDocHigh maps the PDFDocEncoding bytes that are not Latin-1 (ISO 32000-2 Annex D.2).
var pdfDocHigh = map[byte]rune{
	0x18: '\u02d8', 0x19: '\u02c7', 0x1a: '\u02c6', 0x1b: '\u02d9', 0x1c: '\u02dd', 0x1d: '\u02db', 0x1e: '\u02da', 0x1f: '\u02dc',
	0x80: '\u2022', 0x81: '\u2020', 0x82: '\u2021', 0x83: '\u2026', 0x84: '\u2014', 0x85: '\u2013', 0x86: '\u0192', 0x87: '\u2044',
	0x88: '\u2039', 0x89: '\u203a', 0x8a: '\u2212', 0x8b: '\u2030', 0x8c: '\u201e', 0x8d: '\u201c', 0x8e: '\u201d', 0x8f: '\u2018',
	0x90: '\u2019', 0x91: '\u201a', 0x92: '\u2122', 0x93: '\ufb01', 0x94: '\ufb02', 0x95: '\u0141', 0x96: '\u0152', 0x97: '\u0160',
	0x98: '\u0178', 0x99: '\u017d', 0x9a: '\u0131', 0x9b: '\u0142', 0x9c: '\u0153', 0x9d: '\u0161', 0x9e: '\u017e', 0xa0: '\u20ac',
}

var pdfDocRev = func() map[rune]byte {
	m := make(map[rune]byte, 256)
	for b, r := range pdfDocHigh {
		m[r] = b
	}
	return m
}()

// Text reads s as a PDF text string (ISO 32000-2 7.9.2.2): UTF-16BE or
// UTF-16LE after a byte-order mark, UTF-8 after its mark, and PDFDocEncoding
// otherwise. Language escapes in UTF-16 are dropped. A byte that PDFDocEncoding
// leaves undefined (0x7F, 0x9F, 0xAD) reads as U+FFFD, and so does an unpaired surrogate.
func (s String) Text() string {
	b := string(s)
	switch {
	case strings.HasPrefix(b, "\xfe\xff"):
		return utf16Text(b[2:], false)
	case strings.HasPrefix(b, "\xff\xfe"):
		return utf16Text(b[2:], true)
	case strings.HasPrefix(b, "\xef\xbb\xbf"):
		return strings.ToValidUTF8(b[3:], "\uFFFD")
	}
	var sb strings.Builder
	sb.Grow(len(b))
	for i := 0; i < len(b); i++ {
		c := b[i]
		if r, ok := pdfDocHigh[c]; ok {
			sb.WriteRune(r)
			continue
		}
		if c == 0x7f || c == 0x9f || c == 0xad {
			sb.WriteRune(utf8.RuneError)
			continue
		}
		sb.WriteRune(rune(c))
	}
	return sb.String()
}

func utf16Text(b string, little bool) string {
	units := make([]uint16, 0, len(b)/2)
	for i := 0; i+1 < len(b); i += 2 {
		if little {
			units = append(units, uint16(b[i])|uint16(b[i+1])<<8)
		} else {
			units = append(units, uint16(b[i])<<8|uint16(b[i+1]))
		}
	}
	rs := utf16.Decode(units)
	out := make([]rune, 0, len(rs))
	for i := 0; i < len(rs); i++ {
		if rs[i] == 0x1b { // a language escape: ESC, language code, ESC (7.9.2.2)
			j := i + 1
			for j < len(rs) && rs[j] != 0x1b {
				j++
			}
			if j < len(rs) {
				i = j
				continue
			}
		}
		out = append(out, rs[i])
	}
	return string(out)
}

// TextString returns text as a PDF text string: PDFDocEncoding when every
// character has a code in it, otherwise UTF-16BE with a byte-order mark.
func TextString(text string) String {
	out := make([]byte, 0, len(text))
	ok := true
	for _, r := range text {
		switch {
		case r == '\t' || r == '\n' || r == '\r' || (r >= 0x20 && r <= 0x7e) || (r >= 0xa1 && r <= 0xff && r != 0xad):
			out = append(out, byte(r))
		default:
			if b, found := pdfDocRev[r]; found {
				out = append(out, b)
			} else {
				ok = false
			}
		}
		if !ok {
			break
		}
	}
	if ok {
		return String(out)
	}
	units := utf16.Encode([]rune(text))
	u := make([]byte, 0, 2+2*len(units))
	u = append(u, 0xfe, 0xff)
	for _, c := range units {
		u = append(u, byte(c>>8), byte(c))
	}
	return String(u)
}
