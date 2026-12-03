// Package device defines the drawing device that the content-stream
// interpreter drives, and the plain data types it passes: geometry, paths,
// graphics state, colours in a final space, glyph runs, finished images,
// decoded shadings, patterns, soft masks and transparency groups.
//
// A renderer, a PDF writer or any other consumer implements [Device]. The
// interpreter has already resolved everything PDF-specific (fonts and
// encodings, colour spaces down to Gray, RGB, CMYK, Lab or an ICC profile,
// functions, image filters and masks, optional content), so a device sees
// only what a 2D engine already knows.
//
// # Writing a device
//
// Embed [Base] and override what matters; callbacks added later get a no-op:
//
//	type counter struct {
//		device.Base
//		paths int
//	}
//
//	func (c *counter) FillPath(*device.Path, device.FillRule, *device.State) { c.paths++ }
//
// # What a call gives you
//
// Paths are in user space and the full matrix is State.CTM, so strokes under
// a non-uniform scale come out right. Everything passed by pointer — path,
// state, glyph run, mesh slices — is valid for that call only; copy what you
// keep. Fonts, images, patterns, shadings, soft masks and ICC profiles are
// immutable and shared: the same *Font or *Pattern means the same object, so
// they make good cache keys.
//
// Transparency is data in [State]: constant alphas, blend mode and soft
// mask. A [SoftMask] and a tiling [Pattern] carry their content as a
// [Replayer] (a recorded display list) that the device replays into whatever
// it renders the mask or the tile with.
//
// # Determinism
//
// Matrix and shading evaluation use a fixed order of operations with every
// product wrapped in an explicit float64 conversion, which forbids fused
// multiply-add, so results are bit-identical on every platform.
//
// The sub-package displaylist records a device's calls, replays them with
// culling, and reads and writes the versioned text format used to compare
// interpretations.
package device
