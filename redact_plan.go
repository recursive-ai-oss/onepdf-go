package onepdf

import (
	"bytes"
	"math"
	"strconv"

	"recursiveai.org/go/onepdf/device"
)

// Redaction planning. The interpreter runs a page with a redObserver beside
// a redDevice: the observer knows where every operator sits in its stream,
// the device sees what the operator drew. At the end of each operator the
// two are put together and the operator is kept, dropped or replaced in a
// contentRewrite. Nothing in the document changes during planning.

// redCfg is the redaction behaviour chosen by the caller.
type redCfg struct {
	clipOut        bool
	fullyContained bool
	keepAnnots     bool
	overlay        *RedactOverlay
	terms          []string
	embedded       bool
	javascript     bool
	thumbnails     bool
	decoders       *ImageDecoders
}

// redRun is one shown string seen by the device.
type redRun struct {
	codes  []byte
	tf     textFont
	font   string // resource name of the font
	size   float64
	hits   []bool
	adv    []float64 // text-space advance of each glyph with its spacing
	spans  [][2]int  // the bytes of each glyph in codes
	gcodes []uint32  // the character code of each glyph
	bad    bool      // the glyphs do not match the string
}

type redImgCall struct {
	ctm device.Matrix
}

// redMC is an open marked-content sequence.
type redMC struct {
	idx     int // the BDC or BMC operator
	tag     string
	props   *Dict
	named   string // the /Properties resource name when props came from one
	mcid    int
	hasText bool
	removed bool
}

// redOp is the state of the operator in progress.
type redOp struct {
	name     string
	start    int
	operands []operand
	runs     []redRun
	pathHit  bool
	pathCTM  device.Matrix
	pathBox  device.Rect
	pats     []string // the tiling patterns this operator paints with
	removed  bool     // nothing of what the operator painted is left
	pathTile bool     // painted with a tiling pattern: its cell cannot be cut, so the path goes whole
	imgs     []redImgCall
	shHit    bool
	t3       int // index of the glyph whose procedure is running, in the last run
}

// redNewX is a resource entry added to a unit's XObject dictionary.
type redNewX struct {
	name string
	unit *redUnit  // a rewritten form
	img  *redImage // a blanked image
}

// redUnit is one rewritten content stream and what its resource dictionary
// must become. A page is a unit without a form.
type redUnit struct {
	form    *Stream
	data    []byte
	res     *Dict // the resources the content ran with
	ownRes  bool  // res is the stream's own entry, not inherited
	newX    []redNewX
	props   map[string]*Dict
	fonts   map[string]*Dict // fonts added (overlay text)
	used    [5]map[string]int
	shown   map[string]bool
	changed bool
	noPrune bool
	inherit []*redUnit // forms that use this unit's resources
	painted map[string]bool
}

const (
	redX = iota
	redF
	redG
	redP
	redS
)

var redCategories = [5]string{"XObject", "Font", "ExtGState", "Pattern", "Shading"}

// redFrame is a content stream being read.
type redFrame struct {
	kind    uint8
	src     streamSrc
	res     *Dict
	data    []byte
	rw      *contentRewrite
	edit    bool
	cur     redOp
	pathOps []int
	clipSet bool
	q       int
	inText  bool
	mc      []redMC
	unit    *redUnit
	child   *redUnit
	hit     bool
	changed bool
	used    [5]map[string]int
	shown   map[string]bool
	props   map[string]*Dict
	nameSeq int
	newX    []redNewX
	inherit []*redUnit
	painted map[string]bool // tiling patterns that something kept is painted with
}

// redCounts are the totals of one page.
type redCounts struct {
	glyphs, paths, blanked, removed, alt int
}

// redPlan is the result of planning one content tree: the root unit and the counts.
type redPlan struct {
	root   *redUnit
	counts redCounts
	mcids  map[int]bool
}

// redObserver is the interpreter observer and device of one planning run.
type redObserver struct {
	device.Base
	in       *interp
	cfg      *redCfg
	areas    *redAreaSet
	stack    []*redFrame
	clips    []device.Rect
	problems string
	counts   redCounts
	mcids    map[int]bool
	root     *redUnit
	overlay  *redOverlayPlan // drawn over the page after its content; nil for none
}

func (ro *redObserver) top() *redFrame {
	if len(ro.stack) == 0 {
		return nil
	}
	return ro.stack[len(ro.stack)-1]
}

func (ro *redObserver) problem(msg string) {
	if ro.problems == "" {
		ro.problems = msg
	}
}

func (ro *redObserver) anyMeets(b device.Rect) bool { return ro.areas.meets(b) }

func (ro *redObserver) glyphHit(b device.Rect) bool {
	if ro.cfg.fullyContained {
		return ro.areas.holdsAny(b)
	}
	return ro.areas.meets(b)
}

// ---- stream bracket ------------------------------------------------------------------------

func (ro *redObserver) beginStream(s *stream, src streamSrc, data []byte) {
	fr := &redFrame{kind: src.kind, src: src, res: s.res, data: data}
	fr.edit = src.kind == srcPage || src.kind == srcForm
	if p := ro.top(); p != nil && !p.edit {
		fr.edit = false // inside content that is not rewritten, nothing is
	}
	if fr.edit {
		fr.rw = newContentRewrite(data)
	}
	for i := range fr.used {
		fr.used[i] = map[string]int{}
	}
	fr.shown = map[string]bool{}
	ro.stack = append(ro.stack, fr)
}

func (ro *redObserver) endStream(s *stream) {
	n := len(ro.stack)
	if n == 0 {
		return
	}
	fr := ro.stack[n-1]
	ro.stack = ro.stack[:n-1]
	var parent *redFrame
	if n > 1 {
		parent = ro.stack[n-2]
	}
	if !fr.edit {
		if parent != nil && fr.src.stm != nil && fr.src.stm.Dict().Dict("Resources") == nil {
			// It runs on its parent's resources: what it selects must survive pruning there.
			for i := range fr.used {
				for n, k := range fr.used[i] {
					parent.used[i][n] += k
				}
			}
			for n := range fr.shown {
				parent.shown[n] = true
			}
			for n := range fr.used[redP] {
				if parent.painted == nil {
					parent.painted = map[string]bool{}
				}
				parent.painted[n] = true
			}
		}
		// A glyph procedure, pattern cell or soft mask: it is not rewritten, but what it
		// drew under an area takes its glyph (a Type 3 procedure) with it.
		if fr.kind == srcType3 && fr.hit && parent != nil && len(parent.cur.runs) > 0 {
			run := &parent.cur.runs[len(parent.cur.runs)-1]
			if parent.cur.t3 >= 0 && parent.cur.t3 < len(run.hits) {
				run.hits[parent.cur.t3] = true
			}
		}
		if fr.hit && parent != nil && fr.kind != srcType3 {
			parent.hit = true
		}
		return
	}
	open := len(fr.mc)
	for len(fr.mc) > 0 {
		ro.endMC(fr)
	}
	u := ro.finishUnit(fr, open)
	if parent != nil {
		parent.child = u
		if fr.kind == srcForm && !u.ownRes {
			parent.inherit = append(parent.inherit, u)
		}
		return
	}
	ro.root = u
}

// finishUnit turns a finished frame into a unit.
func (ro *redObserver) finishUnit(fr *redFrame, openMC int) *redUnit {
	u := &redUnit{form: fr.src.stm, res: fr.res, used: fr.used, shown: fr.shown, props: fr.props, newX: fr.newX, inherit: fr.inherit, painted: fr.painted}
	if fr.kind == srcPage {
		u.ownRes = true
	} else if fr.src.stm != nil {
		u.ownRes = fr.src.stm.Dict().Dict("Resources") != nil
	}
	if fr.kind == srcPage && ro.overlay != nil {
		ro.overlay.install(fr, u, openMC)
	}
	if fr.rw.changed() || fr.changed || len(fr.props) > 0 {
		u.changed = true
		u.data = fr.rw.bytes()
	}
	u.noPrune = redFontsNeedPage(fr.res)
	return u
}

// redFontsNeedPage reports a Type 3 font without resources of its own: its
// procedures may name anything in the page's resources.
func redFontsNeedPage(res *Dict) bool {
	if res == nil {
		return false
	}
	fd := res.Dict("Font")
	if fd == nil {
		return false
	}
	n := 0
	for _, k := range fd.Keys() {
		if n++; n > 4096 {
			return true
		}
		f := fd.Dict(k)
		if f == nil {
			continue
		}
		if st, _ := f.Name("Subtype"); st == "Type3" && f.Dict("Resources") == nil {
			return true
		}
	}
	return false
}

// ---- operators ----------------------------------------------------------------------------

func (ro *redObserver) beginOp(s *stream, op string, start, kwEnd int) {
	fr := ro.top()
	if fr == nil {
		return
	}
	fr.cur = redOp{name: op, start: start, t3: -1}
	if fr.edit {
		fr.cur.operands = append([]operand(nil), s.ops...)
	}
	fr.child = nil
}

func (ro *redObserver) markRemoved(fr *redFrame) {
	fr.changed = true
	for i := range fr.mc {
		fr.mc[i].removed = true
	}
}

func isPathBuild(op string) bool {
	switch op {
	case "m", "l", "c", "v", "y", "h", "re":
		return true
	}
	return false
}

func isPathPaint(op string) bool {
	switch op {
	case "S", "s", "f", "F", "f*", "B", "B*", "b", "b*":
		return true
	}
	return false
}

func (ro *redObserver) endOp(s *stream, end int) {
	fr := ro.top()
	if fr == nil {
		return
	}
	op := fr.cur.name
	// Which resources the stream selects is kept for every stream, rewritten or not.
	switch op {
	case "Tf":
		fr.noteName(redF, fr.cur.operands, 2)
	case "gs":
		fr.noteName(redG, fr.cur.operands)
	case "scn", "SCN", "sc", "SC":
		fr.noteName(redP, fr.cur.operands)
	case "sh":
		fr.noteName(redS, fr.cur.operands)
	case "Do":
		fr.noteName(redX, fr.cur.operands)
	}
	if !fr.edit {
		if op == "Tf" && len(fr.cur.operands) >= 2 {
			if o := fr.cur.operands[len(fr.cur.operands)-2]; o.kind == opName {
				fr.shown[o.s] = true
			}
		}
		return
	}
	idx := fr.rw.add(fr.cur.start, end, op == "BI")
	defer func() {
		if !fr.cur.removed {
			for _, n := range fr.cur.pats {
				if fr.painted == nil {
					fr.painted = map[string]bool{}
				}
				fr.painted[n] = true
			}
		}
	}()
	switch {
	case isPathBuild(op):
		fr.pathOps = append(fr.pathOps, idx)
	case isPathPaint(op):
		ro.pathPaint(fr, idx)
	case op == "n":
		fr.pathOps, fr.clipSet = fr.pathOps[:0], false
	case op == "W" || op == "W*":
		fr.clipSet = true
	case op == "Tj" || op == "TJ" || op == "'" || op == "\"":
		ro.textOp(fr, idx)
	case op == "Do":
		ro.doOp(fr, s, idx)
	case op == "BI":
		ro.inlineOp(fr, idx)
	case op == "sh":
		if fr.cur.shHit {
			fr.rw.drop(idx)
			fr.used[redS][fr.lastName(fr.cur.operands)]--
			ro.counts.paths++
			ro.markRemoved(fr)
		}
	case op == "BDC" || op == "BMC":
		ro.beginMC(fr, s, idx)
	case op == "EMC":
		ro.endMC(fr)
	case op == "q":
		fr.q++
	case op == "Q":
		if fr.q > 0 {
			fr.q--
		}
	case op == "BT":
		fr.inText = true
	case op == "ET":
		fr.inText = false
	}
}

// noteName records the resource name an operator selects. from is the 1-based
// position of the name counted from the end (default 1).
func (fr *redFrame) noteName(cat int, ops []operand, from ...int) {
	k := 1
	if len(from) > 0 {
		k = from[0]
	}
	if len(ops) < k {
		return
	}
	o := ops[len(ops)-k]
	if o.kind == opName {
		fr.used[cat][o.s]++
	}
}

// ---- paths --------------------------------------------------------------------------------

func (ro *redObserver) pathPaint(fr *redFrame, idx int) {
	c := &fr.cur
	hit := c.pathHit
	pathOps := fr.pathOps
	fr.pathOps = nil
	clip := fr.clipSet
	fr.clipSet = false
	if !hit {
		return
	}
	ro.counts.paths++
	ro.markRemoved(fr)
	switch {
	case clip:
		// The clip must stay (ISO 32000-2 8.5.4): only the painting goes.
		c.removed = true
		fr.rw.replace(idx, []byte("n"))
	case ro.cfg.clipOut && !c.pathTile && len(pathOps) > 0:
		if clipText, ok := ro.clipOutText(c.pathCTM, c.pathBox); ok {
			fr.rw.insertBefore(pathOps[0], clipText)
			fr.rw.insertAfter(idx, []byte("Q"))
			return
		}
		c.removed = true
		for _, i := range pathOps {
			fr.rw.drop(i)
		}
		fr.rw.drop(idx)
	default:
		c.removed = true
		for _, i := range pathOps {
			fr.rw.drop(i)
		}
		fr.rw.drop(idx)
	}
}

// clipOutText writes "q" and a clip that keeps everything but the areas that
// meet the path, in the user space of ctm.
func (ro *redObserver) clipOutText(ctm device.Matrix, box device.Rect) ([]byte, bool) {
	inv, ok := ctm.Invert()
	if !ok {
		return nil, false
	}
	w := &contentWriter{}
	w.op("q").line()
	const big = 1e7
	ro.areas.each(box, func(a redArea) bool {
		quad := func(x0, y0, x1, y1 float64) {
			pts := [4][2]float64{{x0, y0}, {x1, y0}, {x1, y1}, {x0, y1}}
			for i, p := range pts {
				ux, uy := inv.Apply(p[0], p[1])
				w.num(ux).num(uy)
				if i == 0 {
					w.op("m")
				} else {
					w.op("l")
				}
			}
			w.op("h")
		}
		quad(-big, -big, big, big)
		quad(a.r.X0, a.r.Y0, a.r.X1, a.r.Y1)
		w.op("W*").op("n").line()
		return true
	})
	return w.b, true
}

// ---- device -------------------------------------------------------------------------------

func (ro *redObserver) mark(hit bool) {
	if fr := ro.top(); fr != nil && hit {
		fr.hit = true
	}
}

func redStrokeBounds(p *device.Path, st *device.State, stroke bool) device.Rect {
	b := redBounds(p)
	if stroke {
		w := st.LineWidth / 2
		if w < 0 {
			w = 0
		}
		b = device.Rect{X0: b.X0 - w, Y0: b.Y0 - w, X1: b.X1 + w, Y1: b.Y1 + w}
	}
	return redTransform(b, st.CTM)
}

// Which parts of a path an operator paints.
const (
	redPaintFill = 1 << iota
	redPaintStroke
)

func (ro *redObserver) paintPath(p *device.Path, st *device.State, mode int) {
	fr := ro.top()
	if fr == nil || len(p.Points) == 0 {
		return
	}
	if mode&redPaintFill != 0 && st.Fill.Pattern != nil && st.Fill.Pattern.Kind == device.TilingPattern {
		fr.cur.pats = append(fr.cur.pats, st.Fill.Pattern.Name)
	}
	if mode&redPaintStroke != 0 && st.Stroke.Pattern != nil && st.Stroke.Pattern.Kind == device.TilingPattern {
		fr.cur.pats = append(fr.cur.pats, st.Stroke.Pattern.Name)
	}
	b := redStrokeBounds(p, st, mode&redPaintStroke != 0)
	if !ro.anyMeets(b) {
		return
	}
	fr.cur.pathHit = true
	fr.cur.pathBox = b
	fr.cur.pathCTM = st.CTM
	fr.hit = true
	if mode&redPaintFill != 0 && st.Fill.Pattern != nil && st.Fill.Pattern.Kind == device.TilingPattern ||
		mode&redPaintStroke != 0 && st.Stroke.Pattern != nil && st.Stroke.Pattern.Kind == device.TilingPattern {
		fr.cur.pathTile = true
	}
}

// FillPath implements device.Device.
func (ro *redObserver) FillPath(p *device.Path, _ device.FillRule, st *device.State) {
	ro.paintPath(p, st, redPaintFill)
}

// StrokePath implements device.Device.
func (ro *redObserver) StrokePath(p *device.Path, st *device.State) {
	ro.paintPath(p, st, redPaintStroke)
}

// FillStrokePath implements device.FillStroker.
func (ro *redObserver) FillStrokePath(p *device.Path, _ device.FillRule, st *device.State) {
	ro.paintPath(p, st, redPaintFill|redPaintStroke)
}

// Clip implements device.Device: the observer tracks clip bounds for sh.
func (ro *redObserver) Clip(p *device.Path, _ device.FillRule, st *device.State) {
	b := redTransform(redBounds(p), st.CTM)
	if len(ro.clips) > 0 {
		top := ro.clips[len(ro.clips)-1]
		b = device.Rect{X0: maxF(b.X0, top.X0), Y0: maxF(b.Y0, top.Y0), X1: minF(b.X1, top.X1), Y1: minF(b.Y1, top.Y1)}
	}
	ro.clips = append(ro.clips, b)
}

// ClipText implements device.Device.
func (ro *redObserver) ClipText(_ []*device.GlyphRun, _ *device.State) {
	top := device.InfiniteRect
	if len(ro.clips) > 0 {
		top = ro.clips[len(ro.clips)-1]
	}
	ro.clips = append(ro.clips, top)
}

// PopClip implements device.Device.
func (ro *redObserver) PopClip() {
	if len(ro.clips) > 0 {
		ro.clips = ro.clips[:len(ro.clips)-1]
	}
}

func maxF(a, b float64) float64 {
	if a > b {
		return a
	}
	return b
}

func minF(a, b float64) float64 {
	if a < b {
		return a
	}
	return b
}

// PaintShading implements device.Device.
func (ro *redObserver) PaintShading(sh *device.Shading, st *device.State) {
	fr := ro.top()
	if fr == nil {
		return
	}
	ext := device.InfiniteRect
	if len(ro.clips) > 0 {
		ext = ro.clips[len(ro.clips)-1]
	}
	if ext.X0 > ext.X1 || ext.Y0 > ext.Y1 {
		return
	}
	if ro.anyMeets(ext) {
		fr.cur.shHit = true
		fr.hit = true
	}
}

// DrawImage implements device.Device.
func (ro *redObserver) DrawImage(_ *device.Image, st *device.State) {
	fr := ro.top()
	if fr == nil {
		return
	}
	fr.cur.imgs = append(fr.cur.imgs, redImgCall{ctm: st.CTM})
	if ro.anyMeets(redTransform(device.Rect{X0: 0, Y0: 0, X1: 1, Y1: 1}, st.CTM)) {
		fr.hit = true
	}
}

// BeginType3Glyph implements device.Device: the next glyph of the last run with this code.
func (ro *redObserver) BeginType3Glyph(g *device.Type3Glyph, _ *device.State) {
	fr := ro.top()
	if fr == nil || len(fr.cur.runs) == 0 {
		return
	}
	run := &fr.cur.runs[len(fr.cur.runs)-1]
	for i := fr.cur.t3 + 1; i < len(run.gcodes); i++ {
		if int(run.gcodes[i]) == g.Code {
			fr.cur.t3 = i
			return
		}
	}
	fr.cur.t3 = -1
}

// ShowText implements device.Device.
func (ro *redObserver) ShowText(run *device.GlyphRun, st *device.State) {
	fr := ro.top()
	if fr == nil {
		return
	}
	r := redRun{codes: append([]byte(nil), run.Codes...), size: run.Size}
	if f := ro.in.gs.font; f != nil {
		r.tf = f.tf
		if f.dev != nil {
			r.font = f.dev.Name
		}
	}
	r.hits = make([]bool, len(run.Glyphs))
	r.adv = make([]float64, len(run.Glyphs))
	r.gcodes = make([]uint32, len(run.Glyphs))
	// The byte span of each glyph, read as the interpreter reads the string.
	if r.tf != nil {
		for i := 0; i < len(r.codes); {
			code, n := r.tf.nextCode(r.codes[i:])
			if n < 1 {
				n = 1
			}
			end := i + n
			if end > len(r.codes) {
				end = len(r.codes)
			}
			r.spans = append(r.spans, [2]int{i, end})
			if len(r.spans) <= len(run.Glyphs) {
				space := r.tf.isWordSpace(code, n)
				j := len(r.spans) - 1
				r.gcodes[j] = code
				var d float64
				if run.Vertical {
					d = float64(run.Glyphs[j].W1*run.Size) + run.CharSpacing
				} else {
					d = float64(run.Glyphs[j].Width*run.Size) + run.CharSpacing
				}
				if space {
					d += run.WordSpacing
				}
				r.adv[j] = d
			}
			i = end
		}
	}
	r.bad = r.tf == nil || len(r.spans) != len(run.Glyphs)
	if run.Mode.Fills() && st.Fill.Pattern != nil && st.Fill.Pattern.Kind == device.TilingPattern {
		fr.cur.pats = append(fr.cur.pats, st.Fill.Pattern.Name)
	}
	if run.Mode.Strokes() && st.Stroke.Pattern != nil && st.Stroke.Pattern.Kind == device.TilingPattern {
		fr.cur.pats = append(fr.cur.pats, st.Stroke.Pattern.Name)
	}
	for i := range run.Glyphs {
		if run.Size != 0 {
			r.hits[i] = ro.glyphHit(redGlyphBox(run, i, st.CTM))
		}
		if r.hits[i] {
			fr.hit = true
		}
	}
	fr.cur.runs = append(fr.cur.runs, r)
	fr.cur.t3 = -1
}

// ---- text ---------------------------------------------------------------------------------

type redTextItem struct {
	str  []byte
	num  float64
	isNo bool
}

func (ro *redObserver) textOp(fr *redFrame, idx int) {
	c := &fr.cur
	var items []redTextItem
	ops := c.operands
	switch c.name {
	case "TJ":
		if len(ops) == 0 || ops[len(ops)-1].kind != opObj {
			return
		}
		arr, _ := ops[len(ops)-1].obj.(*Array)
		if arr == nil {
			return
		}
		for i := 0; i < arr.Len(); i++ {
			switch v := arr.Get(i).(type) {
			case String:
				items = append(items, redTextItem{str: []byte(v)})
			case Int, Real:
				items = append(items, redTextItem{num: toReal(v, 0), isNo: true})
			}
		}
	default:
		if len(ops) == 0 || ops[len(ops)-1].kind != opStr {
			return
		}
		items = []redTextItem{{str: ops[len(ops)-1].b}}
	}
	// Match the strings of the operator, in order, with the runs the device saw. A string the
	// interpreter skipped (no font, or empty) has no run.
	runs := make([]*redRun, len(items))
	k := 0
	any := false
	for i, it := range items {
		if it.isNo || len(it.str) == 0 || ro.in.gs.font == nil {
			continue
		}
		if k >= len(c.runs) {
			ro.problem("a text operator whose glyphs do not match its string")
			return
		}
		r := &c.runs[k]
		k++
		if r.bad || !bytes.Equal(r.codes, it.str) {
			ro.problem("a text operator whose glyphs do not match its string")
			return
		}
		runs[i] = r
		for _, h := range r.hits {
			any = any || h
		}
	}
	if !any {
		for _, r := range runs {
			if r != nil && len(r.hits) > 0 && r.font != "" {
				fr.shown[r.font] = true
			}
		}
		return
	}
	w := &contentWriter{}
	w.raw("[")
	pending := 0.0
	flush := func() {
		if pending != 0 {
			w.num(pending)
			pending = 0
		}
	}
	removedHere := 0
	for i, it := range items {
		r := runs[i]
		if r == nil {
			if it.isNo {
				flush()
				w.num(it.num)
			} else {
				w.str(it.str)
			}
			continue
		}
		start := -1
		kept := 0
		for gi, sp := range r.spans {
			if r.hits[gi] {
				removedHere++
				if start >= 0 {
					w.str(r.codes[start:sp[0]])
					start = -1
				}
				pending += -r.adv[gi] * 1000 / r.size
				continue
			}
			kept++
			if start < 0 {
				flush()
				start = sp[0]
			}
		}
		if start >= 0 {
			w.str(r.codes[start:])
		}
		if kept > 0 && r.font != "" {
			fr.shown[r.font] = true
		}
	}
	flush()
	w.raw("]").op("TJ")
	var out []byte
	switch c.name {
	case "'":
		out = append([]byte("T*\n"), w.b...)
	case "\"":
		pre := &contentWriter{}
		if len(ops) >= 3 {
			pre.num(ops[len(ops)-3].f).op("Tw").num(ops[len(ops)-2].f).op("Tc")
		}
		pre.op("T*").line()
		out = append(pre.b, w.b...)
	default:
		out = w.b
	}
	fr.rw.replace(idx, out)
	keptAny := false
	for _, r := range runs {
		if r == nil {
			continue
		}
		for _, h := range r.hits {
			keptAny = keptAny || !h
		}
	}
	c.removed = !keptAny
	ro.counts.glyphs += removedHere
	ro.markRemoved(fr)
}

// ---- images -------------------------------------------------------------------------------

// lastName returns the name operand of an operator.
func (fr *redFrame) lastName(ops []operand) string {
	if len(ops) > 0 && ops[len(ops)-1].kind == opName {
		return ops[len(ops)-1].s
	}
	return ""
}

func (ro *redObserver) inlineOp(fr *redFrame, idx int) {
	for _, ic := range fr.cur.imgs {
		if ro.anyMeets(redTransform(device.Rect{X0: 0, Y0: 0, X1: 1, Y1: 1}, ic.ctm)) {
			fr.rw.drop(idx)
			ro.counts.removed++
			ro.markRemoved(fr)
			return
		}
	}
}

func (ro *redObserver) newName(fr *redFrame, base string, taken func(string) bool) string {
	for {
		fr.nameSeq++
		n := base + "Rd" + strconv.Itoa(fr.nameSeq)
		if !taken(n) {
			return n
		}
	}
}

func (ro *redObserver) doOp(fr *redFrame, s *stream, idx int) {
	c := &fr.cur
	if len(c.operands) == 0 || c.operands[len(c.operands)-1].kind != opName {
		return
	}
	name := c.operands[len(c.operands)-1].s
	xd := s.res.Dict("XObject")
	if xd == nil {
		return
	}
	stm, _ := xd.Get(name).(*Stream)
	if stm == nil {
		return
	}
	taken := func(n string) bool {
		if xd.Has(n) {
			return true
		}
		for _, x := range fr.newX {
			if x.name == n {
				return true
			}
		}
		return false
	}
	if sub, _ := stm.Dict().Name("Subtype"); sub == "Image" {
		if len(c.imgs) == 0 {
			return
		}
		ic := c.imgs[0]
		if !ro.anyMeets(redTransform(device.Rect{X0: 0, Y0: 0, X1: 1, Y1: 1}, ic.ctm)) {
			return
		}
		cells := func(w, h int) redCells { return ro.cellFunc(ic.ctm, w, h) }
		img, whole, err := redBlankImage(ro.in.doc, stm, s.res, ro.cfg.decoders, cells)
		switch {
		case err != nil:
			ro.problem("an image could not be read: " + err.Error())
		case whole:
			fr.rw.drop(idx)
			fr.used[redX][name]--
			ro.counts.removed++
			ro.markRemoved(fr)
		case img != nil:
			nn := ro.newName(fr, name, taken)
			fr.newX = append(fr.newX, redNewX{name: nn, img: img})
			fr.rw.replace(idx, []byte("/"+nn+" Do"))
			fr.used[redX][nn]++
			fr.used[redX][name]--
			ro.counts.blanked++
			ro.markRemoved(fr)
		}
		return
	}
	// A form: if its content was rewritten, this use gets the copy.
	if ch := fr.child; ch != nil && ch.changed {
		nn := ro.newName(fr, name, taken)
		fr.newX = append(fr.newX, redNewX{name: nn, unit: ch})
		fr.rw.replace(idx, []byte("/"+nn+" Do"))
		fr.used[redX][nn]++
		fr.used[redX][name]--
		ro.markRemoved(fr)
	}
}

// cellFunc returns the test "pixel (x, y) of a w-by-h image meets an area" for an image drawn with ctm, and the
// range of pixels worth testing: those the areas' union box can reach.
func (ro *redObserver) cellFunc(ctm device.Matrix, w, h int) redCells {
	fw, fh := float64(w), float64(h)
	c := redCells{x1: w, y1: h}
	c.fn = func(x, y int) bool {
		u0, u1 := float64(x)/fw, float64(x+1)/fw
		v0, v1 := 1-float64(y+1)/fh, 1-float64(y)/fh
		b := redTransform(device.Rect{X0: u0, Y0: v0, X1: u1, Y1: v1}, ctm)
		return ro.anyMeets(b)
	}
	if inv, ok := ctm.Invert(); ok && len(ro.areas.a) > 0 {
		u := device.Rect{X0: math.Inf(1), Y0: math.Inf(1), X1: math.Inf(-1), Y1: math.Inf(-1)}
		for _, a := range ro.areas.a {
			r := redTransform(a.r, inv)
			u = device.Rect{X0: math.Min(u.X0, r.X0), Y0: math.Min(u.Y0, r.Y0), X1: math.Max(u.X1, r.X1), Y1: math.Max(u.Y1, r.Y1)}
		}
		if u.IsFinite() {
			clampI := func(v float64, hi int) int {
				if v < 0 {
					return 0
				}
				if v > float64(hi) {
					return hi
				}
				return int(v)
			}
			c.x0, c.x1 = clampI(math.Floor(u.X0*fw)-1, w), clampI(math.Ceil(u.X1*fw)+1, w)
			c.y0, c.y1 = clampI(math.Floor((1-u.Y1)*fh)-1, h), clampI(math.Ceil((1-u.Y0)*fh)+1, h)
		}
	}
	return c
}

// redCells selects the pixels of an image to blank.
type redCells struct {
	fn             func(x, y int) bool
	x0, y0, x1, y1 int
}
