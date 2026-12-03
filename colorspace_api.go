package onepdf

import (
	"context"
	"fmt"

	"recursiveai.org/go/onepdf/device"
)

// ColorSpace is a PDF colour space (ISO 32000-2 8.6) resolved for use outside
// the interpreter: a program that reads image samples, annotation colours or
// shading data itself can turn component values into a colour in a final
// space, the same conversion the interpreter makes before it calls a device.
// A ColorSpace is immutable and safe for concurrent use.
type ColorSpace struct {
	cs *colorSpace
}

// ResolveColorSpace reads a colour space object: a name (a device space, or a
// key of resources' /ColorSpace dictionary) or an array. resources is the
// resource dictionary used to look names up, or nil. Every family is
// understood: DeviceGray/RGB/CMYK, CalGray, CalRGB, Lab, ICCBased, Indexed,
// Separation, DeviceN and Pattern. As in content streams, an ICC profile
// that cannot be read stands in as its /Alternate or the device space of the
// same size, and CalGray and CalRGB convert as their device spaces do.
//
// An object that is not a usable colour space gives an error matching
// ErrFormat. Resolution is bounded by the document's limits.
func (d *Document) ResolveColorSpace(obj Object, resources *Dict) (*ColorSpace, error) {
	if d == nil || obj == nil {
		return nil, &FormatError{Object: -1, Offset: -1, Message: "no colour space object"}
	}
	in := newInterp(d, context.Background(), nil, &interpConfig{})
	cs := in.parseColorSpace(obj, resources, 0)
	if cs == nil {
		return nil, &FormatError{Object: -1, Offset: -1, Message: "unusable colour space " + canonObject(obj)}
	}
	return &ColorSpace{cs: cs}, nil
}

// Family is the colour space family: DeviceGray, DeviceRGB, DeviceCMYK,
// CalGray, CalRGB, Lab, ICCBased, Indexed, Separation, DeviceN or Pattern.
// CalGray and CalRGB given by bare name report as the device space.
func (c *ColorSpace) Family() Name {
	switch c.cs.kind {
	case csGray:
		return "DeviceGray"
	case csRGB:
		return "DeviceRGB"
	case csCMYK:
		return "DeviceCMYK"
	case csCalGray:
		return "CalGray"
	case csCalRGB:
		return "CalRGB"
	case csLab:
		return "Lab"
	case csICC:
		return "ICCBased"
	case csIndexed:
		return "Indexed"
	case csSeparation:
		return "Separation"
	case csDeviceN:
		return "DeviceN"
	}
	return "Pattern"
}

// Components is the number of operands one colour of this space takes: 1 for
// Indexed and Separation, the colorant count for DeviceN, 0 for Pattern.
func (c *ColorSpace) Components() int { return c.cs.n }

// Final is the space colours come out in: the space itself for device, CIE
// and ICC spaces, the base space for Indexed and the alternate space for
// Separation and DeviceN. It is what a device sees in device.Color.Space.
func (c *ColorSpace) Final() device.ColorSpace { return c.cs.final }

// Base is the base space of an Indexed or Pattern space and the alternate
// space of a Separation or DeviceN space; nil for any other.
func (c *ColorSpace) Base() *ColorSpace {
	if c.cs.base == nil {
		return nil
	}
	return &ColorSpace{cs: c.cs.base}
}

// IndexedTable returns, for an Indexed space, the largest index and the
// lookup table: the base space's components for index 0, then for index 1,
// and so on, one byte per component (the table may be shorter than
// (hival+1)*n when the file's is; missing entries read as 0). ok is false for
// any other space. The table is shared and must not be modified.
func (c *ColorSpace) IndexedTable() (hival int, lookup []byte, ok bool) {
	if c.cs.kind != csIndexed {
		return 0, nil, false
	}
	return c.cs.hival, c.cs.lookup, true
}

// ICCProfile returns the profile bytes of an ICCBased space, or nil. The
// bytes are shared and must not be modified.
func (c *ColorSpace) ICCProfile() []byte {
	if c.cs.kind == csICC && c.cs.final.Profile != nil {
		return c.cs.final.Profile.Data
	}
	return nil
}

// Initial is the colour a content stream starts with after selecting the
// space (ISO 32000-2 8.6.5 to 8.6.8): black for the device spaces, full tint
// for Separation and DeviceN, the nearest to zero in range for Lab. A Pattern
// space gives a colour with no pattern.
func (c *ColorSpace) Initial() device.Color { return c.cs.initial() }

// Color converts component operands (one per component, in the space's own
// ranges: 0 to 1 for most, the index for Indexed, L*, a*, b* for Lab) to a
// colour in the final space, evaluating Indexed lookups and tint transforms.
// Operands are clamped to the range as ISO 32000-2 8.6.4 says. ok is false
// when the operand count is wrong or the space is a Pattern.
func (c *ColorSpace) Color(comps ...float64) (col device.Color, ok bool) {
	return c.cs.color(comps)
}

// DefaultDecode is the /Decode array an image of this space gets when it has
// none (ISO 32000-2 8.9.5.2, Table 87) at bitsPerComponent bits: 0 and 1 per
// component, 0 and 2^bits-1 for Indexed, 0 to 100 then the a and b range
// for Lab, the profile's /Range for ICCBased. It is nil for a Pattern space
// and for a bit depth outside 1 to 16.
func (c *ColorSpace) DefaultDecode(bitsPerComponent int) []float64 {
	if c.cs.kind == csPattern || bitsPerComponent < 1 || bitsPerComponent > 16 {
		return nil
	}
	switch c.cs.kind {
	case csIndexed:
		return []float64{0, float64(int(1)<<uint(bitsPerComponent) - 1)}
	case csLab:
		r := c.cs.rng
		return []float64{0, 100, r[0], r[1], r[2], r[3]}
	case csICC:
		if len(c.cs.rng) == 2*c.cs.n {
			return append([]float64(nil), c.cs.rng...)
		}
	}
	out := make([]float64, 0, 2*c.cs.n)
	for i := 0; i < c.cs.n; i++ {
		out = append(out, 0, 1)
	}
	return out
}

// String names the space in the canonical object form (for example
// "[/Indexed /DeviceRGB 1 <...>]").
func (c *ColorSpace) String() string { return fmt.Sprint(c.cs.canon) }
