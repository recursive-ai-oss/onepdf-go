package onepdf

import (
	"context"

	"recursiveai.org/go/onepdf/device"
)

func init() { textRunPage = textInterpretPage }

// textInterpretPage runs a page into dev as a viewer shows it: the CropBox
// with /Rotate applied at scale 1, no UserUnit, no annotations and no glyph
// outlines (extraction needs positions and Unicode only).
func textInterpretPage(ctx context.Context, p *Page, dev device.Device) error {
	return p.InterpretContext(ctx, dev,
		WithBox(device.CropBox), WithRotation(true), WithUserUnit(false), WithScale(1),
		WithAnnotations(AnnotationsNone), WithGlyphOutlines(false))
}
