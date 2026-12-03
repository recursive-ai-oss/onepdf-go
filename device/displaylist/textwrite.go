package displaylist

import (
	"io"
	"math"
	"strconv"

	"recursiveai.org/go/onepdf/device"
)

// FormatVersion is the version of the text format this package writes and
// reads. The first line of every text is "onepdf-display-list <version>".
const FormatVersion = 6

const headerMagic = "onepdf-display-list"

// maxIndent caps the indentation written for deeply nested brackets; the
// indentation is informative and a reader ignores it.
const maxIndent = 256

// maxDefDepth bounds how deep pattern and soft-mask definitions nest in the
// text, whatever the content looks like.
const maxDefDepth = 64

// TextWriter is a [device.Device] that writes the display-list text format as
// it is driven, so an interpretation can be snapshotted without recording it
// first. [List.WriteText] is the same writer driven by a replay.
//
// The format states which graphics state applies to the records that follow
// by a "gs" line written whenever the state differs from the last one
// written; the writer keeps that bookkeeping. The last-written state is
// forgotten when a page, group, annotation, Type 3 glyph, pattern definition
// or soft-mask definition opens or closes, so the first record inside each
// starts with a "gs" line.
//
// Patterns and soft masks are defined in the text where they are first used,
// before the "gs" line that names them, and numbered in order of first use.
//
// Output is buffered: call Flush when done. The first write error sticks and
// is returned by Flush and Err.
type TextWriter struct {
	// MeshDigest makes shading records for meshes carry an "fnv=" field: the
	// FNV-1a 64 hash of the rounded vertex data (x, y and the four values of
	// each vertex, as the text prints them, one per line) followed by the
	// triangle indices (decimal, one per line). Without it the field is left
	// out, which is how the conformance kit's expected texts are written.
	MeshDigest bool

	w        io.Writer
	buf      []byte
	err      error
	depth    int
	defDepth int
	last     device.State
	haveLast bool
	pats     map[*device.Pattern]int
	masks    map[*device.SoftMask]int
}

// NewTextWriter returns a writer that begins with the header line.
func NewTextWriter(w io.Writer) *TextWriter {
	t := &TextWriter{w: w}
	t.buf = append(t.buf, headerMagic+" "...)
	t.buf = strconv.AppendInt(t.buf, FormatVersion, 10)
	t.buf = append(t.buf, '\n')
	return t
}

// Flush writes the buffered text to the underlying writer.
func (t *TextWriter) Flush() error {
	if t.err == nil && len(t.buf) > 0 {
		_, t.err = t.w.Write(t.buf)
	}
	t.buf = t.buf[:0]
	return t.err
}

// Err returns the first write error, if any.
func (t *TextWriter) Err() error { return t.err }

// EmitState writes a "gs" line for st if it differs from the last state
// written. The device calls do it themselves; it is exported for callers that
// state the graphics state where nothing is drawn with it (see
// [device.StateNoter]).
func (t *TextWriter) EmitState(st *device.State) { t.emitState(st) }

// NoteState implements [device.StateNoter]: it is [TextWriter.EmitState].
func (t *TextWriter) NoteState(st *device.State) { t.emitState(st) }

func (t *TextWriter) startLine() {
	n := t.depth
	if n > maxIndent {
		n = maxIndent
	}
	for i := 0; i < n; i++ {
		t.buf = append(t.buf, ' ', ' ')
	}
}

func (t *TextWriter) endLine() {
	t.buf = append(t.buf, '\n')
	if len(t.buf) >= 1<<16 && t.err == nil {
		_, t.err = t.w.Write(t.buf)
		t.buf = t.buf[:0]
	}
}

func (t *TextWriter) word(s string) { t.buf = append(t.buf, s...) }

func (t *TextWriter) forget() { t.haveLast = false }

// BeginPage implements [device.Device].
func (t *TextWriter) BeginPage(p *device.Page) {
	t.forget()
	t.depth = 0
	b := t.buf
	b = append(b, "page box="...)
	b = appendRect(b, p.Box)
	b = append(b, " name="...)
	b = append(b, p.BoxName...)
	b = append(b, " rotate="...)
	b = strconv.AppendInt(b, int64(p.Rotate), 10)
	b = append(b, " unit="...)
	b = appendNum(b, p.UserUnit)
	b = append(b, " scale="...)
	b = appendNum(b, p.Scale)
	b = append(b, " size="...)
	b = appendNum(b, p.Width)
	b = append(b, ' ')
	b = appendNum(b, p.Height)
	b = append(b, " base="...)
	b = appendMatrix(b, p.Base)
	t.buf = b
	t.endLine()
	t.depth = 1
}

// EndPage implements [device.Device].
func (t *TextWriter) EndPage() {
	t.forget()
	t.depth = 0
	t.word("end-page")
	t.endLine()
}

// FillPath implements [device.Device].
func (t *TextWriter) FillPath(path *device.Path, rule device.FillRule, st *device.State) {
	t.emitState(st)
	t.startLine()
	t.word("fill ")
	t.word(rule.String())
	t.buf = append(t.buf, ' ')
	t.buf = appendPath(t.buf, path)
	t.endLine()
}

// StrokePath implements [device.Device].
func (t *TextWriter) StrokePath(path *device.Path, st *device.State) {
	t.emitState(st)
	t.startLine()
	t.word("stroke ")
	t.buf = appendPath(t.buf, path)
	t.endLine()
}

// FillStrokePath writes the combined "fillstroke" record.
func (t *TextWriter) FillStrokePath(path *device.Path, rule device.FillRule, st *device.State) {
	t.emitState(st)
	t.startLine()
	t.word("fillstroke ")
	t.word(rule.String())
	t.buf = append(t.buf, ' ')
	t.buf = appendPath(t.buf, path)
	t.endLine()
}

// Clip implements [device.Device].
func (t *TextWriter) Clip(path *device.Path, rule device.FillRule, st *device.State) {
	t.emitState(st)
	t.startLine()
	t.word("clip ")
	t.word(rule.String())
	t.buf = append(t.buf, ' ')
	t.buf = appendPath(t.buf, path)
	t.endLine()
	t.depth++
}

// ClipText implements [device.Device]. The text format records only that a
// text clip opened, not its glyphs.
func (t *TextWriter) ClipText(runs []*device.GlyphRun, st *device.State) {
	t.startLine()
	t.word("text-clip")
	t.endLine()
	t.depth++
}

// PopClip implements [device.Device].
func (t *TextWriter) PopClip() {
	if t.depth > 0 {
		t.depth--
	}
	t.startLine()
	t.word("pop-clip")
	t.endLine()
}

// ShowText implements [device.Device].
func (t *TextWriter) ShowText(run *device.GlyphRun, st *device.State) {
	t.emitState(st)
	t.startLine()
	b := t.buf
	b = append(b, "text font="...)
	b = appendFontName(b, run.Font)
	b = append(b, " size="...)
	b = appendNum(b, run.Size)
	b = append(b, " mode="...)
	b = strconv.AppendInt(b, int64(run.Mode), 10)
	b = append(b, " tc="...)
	b = appendNum(b, run.CharSpacing)
	b = append(b, " tw="...)
	b = appendNum(b, run.WordSpacing)
	b = append(b, " th="...)
	b = appendNum(b, run.HScale)
	b = append(b, " rise="...)
	b = appendNum(b, run.Rise)
	b = append(b, " tm="...)
	b = appendMatrix(b, run.Matrix)
	b = append(b, " vert="...)
	b = appendBool(b, run.Vertical)
	b = append(b, " adv="...)
	b = appendNum(b, run.AdvX)
	b = append(b, ' ')
	b = appendNum(b, run.AdvY)
	b = append(b, " codes="...)
	b = appendHex(b, run.Codes)
	b = append(b, " glyphs=["...)
	for i := range run.Glyphs {
		g := &run.Glyphs[i]
		if i > 0 {
			b = append(b, ' ')
		}
		b = strconv.AppendUint(b, uint64(g.Code), 10)
		b = append(b, '@')
		b = appendNum(b, g.X)
		b = append(b, ',')
		b = appendNum(b, g.Y)
		b = append(b, ',')
		b = appendNum(b, g.Width)
		if g.HasGID {
			b = append(b, ":g"...)
			b = strconv.AppendUint(b, uint64(g.GID), 10)
		}
		if g.Unicode != "" {
			b = append(b, ":u"...)
			b = appendHex(b, []byte(g.Unicode))
		}
		if run.Vertical {
			b = append(b, ":v"...)
			b = appendNum(b, g.VX)
			b = append(b, ',')
			b = appendNum(b, g.VY)
			b = append(b, ',')
			b = appendNum(b, g.W1)
		}
	}
	b = append(b, ']')
	t.buf = b
	t.endLine()
}

// BeginType3Glyph implements [device.Device].
func (t *TextWriter) BeginType3Glyph(g *device.Type3Glyph, st *device.State) {
	t.emitState(st)
	t.startLine()
	b := t.buf
	b = append(b, "begin-glyph font="...)
	b = appendFontName(b, g.Font)
	b = append(b, " code="...)
	b = strconv.AppendInt(b, int64(g.Code), 10)
	b = append(b, " name="...)
	if g.Name == "" {
		b = append(b, "none"...)
	} else {
		b = appendName(b, g.Name)
	}
	b = append(b, " adv="...)
	b = appendNum(b, g.Advance)
	if g.Unicode != "" {
		b = append(b, " u="...)
		b = appendHex(b, []byte(g.Unicode))
	}
	t.buf = b
	t.endLine()
	t.depth++
	t.forget()
}

// EndType3Glyph implements [device.Device].
func (t *TextWriter) EndType3Glyph() {
	t.closeBracket("end-glyph")
}

func (t *TextWriter) closeBracket(word string) {
	if t.depth > 0 {
		t.depth--
	}
	t.startLine()
	t.word(word)
	t.endLine()
	t.forget()
}

// DrawImage implements [device.Device].
func (t *TextWriter) DrawImage(img *device.Image, st *device.State) {
	t.emitState(st)
	t.startLine()
	b := t.buf
	b = append(b, "image "...)
	if img.Name == "" {
		b = append(b, "inline"...)
	} else {
		b = appendName(b, img.Name)
	}
	b = append(b, " bytes="...)
	var encHash uint64
	switch {
	case img.Digests != nil:
		encHash = img.Digests.Encoded
		if img.Unreadable {
			b = append(b, "-1"...)
		} else {
			b = strconv.AppendInt(b, int64(img.Digests.EncodedLen), 10)
		}
	case img.Unreadable:
		b = append(b, "-1"...)
		encHash = device.FNV64(nil)
	default:
		b = strconv.AppendInt(b, int64(len(img.Encoded)), 10)
		encHash = device.FNV64(img.Encoded)
	}
	b = append(b, " fnv="...)
	b = appendHash(b, encHash)
	b = append(b, " data="...)
	b = appendImageData(b, img)
	b = append(b, " dict="...)
	b = appendObject(b, img.Dict)
	t.buf = b
	t.endLine()
}

func appendImageData(b []byte, img *device.Image) []byte {
	dig := img.Digests
	dim := func(b []byte) []byte {
		b = strconv.AppendInt(b, int64(img.Width), 10)
		b = append(b, 'x')
		return strconv.AppendInt(b, int64(img.Height), 10)
	}
	switch img.Kind {
	case device.ImageDecoded:
		b = append(b, "decoded:"...)
		b = dim(b)
		b = append(b, ':')
		b = appendSpaceKind(b, img.Space)
		b = append(b, ':')
		if dig != nil {
			b = appendHash(b, dig.Samples)
		} else {
			b = appendHash(b, device.FNV64(img.Samples))
		}
		if a := img.Alpha; a != nil {
			b = append(b, ":alpha="...)
			b = strconv.AppendInt(b, int64(a.Width), 10)
			b = append(b, 'x')
			b = strconv.AppendInt(b, int64(a.Height), 10)
			b = append(b, ':')
			if dig != nil {
				b = appendHash(b, dig.Alpha)
			} else {
				b = appendHash(b, device.FNV64(a.Pix))
			}
		}
	case device.ImageStencil:
		b = append(b, "stencil:"...)
		b = dim(b)
		b = append(b, ':')
		if dig != nil {
			b = appendHash(b, dig.Samples)
		} else {
			b = appendHash(b, device.FNV64(img.Coverage))
		}
	case device.ImageEncoded:
		b = append(b, "encoded:"...)
		b = dim(b)
	case device.ImageLimit:
		b = append(b, "limit"...)
	default:
		b = append(b, "none"...)
	}
	return b
}

// PaintShading implements [device.Device].
func (t *TextWriter) PaintShading(sh *device.Shading, st *device.State) {
	t.emitState(st)
	t.writeShading(sh)
}

func (t *TextWriter) writeShading(sh *device.Shading) {
	t.startLine()
	b := t.buf
	b = append(b, "shading type="...)
	b = strconv.AppendInt(b, int64(sh.Type), 10)
	b = append(b, " cs="...)
	b = appendSpaceKind(b, sh.Space)
	b = append(b, " fn="...)
	b = appendBool(b, sh.Function != nil)
	b = append(b, " bbox="...)
	if sh.BBox != nil {
		b = appendRect(b, *sh.BBox)
	} else {
		b = append(b, "none"...)
	}
	b = append(b, " bg="...)
	if sh.Background != nil {
		b = appendList(b, '(', ')', sh.Background)
	} else {
		b = append(b, "none"...)
	}
	b = append(b, " aa="...)
	b = appendBool(b, sh.AntiAlias)
	var out [32]float64
	n := sh.Space.NumComps()
	if n > len(out) {
		n = len(out)
	}
	colour := func(b []byte, ok bool) []byte {
		if !ok {
			return append(b, "()"...)
		}
		return appendList(b, '(', ')', out[:n])
	}
	switch sh.Type {
	case device.FunctionShading:
		b = append(b, " domain="...)
		b = appendList(b, '(', ')', sh.Domain[:4])
		b = append(b, " matrix="...)
		b = appendMatrix(b, sh.Matrix)
		b = append(b, " at-centre="...)
		ok := false
		if sh.Function != nil && n > 0 {
			sh.Function.Eval([2]float64{
				float64((sh.Domain[0] + sh.Domain[1]) * 0.5),
				float64((sh.Domain[2] + sh.Domain[3]) * 0.5)}, out[:n])
			ok = true
		}
		b = colour(b, ok)
	case device.AxialShading, device.RadialShading:
		nc := 4
		if sh.Type == device.RadialShading {
			nc = 6
		}
		b = append(b, " coords="...)
		b = appendList(b, '(', ')', sh.Coords[:nc])
		b = append(b, " domain="...)
		b = appendList(b, '(', ')', sh.Domain[:2])
		b = append(b, " extend="...)
		b = appendBool(b, sh.Extend[0])
		b = appendBool(b, sh.Extend[1])
		t0, t1 := sh.Domain[0], sh.Domain[1]
		for i, name := range [3]string{" at-start=", " at-mid=", " at-end="} {
			v := t0
			switch i {
			case 1:
				v = float64((t0 + t1) * 0.5)
			case 2:
				v = t1
			}
			b = append(b, name...)
			b = colour(b, n > 0 && sh.EvalParam(v, out[:n]))
		}
	default:
		if m := sh.Mesh; m != nil {
			b = append(b, " vertices="...)
			b = strconv.AppendInt(b, int64(m.NumVertices()), 10)
			b = append(b, " triangles="...)
			b = strconv.AppendInt(b, int64(m.NumTriangles()), 10)
			if sh.Type == device.CoonsPatchMesh || sh.Type == device.TensorProductPatches {
				b = append(b, " patches="...)
				b = strconv.AppendInt(b, int64(m.Patches), 10)
				b = append(b, " div="...)
				b = strconv.AppendInt(b, int64(m.Div), 10)
			}
			if t.MeshDigest {
				b = append(b, " fnv="...)
				b = appendHash(b, meshDigest(m))
			}
			if m.Truncated {
				b = append(b, " truncated"...)
			}
		}
	}
	t.buf = b
	t.endLine()
}

// meshDigest hashes the rounded vertex data and the triangle indices as
// documented on [TextWriter.MeshDigest].
func meshDigest(m *device.Mesh) uint64 {
	h := uint64(0xcbf29ce484222325)
	var tmp [32]byte
	feed := func(b []byte) {
		for _, c := range b {
			h ^= uint64(c)
			h *= 0x100000001b3
		}
	}
	for i := range m.Vertices {
		v := &m.Vertices[i]
		for _, x := range [6]float64{v.X, v.Y, v.V[0], v.V[1], v.V[2], v.V[3]} {
			b := appendNum(tmp[:0], x)
			feed(append(b, '\n'))
		}
	}
	for _, ix := range m.Triangles {
		b := strconv.AppendUint(tmp[:0], uint64(ix), 10)
		feed(append(b, '\n'))
	}
	return h
}

// BeginGroup implements [device.Device].
func (t *TextWriter) BeginGroup(g *device.Group, st *device.State) {
	t.emitState(st)
	t.startLine()
	b := t.buf
	b = append(b, "begin-group bbox="...)
	b = appendRect(b, g.BBox)
	b = append(b, " isolated="...)
	b = appendBool(b, g.Isolated)
	b = append(b, " knockout="...)
	b = appendBool(b, g.Knockout)
	b = append(b, " cs="...)
	b = appendObject(b, g.ColorSpace)
	t.buf = b
	t.endLine()
	t.depth++
	t.forget()
}

// EndGroup implements [device.Device].
func (t *TextWriter) EndGroup() { t.closeBracket("end-group") }

// BeginMarkedContent implements [device.Device].
func (t *TextWriter) BeginMarkedContent(mc *device.MarkedContent) {
	t.startLine()
	b := t.buf
	b = append(b, "begin-mc "...)
	b = appendName(b, mc.Tag)
	b = append(b, " props="...)
	b = appendObject(b, mc.Props)
	t.buf = b
	t.endLine()
	t.depth++
}

// EndMarkedContent implements [device.Device].
func (t *TextWriter) EndMarkedContent() {
	if t.depth > 0 {
		t.depth--
	}
	t.startLine()
	t.word("end-mc")
	t.endLine()
}

// BeginAnnotation implements [device.Device].
func (t *TextWriter) BeginAnnotation(a *device.Annotation) {
	t.startLine()
	b := t.buf
	b = append(b, "begin-annot "...)
	b = appendName(b, a.Subtype)
	b = append(b, " rect="...)
	b = appendRect(b, a.Rect)
	b = append(b, " flags="...)
	b = strconv.AppendInt(b, int64(a.Flags), 10)
	if a.Generated {
		b = append(b, " generated=1"...)
	}
	t.buf = b
	t.endLine()
	t.depth++
	t.forget()
}

// EndAnnotation implements [device.Device].
func (t *TextWriter) EndAnnotation() { t.closeBracket("end-annot") }

// emitState writes the definitions st needs and then its "gs" line, unless
// st is what was written last.
func (t *TextWriter) emitState(st *device.State) {
	if t.haveLast && t.last.Equal(st) {
		return
	}
	t.definePattern(st.Fill.Pattern)
	t.definePattern(st.Stroke.Pattern)
	smID := 0
	if st.SoftMask != nil {
		smID = t.defineMask(st.SoftMask)
	}
	t.startLine()
	b := t.buf
	b = append(b, "gs ctm="...)
	b = appendMatrix(b, st.CTM)
	b = append(b, " fill="...)
	b = t.appendColor(b, &st.Fill)
	b = append(b, " stroke="...)
	b = t.appendColor(b, &st.Stroke)
	b = append(b, " lw="...)
	b = appendNum(b, st.LineWidth)
	b = append(b, " cap="...)
	b = strconv.AppendInt(b, int64(st.Cap), 10)
	b = append(b, " join="...)
	b = strconv.AppendInt(b, int64(st.Join), 10)
	b = append(b, " miter="...)
	b = appendNum(b, st.MiterLimit)
	b = append(b, " dash="...)
	b = appendList(b, '[', ']', st.Dash)
	b = append(b, " phase="...)
	b = appendNum(b, st.DashPhase)
	b = append(b, " flat="...)
	b = appendNum(b, st.Flatness)
	b = append(b, " ri="...)
	if st.IntentName != "" {
		b = append(b, appendName(nil, st.IntentName)[1:]...)
	} else {
		b = append(b, st.Intent.String()...)
	}
	b = append(b, " fa="...)
	b = appendNum(b, st.FillAlpha)
	b = append(b, " sa="...)
	b = appendNum(b, st.StrokeAlpha)
	b = append(b, " bm="...)
	b = append(b, st.Blend.String()...)
	b = append(b, " sm="...)
	b = strconv.AppendInt(b, int64(smID), 10)
	b = append(b, " ais="...)
	b = appendBool(b, st.AlphaIsShape)
	b = append(b, " op="...)
	b = appendBool(b, st.FillOverprint)
	b = appendBool(b, st.StrokeOverprint)
	b = strconv.AppendInt(b, int64(st.OverprintMode), 10)
	if !st.TextKnockout {
		b = append(b, " tk=0"...)
	}
	t.buf = b
	t.endLine()
	t.last = st.Clone()
	t.haveLast = true
}

// appendColor prints a colour; pattern ids come from the writer's table.
func (t *TextWriter) appendColor(b []byte, c *device.Color) []byte {
	if c.Space.Kind != device.PatternSpace {
		return appendColorPlain(b, c)
	}
	b = append(b, "pattern(#"...)
	b = strconv.AppendInt(b, int64(t.pats[c.Pattern]), 10)
	b = append(b, ' ')
	if c.Pattern != nil {
		b = appendName(b, c.Pattern.Name)
	} else {
		b = append(b, '/')
	}
	if c.HasTint() {
		b = append(b, ' ')
		b = appendSpaceName(b, c.Tint)
		n := c.Tint.NumComps()
		for i := 0; i < n && i < 4; i++ {
			b = append(b, ' ')
			b = appendNum(b, c.Comps[i])
		}
	}
	return append(b, ')')
}

func (t *TextWriter) definePattern(p *device.Pattern) {
	if p == nil {
		return
	}
	if _, ok := t.pats[p]; ok {
		return
	}
	if t.pats == nil {
		t.pats = make(map[*device.Pattern]int)
	}
	id := len(t.pats) + 1
	t.pats[p] = id
	t.startLine()
	b := t.buf
	b = append(b, "pattern-def #"...)
	b = strconv.AppendInt(b, int64(id), 10)
	b = append(b, ' ')
	b = appendName(b, p.Name)
	if p.Kind == device.ShadingPattern {
		b = append(b, " shading matrix="...)
		b = appendMatrix(b, p.Matrix)
	} else {
		b = append(b, " tiling paint="...)
		b = strconv.AppendInt(b, int64(p.PaintType), 10)
		b = append(b, " tile="...)
		b = strconv.AppendInt(b, int64(p.TilingType), 10)
		b = append(b, " bbox="...)
		b = appendRect(b, p.BBox)
		b = append(b, " step="...)
		b = appendNum(b, p.XStep)
		b = append(b, ' ')
		b = appendNum(b, p.YStep)
		b = append(b, " matrix="...)
		b = appendMatrix(b, p.Matrix)
	}
	t.buf = b
	t.endLine()
	t.depth++
	t.forget()
	if t.defDepth < maxDefDepth {
		t.defDepth++
		if p.Kind == device.ShadingPattern {
			if p.Shading != nil {
				t.writeShading(p.Shading)
			}
		} else if p.Cell != nil {
			p.Cell.Replay(t, nil)
		}
		t.defDepth--
	}
	t.closeBracket("end-pattern-def")
}

func (t *TextWriter) defineMask(m *device.SoftMask) int {
	if id, ok := t.masks[m]; ok {
		return id
	}
	if t.masks == nil {
		t.masks = make(map[*device.SoftMask]int)
	}
	id := len(t.masks) + 1
	t.masks[m] = id
	t.startLine()
	b := t.buf
	b = append(b, "begin-softmask id="...)
	b = strconv.AppendInt(b, int64(id), 10)
	b = append(b, " type="...)
	b = append(b, m.Type.String()...)
	b = append(b, " bbox="...)
	b = appendRect(b, m.BBox)
	b = append(b, " bc="...)
	if m.Backdrop != nil {
		b = appendList(b, '[', ']', m.Backdrop)
	} else {
		b = append(b, "null"...)
	}
	b = append(b, " tr="...)
	b = appendObject(b, m.Transfer)
	b = append(b, " trtable="...)
	if m.Table != nil {
		b = appendHex(b, m.Table[:])
	} else {
		b = append(b, "none"...)
	}
	t.buf = b
	t.endLine()
	t.depth++
	t.forget()
	if t.defDepth < maxDefDepth && m.Content != nil {
		t.defDepth++
		m.Content.Replay(t, nil)
		t.defDepth--
	}
	t.closeBracket("end-softmask")
	return id
}

// ---- number and token formatting ----

// appendNum prints x rounded to four decimals, ties to even, in plain
// decimal with no exponent, trailing zeros or negative zero, using integer
// arithmetic on the scaled value (format "Numbers").
func appendNum(b []byte, x float64) []byte {
	switch {
	case x != x:
		return append(b, "nan"...)
	case math.IsInf(x, 1):
		return append(b, "inf"...)
	case math.IsInf(x, -1):
		return append(b, "-inf"...)
	case x >= 1e14:
		return append(b, "huge"...)
	case x <= -1e14:
		return append(b, "-huge"...)
	}
	q := int64(math.RoundToEven(float64(x * 10000)))
	if q == 0 {
		return append(b, '0')
	}
	if q < 0 {
		b = append(b, '-')
		q = -q
	}
	b = strconv.AppendInt(b, q/10000, 10)
	if f := q % 10000; f != 0 {
		var d [4]byte
		for i := 3; i >= 0; i-- {
			d[i] = byte('0' + f%10)
			f /= 10
		}
		n := 4
		for d[n-1] == '0' {
			n--
		}
		b = append(b, '.')
		b = append(b, d[:n]...)
	}
	return b
}

func appendBool(b []byte, v bool) []byte {
	if v {
		return append(b, '1')
	}
	return append(b, '0')
}

func appendRect(b []byte, r device.Rect) []byte {
	b = appendNum(b, r.X0)
	b = append(b, ' ')
	b = appendNum(b, r.Y0)
	b = append(b, ' ')
	b = appendNum(b, r.X1)
	b = append(b, ' ')
	return appendNum(b, r.Y1)
}

func appendMatrix(b []byte, m device.Matrix) []byte {
	b = append(b, '[')
	for i, v := range [6]float64{m.A, m.B, m.C, m.D, m.E, m.F} {
		if i > 0 {
			b = append(b, ' ')
		}
		b = appendNum(b, v)
	}
	return append(b, ']')
}

func appendList(b []byte, open, close byte, v []float64) []byte {
	b = append(b, open)
	for i, x := range v {
		if i > 0 {
			b = append(b, ' ')
		}
		b = appendNum(b, x)
	}
	return append(b, close)
}

const hexDigits = "0123456789abcdef"

func appendHex(b, data []byte) []byte {
	for _, c := range data {
		b = append(b, hexDigits[c>>4], hexDigits[c&15])
	}
	return b
}

func appendHash(b []byte, h uint64) []byte {
	for i := 60; i >= 0; i -= 4 {
		b = append(b, hexDigits[(h>>uint(i))&15])
	}
	return b
}

func appendPath(b []byte, p *device.Path) []byte {
	first := true
	for v, pts := range p.Segments() {
		if !first {
			b = append(b, ' ')
		}
		first = false
		switch v {
		case device.VerbMove:
			b = append(b, 'M', ' ')
		case device.VerbLine:
			b = append(b, 'L', ' ')
		case device.VerbCubic:
			b = append(b, 'C', ' ')
		default:
			b = append(b, 'Z')
		}
		for i, q := range pts {
			if i > 0 {
				b = append(b, ' ')
			}
			b = appendNum(b, q.X)
			b = append(b, ' ')
			b = appendNum(b, q.Y)
		}
	}
	return b
}

// appendName writes a PDF name with the slash, escaping bytes that are not
// regular characters as #xx.
func appendName(b []byte, s string) []byte {
	b = append(b, '/')
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c <= 0x20 || c >= 0x7f || isNameDelim(c) || c == '#' {
			b = append(b, '#', hexDigits[c>>4], hexDigits[c&15])
		} else {
			b = append(b, c)
		}
	}
	return b
}

func isNameDelim(c byte) bool {
	switch c {
	case '(', ')', '<', '>', '[', ']', '{', '}', '/', '%':
		return true
	}
	return false
}

func appendFontName(b []byte, f *device.Font) []byte {
	if f == nil {
		return append(b, '/')
	}
	return appendName(b, f.Name)
}

// appendObject writes a canonical object, "null" when empty.
func appendObject(b []byte, s string) []byte {
	if s == "" {
		return append(b, "null"...)
	}
	return append(b, s...)
}

// appendSpaceKind names the space without its profile: images and shadings
// print an ICC space as icc<N> only, since the profile is stated by the
// colours and the image dictionary.
func appendSpaceKind(b []byte, s device.ColorSpace) []byte {
	if s.Kind == device.ICC {
		b = append(b, "icc"...)
		return strconv.AppendInt(b, int64(s.NumComps()), 10)
	}
	return appendSpaceName(b, s)
}

func appendSpaceName(b []byte, s device.ColorSpace) []byte {
	switch s.Kind {
	case device.Gray:
		return append(b, "gray"...)
	case device.RGB:
		return append(b, "rgb"...)
	case device.CMYK:
		return append(b, "cmyk"...)
	case device.CalGray:
		return append(b, "calgray"...)
	case device.CalRGB:
		return append(b, "calrgb"...)
	case device.Lab:
		return append(b, "lab"...)
	case device.ICC:
		n, size, h := 0, 0, uint64(0)
		if p := s.Profile; p != nil {
			n, size, h = p.N, p.Size(), p.Hash()
		}
		b = append(b, "icc"...)
		b = strconv.AppendInt(b, int64(n), 10)
		b = append(b, ':')
		b = strconv.AppendInt(b, int64(size), 10)
		b = append(b, ':')
		return appendHash(b, h)
	}
	return append(b, "pattern"...)
}

func appendColorPlain(b []byte, c *device.Color) []byte {
	b = appendSpaceName(b, c.Space)
	b = append(b, '(')
	n := c.Space.NumComps()
	for i := 0; i < n && i < 4; i++ {
		if i > 0 {
			b = append(b, ' ')
		}
		b = appendNum(b, c.Comps[i])
	}
	return append(b, ')')
}
