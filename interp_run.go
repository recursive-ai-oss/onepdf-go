package onepdf

import (
	"context"
	"math"

	"recursiveai.org/go/onepdf/device"
	"recursiveai.org/go/onepdf/internal/lex"
)

// gstate is the interpreter's graphics state: what a device sees plus the
// colour spaces and text state it needs to interpret later operators.
type gstate struct {
	st               device.State
	fillCS, strokeCS *colorSpace

	font       *fontEntry
	size       float64
	tc, tw, th float64 // character spacing, word spacing, horizontal scale (a factor)
	tl, rise   float64
	mode       device.RenderMode
}

type frame struct {
	gs   gstate
	clip int
}

type fontKey struct {
	dict *Dict
	name string
}

type patKey struct {
	dict *Dict
	base device.Matrix
}

// interp is one run of the interpreter over a page.
type interp struct {
	doc *Document
	ctx context.Context
	dev device.Device
	cfg *interpConfig

	maxOps, maxRec int
	maxCalls       int // device calls per page; 0 means no bound
	maxGlyphs      int // glyphs per page; 0 means no bound
	calls, glyphs  int // device calls and glyphs so far on this page
	opFree         [][]operand
	runBuf         device.GlyphRun // reused by showString for runs no one keeps
	glyphBuf       []device.Glyph
	strBuf         []byte // a TJ string, reused for each one

	csCache  map[csKey]*colorSpace
	fonts    map[fontKey]*fontEntry
	patterns map[patKey]*device.Pattern
	shadings map[Object]*device.Shading
	active   map[any]bool

	gs        gstate
	stack     []frame
	clipDepth int
	ocNames   []string       // names of the optional content groups around the operator, kept while an observer watches
	obs       interpObserver // watches the operators and what they draw; nil outside redaction
	src       streamSrc      // what the next runStream call executes, set by its caller for obs
	ops       int
	depth     int
	hidden    int
	err       error // set when a limit or cancellation stops the page
	pageInfo  device.Page
	base      device.Matrix // maps the current content stream's initial user space to the output
	diagSeen  map[string]bool
	oc        *ocState
	images    map[imageKey]*device.Image
}

func newInterp(doc *Document, ctx context.Context, dev device.Device, cfg *interpConfig) *interp {
	if ctx == nil {
		ctx = context.Background()
	}
	in := &interp{doc: doc, ctx: ctx, dev: dev, cfg: cfg,
		csCache:  map[csKey]*colorSpace{},
		fonts:    map[fontKey]*fontEntry{},
		patterns: map[patKey]*device.Pattern{},
		shadings: map[Object]*device.Shading{},
		active:   map[any]bool{},
		diagSeen: map[string]bool{},
	}
	in.maxOps = int(bound(int64(doc.limits.MaxOperators)))
	in.maxRec = int(bound(int64(doc.limits.MaxRecursion)))
	if doc.limits.MaxOperators == 0 {
		in.maxOps = 1 << 24
	}
	if doc.limits.MaxRecursion == 0 {
		in.maxRec = 32
	}
	in.maxCalls = int(bound(int64(doc.limits.MaxDeviceCalls)))
	if doc.limits.MaxDeviceCalls == 0 {
		in.maxCalls = interpMaxDeviceCalls
	}
	in.maxGlyphs = int(bound(int64(doc.limits.MaxGlyphs)))
	if doc.limits.MaxGlyphs == 0 {
		in.maxGlyphs = interpMaxGlyphs
	}
	return in
}

func (in *interp) warn(format string, args ...any) {
	msg := sprintf(format, args...)
	if in.diagSeen[msg] {
		return
	}
	in.diagSeen[msg] = true
	in.doc.note(DiagWarning, 0, 0, "%s", msg)
}

// skipOverBudget reports a function that may run past Limits.MaxFunctionOps
// and records it: a warning, and in a strict document an error matching
// ErrLimit that stops the page. The check is made where the function is read,
// so the caller can leave out what would be drawn from a cut-off evaluation
// (a shading) or knows the colours are not reliable (a tint transform).
func (in *interp) skipOverBudget(fn pdfFunction, what string) bool {
	if !fn.overBudget() {
		return false
	}
	in.warn("%s can run past the operation limit (%d); its colours are not reliable", what, in.doc.limits.MaxFunctionOps)
	if in.doc.cfg.strict && in.err == nil {
		in.err = limitErr("function operations", int64(in.doc.limits.MaxFunctionOps))
	}
	return true
}

func (in *interp) initialState(base device.Matrix) {
	st := device.NewState()
	st.CTM = base
	in.gs = gstate{st: st, fillCS: csDeviceGray, strokeCS: csDeviceGray, th: 1}
	in.stack = in.stack[:0]
	in.clipDepth = 0
	in.base = base
}

// page interprets p: content, then annotations.
func (in *interp) runPage(p *Page) error {
	if err := in.ctx.Err(); err != nil {
		return err
	}
	in.pageInfo = p.pageGeometry(in.cfg)
	in.initOC()
	in.initialState(in.pageInfo.Base)
	in.dev.BeginPage(&in.pageInfo)
	res := p.Resources()
	if res == nil {
		res = NewDict()
	}
	data := in.pageContent(p)
	in.runStream(data, res, false)
	in.popClips(0)
	if in.err == nil && in.cfg.annots != AnnotationsNone {
		in.annotations(p)
	}
	in.dev.EndPage()
	return in.err
}

// pageContent concatenates the page's content streams, with a space between
// them (ISO 32000-2 7.8.2: a token never spans two streams).
func (in *interp) pageContent(p *Page) []byte {
	var out []byte
	add := func(s *Stream) {
		b, err := s.Decode()
		if err != nil && len(b) == 0 {
			in.warn("page content stream could not be decoded: %v", err)
			return
		}
		if out == nil {
			// One stream, the common case, is used as decoded (and cached); the
			// capacity is cut so a later append copies instead of writing into it.
			out = b[:len(b):len(b)]
			return
		}
		out = append(out, '\n')
		out = append(out, b...)
	}
	switch c := p.dict.Get("Contents").(type) {
	case *Stream:
		add(c)
	case *Array:
		for i := 0; i < c.Len() && i < 1<<16; i++ {
			if s, ok := c.Get(i).(*Stream); ok {
				add(s)
			}
		}
	}
	return out
}

// popClips undoes clips until depth remain.
func (in *interp) popClips(depth int) {
	for in.clipDepth > depth {
		in.dev.PopClip()
		in.clipDepth--
	}
}

// operand is one value on the operand stack.
type operand struct {
	kind uint8
	f    float64
	s    string
	b    []byte
	obj  Object
}

const (
	opNum uint8 = iota
	opName
	opStr
	opObj
	opBool
)

// stream is the per-content-stream execution state.
type stream struct {
	nbuf      [8]float64
	res       *Dict
	path      device.Path
	cx, cy    float64 // current point
	sx, sy    float64 // start of the current subpath
	hasCur    bool
	clip      int // 0 none, 1 nonzero, 2 evenodd, pending for the next painting operator
	tm, tlm   device.Matrix
	textClip  []*device.GlyphRun
	inText    bool
	mc        []bool // marked-content stack: true when the sequence is hidden
	qBase     int
	clipBase  int
	uncolored bool // colour operators are ignored (uncoloured tiling cell, Type 3 d1 glyph)
	lastEnd   int  // where the last executed operator ended in the stream data
	ops       []operand
	compat    int
}

// runStream executes one content stream. res are its resources. uncolored
// ignores colour-setting operators.
func (in *interp) runStream(data []byte, res *Dict, uncolored bool) {
	s := &stream{res: res, tm: device.Identity, tlm: device.Identity, qBase: len(in.stack), clipBase: in.clipDepth, uncolored: uncolored}
	// Operand buffers are recycled: a page that draws forms millions of times
	// would otherwise allocate one per draw.
	if n := len(in.opFree); n > 0 {
		s.ops, in.opFree = in.opFree[n-1][:0], in.opFree[:n-1]
	} else {
		s.ops = make([]operand, 0, 16)
	}
	defer func() {
		clear(s.ops[:cap(s.ops)]) // drop references to objects and strings
		if cap(s.ops) <= 1<<12 && len(in.opFree) < 64 {
			in.opFree = append(in.opFree, s.ops[:0])
		}
	}()
	p := newParser(data, in.doc, in.doc.newest)
	defer p.release()
	lx := &p.lx
	if in.obs != nil {
		src := in.src
		in.src = streamSrc{}
		in.obs.beginStream(s, src, data)
	}
	opStart := 0
	var tok lex.Token
	for in.err == nil {
		lx.NextInto(&tok)
		if len(s.ops) == 0 {
			opStart = tok.Start
		}
		switch tok.Kind {
		case lex.EOF:
			in.finishStream(s)
			return
		case lex.Int:
			in.push(s, operand{kind: opNum, f: float64(tok.Int)})
		case lex.Real:
			in.push(s, operand{kind: opNum, f: tok.Real})
		case lex.Name:
			in.push(s, operand{kind: opName, s: in.doc.name(tok.Bytes)})
		case lex.String:
			b := make([]byte, len(tok.Bytes))
			copy(b, tok.Bytes)
			in.push(s, operand{kind: opStr, b: b})
		case lex.ArrayOpen, lex.DictOpen:
			lx.SetPos(tok.Start)
			obj, _, err := p.next()
			if err != nil {
				in.finishStream(s)
				return
			}
			in.push(s, operand{kind: opObj, obj: obj})
		case lex.Keyword:
			kw := tok.Bytes
			switch string(kw) {
			case "true":
				in.push(s, operand{kind: opBool, f: 1})
				continue
			case "false":
				in.push(s, operand{kind: opBool, f: 0})
				continue
			case "null":
				in.push(s, operand{kind: opObj})
				continue
			}
			in.ops++
			if in.ops > in.maxOps && in.maxOps > 0 {
				in.err = limitErr("content operators", int64(in.maxOps))
				in.finishStream(s)
				return
			}
			if in.ops&1023 == 0 {
				if err := in.ctx.Err(); err != nil {
					in.err = err
					in.finishStream(s)
					return
				}
			}
			if in.obs != nil {
				in.obs.beginOp(s, string(kw), opStart, tok.End)
			}
			if string(kw) == "BI" {
				in.inlineImage(s, p)
			} else {
				in.operator(s, kw)
			}
			s.lastEnd = lx.Pos()
			if in.obs != nil {
				in.obs.endOp(s, s.lastEnd)
			}
			s.ops = s.ops[:0]
		default:
			// A stray delimiter: skip it and keep the operands.
		}
	}
	in.finishStream(s)
}

func (in *interp) push(s *stream, o operand) {
	// Only the last 4096 operands can matter; trim in one move per 4096 pushes
	// so a run of millions of operands stays linear.
	if len(s.ops) >= 2<<12 {
		n := copy(s.ops, s.ops[len(s.ops)-1<<12:])
		s.ops = s.ops[:n]
	}
	s.ops = append(s.ops, o)
}

// finishStream closes what the stream left open so every bracket balances.
func (in *interp) finishStream(s *stream) {
	if in.obs != nil {
		in.obs.endStream(s)
	}
	if s.inText {
		in.endText(s)
	}
	for len(s.mc) > 0 {
		in.endMC(s)
	}
	for len(in.stack) > s.qBase {
		in.stack = in.stack[:len(in.stack)-1]
	}
	in.popClips(s.clipBase)
}

// nums returns the last n operands as numbers, false if there are fewer or
// one is not a finite number.
func (s *stream) nums(n int) ([]float64, bool) {
	if len(s.ops) < n {
		return nil, false
	}
	// The result lives in the stream, so it stays valid until the next call and
	// costs no allocation; every caller reads it before asking again.
	out := s.nbuf[:0]
	for _, o := range s.ops[len(s.ops)-n:] {
		if o.kind != opNum || math.IsNaN(o.f) || math.IsInf(o.f, 0) {
			return nil, false
		}
		out = append(out, o.f)
	}
	return out, true
}

func (s *stream) name(i int) (string, bool) {
	if i < 0 || i >= len(s.ops) || s.ops[i].kind != opName {
		return "", false
	}
	return s.ops[i].s, true
}

func (in *interp) operator(s *stream, kw []byte) {
	st := &in.gs.st
	switch string(kw) {
	// ---- graphics state ----
	case "q":
		if len(in.stack) >= 1<<16 {
			in.warn("graphics state stack too deep")
			return
		}
		in.stack = append(in.stack, frame{gs: in.gs, clip: in.clipDepth})
	case "Q":
		if len(in.stack) <= s.qBase {
			in.warn("Q with no matching q")
			return
		}
		f := in.stack[len(in.stack)-1]
		in.stack = in.stack[:len(in.stack)-1]
		in.popClips(f.clip)
		in.gs = f.gs
	case "cm":
		if v, ok := s.nums(6); ok {
			st.CTM = device.Matrix{A: v[0], B: v[1], C: v[2], D: v[3], E: v[4], F: v[5]}.Mul(st.CTM)
		}
	case "w":
		if v, ok := s.nums(1); ok {
			st.LineWidth = math.Abs(v[0])
		}
	case "J":
		if v, ok := s.nums(1); ok && v[0] >= 0 && v[0] <= 2 {
			st.Cap = device.LineCap(v[0])
		}
	case "j":
		if v, ok := s.nums(1); ok && v[0] >= 0 && v[0] <= 2 {
			st.Join = device.LineJoin(v[0])
		}
	case "M":
		if v, ok := s.nums(1); ok {
			st.MiterLimit = v[0]
		}
	case "d":
		if len(s.ops) >= 2 && s.ops[len(s.ops)-2].kind == opObj {
			arr, _ := s.ops[len(s.ops)-2].obj.(*Array)
			in.setDash(arr, s.ops[len(s.ops)-1].f)
		}
	case "ri":
		if n, ok := s.name(len(s.ops) - 1); ok {
			in.setIntent(n)
		}
	case "i":
		if v, ok := s.nums(1); ok {
			st.Flatness = v[0]
		}
	case "gs":
		if n, ok := s.name(len(s.ops) - 1); ok {
			in.extGState(s, n)
		}

	// ---- path construction ----
	case "m":
		if v, ok := s.nums(2); ok {
			s.path.Move(v[0], v[1])
			s.cx, s.cy, s.sx, s.sy, s.hasCur = v[0], v[1], v[0], v[1], true
		}
	case "l":
		if v, ok := s.nums(2); ok {
			if !s.hasCur {
				s.path.Move(v[0], v[1])
				s.sx, s.sy = v[0], v[1]
				s.hasCur = true
			} else {
				s.path.Line(v[0], v[1])
			}
			s.cx, s.cy = v[0], v[1]
		}
	case "c":
		if v, ok := s.nums(6); ok && s.hasCur {
			s.path.Cubic(v[0], v[1], v[2], v[3], v[4], v[5])
			s.cx, s.cy = v[4], v[5]
		}
	case "v":
		if v, ok := s.nums(4); ok && s.hasCur {
			s.path.Cubic(s.cx, s.cy, v[0], v[1], v[2], v[3])
			s.cx, s.cy = v[2], v[3]
		}
	case "y":
		if v, ok := s.nums(4); ok && s.hasCur {
			s.path.Cubic(v[0], v[1], v[2], v[3], v[2], v[3])
			s.cx, s.cy = v[2], v[3]
		}
	case "h":
		if s.hasCur && !s.path.Empty() {
			s.path.Close()
			s.cx, s.cy = s.sx, s.sy
		}
	case "re":
		if v, ok := s.nums(4); ok {
			s.path.Rect(v[0], v[1], v[2], v[3])
			s.cx, s.cy, s.sx, s.sy, s.hasCur = v[0], v[1], v[0], v[1], true
		}

	// ---- path painting ----
	case "S":
		in.paint(s, false, true, false, device.NonZero)
	case "s":
		in.paint(s, false, true, true, device.NonZero)
	case "f", "F":
		in.paint(s, true, false, false, device.NonZero)
	case "f*":
		in.paint(s, true, false, false, device.EvenOdd)
	case "B":
		in.paint(s, true, true, false, device.NonZero)
	case "B*":
		in.paint(s, true, true, false, device.EvenOdd)
	case "b":
		in.paint(s, true, true, true, device.NonZero)
	case "b*":
		in.paint(s, true, true, true, device.EvenOdd)
	case "n":
		in.paint(s, false, false, false, device.NonZero)
	case "W":
		s.clip = 1
	case "W*":
		s.clip = 2

	// ---- colour ----
	case "g", "G", "rg", "RG", "k", "K":
		in.deviceColor(s, string(kw))
	case "cs", "CS":
		in.setColorSpace(s, kw[0] == 'c')
	case "sc", "scn", "SC", "SCN":
		in.setColor(s, kw[0] == 's')
	case "sh":
		if n, ok := s.name(len(s.ops) - 1); ok {
			in.paintShading(s, n)
		}

	// ---- XObjects, marked content ----
	case "Do":
		if n, ok := s.name(len(s.ops) - 1); ok {
			in.doXObject(s, n)
		}
	case "BMC":
		if n, ok := s.name(len(s.ops) - 1); ok {
			in.beginMC(s, n, nil)
		}
	case "BDC":
		if len(s.ops) >= 2 {
			if n, ok := s.name(len(s.ops) - 2); ok {
				in.beginMC(s, n, &s.ops[len(s.ops)-1])
			}
		}
	case "EMC":
		if len(s.mc) > 0 {
			in.endMC(s)
		}
	case "MP", "DP", "d0":
	case "d1":
		s.uncolored = true
	case "BX":
		s.compat++
	case "EX":
		if s.compat > 0 {
			s.compat--
		}

	// ---- text ----
	case "BT":
		if s.inText {
			in.endText(s)
		}
		s.inText = true
		s.tm, s.tlm = device.Identity, device.Identity
	case "ET":
		if s.inText {
			in.endText(s)
		}
	case "Tc", "Tw", "Tz", "TL", "Ts", "Tr", "Tf", "Td", "TD", "Tm", "T*", "Tj", "TJ", "'", "\"":
		in.textOperator(s, string(kw))

	default:
		if s.compat == 0 {
			in.warn("unknown content operator %q", string(kw))
		}
	}
}

func (in *interp) setDash(arr *Array, phase float64) {
	st := &in.gs.st
	if arr == nil || math.IsNaN(phase) || math.IsInf(phase, 0) {
		return
	}
	var d []float64
	sum := 0.0
	for i := 0; i < arr.Len() && i < 1<<10; i++ {
		v := arr.Real(i, 0)
		if v < 0 || math.IsNaN(v) || math.IsInf(v, 0) {
			d, sum = nil, 0
			break
		}
		d = append(d, v)
		sum += v
	}
	if sum == 0 {
		d = nil
		phase = 0
		if arr.Len() > 0 {
			phase = 0
		}
	}
	st.Dash, st.DashPhase = d, phase
}

// Defaults of the per-page budgets (Limits.MaxDeviceCalls and
// Limits.MaxGlyphs) that keep one page's output bounded: a page that asks for
// more device calls or glyphs than real documents ever show stops with a
// limit error after the device has received what came before.
const (
	interpMaxDeviceCalls = 1 << 21
	interpMaxGlyphs      = 1 << 19
)

// spendCall counts one device call and reports whether it may be made. Past
// the budget it stops the page.
func (in *interp) spendCall() bool {
	if in.err != nil {
		return false
	}
	in.calls++
	if in.maxCalls > 0 && in.calls > in.maxCalls {
		in.err = limitErr("device calls per page", int64(in.maxCalls))
		return false
	}
	return true
}

// paint finishes a path: paints it, applies a pending clip, and clears it.
func (in *interp) paint(s *stream, fill, stroke, closePath bool, rule device.FillRule) {
	defer func() {
		s.path.Reset()
		s.clip = 0
		s.hasCur = false
	}()
	if closePath && !s.path.Empty() {
		s.path.Close()
	}
	if len(s.path.Points) < 2 {
		return // a lone move paints and clips nothing
	}
	st := &in.gs.st
	if in.hidden == 0 {
		if (fill || stroke) && in.spendCall() {
			switch {
			case fill && stroke:
				device.FillStroke(in.dev, &s.path, rule, st)
			case fill:
				in.dev.FillPath(&s.path, rule, st)
			case stroke:
				in.dev.StrokePath(&s.path, st)
			}
		}
	}
	if s.clip != 0 && in.spendCall() {
		r := device.NonZero
		if s.clip == 2 {
			r = device.EvenOdd
		}
		in.dev.Clip(&s.path, r, st)
		in.clipDepth++
	}
}
