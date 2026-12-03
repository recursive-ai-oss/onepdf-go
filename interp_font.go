package onepdf

import "recursiveai.org/go/onepdf/device"

// textFont is what the interpreter needs from a PDF font (ISO 32000-2 9.2-9.10).
type textFont interface {
	nextCode(s []byte) (code uint32, n int) // one character code per the font's encoding or CMap
	advance(code uint32) (w0, w1 float64)   // glyph-space advance /1000 (w1 vertical)
	vertical() bool
	verticalOrigin(code uint32) (vx, vy float64)
	isWordSpace(code uint32, n int) bool // single-byte code 32 (9.3.3)
	glyph(code uint32) device.Glyph      // GID, Unicode, em-space outline, font identity
	type3(code uint32) (proc *Stream, m device.Matrix, res *Dict, ok bool)
}

// loadTextFont is implemented by the font code in font_load.go.
var loadTextFont func(d *Document, font *Dict) (textFont, error)
