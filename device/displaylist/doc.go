// Package displaylist records the calls a [device.Device] receives, replays
// them (optionally culled to a clip box), and reads and writes the
// display-list text format.
//
// A [Recorder] is a device. Hand it to the interpreter, then take the [List]:
// it holds a device-space bounding box per item and replays into any other
// device, from any number of goroutines, so a renderer can interpret a page
// once and draw tiles in parallel:
//
//	rec := displaylist.NewRecorder()
//	// ... drive rec ...
//	list := rec.List()
//	list.Replay(tileDevice, &device.Rect{X0: 0, Y0: 0, X1: 256, Y1: 256})
//
// # Text format
//
// [List.WriteText] and [TextWriter] write the plain-text form, one record per
// line, version [FormatVersion]; [ParseText] reads it back. The text is what
// the conformance kit compares across implementations.
//
// Numbers are rounded to four decimals with ties to even, printed without
// exponent, trailing zeros or negative zero; the rounding uses integer
// arithmetic on the scaled value, so every platform prints the same text.
// NaN, infinities and magnitudes of 1e14 or more print as nan, inf, -inf and
// huge.
//
// Readings the format text leaves open:
//   - Indentation (two spaces per open bracket) is informative; writers
//     indent each bracket's contents one level deeper and readers ignore it.
//   - A "gs" line is written when the state differs from the last one
//     written, and the last-written state is forgotten on entering and
//     leaving a page, group, annotation, Type 3 glyph, pattern definition or
//     soft-mask definition.
//   - Mesh shading records carry no "fnv=" field unless
//     [TextWriter.MeshDigest] is set, matching the kit's expected texts.
//   - A stencil's coverage plane has 255 where the fill colour paints.
package displaylist
