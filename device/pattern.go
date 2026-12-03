package device

// Replayer is recorded content that can be played into a device again. A
// display list implements it. Replay is safe for concurrent use.
//
// If clip is non-nil, a replayer may skip items that lie wholly outside it
// (in the output space the items were recorded in); it must still deliver
// balanced brackets. A nil clip replays everything.
type Replayer interface {
	Replay(dev Device, clip *Rect)
}

// PatternKind distinguishes tiling from shading patterns.
type PatternKind uint8

// Pattern kinds (ISO 32000-2 8.7.2).
const (
	TilingPattern PatternKind = iota
	ShadingPattern
)

// Pattern is a pattern colour's paint. It is created once per pattern per
// interpretation, so a device may key caches by the pointer, and is immutable
// afterwards.
type Pattern struct {
	// Name is the resource name without the slash.
	Name string
	Kind PatternKind
	// Matrix maps pattern space to the output space; the parent stream's
	// base transform is already included.
	Matrix Matrix

	// Tiling fields. PaintType is 1 (coloured) or 2 (uncoloured: the cell
	// holds no colour operators and is painted in the colour's tint).
	// TilingType is 1, 2 or 3. BBox is the cell in pattern space, XStep and
	// YStep the spacing. Cell is the cell's content recorded in pattern
	// space; replay it into the device that renders one tile.
	PaintType, TilingType int
	BBox                  Rect
	XStep, YStep          float64
	Cell                  Replayer

	// Shading is the shading of a shading pattern.
	Shading *Shading
}

// MaskType is the kind of a soft mask.
type MaskType uint8

// Soft mask types (ISO 32000-2 11.6.5.2).
const (
	LuminosityMask MaskType = iota
	AlphaMask
)

// String is "luminosity" or "alpha".
func (t MaskType) String() string {
	if t == AlphaMask {
		return "alpha"
	}
	return "luminosity"
}

// SoftMask is an ExtGState soft mask (/SMask dictionary). It is created once
// per interpretation and immutable afterwards, so devices may key caches by
// the pointer. It applies to the paint calls whose [State] holds it.
type SoftMask struct {
	Type MaskType
	// BBox is the mask group's box in the user space where the mask was set.
	BBox Rect
	// Backdrop is the /BC array as written, nil if absent, in the group's
	// colour space. BackdropColor is the same colour in a final space when
	// the interpreter could convert it, else nil.
	Backdrop      []float64
	BackdropColor *Color
	// Transfer is the /TR entry in the canonical object form ("" for
	// absent or /Identity). Table is its evaluation as 256 entries
	// (ISO 32000-2 11.6.5.2), nil for identity: apply it to the 8-bit mask
	// value.
	Transfer string
	Table    *[256]byte
	// Content is the mask group's content, recorded in the output space,
	// starting from the state in force where the mask was set with alpha,
	// blend mode and mask reset. Render it to get the mask: luminosity of
	// the result over Backdrop, or its alpha.
	Content Replayer
}

// Group is a transparency group, passed to [Device.BeginGroup].
type Group struct {
	// BBox is the group's box in the user space of the State passed with
	// the call.
	BBox Rect
	// Isolated and Knockout are the /I and /K flags.
	Isolated, Knockout bool
	// ColorSpace is the group colour space in the canonical object form of
	// the text format ("" when the group names none).
	ColorSpace string
}
