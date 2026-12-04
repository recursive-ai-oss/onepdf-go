package displaylist

import (
	"iter"
	"math"

	"recursiveai.org/go/onepdf/device"
)

// Kind is the kind of a display-list item.
type Kind uint8

// Item kinds, one per record of the text format. The kinds of brackets come
// in Begin and End pairs; a clip's pair is KindClip and KindPopClip.
const (
	KindBeginPage Kind = iota
	KindEndPage
	KindFill
	KindStroke
	KindFillStroke
	KindClip
	KindClipText
	KindPopClip
	KindText
	KindImage
	KindShading
	KindBeginGroup
	KindEndGroup
	KindBeginMarkedContent
	KindEndMarkedContent
	KindBeginAnnotation
	KindEndAnnotation
	KindBeginType3Glyph
	KindEndType3Glyph
	KindState
)

var kindNames = [...]string{"begin-page", "end-page", "fill", "stroke", "fillstroke", "clip", "text-clip",
	"pop-clip", "text", "image", "shading", "begin-group", "end-group", "begin-mc", "end-mc",
	"begin-annot", "end-annot", "begin-glyph", "end-glyph", "gs"}

// String is the keyword of the kind's text-format record ("begin-page" for
// the page record, which the format spells "page").
func (k Kind) String() string {
	if int(k) < len(kindNames) {
		return kindNames[k]
	}
	return "unknown"
}

// Item describes one recorded item for inspection.
type Item struct {
	Kind Kind
	// Bounds is the item's box in the output space of the recording: the
	// painted extent of a paint item (stroke width included), the clip path
	// of a clip, the box of a group or annotation. It is [device.InfiniteRect]
	// when the extent is unbounded or unknown, and [device.EmptyRect] for
	// items without extent (ends and markers).
	Bounds device.Rect
}

// item is the compact form. arg indexes the per-kind table, n is a count,
// end is the index of the matching closing item (-1 if none) for brackets.
type item struct {
	kind Kind
	rule device.FillRule
	st   int32
	arg  int32
	n    int32
	end  int32
	b    device.Rect
}

// List is recorded device content. It is immutable once obtained from
// [Recorder.List] or [ParseText]; Replay and the text writers are safe for
// concurrent use by any number of goroutines.
type List struct {
	items    []item
	states   chunked[device.State]
	paths    []device.Path
	runs     []device.GlyphRun
	images   []*device.Image
	shadings []*device.Shading
	groups   []device.Group
	annots   []device.Annotation
	mcs      []device.MarkedContent
	glyphs3  []device.Type3Glyph
	pages    []device.Page
}

var _ device.Replayer = (*List)(nil)

// Len is the number of items.
func (l *List) Len() int { return len(l.items) }

// Items iterates over the items in order.
func (l *List) Items() iter.Seq[Item] {
	return func(yield func(Item) bool) {
		for i := range l.items {
			if !yield(Item{Kind: l.items[i].kind, Bounds: l.items[i].b}) {
				return
			}
		}
	}
}

// Replay plays the list into dev in recording order.
//
// With a non-nil clip (a box in the output space of the recording), items
// whose bounds miss it are not delivered: paint items individually, and
// clips, groups and annotations together with everything inside them.
// Brackets that cannot be judged from their own bounds (page, marked
// content, Type 3 glyph, text clip) are always delivered, balanced, with
// their contents culled one by one. Culling never drops an item whose bounds
// touch or overlap clip, or whose bounds are unknown.
//
// Replay does not modify the list; the pointers dev receives are into the
// list and valid for the call, and dev must not modify what it receives.
func (l *List) Replay(dev device.Device, clip *device.Rect) {
	items := l.items
	for i := 0; i < len(items); i++ {
		it := &items[i]
		switch it.kind {
		case KindBeginPage:
			dev.BeginPage(&l.pages[it.arg])
		case KindEndPage:
			dev.EndPage()
		case KindFill:
			if visible(it, clip) {
				dev.FillPath(&l.paths[it.arg], it.rule, l.states.at(int(it.st)))
			}
		case KindStroke:
			if visible(it, clip) {
				dev.StrokePath(&l.paths[it.arg], l.states.at(int(it.st)))
			}
		case KindFillStroke:
			if visible(it, clip) {
				device.FillStroke(dev, &l.paths[it.arg], it.rule, l.states.at(int(it.st)))
			}
		case KindClip:
			if !visible(it, clip) && it.end > int32(i) {
				i = int(it.end)
				continue
			}
			dev.Clip(&l.paths[it.arg], it.rule, l.states.at(int(it.st)))
		case KindClipText:
			runs := make([]*device.GlyphRun, it.n)
			for j := range runs {
				runs[j] = &l.runs[int(it.arg)+j]
			}
			dev.ClipText(runs, l.states.at(int(it.st)))
		case KindPopClip:
			dev.PopClip()
		case KindText:
			if visible(it, clip) {
				dev.ShowText(&l.runs[it.arg], l.states.at(int(it.st)))
			}
		case KindImage:
			if visible(it, clip) {
				dev.DrawImage(l.images[it.arg], l.states.at(int(it.st)))
			}
		case KindShading:
			if visible(it, clip) {
				dev.PaintShading(l.shadings[it.arg], l.states.at(int(it.st)))
			}
		case KindBeginGroup:
			if !visible(it, clip) && it.end > int32(i) {
				i = int(it.end)
				continue
			}
			dev.BeginGroup(&l.groups[it.arg], l.states.at(int(it.st)))
		case KindEndGroup:
			dev.EndGroup()
		case KindBeginMarkedContent:
			dev.BeginMarkedContent(&l.mcs[it.arg])
		case KindEndMarkedContent:
			dev.EndMarkedContent()
		case KindBeginAnnotation:
			if !visible(it, clip) && it.end > int32(i) {
				i = int(it.end)
				continue
			}
			dev.BeginAnnotation(&l.annots[it.arg])
		case KindEndAnnotation:
			dev.EndAnnotation()
		case KindBeginType3Glyph:
			dev.BeginType3Glyph(&l.glyphs3[it.arg], l.states.at(int(it.st)))
		case KindEndType3Glyph:
			dev.EndType3Glyph()
		case KindState:
			device.NoteState(dev, l.states.at(int(it.st)))
		}
	}
}

func visible(it *item, clip *device.Rect) bool {
	return clip == nil || it.b.Intersects(*clip)
}

// Recorder is a [device.Device] that records every call into a [List] with a
// device-space bounding box per item. Use [NewRecorder]; the zero value is
// not usable.
//
// The recorder copies what a device may not keep (paths, glyph runs, states)
// and keeps pointers to what is immutable (fonts, images, patterns, shadings,
// soft masks), so recording costs a copy of the geometry, not of the pixels.
// A recorder is not safe for concurrent use.
type Recorder struct {
	l     *List
	last  int32
	stack []int32
	// Geometry is carved from shared blocks, so recording a path or a glyph
	// run copies it once and never moves it again.
	verbs   arena[device.Verb]
	points  arena[device.Point]
	codes   arena[byte]
	glyphs  arena[device.Glyph]
	base    device.Matrix
	hasBase bool
}

var (
	_ device.Device      = (*Recorder)(nil)
	_ device.FillStroker = (*Recorder)(nil)
	_ device.StateNoter  = (*Recorder)(nil)
)

// NewRecorder returns an empty recorder.
func NewRecorder() *Recorder { return &Recorder{l: &List{}, last: -1} }

// List returns what has been recorded and starts a new, empty recording, so
// the returned list is never touched again. Brackets left open stay
// unclosed in the list; replaying delivers them as recorded.
func (r *Recorder) List() *List {
	l := r.l
	r.l = &List{}
	r.last = -1
	r.stack = r.stack[:0]
	r.hasBase = false
	return l
}

func (r *Recorder) state(st *device.State) int32 {
	l := r.l
	if r.last >= 0 && l.states.at(int(r.last)).Equal(st) {
		return r.last
	}
	// Copy straight into the chunk: one write of the state, not two.
	dst := l.states.grow()
	*dst = *st
	if st.Dash != nil {
		dst.Dash = append([]float64(nil), st.Dash...)
	}
	r.last = int32(l.states.n - 1)
	return r.last
}

func (r *Recorder) add(it item) int32 {
	r.l.items = append(r.l.items, it)
	return int32(len(r.l.items) - 1)
}

func (r *Recorder) path(p *device.Path) int32 {
	l := r.l
	l.paths = append(l.paths, device.Path{Verbs: r.verbs.copy(p.Verbs), Points: r.points.copy(p.Points)})
	return int32(len(l.paths) - 1)
}

func (r *Recorder) run(run *device.GlyphRun) int32 {
	l := r.l
	c := *run
	c.Codes, c.Glyphs = r.codes.copy(run.Codes), r.glyphs.copy(run.Glyphs)
	l.runs = append(l.runs, c)
	return int32(len(l.runs) - 1)
}

// open pushes a bracket.
func (r *Recorder) open(idx int32) { r.stack = append(r.stack, idx) }

// close links the most recent open bracket, if it is one of the wanted
// kinds, to the closing item at idx. An end with no matching open bracket
// stays unlinked.
func (r *Recorder) close(idx int32, want ...Kind) {
	n := len(r.stack)
	if n == 0 {
		return
	}
	top := r.stack[n-1]
	k := r.l.items[top].kind
	for _, w := range want {
		if k == w {
			r.l.items[top].end = idx
			r.stack = r.stack[:n-1]
			return
		}
	}
}

// NoteState implements [device.StateNoter].
func (r *Recorder) NoteState(st *device.State) {
	r.add(item{kind: KindState, st: r.state(st), end: -1, b: device.EmptyRect})
}

// BeginPage implements [device.Device].
func (r *Recorder) BeginPage(p *device.Page) {
	r.l.pages = append(r.l.pages, *p)
	r.base, r.hasBase = p.Base, true
	i := r.add(item{kind: KindBeginPage, st: -1, arg: int32(len(r.l.pages) - 1), end: -1, b: device.EmptyRect})
	r.open(i)
}

// EndPage implements [device.Device].
func (r *Recorder) EndPage() {
	i := r.add(item{kind: KindEndPage, st: -1, end: -1, b: device.EmptyRect})
	r.close(i, KindBeginPage)
	r.hasBase = false
}

// FillPath implements [device.Device].
func (r *Recorder) FillPath(p *device.Path, rule device.FillRule, st *device.State) {
	s := r.state(st)
	r.add(item{kind: KindFill, rule: rule, st: s, arg: r.path(p), end: -1, b: p.BoundsUnder(st.CTM)})
}

// StrokePath implements [device.Device].
func (r *Recorder) StrokePath(p *device.Path, st *device.State) {
	s := r.state(st)
	r.add(item{kind: KindStroke, st: s, arg: r.path(p), end: -1, b: strokeBounds(p, st)})
}

// FillStrokePath implements [device.FillStroker]: the pair is one item.
func (r *Recorder) FillStrokePath(p *device.Path, rule device.FillRule, st *device.State) {
	s := r.state(st)
	r.add(item{kind: KindFillStroke, rule: rule, st: s, arg: r.path(p), end: -1, b: strokeBounds(p, st)})
}

// Clip implements [device.Device].
func (r *Recorder) Clip(p *device.Path, rule device.FillRule, st *device.State) {
	s := r.state(st)
	i := r.add(item{kind: KindClip, rule: rule, st: s, arg: r.path(p), end: -1, b: p.BoundsUnder(st.CTM)})
	r.open(i)
}

// ClipText implements [device.Device].
func (r *Recorder) ClipText(runs []*device.GlyphRun, st *device.State) {
	s := r.state(st)
	first := int32(len(r.l.runs))
	for _, run := range runs {
		r.run(run)
	}
	i := r.add(item{kind: KindClipText, st: s, arg: first, n: int32(len(runs)), end: -1, b: device.InfiniteRect})
	r.open(i)
}

// PopClip implements [device.Device].
func (r *Recorder) PopClip() {
	i := r.add(item{kind: KindPopClip, st: -1, end: -1, b: device.EmptyRect})
	r.close(i, KindClip, KindClipText)
}

// ShowText implements [device.Device].
func (r *Recorder) ShowText(run *device.GlyphRun, st *device.State) {
	s := r.state(st)
	r.add(item{kind: KindText, st: s, arg: r.run(run), end: -1, b: textBounds(run, st)})
}

// BeginType3Glyph implements [device.Device].
func (r *Recorder) BeginType3Glyph(g *device.Type3Glyph, st *device.State) {
	s := r.state(st)
	r.l.glyphs3 = append(r.l.glyphs3, *g)
	i := r.add(item{kind: KindBeginType3Glyph, st: s, arg: int32(len(r.l.glyphs3) - 1), end: -1, b: device.InfiniteRect})
	r.open(i)
}

// EndType3Glyph implements [device.Device].
func (r *Recorder) EndType3Glyph() {
	i := r.add(item{kind: KindEndType3Glyph, st: -1, end: -1, b: device.EmptyRect})
	r.close(i, KindBeginType3Glyph)
}

// DrawImage implements [device.Device].
func (r *Recorder) DrawImage(img *device.Image, st *device.State) {
	s := r.state(st)
	r.l.images = append(r.l.images, img)
	r.add(item{kind: KindImage, st: s, arg: int32(len(r.l.images) - 1), end: -1,
		b: device.Rect{X0: 0, Y0: 0, X1: 1, Y1: 1}.Transform(st.CTM)})
}

// PaintShading implements [device.Device].
func (r *Recorder) PaintShading(sh *device.Shading, st *device.State) {
	s := r.state(st)
	r.l.shadings = append(r.l.shadings, sh)
	b := device.InfiniteRect
	if sh.BBox != nil {
		b = sh.BBox.Transform(st.CTM)
	}
	r.add(item{kind: KindShading, st: s, arg: int32(len(r.l.shadings) - 1), end: -1, b: b})
}

// BeginGroup implements [device.Device].
func (r *Recorder) BeginGroup(g *device.Group, st *device.State) {
	s := r.state(st)
	r.l.groups = append(r.l.groups, *g)
	i := r.add(item{kind: KindBeginGroup, st: s, arg: int32(len(r.l.groups) - 1), end: -1, b: g.BBox.Transform(st.CTM)})
	r.open(i)
}

// EndGroup implements [device.Device].
func (r *Recorder) EndGroup() {
	i := r.add(item{kind: KindEndGroup, st: -1, end: -1, b: device.EmptyRect})
	r.close(i, KindBeginGroup)
}

// BeginMarkedContent implements [device.Device].
func (r *Recorder) BeginMarkedContent(mc *device.MarkedContent) {
	r.l.mcs = append(r.l.mcs, *mc)
	i := r.add(item{kind: KindBeginMarkedContent, st: -1, arg: int32(len(r.l.mcs) - 1), end: -1, b: device.EmptyRect})
	r.open(i)
}

// EndMarkedContent implements [device.Device].
func (r *Recorder) EndMarkedContent() {
	i := r.add(item{kind: KindEndMarkedContent, st: -1, end: -1, b: device.EmptyRect})
	r.close(i, KindBeginMarkedContent)
}

// BeginAnnotation implements [device.Device].
func (r *Recorder) BeginAnnotation(a *device.Annotation) {
	r.l.annots = append(r.l.annots, *a)
	b := device.InfiniteRect
	if r.hasBase {
		b = a.Rect.Transform(r.base)
	}
	i := r.add(item{kind: KindBeginAnnotation, st: -1, arg: int32(len(r.l.annots) - 1), end: -1, b: b})
	r.open(i)
}

// EndAnnotation implements [device.Device].
func (r *Recorder) EndAnnotation() {
	i := r.add(item{kind: KindEndAnnotation, st: -1, end: -1, b: device.EmptyRect})
	r.close(i, KindBeginAnnotation)
}

// strokeBounds is a conservative device-space box of a stroked path: the
// path box grown in user space by half the line width times the larger of
// the miter limit (miter joins) and the square-cap diagonal, mapped through
// the CTM and grown by one device pixel for hairlines and antialiasing.
func strokeBounds(p *device.Path, st *device.State) device.Rect {
	b := p.Bounds()
	if b.Empty() {
		return b
	}
	k := math.Sqrt2
	if st.Join == device.MiterJoin && st.MiterLimit > k {
		k = st.MiterLimit
	}
	half := float64(float64(math.Abs(st.LineWidth)*k) * 0.5)
	return b.Inflate(half).Transform(st.CTM).Inflate(1)
}

// textBounds is the union of the glyph boxes: the outline's box when the
// glyph has one, otherwise an em square grown by one em on every side, which
// holds any ordinary glyph. Stroking modes grow it by the line width.
func textBounds(run *device.GlyphRun, st *device.State) device.Rect {
	out := device.EmptyRect
	fallback := device.Rect{X0: -1, Y0: -1, X1: 2, Y1: 2}
	if len(run.Glyphs) > 0 {
		// Every glyph of a run shares the matrix's linear part; only the
		// translation differs. Compute the shared part once and the two
		// translation terms per glyph, in the order [device.GlyphRun.GlyphMatrix]
		// uses, so the boxes are bit for bit the same.
		m0 := run.GlyphMatrix(0, st.CTM)
		r, c := run.Matrix, st.CTM
		// The fallback box is the same for glyphs without an outline, so its
		// corners, less the translation, are too.
		var fx, fy [4]float64
		for k, p := range [4][2]float64{{fallback.X0, fallback.Y0}, {fallback.X1, fallback.Y0}, {fallback.X1, fallback.Y1}, {fallback.X0, fallback.Y1}} {
			fx[k] = float64(m0.A*p[0]) + float64(m0.C*p[1])
			fy[k] = float64(m0.B*p[0]) + float64(m0.D*p[1])
		}
		for i := range run.Glyphs {
			g := &run.Glyphs[i]
			f0 := g.Y + run.Rise
			e1 := float64(g.X*r.A) + float64(f0*r.C) + r.E
			f1 := float64(g.X*r.B) + float64(f0*r.D) + r.F
			m := m0
			m.E = float64(e1*c.A) + float64(f1*c.C) + c.E
			m.F = float64(e1*c.B) + float64(f1*c.D) + c.F
			var box device.Rect
			if o := g.Outline; o != nil && !o.Empty() {
				box = o.Bounds().Transform(m)
			} else {
				box = device.Rect{
					X0: math.Min(math.Min(fx[0]+m.E, fx[1]+m.E), math.Min(fx[2]+m.E, fx[3]+m.E)),
					Y0: math.Min(math.Min(fy[0]+m.F, fy[1]+m.F), math.Min(fy[2]+m.F, fy[3]+m.F)),
					X1: math.Max(math.Max(fx[0]+m.E, fx[1]+m.E), math.Max(fx[2]+m.E, fx[3]+m.E)),
					Y1: math.Max(math.Max(fy[0]+m.F, fy[1]+m.F), math.Max(fy[2]+m.F, fy[3]+m.F)),
				}
				if !box.IsFinite() {
					box = device.InfiniteRect
				}
			}
			out = out.Union(box)
		}
	}
	if out.Empty() {
		return device.InfiniteRect
	}
	if run.Mode.Strokes() {
		out = out.Inflate(float64(float64(math.Abs(st.LineWidth)*st.CTM.ScaleFactor()) * math.Sqrt2))
	}
	return out
}

// arena hands out copies of slices carved from shared blocks.
type arena[T any] struct{ block []T }

const arenaLen = 1024

// copy returns a copy of src whose capacity is its length. The result stays
// valid for as long as it is referenced; a block is freed once nothing in it is.
func (a *arena[T]) copy(src []T) []T {
	n := len(src)
	if n == 0 {
		return nil
	}
	if n > arenaLen/4 {
		return append([]T(nil), src...)
	}
	if cap(a.block)-len(a.block) < n {
		a.block = make([]T, 0, arenaLen)
	}
	k := len(a.block)
	a.block = append(a.block, src...)
	return a.block[k : k+n : k+n]
}

// chunked is an append-only sequence stored in fixed-size chunks, so adding
// never copies what is already there and pointers into it stay valid.
type chunked[T any] struct {
	chunks [][]T
	n      int
}

const (
	chunkShift = 8
	chunkLen   = 1 << chunkShift
)

// grow appends a zero element and returns it.
func (c *chunked[T]) grow() *T {
	if k := len(c.chunks); k == 0 || len(c.chunks[k-1]) == chunkLen {
		c.chunks = append(c.chunks, make([]T, 0, chunkLen))
	}
	k := len(c.chunks) - 1
	n := len(c.chunks[k])
	c.chunks[k] = c.chunks[k][:n+1]
	c.n++
	return &c.chunks[k][n]
}

func (c *chunked[T]) at(i int) *T { return &c.chunks[i>>chunkShift][i&(chunkLen-1)] }
