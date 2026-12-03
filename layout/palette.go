package layout

import "fmt"

// ColorPalette chooses which CPAL palette a colour font draws its colour
// glyphs with (OpenType CPAL). The zero value, [PaletteDefault], is palette 0.
type ColorPalette struct {
	kind  uint8
	index int
}

const (
	paletteDefault uint8 = iota
	paletteLight
	paletteDark
	paletteIndex
)

// The palettes every colour font has. Light and Dark pick the first palette
// the font tags for light or dark backgrounds (CPAL version 1), and palette 0
// when it tags none.
var (
	PaletteDefault = ColorPalette{}
	PaletteLight   = ColorPalette{kind: paletteLight}
	PaletteDark    = ColorPalette{kind: paletteDark}
)

// PaletteIndex picks palette n, or palette 0 in a font that has fewer. An n
// outside 0 to 65535 is refused when text that uses it is laid out, with an
// error wrapping [ErrInvalid].
func PaletteIndex(n int) ColorPalette { return ColorPalette{kind: paletteIndex, index: n} }

func (p ColorPalette) validate() error {
	if p.kind == paletteIndex && (p.index < 0 || p.index > 0xFFFF) {
		return fmt.Errorf("%w: palette index %d is outside 0 to 65535", ErrInvalid, p.index)
	}
	return nil
}

// pick returns the index of the palette p selects in the table.
func (t *colorTable) pick(p ColorPalette) int {
	switch p.kind {
	case paletteLight, paletteDark:
		bit := uint32(1)
		if p.kind == paletteDark {
			bit = 2
		}
		for i, ty := range t.types {
			if ty&bit != 0 && i < len(t.palettes) {
				return i
			}
		}
	case paletteIndex:
		if p.index >= 0 && p.index < len(t.palettes) {
			return p.index
		}
	}
	return 0
}
