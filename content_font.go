package onepdf

import (
	"fmt"
	"sync"

	"recursiveai.org/go/onepdf/internal/fontdata"
)

// CreatedFont is a font a content builder draws with. A document or a
// streaming writer makes one with AddStandardFont or AddFont; it can only be
// used with the document or writer that made it.
//
// Text is not shaped: characters are placed one after another in the order of
// the string, using the font's character map and advance widths.
type CreatedFont interface {
	// BaseFontName is the name the font dictionary carries as /BaseFont.
	BaseFontName() string
	// Ascent is the distance from the baseline to the top of the tallest
	// letters, in em (1 = the font size).
	Ascent() float64
	// Descent is the distance from the baseline to the bottom of the lowest
	// letters, in em; it is zero or negative.
	Descent() float64
	// MeasureText is the width of text in a font of the given size, without
	// character or word spacing. Characters the font cannot show count as the
	// character it shows in their place. An empty string measures 0.
	MeasureText(text string, size float64) float64

	builderFont
}

// builderFont is what the content builder needs from a font. The embedded
// fonts of the font-embedding code implement the same interface, so the
// builder never learns how a font is stored.
type builderFont interface {
	// fontOwner identifies the document or writer that made the font.
	fontOwner() any
	// fontRef is the reference of the font dictionary the page resources name.
	// It may be reserved before the dictionary is written.
	fontRef() Ref
	// encodeRune returns the bytes that show r (one byte for a simple font,
	// two for a font with an Identity-H encoding) and its advance in em.
	// A character the font cannot show is replaced by what it can show, and
	// note is called once with a message that names it.
	encodeRune(r rune, note func(string)) (code []byte, advance float64)
	// encodeGlyph returns the bytes that show glyph gid. A non-empty text is
	// what the glyph alone stands for: when the font can map the code to it
	// (a /ToUnicode entry) mapped is true; when the code already stands for
	// other text, mapped is false and the caller wraps the glyph in an
	// ActualText span. A glyph the font does not have, or a font that takes no
	// glyph runs, is an error that matches ErrArgument.
	encodeGlyph(gid int, text string) (code []byte, mapped bool, err error)
	// isSpace reports a one-byte code 32, which word spacing applies to.
	isSpace(code []byte) bool
}

// stdFont is one of the standard 14 fonts: not embedded, WinAnsi text (or the
// built-in encoding of Symbol and ZapfDingbats), Adobe Core 14 widths.
type stdFont struct {
	owner  any
	ref    Ref
	base   string
	asc    float64
	desc   float64
	widths *fontdata.Core14
	enc    *[256]string
	rev    *stdRev
}

// stdRev maps characters to codes, built once per encoding.
type stdRev struct {
	code  map[rune]byte
	width [256]float64
}

var (
	stdRevMu    sync.Mutex
	stdRevCache = map[string]*stdRev{}
)

// stdMetrics holds the Ascender and Descender of Adobe's Core 14 AFM files,
// in thousandths of an em. Symbol and ZapfDingbats have none; they use the
// font bounding box height of the file.
var stdMetrics = map[string][2]float64{
	"Courier": {629, -157}, "Courier-Bold": {629, -157}, "Courier-Oblique": {629, -157}, "Courier-BoldOblique": {629, -157},
	"Helvetica": {718, -207}, "Helvetica-Bold": {718, -207}, "Helvetica-Oblique": {718, -207}, "Helvetica-BoldOblique": {718, -207},
	"Times-Roman": {683, -217}, "Times-Bold": {676, -205}, "Times-Italic": {683, -217}, "Times-BoldItalic": {683, -217},
	"Symbol": {1010, -293}, "ZapfDingbats": {820, -143},
}

// StandardFont is one of the 14 standard fonts of PDF (ISO 32000-2 9.6.2.2), which a
// viewer supplies and a file need not embed. The zero value is not a font.
type StandardFont uint8

// The 14 standard fonts.
const (
	FontCourier StandardFont = iota + 1
	FontCourierBold
	FontCourierOblique
	FontCourierBoldOblique
	FontHelvetica
	FontHelveticaBold
	FontHelveticaOblique
	FontHelveticaBoldOblique
	FontTimesRoman
	FontTimesBold
	FontTimesItalic
	FontTimesBoldItalic
	FontSymbol
	FontZapfDingbats
)

var standardFontNames = [...]string{"", "Courier", "Courier-Bold", "Courier-Oblique", "Courier-BoldOblique",
	"Helvetica", "Helvetica-Bold", "Helvetica-Oblique", "Helvetica-BoldOblique",
	"Times-Roman", "Times-Bold", "Times-Italic", "Times-BoldItalic", "Symbol", "ZapfDingbats"}

// String returns the font's PostScript name, such as "Helvetica-Bold", or "" for a value that is
// not one of the 14.
func (f StandardFont) String() string {
	if int(f) < len(standardFontNames) {
		return standardFontNames[f]
	}
	return ""
}

// ParseStandardFont finds the standard font that name stands for: the 14 PostScript names and the
// usual aliases (Arial, ArialMT, "Arial,Bold", TimesNewRoman, CourierNew, ...). Any other name is
// ErrArgument.
func ParseStandardFont(name string) (StandardFont, error) {
	std := standard14Name(name)
	for i := 1; i < len(standardFontNames); i++ {
		if std != "" && standardFontNames[i] == std {
			return StandardFont(i), nil
		}
	}
	return 0, argErr("%q is not a standard font name", name)
}

// newStdFont builds the standard font f.
func newStdFont(owner any, which StandardFont) (*stdFont, error) {
	std := which.String()
	if std == "" {
		return nil, argErr("%d is not a standard font", int(which))
	}
	f := &stdFont{owner: owner, base: std, widths: fontdata.Core14Face(std)}
	if f.widths == nil {
		return nil, argErr("no metrics for the standard font %q", std)
	}
	m := stdMetrics[std]
	f.asc, f.desc = m[0]/1000, m[1]/1000
	encName := "WinAnsiEncoding"
	if std == "Symbol" || std == "ZapfDingbats" {
		encName = std
	}
	f.enc = fontdata.Encoding(encName)
	f.rev = stdReverse(encName, f.enc, f.widths)
	return f, nil
}

// stdReverse builds the character-to-code table of an encoding. The lowest
// code wins, except that codes WinAnsi leaves unused are skipped: ISO 32000-2
// Annex D note 4 lets them all stand for the bullet, but the bullet's own
// code is the one to write.
func stdReverse(encName string, enc *[256]string, w *fontdata.Core14) *stdRev {
	key := fmt.Sprintf("%s/%p", encName, w)
	stdRevMu.Lock()
	defer stdRevMu.Unlock()
	if r := stdRevCache[key]; r != nil {
		return r
	}
	r := &stdRev{code: map[rune]byte{}}
	for c := 0; c < 256; c++ {
		name := enc[c]
		if name == "" {
			continue
		}
		if encName == "WinAnsiEncoding" && (c < 32 || c == 127 || c == 129 || c == 141 || c == 143 || c == 144 || c == 157) {
			continue
		}
		if width, ok := w.ByName[name]; ok {
			r.width[c] = width
		} else if w.HasCode[c] {
			r.width[c] = w.ByCode[c]
		}
		for _, u := range fontdata.GlyphToUnicode(name) {
			if _, taken := r.code[u]; !taken {
				r.code[u] = byte(c)
			}
			break
		}
	}
	// A no-break space and a soft hyphen show as their plain forms.
	if encName == "WinAnsiEncoding" {
		r.code[0xA0], r.code[0xAD] = 32, 45
		r.width[0xA0], r.width[0xAD] = r.width[32], r.width[45]
	}
	stdRevCache[key] = r
	return r
}

func (f *stdFont) BaseFontName() string { return f.base }
func (f *stdFont) Ascent() float64      { return f.asc }
func (f *stdFont) Descent() float64     { return f.desc }
func (f *stdFont) fontOwner() any       { return f.owner }
func (f *stdFont) fontRef() Ref         { return f.ref }

func (f *stdFont) MeasureText(text string, size float64) float64 {
	var sum float64
	for _, r := range text {
		if r < 32 || r == 0x7f {
			continue
		}
		_, adv := f.encodeRune(r, nil)
		sum += adv
	}
	return sum * size
}

func (f *stdFont) encodeRune(r rune, note func(string)) ([]byte, float64) {
	c, ok := f.rev.code[r]
	if !ok {
		if note != nil {
			note(fmt.Sprintf("character U+%04X is not in the encoding of %s; drawn as ?", r, f.base))
		}
		c, ok = f.rev.code['?']
		if !ok {
			c = 0x3f
		}
	}
	return []byte{c}, f.rev.width[c] / 1000
}

func (f *stdFont) encodeGlyph(int, string) ([]byte, bool, error) {
	return nil, false, argErr("glyph runs need an embedded font; %s is a standard font", f.base)
}

func (f *stdFont) isSpace(code []byte) bool { return len(code) == 1 && code[0] == 32 }

// fontDict is the font dictionary of a standard font.
func (f *stdFont) fontDict() *Dict {
	d := NewDict()
	d.set("Type", Name("Font"))
	d.set("Subtype", Name("Type1"))
	d.set("BaseFont", Name(f.base))
	if f.base != "Symbol" && f.base != "ZapfDingbats" {
		d.set("Encoding", Name("WinAnsiEncoding"))
	}
	return d
}
