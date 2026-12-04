package onepdf

import (
	"unicode/utf16"

	"recursiveai.org/go/onepdf/internal/pdfstr"
)

var pdfDocRev = func() map[rune]byte {
	m := make(map[rune]byte, 256)
	for b, r := range pdfstr.PDFDocHigh {
		m[r] = b
	}
	return m
}()

// Text reads s as a PDF text string (ISO 32000-2 7.9.2.2): UTF-16BE or
// UTF-16LE after a byte-order mark, UTF-8 after its mark, and PDFDocEncoding
// otherwise. Language escapes in UTF-16 are dropped. A byte that PDFDocEncoding
// leaves undefined (0x7F, 0x9F, 0xAD) reads as U+FFFD, and so does an unpaired surrogate.
func (s String) Text() string { return pdfstr.Decode(string(s)) }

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
