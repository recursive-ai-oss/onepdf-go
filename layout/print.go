package layout

import (
	"fmt"

	"recursiveai.org/go/onepdf"
)

// BoxColor is how a viewer outlines a page box (/BoxColorInfo, ISO 32000-2
// 14.11.2.2): the colour as red, green and blue between 0 and 1, the line
// width in points (0 means 1) and, when set, the lengths of a dashed line.
type BoxColor struct {
	R, G, B   float64
	LineWidth float64
	Dash      []float64
}

// Print is the geometry of a page made for a printer: bleed and slug around
// the trim size, printer's marks in the slug, and the boxes a print workflow
// reads (ISO 32000-2 14.11.2). Set it on a [Document] for every section that
// sets none, or on a [Section], which replaces the document's.
//
// The page's size, its margins and everything laid out on it stay relative to
// the trim box, so adding a bleed moves nothing on the page. The media box
// is the trim size plus bleed plus slug on each side.
type Print struct {
	// Bleed is the room around the trim box that a background may run into;
	// Slug is the room around that for marks and notes. Only Left, Right, Top
	// and Bottom count. They are never negative.
	Bleed, Slug Insets
	// NoBleedBackground keeps the section's Background on the trim size.
	// By default it is laid out over the trim size grown by the bleed, so a
	// colour reaches the bleed box.
	NoBleedBackground bool
	// CropBox and ArtBox are written when set, in points from the trim
	// box's lower-left corner with y up, so a negative origin reaches into
	// the bleed. Without a crop box viewers show the whole media box.
	CropBox, ArtBox *onepdf.Rect
	// Marks draws crop and registration marks in the slug of every page, as
	// page artifacts. A slug narrower than Marks.MinimumSlug on any side is
	// refused with an error wrapping [ErrInvalid].
	Marks *onepdf.PrinterMarks
	// CropColor, BleedColor, TrimColor and ArtColor set /BoxColorInfo.
	CropColor, BleedColor, TrimColor, ArtColor *BoxColor
}

// PrintBleed returns a setup with a bleed and a slug of the given widths on
// every side.
func PrintBleed(bleed, slug float64) *Print {
	return &Print{Bleed: All(bleed), Slug: All(slug)}
}

// validate checks the setup is usable: finite, not negative, room for marks.
func (p *Print) validate() error {
	for _, in := range []Insets{p.Bleed, p.Slug} {
		for _, v := range []float64{in.Left, in.Right, in.Top, in.Bottom} {
			if v != v || v < 0 || v > 1e6 {
				return fmt.Errorf("%w: bleed and slug widths are finite and not negative", ErrInvalid)
			}
		}
	}
	if m := p.Marks; m != nil {
		if need := m.MinimumSlug(); need > 0 {
			for _, v := range []float64{p.Slug.Left, p.Slug.Right, p.Slug.Top, p.Slug.Bottom} {
				if v < need {
					return fmt.Errorf("%w: a slug of %v is smaller than the %v the marks need", ErrInvalid, v, need)
				}
			}
		}
	}
	return nil
}

func (p *Print) bleedOn() bool {
	return p != nil && !p.NoBleedBackground &&
		(p.Bleed.Left > 0 || p.Bleed.Right > 0 || p.Bleed.Top > 0 || p.Bleed.Bottom > 0)
}
