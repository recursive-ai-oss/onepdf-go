package onepdf

import (
	"context"
	"math"
	"strconv"
	"strings"

	"recursiveai.org/go/onepdf/device"
)

// Text that shows .notdef: a code the embedded font program has no glyph for
// draws the font's glyph 0, a box or nothing. ISO 14289-1 7.21.8 forbids that
// even when the text is never drawn (an OCR layer, hidden content), and
// ISO 19005 6.2.11.8 forbids it in PDF/A.

// ocGroupNames names the optional content group or membership dictionary an
// /OC marked-content property list points at. A membership dictionary lists
// the names of its groups; one that lists another membership dictionary (or
// itself) is followed with an explicit stack and a visited set, so a loop in
// the file ends the walk instead of the stack.
func ocGroupNames(pd Object) string {
	d, _ := pd.(*Dict)
	if d == nil {
		return ""
	}
	if ty, _ := d.Name("Type"); ty != "OCMD" {
		if s, ok := d.Text("Name"); ok {
			return decodeTextString(s)
		}
		return ""
	}
	// Each frame is a membership dictionary and the next entry of its /OCGs to read.
	type frame struct {
		members []Object
		next    int
	}
	members := func(d *Dict) []Object {
		switch g := d.Get("OCGs").(type) {
		case *Dict:
			return []Object{g}
		case *Array:
			var out []Object
			for i := 0; i < g.Len() && i < 64; i++ {
				out = append(out, g.Get(i))
			}
			return out
		}
		return nil
	}
	var names []string
	seen := map[*Dict]bool{d: true}
	stack := []frame{{members: members(d)}}
	for len(stack) > 0 && len(names) < ocNameCap {
		top := &stack[len(stack)-1]
		if top.next >= len(top.members) {
			stack = stack[:len(stack)-1]
			continue
		}
		gd, _ := top.members[top.next].(*Dict)
		top.next++
		if gd == nil || seen[gd] {
			continue
		}
		if ty, _ := gd.Name("Type"); ty == "OCMD" {
			if len(stack) < maxOCDepth {
				seen[gd] = true
				stack = append(stack, frame{members: members(gd)})
			}
			continue
		}
		n := ""
		if s, ok := gd.Text("Name"); ok {
			n = decodeTextString(s)
		}
		names = append(names, n)
	}
	return strings.Join(names, ", ")
}

// ocNameCap bounds the names collected from one membership dictionary.
const ocNameCap = 4096

// NotdefSource says where a text operator was found.
type NotdefSource int

const (
	// NotdefInPage is the page's own content.
	NotdefInPage NotdefSource = iota
	// NotdefInForm is a Form XObject the page or another form draws.
	NotdefInForm
	// NotdefInAppearance is an annotation's appearance stream.
	NotdefInAppearance
)

// String returns "PageContent", "Form" or "AnnotationAppearance".
func (s NotdefSource) String() string {
	switch s {
	case NotdefInPage:
		return "PageContent"
	case NotdefInForm:
		return "Form"
	case NotdefInAppearance:
		return "AnnotationAppearance"
	}
	return "unknown"
}

// A NotdefRun is one text-showing operator (Tj, TJ, ' or ") that shows at
// least one code the font draws as .notdef.
type NotdefRun struct {
	// Page is the zero-based index of the first page on which the operator was found.
	Page int
	// Font is the font dictionary; FontName its BaseFont without a subset tag
	// and FontResource the name the content selects it by.
	Font         *Dict
	FontName     string
	FontResource string
	Source       NotdefSource
	// Stream holds the operator, and Offset is where its first operand starts
	// in the decoded stream. For page content Stream is the one content
	// stream of the page that holds it.
	Stream *Stream
	Offset int
	// Operator is "Tj", "TJ", "'" or "\"".
	Operator string
	// Codes are the codes that draw .notdef, in order of appearance;
	// ShownCodes are all codes the operator shows.
	Codes, ShownCodes []int
	// Text is the text the shown codes extract as; NotdefText the part of it
	// that belongs to the .notdef codes.
	Text, NotdefText string
	RenderMode       device.RenderMode
	// Visible is false for text that is never seen: render mode 3 or hidden
	// optional content. Clipping modes count as drawn.
	Visible bool
	// OCVisible is false when optional content hides the operator.
	OCVisible bool
	// Groups names the optional content groups around the operator.
	Groups []string
}

// notdefTarget reports whether a font can show .notdef: an embedded program
// that is not a stand-in, and then glyph 0 for the code.
func notdefTarget(tf textFont, code uint32) bool {
	var embedded bool
	switch f := tf.(type) {
	case *simpleFont:
		embedded = f.prog != nil && !f.subst
	case *cidFont:
		embedded = f.prog != nil && !f.subst
	}
	if !embedded {
		return false
	}
	g := tf.glyph(code)
	return g.HasGID && g.GID == 0
}

// notdefFound is a run with where its replacement goes if it is removed.
type notdefFound struct {
	run    NotdefRun
	rw     *contentRewrite
	seg    int
	repl   []byte
	glyphs int
}

// notdefObs watches an interpretation of the pages: it registers every
// operator of every stream with a rewriter (so the stream can be written
// again), and notes the text operators that show .notdef.
type notdefObs struct {
	device.Base
	in       *interp
	page     int
	bounds   []contentBound
	ctxs     map[*stream]*notdefCtx
	done     map[*Stream]int // stream -> the page whose pass registered it
	found    []notdefFound
	annot    bool
	streams  []*Stream
	rws      map[*Stream]*contentRewrite
	problems string
}

// notdefCtx is one stream being run: where its bytes belong.
type notdefCtx struct {
	skip   bool
	source NotdefSource
	stm    *Stream // the form or appearance; nil for page content

	// the operator being run (a form drawn by Do runs its own while this one waits)
	pendPos [2]int
	pendOp  string
	pend    *notdefFound
}

func (o *notdefObs) BeginAnnotation(*device.Annotation) { o.annot = true }
func (o *notdefObs) EndAnnotation()                     { o.annot = false }

func (o *notdefObs) beginStream(s *stream, src streamSrc, data []byte) {
	c := &notdefCtx{}
	o.ctxs[s] = c
	switch src.kind {
	case srcPage:
		c.source = NotdefInPage
		// A stream another page shares is registered by the first page that
		// reaches it; later pages skip its operators.
		for _, b := range o.bounds {
			if _, ok := o.done[b.s]; !ok {
				o.done[b.s] = o.page
				d, _ := b.s.Decode()
				o.rewriterFor(b.s, d)
			}
		}
	case srcForm:
		c.source, c.stm = NotdefInForm, src.stm
		if o.annot {
			c.source, o.annot = NotdefInAppearance, false
		}
		if _, seen := o.done[src.stm]; seen {
			c.skip = true
			return
		}
		o.done[src.stm] = o.page
		o.rewriterFor(src.stm, data)
	default:
		c.skip = true
	}
}

func (o *notdefObs) endStream(s *stream) { delete(o.ctxs, s) }

func (o *notdefObs) problem(msg string) {
	if o.problems == "" {
		o.problems = msg
	}
}

func (o *notdefObs) rewriterFor(stm *Stream, data []byte) *contentRewrite {
	if rw, ok := o.rws[stm]; ok {
		return rw
	}
	rw := newContentRewrite(data)
	o.rws[stm] = rw
	o.streams = append(o.streams, stm)
	return rw
}

// target finds the stream and the rewriter an operator at start belongs to.
func (o *notdefObs) target(c *notdefCtx, start int) (*Stream, int, *contentRewrite) {
	if c.source != NotdefInPage {
		return c.stm, start, o.rws[c.stm]
	}
	stm, off := pageStreamAt(o.bounds, start)
	if stm == nil || o.done[stm] != o.page {
		return nil, 0, nil
	}
	rw, ok := o.rws[stm]
	if !ok {
		data, _ := stm.Decode()
		rw = o.rewriterFor(stm, data)
	}
	return stm, off, rw
}

func (o *notdefObs) beginOp(s *stream, op string, start, kwEnd int) {
	c := o.ctxs[s]
	if c == nil || c.skip {
		return
	}
	c.pend, c.pendPos, c.pendOp = nil, [2]int{start, kwEnd}, op
	switch op {
	case "Tj", "TJ", "'", "\"":
	default:
		return
	}
	in := o.in
	g := &in.gs
	if g.font == nil || g.font.type3 || len(s.ops) == 0 {
		return
	}
	tf := g.font.tf
	var strs [][]byte
	var elems []operand
	last := s.ops[len(s.ops)-1]
	if op == "TJ" {
		arr, _ := last.obj.(*Array)
		if last.kind != opObj || arr == nil {
			return
		}
		for i := 0; i < arr.Len() && i < 1<<20; i++ {
			switch v := arr.Get(i).(type) {
			case String:
				strs = append(strs, []byte(v))
				elems = append(elems, operand{kind: opStr, b: []byte(v)})
			case Int, Real:
				elems = append(elems, operand{kind: opNum, f: toReal(v, 0)})
			}
		}
	} else {
		if last.kind != opStr {
			return
		}
		strs = [][]byte{last.b}
		elems = []operand{{kind: opStr, b: last.b}}
	}
	var shown, notdef []int
	var text, ntext strings.Builder
	for _, b := range strs {
		for i := 0; i < len(b); {
			code, n := tf.nextCode(b[i:])
			if n < 1 {
				n = 1
			}
			i += n
			shown = append(shown, int(code))
			u := tf.glyph(code).Unicode
			text.WriteString(u)
			if notdefTarget(tf, code) {
				notdef = append(notdef, int(code))
				ntext.WriteString(u)
			}
		}
	}
	if len(notdef) == 0 {
		return
	}
	stm, off, rw := o.target(c, start)
	if rw == nil {
		return
	}
	bn, _ := g.font.dict.Name("BaseFont")
	visible := g.mode != device.TextInvisible && in.hidden == 0
	run := NotdefRun{Page: o.page, Font: g.font.dict, FontName: stripSubsetTag(string(bn)), FontResource: g.font.res,
		Source: c.source, Stream: stm, Offset: off, Operator: op,
		Codes: notdef, ShownCodes: shown, Text: text.String(), NotdefText: ntext.String(),
		RenderMode: g.mode, Visible: visible, OCVisible: in.hidden == 0, Groups: []string{}}
	for _, n := range in.ocNames {
		if n != "" {
			run.Groups = append(run.Groups, n)
		}
	}
	repl, glyphs := notdefReplacement(op, s.ops, tf, g.tc, g.tw, g.size, elems)
	c.pend = &notdefFound{run: run, rw: rw, repl: repl, glyphs: glyphs}
}

func (o *notdefObs) endOp(s *stream, end int) {
	c := o.ctxs[s]
	if c == nil || c.skip {
		return
	}
	start := c.pendPos[0]
	stm, off, rw := o.target(c, start)
	if rw == nil || stm == nil {
		return
	}
	seg := rw.add(off, end-(start-off), c.pendOp == "BI")
	if c.pend != nil && c.pend.rw == rw {
		c.pend.seg = seg
		o.found = append(o.found, *c.pend)
	}
	c.pend = nil
}

func (d *Document) notdefScan(ctx context.Context) ([]notdefFound, []*Stream, map[*Stream]*contentRewrite, error) {
	o := &notdefObs{ctxs: map[*stream]*notdefCtx{}, done: map[*Stream]int{}, rws: map[*Stream]*contentRewrite{}}
	cfg := newInterpConfig([]InterpretOption{WithGlyphOutlines(false), WithGeneratedAppearances(false)})
	for p := range d.Pages() {
		if err := ctx.Err(); err != nil {
			return nil, nil, nil, err
		}
		o.bounds = pageContentBounds(p)
		in := newInterp(d, ctx, o, cfg)
		in.obs, o.in = o, in
		func() {
			defer func() { _ = recover() }()
			_ = in.runPage(p)
		}()
		if err := ctx.Err(); err != nil {
			return nil, nil, nil, err
		}
		o.page++
	}
	return o.found, o.streams, o.rws, nil
}

// contentBound is where one of a page's content streams starts in the
// concatenation the interpreter reads (one newline between streams).
type contentBound struct {
	s     *Stream
	start int
}

func pageContentBounds(p *Page) []contentBound {
	var out []contentBound
	pos := 0
	for _, s := range p.Contents() {
		b, err := s.Decode()
		if err != nil && len(b) == 0 {
			continue
		}
		out = append(out, contentBound{s, pos})
		pos += len(b) + 1
	}
	return out
}

// pageStreamAt maps an offset in the concatenated page content to the stream
// that holds it and the offset inside that stream.
func pageStreamAt(b []contentBound, off int) (*Stream, int) {
	for i := len(b) - 1; i >= 0; i-- {
		if off >= b[i].start {
			return b[i].s, off - b[i].start
		}
	}
	return nil, 0
}

// notdefReplacement builds the operator text without the .notdef codes: a
// TJ array in which each removed code leaves its advance behind as a number,
// so the text after it does not move.
func notdefReplacement(op string, ops []operand, tf textFont, tc, tw, size float64, elems []operand) ([]byte, int) {
	var pre []byte
	switch op {
	case "'":
		pre = append(pre, "T* "...)
	case "\"":
		if len(ops) >= 3 && ops[len(ops)-3].kind == opNum && ops[len(ops)-2].kind == opNum {
			tw, tc = ops[len(ops)-3].f, ops[len(ops)-2].f
		}
		pre = notdefNum(pre, tw)
		pre = append(pre, " Tw "...)
		pre = notdefNum(pre, tc)
		pre = append(pre, " Tc T* "...)
	}
	vert := tf.vertical()
	out := append(pre, '[')
	glyphs := 0
	for _, e := range elems {
		if e.kind == opNum {
			out = notdefNum(out, e.f)
			out = append(out, ' ')
			continue
		}
		var run []byte
		flush := func() {
			if len(run) > 0 {
				out = notdefString(out, run)
				out = append(out, ' ')
				run = run[:0]
			}
		}
		for i := 0; i < len(e.b); {
			code, n := tf.nextCode(e.b[i:])
			if n < 1 {
				n = 1
			}
			if !notdefTarget(tf, code) {
				run = append(run, e.b[i:min(i+n, len(e.b))]...)
				i += n
				continue
			}
			flush()
			glyphs++
			w0, w1 := tf.advance(code)
			w := w0
			if vert {
				w = w1
			}
			spacing := tc
			if tf.isWordSpace(code, n) {
				spacing += tw
			}
			if size != 0 {
				adj := -(float64(w*1000) + float64(spacing*1000)/size)
				if !math.IsNaN(adj) && !math.IsInf(adj, 0) && adj != 0 {
					out = notdefNum(out, adj)
					out = append(out, ' ')
				}
			}
			i += n
		}
		flush()
	}
	out = append(out, "] TJ"...)
	return out, glyphs
}

// notdefNum writes a number with up to six decimals and no exponent.
func notdefNum(dst []byte, v float64) []byte {
	s := strconv.FormatFloat(v, 'f', 6, 64)
	if strings.Contains(s, ".") {
		s = strings.TrimRight(s, "0")
		s = strings.TrimSuffix(s, ".")
	}
	if s == "-0" || s == "" {
		s = "0"
	}
	return append(dst, s...)
}

// notdefString writes a literal string (ISO 32000-2 7.3.4.2).
func notdefString(dst []byte, b []byte) []byte {
	dst = append(dst, '(')
	for _, c := range b {
		switch {
		case c == '(' || c == ')' || c == '\\':
			dst = append(dst, '\\', c)
		case c < 32 || c > 126:
			dst = append(dst, '\\', '0'+c>>6, '0'+(c>>3)&7, '0'+c&7)
		default:
			dst = append(dst, c)
		}
	}
	return append(dst, ')')
}

// FindNotdefText returns every text operator that shows .notdef, over all
// pages, with the forms they draw and the annotation appearances. Only
// embedded fonts that are not stand-ins and not Type 3 can show .notdef. An
// operator in a form drawn more than once is listed once, under the first
// page that draws it. Optional content uses the default configuration, and a
// form hidden by it is not entered.
func (d *Document) FindNotdefText() ([]NotdefRun, error) {
	return d.FindNotdefTextContext(context.Background())
}

// FindNotdefTextContext is [Document.FindNotdefText] with cancellation, checked between pages.
func (d *Document) FindNotdefTextContext(ctx context.Context) ([]NotdefRun, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	found, _, _, err := d.notdefScan(ctx)
	runs := make([]NotdefRun, len(found))
	for i, f := range found {
		runs[i] = f.run
	}
	return runs, err
}

// NotdefScope chooses which .notdef text [Document.RemoveNotdefText] removes.
type NotdefScope int

const (
	// NotdefInvisible removes only text that is never seen: render mode 3 or
	// hidden optional content. The picture does not change. This is the default.
	NotdefInvisible NotdefScope = iota
	// NotdefAll removes drawn text too, which changes what is visible.
	NotdefAll
)

// NotdefKeepReason says why a run was left alone.
type NotdefKeepReason int

const (
	// NotdefKeptVisible: the text is drawn and the scope is NotdefInvisible.
	NotdefKeptVisible NotdefKeepReason = iota
	// NotdefKeptExcluded: the include function said no.
	NotdefKeptExcluded
)

// String returns "Visible" or "ExcludedByCaller".
func (r NotdefKeepReason) String() string {
	if r == NotdefKeptExcluded {
		return "ExcludedByCaller"
	}
	return "Visible"
}

// A NotdefKept is a run RemoveNotdefText left as it was.
type NotdefKept struct {
	Reason NotdefKeepReason
	Run    NotdefRun
}

// NotdefRemoval says what [Document.RemoveNotdefText] did.
type NotdefRemoval struct {
	// Removed lists the runs whose .notdef codes were taken out (or would be,
	// in a dry run); Kept the runs left alone.
	Removed []NotdefRun
	Kept    []NotdefKept
	// GlyphsRemoved counts the codes removed, OperatorsChanged the operators
	// rewritten and StreamsChanged the content streams that changed.
	GlyphsRemoved, OperatorsChanged, StreamsChanged int
}

type notdefConfig struct {
	scope   NotdefScope
	dryRun  bool
	include func(NotdefRun) bool
}

// NotdefOption configures [Document.RemoveNotdefText].
type NotdefOption interface {
	applyNotdef(*notdefConfig)
}

type notdefOpt func(*notdefConfig)

func (f notdefOpt) applyNotdef(c *notdefConfig) { f(c) }

// WithNotdefScope sets the scope; the default is [NotdefInvisible].
func WithNotdefScope(s NotdefScope) NotdefOption {
	return notdefOpt(func(c *notdefConfig) { c.scope = s })
}

// WithNotdefDryRun reports what would be removed and changes nothing.
func WithNotdefDryRun() NotdefOption {
	return notdefOpt(func(c *notdefConfig) { c.dryRun = true })
}

// WithNotdefInclude limits removal to the runs the function accepts; the
// others are kept with [NotdefKeptExcluded]. The function is called once per
// run, before the scope is applied.
func WithNotdefInclude(fn func(NotdefRun) bool) NotdefOption {
	return notdefOpt(func(c *notdefConfig) { c.include = fn })
}

// RemoveNotdefText takes the .notdef codes out of the text operators
// [Document.FindNotdefText] lists. A removed code is replaced by a TJ
// adjustment of its advance, so the text after it does not move. A stream with
// a change is written again by the content rewriter: every operator keeps its
// bytes, one per line, and comments are dropped; a stream with no change is
// left alone. A changed stream is stored Flate-compressed. Extracted text loses exactly the
// NotdefText of the removed runs. The document must be editable unless the
// run is a dry run.
func (d *Document) RemoveNotdefText(opts ...NotdefOption) (*NotdefRemoval, error) {
	return d.RemoveNotdefTextContext(context.Background(), opts...)
}

// RemoveNotdefTextContext is [Document.RemoveNotdefText] with cancellation.
func (d *Document) RemoveNotdefTextContext(ctx context.Context, opts ...NotdefOption) (*NotdefRemoval, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	var cfg notdefConfig
	for _, o := range opts {
		if o != nil {
			o.applyNotdef(&cfg)
		}
	}
	if !cfg.dryRun && !d.Editable() {
		return nil, ErrNotEditable
	}
	found, streams, rws, err := d.notdefScan(ctx)
	if err != nil {
		return nil, err
	}
	rep := &NotdefRemoval{}
	changed := map[*Stream]bool{}
	for _, f := range found {
		switch {
		case cfg.include != nil && !cfg.include(f.run):
			rep.Kept = append(rep.Kept, NotdefKept{NotdefKeptExcluded, f.run})
			continue
		case cfg.scope == NotdefInvisible && f.run.Visible:
			rep.Kept = append(rep.Kept, NotdefKept{NotdefKeptVisible, f.run})
			continue
		}
		rep.Removed = append(rep.Removed, f.run)
		rep.GlyphsRemoved += f.glyphs
		rep.OperatorsChanged++
		changed[f.run.Stream] = true
		if !cfg.dryRun {
			f.rw.replace(f.seg, f.repl)
		}
	}
	var order []*Stream
	for _, s := range streams {
		if changed[s] {
			order = append(order, s)
		}
	}
	rep.StreamsChanged = len(order)
	if cfg.dryRun {
		return rep, nil
	}
	// Every new stream is computed before any is stored, so a failure leaves
	// the document as it was.
	newData := make([][]byte, len(order))
	for i, s := range order {
		newData[i] = rws[s].bytes()
	}
	for i, s := range order {
		if err := s.SetData(newData[i], true); err != nil {
			return nil, err
		}
	}
	return rep, nil
}
