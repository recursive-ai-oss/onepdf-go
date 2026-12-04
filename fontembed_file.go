package onepdf

import (
	"fmt"
	"math"

	"recursiveai.org/go/onepdf/internal/cff"
	"recursiveai.org/go/onepdf/internal/truetype"
)

// FontKind is the format of a font program read by [OpenFontFile].
type FontKind int

// The program formats a [FontFile] reads.
const (
	// FontTrueType is an sfnt with glyf outlines.
	FontTrueType FontKind = iota + 1
	// FontOpenTypeCFF is an sfnt whose outlines are a CFF table.
	FontOpenTypeCFF
	// FontCFF is a bare Compact Font Format program.
	FontCFF
)

// String returns "TrueType", "OpenTypeCff" or "Cff".
func (k FontKind) String() string {
	switch k {
	case FontTrueType:
		return "TrueType"
	case FontOpenTypeCFF:
		return "OpenTypeCff"
	case FontCFF:
		return "Cff"
	}
	return "unknown"
}

// EmbeddingRights is what a font's OS/2 fsType field permits.
type EmbeddingRights int

// The embedding permissions of OpenType OS/2 fsType.
const (
	// RightsInstallable: the font may be embedded and used permanently.
	RightsInstallable EmbeddingRights = iota
	// RightsRestricted: the font must not be embedded (fsType bit 1).
	RightsRestricted
	// RightsPreviewAndPrint: embedding is allowed for viewing and printing only.
	RightsPreviewAndPrint
	// RightsEditable: embedding is allowed and the document may be edited.
	RightsEditable
	// RightsBitmapOnly: only bitmap embedding is allowed (fsType bit 9), so no outlines.
	RightsBitmapOnly
)

// String returns the name of the permission.
func (r EmbeddingRights) String() string {
	switch r {
	case RightsInstallable:
		return "Installable"
	case RightsRestricted:
		return "Restricted"
	case RightsPreviewAndPrint:
		return "PreviewAndPrint"
	case RightsEditable:
		return "Editable"
	case RightsBitmapOnly:
		return "BitmapOnly"
	}
	return "unknown"
}

// A FontFile is a font program read for embedding: TrueType, OpenType with
// TrueType or CFF outlines, or bare CFF. It is immutable and safe for
// concurrent use once opened.
type FontFile struct {
	data []byte
	kind FontKind
	tt   *truetype.Font // nil for bare CFF
	cff  *cff.Font      // CFF table of an OpenType font, or the bare program
	face int
	upem int
}

// OpenFontFile reads a font program. A collection (TTC) is read at face,
// the index of the font in it; every other format has only face 0. The
// bytes are kept, not copied: the caller must not change them afterwards.
//
// A damaged program, or a face index past the collection, returns an error
// matching [ErrFormat]; a negative face is [ErrArgument].
func OpenFontFile(data []byte, face int) (*FontFile, error) {
	if face < 0 {
		return nil, argErr("font face index %d is negative", face)
	}
	if len(data) > maxFontProgram {
		return nil, limitErr("font program size", maxFontProgram)
	}
	f := &FontFile{data: data, face: face}
	if len(data) >= 4 && data[0] == 1 && data[1] == 0 && string(data[:4]) != "\x00\x01\x00\x00" {
		c, err := cff.Parse(data)
		if err != nil {
			return nil, fmt.Errorf("%w: font program: %v", ErrFormat, err)
		}
		f.kind, f.cff, f.upem = FontCFF, c, 1000
		if face != 0 {
			return nil, fmt.Errorf("%w: font face %d of a single font", ErrFormat, face)
		}
		if c.Matrix[0] > 0 {
			f.upem = int(1/c.Matrix[0] + 0.5)
		}
		return f, nil
	}
	t, err := truetype.ParseFace(data, face)
	if err != nil {
		return nil, fmt.Errorf("%w: font program: %v", ErrFormat, err)
	}
	f.tt, f.upem = t, t.UnitsPerEm
	if t.IsCFF {
		f.kind, f.cff = FontOpenTypeCFF, t.CFF
	} else {
		f.kind = FontTrueType
	}
	return f, nil
}

// Kind returns the program format.
func (f *FontFile) Kind() FontKind { return f.kind }

// Data returns the font file as it was given.
func (f *FontFile) Data() []byte { return f.data }

// Face returns the collection index the font was opened at.
func (f *FontFile) Face() int { return f.face }

// GlyphCount returns the number of glyphs, .notdef included.
func (f *FontFile) GlyphCount() int {
	if f.tt != nil {
		return f.tt.NumGlyphs
	}
	return f.cff.NumGlyphs
}

// UnitsPerEm returns the size of the em square in font units (1000 for CFF
// programs without a FontMatrix).
func (f *FontFile) UnitsPerEm() int { return f.upem }

// FsType returns the OS/2 embedding flags, 0 when the font has none (bare
// CFF has no OS/2 table).
func (f *FontFile) FsType() int {
	if f.tt == nil {
		return 0
	}
	return f.tt.FsType()
}

// EmbeddingRights returns the permission fsType gives. Bits 1 to 3 of the
// OS/2 table are meant to be exclusive, and the OpenType specification
// says Restricted License embedding takes effect only when bit 1 is the one
// bit set there. When several are set, the least restrictive permission
// wins (the rule OS/2 versions 0 to 2 state, and what the specification says
// applications may assume): 0x0006 is [RightsPreviewAndPrint], 0x000C and
// 0x000E are [RightsEditable]. Bit 0 is reserved and ignored. Bit 9 (bitmaps
// only) gives [RightsBitmapOnly] unless bit 1 stands alone.
func (f *FontFile) EmbeddingRights() EmbeddingRights {
	v := f.FsType()
	use := v & 0x000E
	switch {
	case use == 0x0002:
		return RightsRestricted
	case v&0x0200 != 0:
		return RightsBitmapOnly
	case use&0x0008 != 0:
		return RightsEditable
	case use&0x0004 != 0:
		return RightsPreviewAndPrint
	}
	return RightsInstallable
}

// AllowsEmbedding reports whether fsType lets the font be embedded at all:
// it is false for [RightsRestricted] and [RightsBitmapOnly].
func (f *FontFile) AllowsEmbedding() bool {
	r := f.EmbeddingRights()
	return r != RightsRestricted && r != RightsBitmapOnly
}

// AllowsSubsetting reports whether fsType leaves bit 8 (no subsetting) clear.
func (f *FontFile) AllowsSubsetting() bool { return f.FsType()&0x0100 == 0 }

// PostScriptName returns the PostScript name (name ID 6, or the CFF font
// name), "" if the font has none.
func (f *FontFile) PostScriptName() string {
	if f.tt != nil {
		if n := f.tt.PostScriptName(); n != "" {
			return n
		}
	}
	if f.cff != nil {
		return f.cff.Name
	}
	return ""
}

// HasGlyphNames reports whether glyphs have names (a post table with names,
// or a CFF charset of a font that is not CID-keyed).
func (f *FontFile) HasGlyphNames() bool {
	if f.kind == FontTrueType {
		return f.tt.HasGlyphNames()
	}
	return !f.cff.IsCID
}

// HasUnicodeCmap reports whether the font has a Unicode character map.
func (f *FontFile) HasUnicodeCmap() bool { return f.tt != nil && f.tt.UnicodeCMap() != nil }

// HasSymbolicCmap reports whether the font has a (3,0) character map.
func (f *FontFile) HasSymbolicCmap() bool { return f.tt != nil && f.tt.FindCMap(3, 0) != nil }

// GlyphForUnicode returns the glyph the Unicode character map gives a code
// point, 0 when there is none (or no character map).
func (f *FontFile) GlyphForUnicode(cp int) int {
	if f.tt == nil || cp < 0 {
		return 0
	}
	if c := f.tt.UnicodeCMap(); c != nil {
		return f.clampGlyph(c.Lookup(uint32(cp)))
	}
	return 0
}

// GlyphForName returns the glyph with a glyph name, 0 when there is none.
func (f *FontFile) GlyphForName(name string) int {
	var g int
	var ok bool
	switch {
	case f.kind == FontTrueType:
		g, ok = f.tt.GIDByName(name)
	case !f.cff.IsCID:
		g, ok = f.cff.GIDByName(name)
	}
	if !ok {
		return 0
	}
	return f.clampGlyph(g)
}

// GlyphForSymbolicCode returns the glyph a (3,0) character map gives a
// one-byte code, also trying the 0xF000, 0xF100 and 0xF200 offsets symbol
// fonts use (ISO 32000-2 9.6.5.4); 0 when none.
func (f *FontFile) GlyphForSymbolicCode(code int) int {
	if f.tt == nil || code < 0 || code > 0xFF {
		return 0
	}
	c := f.tt.FindCMap(3, 0)
	if c == nil {
		return 0
	}
	for _, base := range [...]int{0, 0xF000, 0xF100, 0xF200} {
		if g := c.Lookup(uint32(base + code)); g != 0 {
			return f.clampGlyph(g)
		}
	}
	return 0
}

func (f *FontFile) clampGlyph(g int) int {
	if g < 0 || g >= f.GlyphCount() {
		return 0
	}
	return g
}

// GlyphName returns the name of a glyph, "" when unnamed or out of range;
// glyph 0 is ".notdef".
func (f *FontFile) GlyphName(gid int) string {
	if gid < 0 || gid >= f.GlyphCount() {
		return ""
	}
	if gid == 0 {
		return ".notdef"
	}
	if f.kind == FontTrueType {
		return f.tt.GlyphName(gid)
	}
	return f.cff.GlyphName(gid)
}

// AdvanceWidth returns the advance of a glyph in thousandths of an em. A
// glyph the font does not have is an error matching [ErrArgument].
func (f *FontFile) AdvanceWidth(gid int) (float64, error) {
	w, ok := f.TryAdvanceWidth(gid)
	if !ok {
		return 0, argErr("glyph %d is not in the font (it has %d)", gid, f.GlyphCount())
	}
	return w, nil
}

// advanceThousandths is the advance of a glyph in whole thousandths of an em:
// round(units * 1000 / unitsPerEm), halves rounded up. It is what /W holds.
func (f *FontFile) advanceThousandths(gid int) (int, bool) {
	if gid < 0 || gid >= f.GlyphCount() {
		return 0, false
	}
	if f.tt != nil {
		if u, ok := f.tt.AdvanceUnits(gid); ok && f.upem > 0 {
			return (2*u*1000 + f.upem) / (2 * f.upem), true
		}
	}
	if f.cff != nil {
		if g, err := f.cff.Outline(gid); err == nil {
			return int(math.Floor(float64(g.Width*1000) + 0.5)), true
		}
	}
	return 0, false
}

// TryAdvanceWidth is [FontFile.AdvanceWidth] without the error: it returns
// 0 and false for a glyph the font does not have.
func (f *FontFile) TryAdvanceWidth(gid int) (float64, bool) {
	if gid < 0 || gid >= f.GlyphCount() {
		return 0, false
	}
	if f.tt != nil {
		if u, ok := f.tt.AdvanceUnits(gid); ok {
			return float64(u) * 1000 / float64(f.upem), true
		}
	}
	if f.cff != nil {
		if g, err := f.cff.Outline(gid); err == nil {
			return g.Width * 1000, true
		}
	}
	return 0, false
}

// Ascent is the distance from the baseline to the top of the line in em, from
// the horizontal header (OpenType hhea). A program without one, such as bare
// CFF, gets 0.9.
func (f *FontFile) Ascent() float64 {
	if f.tt != nil {
		if h := f.tt.Table("hhea"); len(h) >= 8 && f.upem > 0 {
			return float64(int16(int(h[4])<<8|int(h[5]))) / float64(f.upem)
		}
	}
	return 0.9
}

// Descent is the distance from the baseline to the bottom of the line in em,
// zero or negative, from hhea; -0.2 when the program has none.
func (f *FontFile) Descent() float64 {
	if f.tt != nil {
		if h := f.tt.Table("hhea"); len(h) >= 8 && f.upem > 0 {
			d := float64(int16(int(h[6])<<8|int(h[7]))) / float64(f.upem)
			if d > 0 {
				d = -d
			}
			return d
		}
	}
	return -0.2
}
