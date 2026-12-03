package onepdf

import (
	"recursiveai.org/go/onepdf/device"
)

// textFont is what the interpreter needs from a PDF font (ISO 32000-2
// 9.2-9.10). Advances are in em: the displacement for font size 1, so a
// glyph that is 600 units wide in a 1000-unit em advances 0.6, and a Type 3
// glyph advances its width times FontMatrix.a.
type textFont interface {
	// nextCode reads one character code from the start of s, per the font's
	// encoding or CMap, and says how many bytes it took (at least 1).
	nextCode(s []byte) (code uint32, n int)
	// advance gives the horizontal and vertical advances in em.
	advance(code uint32) (w0, w1 float64)
	// vertical reports a vertical writing mode.
	vertical() bool
	// verticalOrigin gives the position vector of a vertical glyph in em.
	verticalOrigin(code uint32) (vx, vy float64)
	// isWordSpace reports a single-byte code 32, which word spacing adds to
	// (ISO 32000-2 9.3.3).
	isWordSpace(code uint32, n int) bool
	// glyph describes the code: glyph id, Unicode and em-space outline.
	glyph(code uint32) device.Glyph
	// type3 returns the glyph procedure of a Type 3 font, its font matrix and
	// its resources (nil: use the page's).
	type3(code uint32) (proc *Stream, m device.Matrix, res *Dict, ok bool)
}

// loadTextFont is implemented by the font code: it builds the interpreter's
// view of a font dictionary.
var loadTextFont func(d *Document, font *Dict) (textFont, error)

// fontEntry is a loaded font with its device identity.
type fontEntry struct {
	tf    textFont
	dev   *device.Font
	dict  *Dict
	type3 bool
	res   string // the resource name the font was selected by
}

// fontFor loads the font dictionary fd, once per dictionary and resource name.
func (in *interp) fontFor(fd *Dict, resName string) *fontEntry {
	key := fontKey{fd, resName}
	if fe, ok := in.fonts[key]; ok {
		return fe
	}
	in.fonts[key] = nil
	if loadTextFont == nil {
		return nil
	}
	tf, err := loadTextFont(in.doc, fd)
	if err != nil || tf == nil {
		in.warn("font %q could not be loaded: %v", resName, err)
		return nil
	}
	fe := &fontEntry{tf: tf, dict: fd, res: resName}
	fe.dev = &device.Font{Name: resName}
	if n, ok := fd.Name("BaseFont"); ok {
		fe.dev.BaseFont = string(n)
	}
	if st, _ := fd.Name("Subtype"); st == "Type3" {
		fe.type3 = true
		fe.dev.Type3 = true
	}
	in.fonts[key] = fe
	return fe
}

// type3GlyphName is the glyph name the font's /Encoding /Differences gives
// code, "" if none.
func type3GlyphName(fd *Dict, code uint32) string {
	enc := fd.Dict("Encoding")
	if enc == nil {
		return ""
	}
	diff := enc.Array("Differences")
	if diff == nil {
		return ""
	}
	cur := int64(-1)
	name := ""
	for i := 0; i < diff.Len(); i++ {
		switch v := diff.Get(i).(type) {
		case Int:
			cur = int64(v)
		case Name:
			if cur == int64(code) {
				name = string(v)
			}
			cur++
		}
	}
	return name
}
