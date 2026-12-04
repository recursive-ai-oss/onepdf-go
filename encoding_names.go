package onepdf

import (
	"strings"
	"sync"

	"recursiveai.org/go/onepdf/internal/fontdata"
	"recursiveai.org/go/onepdf/internal/pdfstr"
)

// asciiLower folds ASCII upper case; PDF font names are compared this way,
// never with locale-aware case folding.
func asciiLower(s string) string {
	for i := 0; i < len(s); i++ {
		if s[i] >= 'A' && s[i] <= 'Z' {
			b := []byte(s)
			for j := i; j < len(b); j++ {
				if b[j] >= 'A' && b[j] <= 'Z' {
					b[j] += 32
				}
			}
			return string(b)
		}
	}
	return s
}

// stripSubsetTag removes the six capital letters and plus sign that mark a
// font subset (ISO 32000-2 9.6.4).
func stripSubsetTag(name string) string { return pdfstr.StripSubsetTag(name) }

// standard14Name maps a BaseFont to one of the 14 standard faces, accepting
// the usual aliases (Arial, Times New Roman, Courier New and their style
// suffixes). It returns "" for any other font.
func standard14Name(base string) string {
	s := asciiLower(stripSubsetTag(base))
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= 'a' && c <= 'z' || c >= '0' && c <= '9' {
			b.WriteByte(c)
		}
	}
	s = b.String()
	family := ""
	for _, f := range [...]struct{ prefix, name string }{
		{"helvetica", "Helvetica"}, {"arial", "Helvetica"}, {"timesnewroman", "Times"}, {"times", "Times"},
		{"couriernew", "Courier"}, {"courier", "Courier"}, {"symbol", "Symbol"}, {"zapfdingbats", "ZapfDingbats"},
	} {
		if strings.HasPrefix(s, f.prefix) {
			family, s = f.name, s[len(f.prefix):]
			break
		}
	}
	if family == "" {
		return ""
	}
	bold, italic := false, false
	for s != "" {
		switch {
		case strings.HasPrefix(s, "bold"):
			bold, s = true, s[4:]
		case strings.HasPrefix(s, "italic"):
			italic, s = true, s[6:]
		case strings.HasPrefix(s, "oblique"):
			italic, s = true, s[7:]
		case strings.HasPrefix(s, "roman"):
			s = s[5:]
		case strings.HasPrefix(s, "regular"):
			s = s[7:]
		case strings.HasPrefix(s, "psmt"), strings.HasPrefix(s, "ps"):
			s = strings.TrimPrefix(s[2:], "mt")
		case strings.HasPrefix(s, "mt"):
			s = s[2:]
		default:
			return ""
		}
	}
	switch family {
	case "Symbol", "ZapfDingbats":
		return family
	case "Times":
		switch {
		case bold && italic:
			return "Times-BoldItalic"
		case bold:
			return "Times-Bold"
		case italic:
			return "Times-Italic"
		}
		return "Times-Roman"
	}
	switch {
	case bold && italic:
		return family + "-BoldOblique"
	case bold:
		return family + "-Bold"
	case italic:
		return family + "-Oblique"
	}
	return family
}

// macRomanCode finds the MacRomanEncoding code of a glyph name.
func macRomanCode(name string) (int, bool) {
	macRomanOnce.Do(func() {
		macRomanCodes = make(map[string]int, len(fontdata.MacRomanEncoding))
		for c, n := range fontdata.MacRomanEncoding {
			if _, dup := macRomanCodes[n]; !dup {
				macRomanCodes[n] = c // the lowest code wins, as a scan in code order would give
			}
		}
	})
	c, ok := macRomanCodes[name]
	return c, ok
}

var (
	macRomanOnce  sync.Once
	macRomanCodes map[string]int
)

// baseEncodingByName returns the named predefined encoding.
func baseEncodingByName(name string) *[256]string {
	switch name {
	case "WinAnsiEncoding", "MacRomanEncoding", "MacExpertEncoding", "StandardEncoding":
		return fontdata.Encoding(name)
	}
	return nil
}

// firstRune returns the first code point of s, or -1.
func firstRune(s string) int {
	for _, r := range s {
		return int(r)
	}
	return -1
}
