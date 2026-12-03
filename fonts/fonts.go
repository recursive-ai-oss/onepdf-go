// Package fonts holds the substitute fonts for onepdf: Liberation Sans, Serif
// and Mono, and the Noto faces that stand in for Symbol and ZapfDingbats.
// A document that names Arial, Times New Roman, Courier New or one of the
// standard 14 faces without embedding it can get one of these as a subset
// with [onepdf.Document.EmbedSubstituteFonts].
//
// Nothing is found by itself: call [Register] once at startup, or give
// [Provider] to one document with [onepdf.Document.SetFontProvider] or to one
// call with [onepdf.WithSubstituteProvider].
//
// The faces are the upstream release files, byte for byte, under the SIL
// Open Font License 1.1: Liberation 2.1.5 (Red Hat, Google), and Noto Sans
// Math 3.000, Noto Sans Symbols 2 2.008 and Noto Sans Symbols 2.003 (The
// Noto Project Authors). Their licence texts are in the licenses directory
// of this module and must travel with them. A subset embedded in a document
// is covered by OFL-FAQ 1.12; the subsets carry no name table, so no
// Reserved Font Name is used. The Go code here is MIT OR Apache-2.0.
package fonts

import (
	"embed"
	"sync"

	"recursiveai.org/go/onepdf"
)

//go:embed data/*.ttf
var files embed.FS

// cacheKeyPrefix starts the cache key of every substitute this package returns.
const cacheKeyPrefix = "OnePdf.Fonts"

// Face is one font program of the package.
type Face struct {
	// Name is the PostScript-style name, such as "LiberationSans-Regular".
	Name string
	// Family is the family, such as "Liberation Sans".
	Family       string
	Bold, Italic bool
}

var (
	faceList = []Face{
		{"LiberationSans-Regular", "Liberation Sans", false, false},
		{"LiberationSans-Bold", "Liberation Sans", true, false},
		{"LiberationSans-Italic", "Liberation Sans", false, true},
		{"LiberationSans-BoldItalic", "Liberation Sans", true, true},
		{"LiberationSerif-Regular", "Liberation Serif", false, false},
		{"LiberationSerif-Bold", "Liberation Serif", true, false},
		{"LiberationSerif-Italic", "Liberation Serif", false, true},
		{"LiberationSerif-BoldItalic", "Liberation Serif", true, true},
		{"LiberationMono-Regular", "Liberation Mono", false, false},
		{"LiberationMono-Bold", "Liberation Mono", true, false},
		{"LiberationMono-Italic", "Liberation Mono", false, true},
		{"LiberationMono-BoldItalic", "Liberation Mono", true, true},
		{"NotoSansMath-Regular", "Noto Sans Math", false, false},
		{"NotoSansSymbols2-Regular", "Noto Sans Symbols 2", false, false},
		{"NotoSansSymbols-Regular", "Noto Sans Symbols", false, false},
	}
	dataMu sync.Mutex
	data   = map[string][]byte{}
)

// Faces returns every face: Liberation Sans, Serif and Mono (regular, bold,
// italic, bold italic each), then Noto Sans Math, Noto Sans Symbols 2 and
// Noto Sans Symbols.
func Faces() []Face { return append([]Face(nil), faceList...) }

// Data returns the font program of the face, a TrueType file. The slice is
// shared: do not change it.
func (f Face) Data() []byte {
	dataMu.Lock()
	defer dataMu.Unlock()
	if b, ok := data[f.Name]; ok {
		return b
	}
	b, err := files.ReadFile("data/" + f.Name + ".ttf")
	if err != nil {
		return nil
	}
	data[f.Name] = b
	return b
}

func face(name string) Face {
	for _, f := range faceList {
		if f.Name == name {
			return f
		}
	}
	return Face{}
}

// StandardNames returns the standard 14 base font names the package covers.
func StandardNames() []string {
	return []string{"Courier", "Courier-Bold", "Courier-Oblique", "Courier-BoldOblique",
		"Helvetica", "Helvetica-Bold", "Helvetica-Oblique", "Helvetica-BoldOblique",
		"Times-Roman", "Times-Bold", "Times-Italic", "Times-BoldItalic", "Symbol", "ZapfDingbats"}
}

// ASCII folding: PDF font names are ASCII, and Unicode case folding would
// give locale-dependent answers.
func foldAlnum(s string) string {
	b := make([]byte, 0, len(s))
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= 'A' && c <= 'Z':
			b = append(b, c+'a'-'A')
		case c >= 'a' && c <= 'z', c >= '0' && c <= '9':
			b = append(b, c)
		}
	}
	return string(b)
}

func stripTag(s string) string {
	if len(s) > 7 && s[6] == '+' {
		for i := 0; i < 6; i++ {
			if s[i] < 'A' || s[i] > 'Z' {
				return s
			}
		}
		return s[7:]
	}
	return s
}

type family int

const (
	famNone family = iota
	famSans
	famSerif
	famMono
	famSymbol
	famZapf
)

// styleTokens are what may follow a family name and is understood; the
// longest first so "bolditalic" is not read as "bold" then "italic".
var styleTokens = []string{"boldoblique", "bolditalic", "bold", "italic", "oblique", "roman", "regular", "normal", "psmt", "ps", "mt"}

// classify reads a base font name: the family it names and the style it
// states. A name with anything else after the family (Arial-Black,
// ArialNarrow) is not ours.
func classify(name string) (fam family, bold, italic bool) {
	n := foldAlnum(stripTag(name))
	for _, p := range []struct {
		prefix string
		fam    family
	}{{"helvetica", famSans}, {"arial", famSans}, {"timesnewroman", famSerif}, {"times", famSerif},
		{"couriernew", famMono}, {"courier", famMono}, {"symbol", famSymbol}, {"zapfdingbats", famZapf}} {
		if len(n) < len(p.prefix) || n[:len(p.prefix)] != p.prefix {
			continue
		}
		rest := n[len(p.prefix):]
		for rest != "" {
			matched := false
			for _, t := range styleTokens {
				if len(rest) >= len(t) && rest[:len(t)] == t {
					switch t {
					case "boldoblique", "bolditalic":
						bold, italic = true, true
					case "bold":
						bold = true
					case "italic", "oblique":
						italic = true
					}
					rest = rest[len(t):]
					matched = true
					break
				}
			}
			if !matched {
				return famNone, false, false
			}
		}
		return p.fam, bold, italic
	}
	return famNone, false, false
}

func liberation(base string, bold, italic bool) string {
	switch {
	case bold && italic:
		return base + "-BoldItalic"
	case bold:
		return base + "-Bold"
	case italic:
		return base + "-Italic"
	}
	return base + "-Regular"
}

func chainOf(fam family, bold, italic bool) []Face {
	switch fam {
	case famSans:
		return []Face{face(liberation("LiberationSans", bold, italic))}
	case famSerif:
		return []Face{face(liberation("LiberationSerif", bold, italic))}
	case famMono:
		return []Face{face(liberation("LiberationMono", bold, italic))}
	case famSymbol:
		return []Face{face("NotoSansMath-Regular"), face("LiberationSerif-Regular")}
	case famZapf:
		return []Face{face("NotoSansSymbols2-Regular"), face("NotoSansMath-Regular"), face("NotoSansSymbols-Regular")}
	}
	return nil
}

// Chain returns the faces to try, in order, for a base font name (the first
// that has every shown character is the one to use), or nil for a name the
// package has no face for. Matching ignores the subset tag, case,
// punctuation and the MT and PS suffixes: Helvetica-BoldOblique,
// Arial-BoldMT, Arial,Bold and ABCDEF+arial are all Liberation Sans.
func Chain(name string) []Face {
	fam, b, i := classify(name)
	return chainOf(fam, b, i)
}

// Lookup returns the first face of [Chain], false for an unknown name.
func Lookup(name string) (Face, bool) {
	c := Chain(name)
	if len(c) == 0 {
		return Face{}, false
	}
	return c[0], true
}

// symbolPUA maps the private-use code points the Adobe Glyph List gives some
// of Symbol's glyphs to the Unicode characters that name the same shapes
// (Miscellaneous Technical, Latin-1 and Letterlike Symbols).
var symbolPUA = map[int]int{
	0xF6D9: 0xA9, 0xF6DA: 0xAE, 0xF6DB: 0x2122,
	0xF8E6: 0x23D0, 0xF8E7: 0x23AF, 0xF8E8: 0xAE, 0xF8E9: 0xA9, 0xF8EA: 0x2122,
	0xF8EB: 0x239B, 0xF8EC: 0x239C, 0xF8ED: 0x239D, 0xF8EE: 0x23A1, 0xF8EF: 0x23A2, 0xF8F0: 0x23A3,
	0xF8F1: 0x23A7, 0xF8F2: 0x23A8, 0xF8F3: 0x23A9, 0xF8F4: 0x23AA, 0xF8F5: 0x23AE,
	0xF8F6: 0x239E, 0xF8F7: 0x239F, 0xF8F8: 0x23A0, 0xF8F9: 0x23A4, 0xF8FA: 0x23A5, 0xF8FB: 0x23A6,
	0xF8FC: 0x23AB, 0xF8FD: 0x23AC, 0xF8FE: 0x23AD,
}

// remapSymbolCodePoint maps a code point the Adobe Glyph List gives a Symbol
// glyph in the private use area to the standard character with the same
// shape, and every other code point to itself. The faces for Symbol and
// ZapfDingbats carry the standard characters.
func remapSymbolCodePoint(cp int) int {
	if m, ok := symbolPUA[cp]; ok {
		return m
	}
	return cp
}

type provider struct{}

// Provider returns the package's [onepdf.FontProvider]. It answers for the
// standard 14 names and their common aliases, as [Chain] reads them, using
// the request's name, standard face and family in that order and the
// request's bold and italic flags besides the name's.
func Provider() onepdf.FontProvider { return provider{} }

func (provider) FindFont(req onepdf.FontRequest) (*onepdf.Substitute, bool) {
	for _, key := range []string{req.Name, req.Standard14, req.Family} {
		if key == "" {
			continue
		}
		fam, b, i := classify(key)
		if fam == famNone {
			continue
		}
		chain := chainOf(fam, b || req.Bold, i || req.Italic)
		return substituteOf(chain, fam), true
	}
	// An unknown name drawn from a descriptor: its flags pick the face. A
	// symbolic font or a CID collection has no Latin stand-in.
	if req.AnyFace && !req.Symbolic && req.Ordering == "" {
		fam := famSans
		switch {
		case req.FixedPitch:
			fam = famMono
		case req.Serif:
			fam = famSerif
		}
		return substituteOf(chainOf(fam, req.Bold, req.Italic), fam), true
	}
	return nil, false
}

func substituteOf(chain []Face, fam family) *onepdf.Substitute {
	var first *onepdf.Substitute
	var fallbacks []*onepdf.Substitute
	for i, f := range chain {
		s := &onepdf.Substitute{Name: f.Name, CacheKey: cacheKeyPrefix + "/" + f.Name, Data: f.Data()}
		if i == 0 {
			first = s
		} else {
			fallbacks = append(fallbacks, s)
		}
	}
	first.Fallbacks = fallbacks
	if fam == famSymbol || fam == famZapf {
		first.MapCodePoint = remapSymbolCodePoint
	}
	return first
}

// Register adds [Provider] to the process-wide providers of onepdf, so every
// document without a provider of its own can embed these faces and draw
// fonts it does not embed with them. Calling it again changes nothing. Like
// image.RegisterFormat it belongs in a program's init or main, before the first
// Open. [Provider] has no side effect and is the route for a library: pass it
// to one document with [onepdf.Document.SetFontProvider].
func Register() { onepdf.RegisterFontProvider(Provider()) }
