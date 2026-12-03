package device

// PageBox names a page boundary.
type PageBox string

// String returns the boundary's key in the page dictionary, such as "CropBox".
func (b PageBox) String() string { return string(b) }

// Page boundaries (ISO 32000-2 14.11.2).
const (
	MediaBox PageBox = "MediaBox"
	CropBox  PageBox = "CropBox"
	BleedBox PageBox = "BleedBox"
	TrimBox  PageBox = "TrimBox"
	ArtBox   PageBox = "ArtBox"
)

// Page describes the page being interpreted and the output space.
type Page struct {
	// Box is the selected boundary in default user space; BoxName says which
	// one it is.
	Box     Rect
	BoxName PageBox
	// Rotate is the effective /Rotate: 0, 90, 180 or 270.
	Rotate int
	// UserUnit is the /UserUnit applied, 1 by default; Scale is the total
	// scale from default user space units to output units.
	UserUnit, Scale float64
	// Width and Height are the output size.
	Width, Height float64
	// Base maps default user space to the output space (y grows downward).
	Base Matrix
}

// Annotation describes an annotation whose appearance follows.
type Annotation struct {
	// Subtype is the annotation subtype without the slash.
	Subtype string
	// Rect is the annotation rectangle in default user space (for a
	// generated appearance, the rectangle the appearance was fitted to).
	Rect  Rect
	Flags int
	// Generated is true when the library built the appearance because the
	// file stored none.
	Generated bool

	// The fields below are the annotation dictionary's identity, read from
	// the file so a device does not have to re-parse it. A zero value means
	// the entry is absent.
	//
	// Name is /NM, the annotation's unique name on the page (a text string).
	Name string
	// Contents is /Contents, the text or alternate description (a text string).
	Contents string
	// Title is /T, the author or title of a markup annotation (a text string).
	Title string
	// State is /AS, the appearance state of a button or check box, without the slash.
	State string
	// Object is the object number of the annotation dictionary, 0 when it is
	// a direct object or the annotation was made up by the library.
	Object int
}

// MarkedContent is a marked-content sequence (BMC or BDC).
type MarkedContent struct {
	// Tag is the tag name without the slash.
	Tag string
	// Props is the property list in the canonical object form of the text
	// format, resolved when it named a Properties resource; "" when none.
	Props string

	// The fields below are read from the property list so a tagging or
	// accessibility device does not have to parse Props (ISO 32000-2 14.6,
	// 14.9.4). A zero value means the entry is absent.
	//
	// MCID is the marked-content identifier (/MCID); HasMCID tells 0 from absent.
	MCID    int
	HasMCID bool
	// Lang is /Lang, ActualText is /ActualText, Alt is /Alt and Expansion is
	// /E, all text strings decoded to UTF-8.
	Lang, ActualText, Alt, Expansion string
	// Group is, for an /OC sequence, the name of the optional content group
	// (the names of the groups of a membership dictionary, joined by ", ").
	Group string
}

// Device receives what a page draws. The interpreter calls it in content
// order; every Begin has a matching End, and every Clip or ClipText has a
// matching PopClip.
//
// All arguments are valid only for the duration of the call (see the type
// docs of [Path], [State] and [GlyphRun]); the pointed-to fonts, images,
// patterns, shadings, soft masks and profiles are immutable and may be kept.
// A device must not modify anything it is given.
//
// Paths are in user space with the full matrix in State.CTM, so a device
// strokes correctly under non-uniform scale. Colours are in a final space.
// Transparency (alpha, blend mode, soft mask) arrives through State.
//
// Embed [Base] in a device to implement every method as a no-op and keep
// compiling when callbacks are added. Fill-and-stroke is an optional extra,
// see [FillStroker].
type Device interface {
	// BeginPage and EndPage bracket a page.
	BeginPage(p *Page)
	EndPage()

	// FillPath fills path with st.Fill.
	FillPath(path *Path, rule FillRule, st *State)
	// StrokePath strokes path with st.Stroke and the line parameters.
	StrokePath(path *Path, st *State)

	// Clip intersects the clip with path; PopClip undoes the most recent
	// Clip or ClipText.
	Clip(path *Path, rule FillRule, st *State)
	// ClipText intersects the clip with the glyphs of runs, which were shown
	// in clipping render modes since the last BT (ISO 32000-2 9.3.6).
	ClipText(runs []*GlyphRun, st *State)
	PopClip()

	// ShowText draws one shown string. Invisible (mode 3) and clip-only
	// (mode 7) runs are delivered too: Mode says what to do. Glyph.Outline
	// is set when outlines were requested.
	ShowText(run *GlyphRun, st *State)
	// BeginType3Glyph and EndType3Glyph bracket the content of a Type 3
	// glyph procedure, delivered after the ShowText of its run. st.CTM
	// already includes the font matrix and the text space.
	BeginType3Glyph(g *Type3Glyph, st *State)
	EndType3Glyph()

	// DrawImage paints an image into the unit square of st.CTM.
	DrawImage(img *Image, st *State)
	// PaintShading paints a shading over the current clip (the sh operator).
	PaintShading(sh *Shading, st *State)

	// BeginGroup opens a transparency group. st is the state where the
	// group is painted: its FillAlpha, Blend and SoftMask apply to the
	// composited group, and content inside starts from fresh values of
	// those.
	BeginGroup(g *Group, st *State)
	EndGroup()

	BeginMarkedContent(mc *MarkedContent)
	EndMarkedContent()

	// BeginAnnotation and EndAnnotation bracket an annotation's appearance.
	BeginAnnotation(a *Annotation)
	EndAnnotation()
}

// FillStroker is an optional interface for a [Device]. The B, B*, b and b*
// operators fill and stroke one path as a single knockout group (ISO 32000-2
// 11.7.4.4); a device that wants the pair as one call implements this. One
// that does not sees a FillPath followed by a StrokePath, which is what
// [FillStroke] delivers.
type FillStroker interface {
	FillStrokePath(path *Path, rule FillRule, st *State)
}

// FillStroke delivers a combined fill and stroke to dev: through
// [FillStroker] when dev has it, else as FillPath then StrokePath. The
// interpreter and every replayer call it.
func FillStroke(dev Device, path *Path, rule FillRule, st *State) {
	if fs, ok := dev.(FillStroker); ok {
		fs.FillStrokePath(path, rule, st)
		return
	}
	dev.FillPath(path, rule, st)
	dev.StrokePath(path, st)
}

// StateNoter is an optional interface for a [Device]. The interpreter calls
// [NoteState] where a graphics state is in force but nothing is drawn with it
// yet: on entering a form XObject or transparency group it then may not
// report. Display lists keep these notes, so a text snapshot shows the state
// the way an independent writer does; a device that does not care ignores
// them.
type StateNoter interface {
	NoteState(st *State)
}

// NoteState delivers a state note to dev if it implements [StateNoter].
func NoteState(dev Device, st *State) {
	if n, ok := dev.(StateNoter); ok {
		n.NoteState(st)
	}
}

// EncodedPreferrer is an optional interface for a [Device]. When
// PreferEncoded returns true, the interpreter hands over DCT, JPEG 2000 and
// JBIG2 images undecoded (kind [ImageEncoded], with [Image.Encoding])
// instead of calling a registered decoder.
type EncodedPreferrer interface {
	PreferEncoded() bool
}

// Base implements [Device] with no-ops. Embed it by value or pointer and
// override what the device cares about:
//
//	type pathCounter struct {
//		device.Base
//		n int
//	}
//
//	func (c *pathCounter) FillPath(*device.Path, device.FillRule, *device.State) { c.n++ }
//
// Callbacks added to Device later get a no-op here, so such devices keep
// compiling.
type Base struct{}

var _ Device = Base{}

// BeginPage does nothing.
func (Base) BeginPage(*Page) {}

// EndPage does nothing.
func (Base) EndPage() {}

// FillPath does nothing.
func (Base) FillPath(*Path, FillRule, *State) {}

// StrokePath does nothing.
func (Base) StrokePath(*Path, *State) {}

// Clip does nothing.
func (Base) Clip(*Path, FillRule, *State) {}

// ClipText does nothing.
func (Base) ClipText([]*GlyphRun, *State) {}

// PopClip does nothing.
func (Base) PopClip() {}

// ShowText does nothing.
func (Base) ShowText(*GlyphRun, *State) {}

// BeginType3Glyph does nothing.
func (Base) BeginType3Glyph(*Type3Glyph, *State) {}

// EndType3Glyph does nothing.
func (Base) EndType3Glyph() {}

// DrawImage does nothing.
func (Base) DrawImage(*Image, *State) {}

// PaintShading does nothing.
func (Base) PaintShading(*Shading, *State) {}

// BeginGroup does nothing.
func (Base) BeginGroup(*Group, *State) {}

// EndGroup does nothing.
func (Base) EndGroup() {}

// BeginMarkedContent does nothing.
func (Base) BeginMarkedContent(*MarkedContent) {}

// EndMarkedContent does nothing.
func (Base) EndMarkedContent() {}

// BeginAnnotation does nothing.
func (Base) BeginAnnotation(*Annotation) {}

// EndAnnotation does nothing.
func (Base) EndAnnotation() {}
