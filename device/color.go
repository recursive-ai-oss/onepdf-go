package device

import "math"

// FNV64 is the 64-bit FNV-1a hash of data. The display-list text format uses
// it to fingerprint encoded streams, ICC profiles and sample planes.
func FNV64(data []byte) uint64 {
	h := uint64(0xcbf29ce484222325)
	for _, b := range data {
		h ^= uint64(b)
		h *= 0x100000001b3
	}
	return h
}

// Space is a colour space kind in its final form: what a device has to
// understand after the interpreter has resolved Indexed, Separation, DeviceN
// and tint transforms down to one of these.
type Space uint8

// Colour space kinds.
const (
	Gray         Space = iota // DeviceGray, one component in [0, 1]
	RGB                       // DeviceRGB, three components in [0, 1]
	CMYK                      // DeviceCMYK, four components in [0, 1]
	CalGray                   // CalGray, one component in [0, 1]
	CalRGB                    // CalRGB, three components in [0, 1]
	Lab                       // CIE L*a*b*: L in [0, 100], a and b in the space's range
	ICC                       // ICCBased: see ColorSpace.Profile
	PatternSpace              // Pattern: see Color.Pattern
)

// ICCProfile is an ICC profile as it appears in an ICCBased colour space. It
// is immutable once built, and a *ICCProfile may be shared by many colours; a
// device can use the pointer as a cache key.
type ICCProfile struct {
	// N is the number of components (1, 3 or 4).
	N int
	// Data is the profile. It is nil for a profile known only by digest, as
	// parsed back from a text snapshot.
	Data []byte

	size int
	hash uint64
}

// NewICCProfile wraps profile bytes for an n-component space. The bytes are
// referenced, not copied; the caller must not change them afterwards.
func NewICCProfile(n int, data []byte) *ICCProfile {
	return &ICCProfile{N: n, Data: data, size: len(data), hash: FNV64(data)}
}

// NewICCProfileDigest describes a profile by its length and FNV-1a hash only,
// which is all the text format keeps.
func NewICCProfileDigest(n, size int, hash uint64) *ICCProfile {
	return &ICCProfile{N: n, size: size, hash: hash}
}

// Size is the profile length in bytes.
func (p *ICCProfile) Size() int { return p.size }

// Hash is the FNV-1a hash of the profile bytes.
func (p *ICCProfile) Hash() uint64 { return p.hash }

// ColorSpace names a final colour space. The zero value is DeviceGray.
type ColorSpace struct {
	Kind Space
	// Profile is set only for [ICC].
	Profile *ICCProfile
	// CIE carries the parameters of a [CalGray], [CalRGB] or [Lab] space. It
	// is nil for every other kind, and for a space built by hand without
	// them, in which case a device uses the defaults of [DefaultCIE].
	CIE *CIE
}

// CIE holds the parameters of a CIE-based colour space (ISO 32000-2 8.6.5.2
// to 8.6.5.4). The interpreter delivers colours as written in the file and
// does no white point adaptation: converting to the device's own space is the
// device's job. Values the file leaves out are filled with the defaults the
// standard gives, so every field is always meaningful.
type CIE struct {
	// WhitePoint is the diffuse white in CIE XYZ. The standard requires it;
	// a file that omits it or gives an unusable one gets D50 (0.9642 1 0.8249).
	WhitePoint [3]float64
	// BlackPoint is the diffuse black in CIE XYZ, default 0 0 0.
	BlackPoint [3]float64
	// Gamma is the decoding exponent: Gamma[0] for [CalGray]; red, green and
	// blue for [CalRGB]. Default 1. Unused by [Lab].
	Gamma [3]float64
	// Matrix maps the decoded A, B, C components to XYZ for [CalRGB], nine
	// numbers in the PDF order XA YA ZA XB YB ZB XC YC ZC. Default is the
	// identity matrix. Unused by the other kinds.
	Matrix [9]float64
	// Range is the permitted a and b range of [Lab] (amin amax bmin bmax),
	// default -100 100 -100 100. Lab image samples map 0..255 onto it. Unused
	// by the other kinds.
	Range [4]float64
}

// DefaultCIE returns the parameters a space has when the file states none:
// D50 white point, black point 0, gamma 1, identity matrix, range -100..100.
func DefaultCIE() CIE {
	return CIE{
		WhitePoint: [3]float64{0.9642, 1, 0.8249},
		Gamma:      [3]float64{1, 1, 1},
		Matrix:     [9]float64{1, 0, 0, 0, 1, 0, 0, 0, 1},
		Range:      [4]float64{-100, 100, -100, 100},
	}
}

// NumComps is the number of colour components: 1, 3, 4, 1, 3, 3, the
// profile's N, and 0 for [PatternSpace].
func (s ColorSpace) NumComps() int {
	switch s.Kind {
	case Gray, CalGray:
		return 1
	case RGB, CalRGB, Lab:
		return 3
	case CMYK:
		return 4
	case ICC:
		if s.Profile != nil && s.Profile.N >= 1 && s.Profile.N <= 4 {
			return s.Profile.N
		}
		return 0
	}
	return 0
}

// Equal compares kinds and, for ICC, the profile's component count, length
// and hash (not pointer identity).
func (s ColorSpace) Equal(o ColorSpace) bool {
	if s.Kind != o.Kind {
		return false
	}
	if s.Kind != ICC {
		a, b := s.CIE, o.CIE
		if a == nil || b == nil {
			return a == b
		}
		return *a == *b
	}
	a, b := s.Profile, o.Profile
	if a == nil || b == nil {
		return a == b
	}
	return a.N == b.N && a.size == b.size && a.hash == b.hash
}

// Color is a colour in a final space. The comparable value type holds up to
// four components inline, so passing and storing colours allocates nothing.
//
// For a [PatternSpace] colour, Pattern is the pattern. An uncoloured tiling
// pattern also has Tint set to the space of the underlying colour, and
// Comps holds that colour (see [Color.HasTint]); for coloured and shading
// patterns Comps and Tint are unused.
type Color struct {
	Space ColorSpace
	Comps [4]float64

	// Pattern is set when Space.Kind is PatternSpace.
	Pattern *Pattern
	// Tint is the colour space of Comps for an uncoloured pattern.
	Tint    ColorSpace
	hasTint bool
}

// GrayColor returns a DeviceGray colour.
func GrayColor(g float64) Color { return Color{Comps: [4]float64{g}} }

// RGBColor returns a DeviceRGB colour.
func RGBColor(r, g, b float64) Color {
	return Color{Space: ColorSpace{Kind: RGB}, Comps: [4]float64{r, g, b}}
}

// CMYKColor returns a DeviceCMYK colour.
func CMYKColor(c, m, y, k float64) Color {
	return Color{Space: ColorSpace{Kind: CMYK}, Comps: [4]float64{c, m, y, k}}
}

// PatternColor returns a colour that paints with p. For an uncoloured
// tiling pattern pass its tint colour as tint; otherwise pass nil.
func PatternColor(p *Pattern, tint *Color) Color {
	c := Color{Space: ColorSpace{Kind: PatternSpace}, Pattern: p}
	if tint != nil {
		c.Tint = tint.Space
		c.Comps = tint.Comps
		c.hasTint = true
	}
	return c
}

// HasTint reports whether a pattern colour carries an underlying tint colour
// (an uncoloured tiling pattern).
func (c Color) HasTint() bool { return c.hasTint }

// TintColor is the underlying colour of an uncoloured pattern colour.
func (c Color) TintColor() Color {
	return Color{Space: c.Tint, Comps: c.Comps}
}

// Equal compares spaces, components bit for bit (so NaN equals NaN, and 0
// differs from -0 only if their bits do) and the pattern pointer.
func (c Color) Equal(o Color) bool {
	if !c.Space.Equal(o.Space) || c.Pattern != o.Pattern || c.hasTint != o.hasTint {
		return false
	}
	if c.hasTint && !c.Tint.Equal(o.Tint) {
		return false
	}
	for i := range c.Comps {
		if math.Float64bits(c.Comps[i]) != math.Float64bits(o.Comps[i]) {
			return false
		}
	}
	return true
}
