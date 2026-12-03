package device

// RenderMode is a text rendering mode (ISO 32000-2 9.3.6, Tr operator).
type RenderMode uint8

// Text rendering modes with the Tr operand values.
const (
	TextFill           RenderMode = 0
	TextStroke         RenderMode = 1
	TextFillStroke     RenderMode = 2
	TextInvisible      RenderMode = 3
	TextFillClip       RenderMode = 4
	TextStrokeClip     RenderMode = 5
	TextFillStrokeClip RenderMode = 6
	TextClip           RenderMode = 7
)

// Fills reports whether glyphs are filled in this mode.
func (m RenderMode) Fills() bool { return m == 0 || m == 2 || m == 4 || m == 6 }

// Strokes reports whether glyphs are stroked in this mode.
func (m RenderMode) Strokes() bool { return m == 1 || m == 2 || m == 5 || m == 6 }

// Clips reports whether glyphs are added to the text clip in this mode.
func (m RenderMode) Clips() bool { return m >= 4 && m <= 7 }

// Font identifies a font. A *Font is created once per font per document and
// shared by every run that uses it, so a device may key caches by the
// pointer. It is immutable once handed to a device.
type Font struct {
	// Name is the resource name the content stream used, without the slash
	// ("F1"). It is not unique across pages.
	Name string
	// BaseFont is the font's /BaseFont, without the slash, "" if none.
	BaseFont string
	// Type3 is true for a Type 3 font: its glyphs have no outline and are
	// drawn by procedures delivered through [Device.BeginType3Glyph].
	Type3 bool

	// Subtype is the font dictionary's /Subtype without the slash: Type1,
	// MMType1, TrueType, Type3 or Type0; "" when absent.
	Subtype string
	// Descriptor is the font descriptor (ISO 32000-2 9.8) so a device needs no
	// re-parse of the font dictionary. For a Type 0 font it is the
	// descendant font's. Nil when the font has none (a standard 14 font
	// without one, or a Type 3 font).
	Descriptor *FontDescriptor
}

// FontDescriptor is the data of a font descriptor a device is likely to want
// (ISO 32000-2 9.8.1, Table 120). Zero values mean the entry is absent.
// It is immutable once handed to a device.
type FontDescriptor struct {
	// FontName is /FontName without the slash.
	FontName string
	// Family is /FontFamily, Stretch is /FontStretch without the slash.
	Family, Stretch string
	// Flags is /Flags (Table 121); see the methods for its bits.
	Flags int
	// Weight is /FontWeight (100 to 900), 0 when absent.
	Weight int
	// ItalicAngle, Ascent, Descent, CapHeight, XHeight and StemV are the
	// descriptor's numbers in glyph space units (/1000 em).
	ItalicAngle, Ascent, Descent, CapHeight, XHeight, StemV float64
	// Embedded is true when the descriptor has a /FontFile, /FontFile2 or
	// /FontFile3 stream; Program names which of the three, "" if none.
	Embedded bool
	Program  string
}

// FixedPitch reports flag bit 1.
func (d *FontDescriptor) FixedPitch() bool { return d.Flags&1 != 0 }

// Serif reports flag bit 2.
func (d *FontDescriptor) Serif() bool { return d.Flags&2 != 0 }

// Symbolic reports flag bit 3: the font uses characters outside the standard Latin set.
func (d *FontDescriptor) Symbolic() bool { return d.Flags&4 != 0 }

// Script reports flag bit 4.
func (d *FontDescriptor) Script() bool { return d.Flags&8 != 0 }

// Nonsymbolic reports flag bit 6.
func (d *FontDescriptor) Nonsymbolic() bool { return d.Flags&32 != 0 }

// Italic reports flag bit 7.
func (d *FontDescriptor) Italic() bool { return d.Flags&64 != 0 }

// AllCap reports flag bit 17.
func (d *FontDescriptor) AllCap() bool { return d.Flags&(1<<16) != 0 }

// SmallCap reports flag bit 18.
func (d *FontDescriptor) SmallCap() bool { return d.Flags&(1<<17) != 0 }

// ForceBold reports flag bit 19.
func (d *FontDescriptor) ForceBold() bool { return d.Flags&(1<<18) != 0 }

// Glyph is one shown character.
type Glyph struct {
	// Code is the character code from the string, 1 to 4 bytes read big
	// endian.
	Code uint32
	// GID is the glyph index in the font program; valid when HasGID.
	GID    uint32
	HasGID bool
	// Unicode is the text the glyph stands for (UTF-8), "" when the Unicode
	// chain found none.
	Unicode string

	// X and Y are the glyph origin in text space, in text-space units
	// (already scaled by the font size, horizontal scale, character and word
	// spacing), relative to the start of the run. They do not include the
	// text rise.
	X, Y float64
	// Width is the advance in em (1 = the font size), as the PDF gives it.
	Width float64

	// Outline is the glyph shape in em space (1 unit = the font size, y up),
	// or nil when outlines were not requested or the glyph has none.
	// Outlines are shared between runs and are immutable.
	Outline *Path

	// VX, VY and W1 are, in a vertical run, the position vector and the
	// vertical advance in em (ISO 32000-2 9.7.4.3).
	VX, VY, W1 float64
}

// GlyphRun is one shown string (Tj, or one element of a TJ array).
//
// Glyph i is drawn with the matrix returned by [GlyphRun.GlyphMatrix]
// applied to its em-space outline.
//
// A *GlyphRun given to a [Device] call is valid for that call only.
type GlyphRun struct {
	Font *Font
	// Size is the font size in text space units (Tf).
	Size float64
	Mode RenderMode
	// CharSpacing (Tc), WordSpacing (Tw) and Rise (Ts) are in text space
	// units; HScale is the horizontal scaling as a factor (Tz / 100).
	CharSpacing, WordSpacing, HScale, Rise float64
	// Matrix is the text matrix at the start of the string.
	Matrix Matrix
	// Vertical is true for a vertical writing mode run.
	Vertical bool
	// AdvX and AdvY are the total displacement of the text matrix.
	AdvX, AdvY float64
	// Codes are the string bytes.
	Codes  []byte
	Glyphs []Glyph
}

// GlyphMatrix maps glyph i's em space to the output: the glyph's offset and
// the size, horizontal scale and rise, then the text matrix at the start of
// the run, then ctm. It performs no allocation and evaluates in a fixed order.
func (r *GlyphRun) GlyphMatrix(i int, ctm Matrix) Matrix {
	g := &r.Glyphs[i]
	local := Matrix{
		A: float64(r.Size * r.HScale), D: r.Size,
		E: g.X, F: g.Y + r.Rise,
	}
	return local.Mul(r.Matrix).Mul(ctm)
}

// Type3Glyph announces a Type 3 glyph procedure; see
// [Device.BeginType3Glyph].
type Type3Glyph struct {
	Font *Font
	Code int
	// Name is the glyph name from the font's encoding without the slash, ""
	// if it has none.
	Name string
	// Advance is the width in em.
	Advance float64
	// Unicode is the text the glyph stands for, "" if unknown.
	Unicode string
}
