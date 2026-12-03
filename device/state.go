package device

import "math"

// FillRule selects how a path's interior is decided (ISO 32000-2 8.5.3.3).
type FillRule uint8

// Fill rules.
const (
	NonZero FillRule = iota // nonzero winding number
	EvenOdd                 // even-odd
)

// String is "nonzero" or "evenodd", the names of the text format.
func (r FillRule) String() string {
	if r == EvenOdd {
		return "evenodd"
	}
	return "nonzero"
}

// LineCap is the stroke end style (ISO 32000-2 8.4.3.3).
type LineCap uint8

// Line caps, with the PDF operand values.
const (
	ButtCap       LineCap = 0
	RoundCap      LineCap = 1
	ProjectingCap LineCap = 2
)

// LineJoin is the stroke corner style (ISO 32000-2 8.4.3.4).
type LineJoin uint8

// Line joins, with the PDF operand values.
const (
	MiterJoin LineJoin = 0
	RoundJoin LineJoin = 1
	BevelJoin LineJoin = 2
)

// RenderingIntent is the colour-rendering intent (ISO 32000-2 8.6.5.8).
type RenderingIntent uint8

// Rendering intents. The zero value is RelativeColorimetric, the PDF default.
const (
	RelativeColorimetric RenderingIntent = iota
	AbsoluteColorimetric
	Saturation
	Perceptual
)

var intentNames = [...]string{"RelativeColorimetric", "AbsoluteColorimetric", "Saturation", "Perceptual"}

// String is the PDF name without the slash.
func (i RenderingIntent) String() string {
	if int(i) < len(intentNames) {
		return intentNames[i]
	}
	return intentNames[0]
}

// BlendMode is a PDF blend mode (ISO 32000-2 11.3.5). The zero value is
// Normal; the deprecated name Compatible reads as Normal.
type BlendMode uint8

// Blend modes.
const (
	BlendNormal BlendMode = iota
	BlendMultiply
	BlendScreen
	BlendOverlay
	BlendDarken
	BlendLighten
	BlendColorDodge
	BlendColorBurn
	BlendHardLight
	BlendSoftLight
	BlendDifference
	BlendExclusion
	BlendHue
	BlendSaturation
	BlendColor
	BlendLuminosity
)

var blendNames = [...]string{"Normal", "Multiply", "Screen", "Overlay", "Darken", "Lighten", "ColorDodge",
	"ColorBurn", "HardLight", "SoftLight", "Difference", "Exclusion", "Hue", "Saturation", "Color", "Luminosity"}

// String is the PDF name without the slash.
func (b BlendMode) String() string {
	if int(b) < len(blendNames) {
		return blendNames[b]
	}
	return "Normal"
}

// ParseBlendMode maps a PDF blend-mode name (no slash) to its constant.
// "Compatible" is Normal. ok is false for any other name, which is also
// Normal.
func ParseBlendMode(name string) (BlendMode, bool) {
	for i, n := range blendNames {
		if n == name {
			return BlendMode(i), true
		}
	}
	return BlendNormal, name == "Compatible"
}

// ParseRenderingIntent maps a PDF intent name (no slash) to its constant. ok
// is false for an unknown name, which reads as RelativeColorimetric.
func ParseRenderingIntent(name string) (RenderingIntent, bool) {
	for i, n := range intentNames {
		if n == name {
			return RenderingIntent(i), true
		}
	}
	return RelativeColorimetric, false
}

// State is the graphics state that applies to the paint call it is passed
// with. Build one with [NewState]; the zero value has zero alpha and a
// singular matrix.
//
// A *State given to a [Device] call is valid for that call only. Copy it
// with [State.Clone] to keep it. Everything it points at (patterns, soft
// masks, profiles) is immutable and may be kept.
type State struct {
	// CTM maps the user space of the call's path, glyph run or image to the
	// output space chosen by the caller of the interpreter.
	CTM Matrix

	Fill, Stroke Color

	LineWidth  float64
	Cap        LineCap
	Join       LineJoin
	MiterLimit float64
	// Dash is the dash array, nil for a solid line.
	Dash      []float64
	DashPhase float64
	// Flatness is the flatness tolerance (ISO 32000-2 10.6.2).
	Flatness float64
	Intent   RenderingIntent
	// IntentName is the intent name as the file wrote it when it is none of
	// the four defined ones (ISO 32000-2 8.6.5.8 says to treat it as
	// RelativeColorimetric, which [State.Intent] then holds). It is empty for
	// a defined intent.
	IntentName string

	// FillAlpha and StrokeAlpha are the constant opacities (ca and CA).
	FillAlpha, StrokeAlpha float64
	Blend                  BlendMode
	// SoftMask is the active soft mask, nil for none.
	SoftMask *SoftMask
	// AlphaIsShape is the AIS flag.
	AlphaIsShape bool

	FillOverprint, StrokeOverprint bool
	// OverprintMode is 0 or 1 (OPM).
	OverprintMode int

	// TextKnockout is the TK flag (ISO 32000-2 9.3.8), true by default.
	TextKnockout bool
}

// NewState returns the initial graphics state (ISO 32000-2 8.4.1, Table 52):
// identity matrix, black in DeviceGray, line width 1, butt caps, miter joins
// with limit 10, solid, flatness 1, full opacity, Normal blend, no soft mask,
// no overprint and text knockout on.
func NewState() State {
	return State{
		CTM: Identity, LineWidth: 1, MiterLimit: 10, Flatness: 1,
		FillAlpha: 1, StrokeAlpha: 1, TextKnockout: true,
	}
}

// Clone returns a copy that shares nothing mutable with s.
func (s *State) Clone() State {
	c := *s
	if s.Dash != nil {
		c.Dash = append([]float64(nil), s.Dash...)
	}
	return c
}

// Equal reports whether both states are identical, comparing numbers bit for
// bit and soft masks and patterns by identity.
func (s *State) Equal(o *State) bool {
	if s == o {
		return true
	}
	if !matEq(s.CTM, o.CTM) || !s.Fill.Equal(o.Fill) || !s.Stroke.Equal(o.Stroke) {
		return false
	}
	if !feq(s.LineWidth, o.LineWidth) || s.Cap != o.Cap || s.Join != o.Join || !feq(s.MiterLimit, o.MiterLimit) ||
		!feq(s.DashPhase, o.DashPhase) || !feq(s.Flatness, o.Flatness) || s.Intent != o.Intent || s.IntentName != o.IntentName {
		return false
	}
	if len(s.Dash) != len(o.Dash) {
		return false
	}
	for i := range s.Dash {
		if !feq(s.Dash[i], o.Dash[i]) {
			return false
		}
	}
	return feq(s.FillAlpha, o.FillAlpha) && feq(s.StrokeAlpha, o.StrokeAlpha) && s.Blend == o.Blend &&
		s.SoftMask == o.SoftMask && s.AlphaIsShape == o.AlphaIsShape &&
		s.FillOverprint == o.FillOverprint && s.StrokeOverprint == o.StrokeOverprint &&
		s.OverprintMode == o.OverprintMode && s.TextKnockout == o.TextKnockout
}

func feq(a, b float64) bool { return math.Float64bits(a) == math.Float64bits(b) }

func matEq(a, b Matrix) bool {
	return feq(a.A, b.A) && feq(a.B, b.B) && feq(a.C, b.C) && feq(a.D, b.D) && feq(a.E, b.E) && feq(a.F, b.F)
}
