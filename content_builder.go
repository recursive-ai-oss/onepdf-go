package onepdf

import (
	"math"
	"strconv"

	"recursiveai.org/go/onepdf/device"
)

// builderHost is what a content builder needs from the document or streaming
// writer it draws into.
type builderHost interface {
	// hostOwner identifies the host: the *Document or *DocumentWriter that
	// fonts, images and forms must have been made by.
	hostOwner() any
	// hostAddObject stores a new indirect object (a shading, a profile).
	hostAddObject(Object) (Ref, error)
	// hostNote records a diagnostic.
	hostNote(msg string)
	// hostTaken reports whether name is already a resource of that kind in
	// the resource dictionary the content will join.
	hostTaken(kind, name string) bool
}

// resEntry is one resource a builder named.
type resEntry struct {
	name string
	obj  Object // a Ref, or a direct dictionary or array
	key  string // identity for resources that are compared by value
}

// builderResources is what a builder names in its content, by kind.
type builderResources struct {
	kinds map[string][]resEntry
	count map[string]int
}

var resPrefix = map[string]string{
	"Font": "OpF", "XObject": "OpFm", "ExtGState": "OpGs", "Shading": "OpSh", "ColorSpace": "OpCs",
}

// ContentBuilder is a drawing surface: paths, colours, graphics state,
// images, forms, gradients, text and marked content, written as a content
// stream. PageContent and FormContent embed it; the streaming writer's
// pages do too.
//
// A builder collects its operators and writes them only when it is
// committed, so a builder that is closed first leaves its target as it was.
//
// Coordinates are those of the page's default user space: the origin is the
// lower left corner of the MediaBox as stored, y points up and one unit is
// 1/72 inch (times /UserUnit). /Rotate and the CropBox are not applied to
// what is drawn. Numbers are written rounded to four decimals.
//
// The first call that fails records its error and every later call does
// nothing: check Err, or the error Commit returns. A value that is not a
// finite number, or that belongs to another document, is ErrArgument; a call
// the builder's state forbids (a restore with nothing saved, a closed
// builder) is ErrNotEditable.
type ContentBuilder struct {
	host builderHost
	w    contentWriter
	err  error
	done bool // committed or closed

	qDepth  int   // Save calls not yet matched by Restore
	mcDepth []int // for each open marked-content sequence, the qDepth it began at
	inPath  bool
	stack   []textState

	ts  textState
	res builderResources

	gsKeys map[string]string // graphics-state parameters seen, by key, to the resource name

	runBuf []byte // the codes of the run ShowGlyphRun is writing, kept between calls

	fontSeen CreatedFont // the font SetFont looked up last, and its resource name
	fontName string
}

// textState is the part of the graphics state the text methods track, so a
// Restore brings it back with the PDF state.
type textState struct {
	font     CreatedFont
	size     float64
	charSp   float64
	wordSp   float64
	renderMd TextRenderMode
	// fill and stroke are the RGB colours last set, so that setting the same one again
	// writes nothing.
	fill, stroke knownColour
	// width and cap are the line width and cap last set.
	width, cap knownNumber
	// solid is set when the last dash pattern written was the empty one and an ExtGState
	// has not been used since, so setting it again writes nothing.
	solid bool
}

// knownNumber is a graphics-state number the stream has set and not replaced since.
type knownNumber struct {
	v   float64
	set bool
}

// knownColour is a DeviceRGB colour the stream has set and not replaced since.
type knownColour struct {
	rgb [3]float64
	set bool
}

func newContentBuilder(h builderHost) *ContentBuilder {
	return &ContentBuilder{host: h, res: builderResources{kinds: map[string][]resEntry{}, count: map[string]int{}}, gsKeys: map[string]string{}}
}

// Err returns the first error a call recorded, or nil.
func (b *ContentBuilder) Err() error { return b.err }

// IsClosed reports whether the builder was committed or closed; a closed
// builder takes no more calls.
func (b *ContentBuilder) IsClosed() bool { return b.done }

// Close discards what was drawn and closes the builder; the target is left as
// it was. It does nothing after Commit. A closed builder takes no more calls.
func (b *ContentBuilder) Close() { b.done = true }

// Document returns the document the builder draws into, or nil for a
// streaming writer's builder.
func (b *ContentBuilder) Document() *Document {
	d, _ := b.host.hostOwner().(*Document)
	return d
}

// fail records err unless an earlier call failed. It reports false.
func (b *ContentBuilder) fail(err error) bool {
	if b.err == nil {
		b.err = err
	}
	return false
}

// ok says whether a drawing call may go ahead: no earlier failure, not closed.
func (b *ContentBuilder) ok() bool {
	if b.err != nil {
		return false
	}
	if b.done {
		return b.fail(builderErr("the content builder is closed"))
	}
	return true
}

// okNums is ok plus a check that every number is finite.
func (b *ContentBuilder) okNums(v ...float64) bool {
	if !b.ok() {
		return false
	}
	if !contentFinite(v...) {
		return b.fail(argErr("a coordinate or size is not a finite number"))
	}
	return true
}

// ---- resources ----------------------------------------------------------------------------------------

// resource names obj in the builder's resources of the given kind and returns
// the name. The same reference, or the same key, gets the same name.
func (b *ContentBuilder) resource(kind string, obj Object, key string) string {
	list := b.res.kinds[kind]
	for _, e := range list {
		if key != "" && e.key == key {
			return e.name
		}
		if r, ok := obj.(Ref); ok {
			if er, ok := e.obj.(Ref); ok && er == r {
				return e.name
			}
		}
	}
	for {
		b.res.count[kind]++
		name := resPrefix[kind] + strconv.Itoa(b.res.count[kind])
		if !b.host.hostTaken(kind, name) {
			b.res.kinds[kind] = append(list, resEntry{name: name, obj: obj, key: key})
			return name
		}
	}
}

// ---- paths --------------------------------------------------------------------------------------------

// MoveTo begins a new subpath at (x, y).
func (b *ContentBuilder) MoveTo(x, y float64) {
	if b.okNums(x, y) {
		b.w.nums(x, y)
		b.w.op("m")
		b.inPath = true
	}
}

// LineTo adds a straight line to (x, y).
func (b *ContentBuilder) LineTo(x, y float64) {
	if b.okNums(x, y) {
		b.w.nums(x, y)
		b.w.op("l")
		b.inPath = true
	}
}

// CurveTo adds a cubic Bézier curve to (x3, y3) with control points (x1, y1)
// and (x2, y2).
func (b *ContentBuilder) CurveTo(x1, y1, x2, y2, x3, y3 float64) {
	if b.okNums(x1, y1, x2, y2, x3, y3) {
		b.w.nums(x1, y1, x2, y2, x3, y3)
		b.w.op("c")
		b.inPath = true
	}
}

// ClosePath closes the current subpath with a straight line to its start.
func (b *ContentBuilder) ClosePath() {
	if b.ok() {
		b.w.op("h")
	}
}

// Rectangle adds a closed rectangle with its lower left corner at (x, y). A
// negative width or height extends it to the left or down.
func (b *ContentBuilder) Rectangle(x, y, width, height float64) {
	if b.okNums(x, y, width, height) {
		b.w.nums(x, y, width, height)
		b.w.op("re")
		b.inPath = true
	}
}

// ellipseK is the Bézier control distance for a quarter circle, 4/3 (√2 − 1).
const ellipseK = 0.5522847498307936

// Ellipse adds a closed ellipse inscribed in the rectangle at (x, y) of the
// given size, as four Bézier curves starting at its rightmost point and
// going counter-clockwise.
func (b *ContentBuilder) Ellipse(x, y, width, height float64) {
	if !b.okNums(x, y, width, height) {
		return
	}
	rx, ry := contentHalf(width), contentHalf(height)
	cx, cy := x+rx, y+ry
	kx, ky := float64(rx*ellipseK), float64(ry*ellipseK)
	b.w.nums(cx+rx, cy)
	b.w.op("m")
	b.w.nums(cx+rx, cy+ky, cx+kx, cy+ry, cx, cy+ry)
	b.w.op("c")
	b.w.nums(cx-kx, cy+ry, cx-rx, cy+ky, cx-rx, cy)
	b.w.op("c")
	b.w.nums(cx-rx, cy-ky, cx-kx, cy-ry, cx, cy-ry)
	b.w.op("c")
	b.w.nums(cx+kx, cy-ry, cx+rx, cy-ky, cx+rx, cy)
	b.w.op("c")
	b.w.op("h")
	b.inPath = true
}

// Fill fills the current path with the fill colour by the given rule
// (device.NonZero, the nonzero winding rule, or device.EvenOdd; ISO 32000-2
// 8.5.3.3.2) and ends it. The zero rule is the nonzero one.
func (b *ContentBuilder) Fill(rule device.FillRule) { b.paint(ruleOp(rule, "f", "f*")) }

// Stroke strokes the current path with the stroke colour and line settings
// and ends it.
func (b *ContentBuilder) Stroke() { b.paint("S") }

// FillStroke fills the current path by the given rule, strokes it and ends it.
// The two paint as one knockout group (ISO 32000-2 11.7.4.4).
func (b *ContentBuilder) FillStroke(rule device.FillRule) { b.paint(ruleOp(rule, "B", "B*")) }

// Clip intersects the clipping region with the current path by the given rule.
// The path ends without painting; the clip lasts until the matching Restore.
func (b *ContentBuilder) Clip(rule device.FillRule) { b.paint(ruleOp(rule, "W n", "W* n")) }

// ruleOp picks the operator for a fill rule.
func ruleOp(rule device.FillRule, nonzero, evenOdd string) string {
	if rule == device.EvenOdd {
		return evenOdd
	}
	return nonzero
}

// EndPath ends the current path without painting it.
func (b *ContentBuilder) EndPath() { b.paint("n") }

func (b *ContentBuilder) paint(op string) {
	if b.ok() {
		b.w.op(op)
		b.inPath = false
	}
}

// ---- graphics state -----------------------------------------------------------------------------------

// SetLineWidth sets the stroke width. A negative width is ErrArgument.
func (b *ContentBuilder) SetLineWidth(w float64) {
	if !b.okNums(w) {
		return
	}
	if w < 0 {
		b.fail(argErr("a line width cannot be negative"))
		return
	}
	if b.ts.width.set && b.ts.width.v == w {
		return
	}
	b.ts.width = knownNumber{v: w, set: true}
	b.w.num(w)
	b.w.op("w")
}

// LineCap is the shape at the ends of open subpaths (ISO 32000-2 8.4.3.3). It
// is the device package's type; the constants keep the PDF's names.
type LineCap = device.LineCap

// The line caps.
const (
	CapButt   = device.ButtCap
	CapRound  = device.RoundCap
	CapSquare = device.ProjectingCap
)

// LineJoin is the shape at the corners of a stroked path (ISO 32000-2
// 8.4.3.4). It is the device package's type; the constants keep the PDF's names.
type LineJoin = device.LineJoin

// The line joins.
const (
	JoinMiter = device.MiterJoin
	JoinRound = device.RoundJoin
	JoinBevel = device.BevelJoin
)

// SetLineCap sets the line cap.
func (b *ContentBuilder) SetLineCap(c LineCap) {
	if !b.ok() {
		return
	}
	if c < CapButt || c > CapSquare {
		b.fail(argErr("unknown line cap %d", c))
		return
	}
	if b.ts.cap.set && b.ts.cap.v == float64(c) {
		return
	}
	b.ts.cap = knownNumber{v: float64(c), set: true}
	b.w.num(float64(c))
	b.w.op("J")
}

// SetLineJoin sets the line join.
func (b *ContentBuilder) SetLineJoin(j LineJoin) {
	if !b.ok() {
		return
	}
	if j < JoinMiter || j > JoinBevel {
		b.fail(argErr("unknown line join %d", j))
		return
	}
	b.w.num(float64(j))
	b.w.op("j")
}

// SetMiterLimit sets the miter limit, which must be at least 1.
func (b *ContentBuilder) SetMiterLimit(limit float64) {
	if !b.okNums(limit) {
		return
	}
	if limit < 1 {
		b.fail(argErr("a miter limit is at least 1"))
		return
	}
	b.w.num(limit)
	b.w.op("M")
}

// SetDash sets the dash pattern: alternating dash and gap lengths, starting
// phase units in. No lengths gives a solid line. Lengths cannot be negative
// and cannot all be zero.
func (b *ContentBuilder) SetDash(lengths []float64, phase float64) {
	if !b.okNums(lengths...) || !b.okNums(phase) {
		return
	}
	var sum float64
	for _, l := range lengths {
		if l < 0 {
			b.fail(argErr("a dash length cannot be negative"))
			return
		}
		sum += l
	}
	if len(lengths) > 0 && sum == 0 {
		b.fail(argErr("a dash pattern cannot be all zeros"))
		return
	}
	if len(lengths) == 0 && phase == 0 {
		if b.ts.solid {
			return
		}
		b.ts.solid = true
	} else {
		b.ts.solid = false
	}
	b.w.raw("[")
	for i, l := range lengths {
		if i > 0 {
			b.w.raw(" ")
		}
		b.w.buf = contentNumber(b.w.buf, l)
	}
	b.w.raw("] ")
	b.w.num(phase)
	b.w.op("d")
}

// Save pushes the graphics state (q). Every Save needs a Restore; Commit
// closes the ones left open.
func (b *ContentBuilder) Save() {
	if !b.ok() {
		return
	}
	b.w.op("q")
	b.qDepth++
	b.stack = append(b.stack, b.ts)
}

// Restore pops the graphics state (Q). With nothing saved, or inside a
// marked-content sequence begun after the matching Save, it is ErrNotEditable.
func (b *ContentBuilder) Restore() {
	if !b.ok() {
		return
	}
	if b.qDepth == 0 {
		b.fail(builderErr("Restore without a matching Save"))
		return
	}
	if n := len(b.mcDepth); n > 0 && b.mcDepth[n-1] >= b.qDepth {
		b.fail(builderErr("Restore inside a marked-content sequence begun after the Save"))
		return
	}
	b.w.op("Q")
	b.qDepth--
	b.ts = b.stack[len(b.stack)-1]
	b.stack = b.stack[:len(b.stack)-1]
}

// Transform multiplies the current transformation matrix by m (ISO 32000-2
// 8.3.4): later coordinates are mapped through it first. The matrix must be
// finite.
func (b *ContentBuilder) Transform(m device.Matrix) {
	if b.okNums(m.A, m.B, m.C, m.D, m.E, m.F) {
		b.w.nums(m.A, m.B, m.C, m.D, m.E, m.F)
		b.w.op("cm")
	}
}

// Translate moves the origin by (tx, ty).
func (b *ContentBuilder) Translate(tx, ty float64) {
	b.Transform(device.Matrix{A: 1, D: 1, E: tx, F: ty})
}

// Scale scales by (sx, sy) about the origin.
func (b *ContentBuilder) Scale(sx, sy float64) { b.Transform(device.Matrix{A: sx, D: sy}) }

// Rotate turns later coordinates counter-clockwise by degrees about the
// origin. Multiples of 90 are exact.
func (b *ContentBuilder) Rotate(degrees float64) {
	if !b.okNums(degrees) {
		return
	}
	s, c := rotationSinCos(degrees)
	b.Transform(device.Matrix{A: c, B: s, C: -s, D: c})
}

// rotationSinCos returns sine and cosine of an angle in degrees, exact for
// multiples of 90.
func rotationSinCos(degrees float64) (s, c float64) {
	r := math.Mod(degrees, 360)
	if r < 0 {
		r += 360
	}
	switch r {
	case 0:
		return 0, 1
	case 90:
		return 1, 0
	case 180:
		return 0, -1
	case 270:
		return -1, 0
	}
	return math.Sin(r * math.Pi / 180), math.Cos(r * math.Pi / 180)
}

// ---- colour -------------------------------------------------------------------------------------------

func clamp01c(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

// SetFillGray sets the fill colour in DeviceGray; components are clamped to 0..1.
func (b *ContentBuilder) SetFillGray(g float64) { b.colour("g", g) }

// SetFillRGB sets the fill colour in DeviceRGB; components are clamped to 0..1.
func (b *ContentBuilder) SetFillRGB(r, g, bl float64) { b.colour("rg", r, g, bl) }

// SetFillCMYK sets the fill colour in DeviceCMYK; components are clamped to 0..1.
func (b *ContentBuilder) SetFillCMYK(c, m, y, k float64) { b.colour("k", c, m, y, k) }

// SetStrokeGray sets the stroke colour in DeviceGray.
func (b *ContentBuilder) SetStrokeGray(g float64) { b.colour("G", g) }

// SetStrokeRGB sets the stroke colour in DeviceRGB.
func (b *ContentBuilder) SetStrokeRGB(r, g, bl float64) { b.colour("RG", r, g, bl) }

// SetStrokeCMYK sets the stroke colour in DeviceCMYK.
func (b *ContentBuilder) SetStrokeCMYK(c, m, y, k float64) { b.colour("K", c, m, y, k) }

func (b *ContentBuilder) colour(op string, v ...float64) {
	if !b.okNums(v...) {
		return
	}
	// An RGB colour that is already the current one is not written again: layout sets the
	// stroke colour for every rule and the fill colour for every run of text, and the
	// state travels with q and Q, so the last value set is the current one.
	switch op {
	case "rg", "RG":
		cur := &b.ts.fill
		if op == "RG" {
			cur = &b.ts.stroke
		}
		c := [3]float64{clamp01c(v[0]), clamp01c(v[1]), clamp01c(v[2])}
		if cur.set && cur.rgb == c {
			return
		}
		*cur = knownColour{rgb: c, set: true}
	case "g", "k":
		b.ts.fill = knownColour{}
	case "G", "K":
		b.ts.stroke = knownColour{}
	}
	for _, x := range v {
		b.w.num(clamp01c(x))
	}
	b.w.op(op)
}

// SetFillRegistration sets the fill colour to the registration colour, which
// prints on every plate of a separated job: the Separation colour space /All
// at full tint with DeviceGray as alternate (ISO 32000-2 8.6.6.4).
func (b *ContentBuilder) SetFillRegistration() { b.registration("cs", "sc") }

// SetStrokeRegistration sets the stroke colour to the registration colour.
func (b *ContentBuilder) SetStrokeRegistration() { b.registration("CS", "SC") }

func (b *ContentBuilder) registration(csOp, scOp string) {
	if !b.ok() {
		return
	}
	if csOp == "cs" {
		b.ts.fill = knownColour{}
	} else {
		b.ts.stroke = knownColour{}
	}
	name := b.resource("ColorSpace", registrationSpace(), "registration")
	b.w.name(name)
	b.w.op(csOp)
	b.w.num(1)
	b.w.op(scOp)
}

// registrationSpace is [/Separation /All /DeviceGray f] where f maps a tint
// of 1 to black and 0 to white.
func registrationSpace() *Array {
	f := NewDict()
	f.set("FunctionType", Int(2))
	f.set("Domain", NewArray(Int(0), Int(1)))
	f.set("C0", NewArray(Int(1)))
	f.set("C1", NewArray(Int(0)))
	f.set("N", Int(1))
	return NewArray(Name("Separation"), Name("All"), Name("DeviceGray"), f)
}

// ---- transparency -------------------------------------------------------------------------------------

// BlendMode is a PDF blend mode (ISO 32000-2 11.3.5). It is the device
// package's type; the constants keep their names.
type BlendMode = device.BlendMode

// The blend modes.
const (
	BlendNormal     = device.BlendNormal
	BlendMultiply   = device.BlendMultiply
	BlendScreen     = device.BlendScreen
	BlendOverlay    = device.BlendOverlay
	BlendDarken     = device.BlendDarken
	BlendLighten    = device.BlendLighten
	BlendColorDodge = device.BlendColorDodge
	BlendColorBurn  = device.BlendColorBurn
	BlendHardLight  = device.BlendHardLight
	BlendSoftLight  = device.BlendSoftLight
	BlendDifference = device.BlendDifference
	BlendExclusion  = device.BlendExclusion
	BlendHue        = device.BlendHue
	BlendSaturation = device.BlendSaturation
	BlendColor      = device.BlendColor
	BlendLuminosity = device.BlendLuminosity
)

// SetFillOpacity sets the fill and image opacity (/ca), 0 to 1; values
// outside are clamped.
func (b *ContentBuilder) SetFillOpacity(a float64) { b.extGState("ca", a) }

// SetStrokeOpacity sets the stroke opacity (/CA), 0 to 1.
func (b *ContentBuilder) SetStrokeOpacity(a float64) { b.extGState("CA", a) }

// SetOpacity sets both the fill and the stroke opacity.
func (b *ContentBuilder) SetOpacity(a float64) {
	if b.okNums(a) {
		b.extGState("ca", a)
		b.extGState("CA", a)
	}
}

// SetBlendMode sets the blend mode.
func (b *ContentBuilder) SetBlendMode(m BlendMode) {
	if !b.ok() {
		return
	}
	if m < BlendNormal || m > BlendLuminosity {
		b.fail(argErr("unknown blend mode %d", int(m)))
		return
	}
	d := NewDict()
	d.set("BM", Name(m.String()))
	b.useGState("BM:"+m.String(), d)
}

func (b *ContentBuilder) extGState(key string, a float64) {
	if !b.okNums(a) {
		return
	}
	a = clamp01c(a)
	d := NewDict()
	d.set(key, Real(a))
	b.useGState(key+":"+string(contentNumber(nil, a)), d)
}

// useGState sets a graphics-state parameter dictionary, shared by value.
func (b *ContentBuilder) useGState(key string, d *Dict) {
	d.set("Type", Name("ExtGState"))
	name := b.resource("ExtGState", d, key)
	b.w.name(name)
	b.w.op("gs")
	b.ts.solid = false
}

// ---- marked content -----------------------------------------------------------------------------------

// MarkedContentDepth is the number of marked-content sequences begun and not
// yet ended.
func (b *ContentBuilder) MarkedContentDepth() int { return len(b.mcDepth) }

// BeginMarkedContent begins a marked-content sequence with the given tag
// (ISO 32000-2 14.6), such as "P" or "Span". Every sequence needs an
// EndMarkedContent at the same Save depth; Commit ends the ones left open.
func (b *ContentBuilder) BeginMarkedContent(tag string) {
	if !b.ok() {
		return
	}
	if tag == "" {
		b.fail(argErr("a marked-content tag cannot be empty"))
		return
	}
	b.w.name(tag)
	b.w.op("BMC")
	b.mcDepth = append(b.mcDepth, b.qDepth)
}

// BeginMarkedContentID begins a sequence with a marked-content identifier
// (/MCID) that a structure element refers to.
func (b *ContentBuilder) BeginMarkedContentID(tag string, mcid int) {
	if !b.ok() {
		return
	}
	if tag == "" || mcid < 0 {
		b.fail(argErr("a marked-content sequence needs a tag and a non-negative identifier"))
		return
	}
	b.w.name(tag)
	b.w.raw("<</MCID ")
	b.w.num(float64(mcid))
	b.w.raw(">> ")
	b.w.op("BDC")
	b.mcDepth = append(b.mcDepth, b.qDepth)
}

// EndMarkedContent ends the innermost sequence. With none open, or when a
// Save was made inside it, it is ErrNotEditable.
func (b *ContentBuilder) EndMarkedContent() {
	if !b.ok() {
		return
	}
	n := len(b.mcDepth)
	if n == 0 {
		b.fail(builderErr("EndMarkedContent without a matching begin"))
		return
	}
	if b.mcDepth[n-1] != b.qDepth {
		b.fail(builderErr("EndMarkedContent inside a Save begun after the sequence"))
		return
	}
	b.w.op("EMC")
	b.mcDepth = b.mcDepth[:n-1]
}

// ArtifactType is the kind of an artifact: content that is not part of the
// document's real content (ISO 32000-2 14.8.2.2).
type ArtifactType int

// The artifact types.
const (
	ArtifactNone ArtifactType = iota
	ArtifactPagination
	ArtifactLayout
	ArtifactPage
	ArtifactBackground
)

// ArtifactSubtype refines a pagination artifact.
type ArtifactSubtype int

// The artifact subtypes.
const (
	ArtifactSubtypeNone ArtifactSubtype = iota
	ArtifactHeader
	ArtifactFooter
	ArtifactWatermark
)

var artifactTypeNames = [...]string{"", "Pagination", "Layout", "Page", "Background"}
var artifactSubtypeNames = [...]string{"", "Header", "Footer", "Watermark"}

// BeginArtifact begins an artifact sequence, ended by EndMarkedContent. The
// type and subtype are left out when None; bbox, when not nil, is the
// artifact's bounding box.
func (b *ContentBuilder) BeginArtifact(t ArtifactType, sub ArtifactSubtype, bbox *Rect) {
	if !b.ok() {
		return
	}
	if t < ArtifactNone || int(t) >= len(artifactTypeNames) || sub < ArtifactSubtypeNone || int(sub) >= len(artifactSubtypeNames) {
		b.fail(argErr("unknown artifact type"))
		return
	}
	if bbox != nil && !bbox.IsFinite() {
		b.fail(argErr("an artifact's bounding box is not finite"))
		return
	}
	b.w.name("Artifact")
	if t == ArtifactNone && sub == ArtifactSubtypeNone && bbox == nil {
		b.w.op("BMC")
	} else {
		b.w.raw("<<")
		if t != ArtifactNone {
			b.w.raw("/Type /" + artifactTypeNames[t] + " ")
		}
		if sub != ArtifactSubtypeNone {
			b.w.raw("/Subtype /" + artifactSubtypeNames[sub] + " ")
		}
		if bbox != nil {
			b.w.raw("/BBox [")
			b.w.nums(bbox.X0, bbox.Y0, bbox.X1, bbox.Y1)
			b.w.raw("] ")
		}
		b.w.raw(">> ")
		b.w.op("BDC")
	}
	b.mcDepth = append(b.mcDepth, b.qDepth)
}

// SpanOptions are the properties of a Span sequence. Empty fields are left out, so the
// zero value is a span with no properties.
type SpanOptions struct {
	// ActualText is the text the span stands for (ISO 32000-2 14.9.4).
	ActualText string
	// NoText writes an empty /ActualText: the span stands for no text, as a
	// further colour layer of a glyph already shown does. It is ignored when
	// ActualText is set.
	NoText bool
	// Alt is alternate text.
	Alt string
	// Lang is a language tag such as "en-US".
	Lang string
	// Expansion expands an abbreviation.
	Expansion string
}

// BeginSpan begins a Span marked-content sequence with the given properties,
// ended by EndMarkedContent.
func (b *ContentBuilder) BeginSpan(o SpanOptions) {
	if !b.ok() {
		return
	}
	b.w.name("Span")
	var props []byte
	add := func(key, v string) {
		if v == "" {
			return
		}
		props = append(props, '/')
		props = append(props, key...)
		props = append(props, ' ')
		props = appendTextString(props, v)
		props = append(props, ' ')
	}
	add("ActualText", o.ActualText)
	if o.NoText && o.ActualText == "" {
		props = append(props, "/ActualText () "...)
	}
	add("Alt", o.Alt)
	add("Lang", o.Lang)
	add("E", o.Expansion)
	if len(props) == 0 {
		b.w.op("BMC")
	} else {
		b.w.raw("<<")
		b.w.buf = append(b.w.buf, props...)
		b.w.raw(">> ")
		b.w.op("BDC")
	}
	b.mcDepth = append(b.mcDepth, b.qDepth)
}

// appendTextString appends s as a PDF text string: ASCII as a literal, anything
// else as UTF-16BE with a byte order mark (ISO 32000-2 7.9.2.2).
func appendTextString(dst []byte, s string) []byte {
	e := objEncoder{buf: dst, maxDepth: 8}
	_ = e.encode(TextString(s))
	return e.buf
}
