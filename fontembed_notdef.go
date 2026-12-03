package onepdf

import (
	"context"
	"math"
	"sort"
	"strconv"
	"strings"

	"recursiveai.org/go/onepdf/device"
)

// Text that shows .notdef: a code the embedded font program has no glyph for
// draws the font's glyph 0, a box or nothing. ISO 14289-1 7.21.8 forbids that
// even when the text is never drawn (an OCR layer, hidden content), and
// ISO 19005 6.2.11.8 forbids it in PDF/A.

// textSourceKind says which kind of content stream holds an operator.
type textSourceKind uint8

const (
	textInPage textSourceKind = iota
	textInForm
	textInAppearance
)

type textSource struct {
	kind   textSourceKind
	stream *Stream // the form or appearance stream; nil for page content
}

// textOpEvent describes a text-showing operator the interpreter is about to
// run. ops is valid for the call only.
type textOpEvent struct {
	op         string
	ops        []operand
	start, end int // the operator's first operand to just past its keyword
	src        textSource
	font       *fontEntry
	mode       device.RenderMode
	hidden     bool
	groups     []string
	tc, tw     float64
	size, th   float64
}

func (in *interp) textHook(s *stream, op string) {
	if in.cfg.textOp == nil || in.gs.font == nil {
		return
	}
	g := &in.gs
	ev := &textOpEvent{op: op, ops: s.ops, start: s.opStart, end: s.opEnd, src: in.src, font: g.font,
		mode: g.mode, hidden: in.hidden > 0, tc: g.tc, tw: g.tw, size: g.size, th: g.th}
	for _, n := range in.ocNames {
		if n != "" {
			ev.groups = append(ev.groups, n)
		}
	}
	in.cfg.textOp(ev)
}

// ocGroupNames names the optional content group or membership dictionary an
// /OC marked-content property list points at.
func ocGroupNames(pd Object) string {
	d, _ := pd.(*Dict)
	if d == nil {
		return ""
	}
	if ty, _ := d.Name("Type"); ty == "OCMD" {
		var names []string
		switch g := d.Get("OCGs").(type) {
		case *Dict:
			names = append(names, ocGroupNames(g))
		case *Array:
			for i := 0; i < g.Len() && i < 64; i++ {
				if gd, ok := g.Get(i).(*Dict); ok {
					names = append(names, ocGroupNames(gd))
				}
			}
		}
		return strings.Join(names, ", ")
	}
	if s, ok := d.String("Name"); ok {
		return decodeTextString(s)
	}
	return ""
}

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

type notdefEdit struct {
	start, end int
	repl       []byte
	glyphs     int
}

// notdefScan interprets every page and returns the runs with .notdef codes.
// With build set it also computes the replacement text of each operator.
type notdefFound struct {
	run  NotdefRun
	edit notdefEdit
}

func (d *Document) notdefScan(ctx context.Context) ([]notdefFound, error) {
	var found []notdefFound
	seen := map[notdefKey]bool{}
	pageNo := 0
	var bounds []contentBound
	hook := func(ev *textOpEvent) {
		if ev.font == nil || ev.font.type3 || len(ev.ops) == 0 {
			return
		}
		tf := ev.font.tf
		var strs [][]byte
		var elems []operand // TJ: strings and numbers in order
		switch ev.op {
		case "TJ":
			arr, _ := ev.ops[len(ev.ops)-1].obj.(*Array)
			if ev.ops[len(ev.ops)-1].kind != opObj || arr == nil {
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
		default:
			l := ev.ops[len(ev.ops)-1]
			if l.kind != opStr {
				return
			}
			strs = [][]byte{l.b}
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
		stream, off := ev.src.stream, ev.start
		if ev.src.kind == textInPage {
			stream, off = pageStreamAt(bounds, ev.start)
			if stream == nil {
				return
			}
		}
		key := notdefKey{stream, off}
		if seen[key] {
			return
		}
		seen[key] = true
		bn, _ := ev.font.dict.Name("BaseFont")
		run := NotdefRun{Page: pageNo, Font: ev.font.dict, FontName: stripSubsetTag(string(bn)), FontResource: ev.font.res,
			Source: NotdefSource(ev.src.kind), Stream: stream, Offset: off, Operator: ev.op,
			Codes: notdef, ShownCodes: shown, Text: text.String(), NotdefText: ntext.String(),
			RenderMode: ev.mode, Visible: ev.mode != device.TextInvisible && !ev.hidden, OCVisible: !ev.hidden,
			Groups: append([]string(nil), ev.groups...)}
		if run.Groups == nil {
			run.Groups = []string{}
		}
		f := notdefFound{run: run}
		f.edit = notdefReplacement(ev, tf, strs, elems)
		if ev.src.kind == textInPage {
			f.edit.start, f.edit.end = off, off+(ev.end-ev.start)
		}
		found = append(found, f)
	}
	for p := range d.Pages() {
		if err := ctx.Err(); err != nil {
			return found, err
		}
		bounds = pageContentBounds(p)
		err := p.InterpretContext(ctx, device.Base{}, WithGlyphOutlines(false), WithGeneratedAppearances(false),
			func(c *interpConfig) { c.textOp = hook })
		if err != nil && ctx.Err() != nil {
			return found, ctx.Err()
		}
		pageNo++
	}
	return found, nil
}

type notdefKey struct {
	s   *Stream
	off int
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
func notdefReplacement(ev *textOpEvent, tf textFont, strs [][]byte, elems []operand) notdefEdit {
	tc, tw := ev.tc, ev.tw
	var pre []byte
	switch ev.op {
	case "'":
		pre = append(pre, "T* "...)
	case "\"":
		if len(ev.ops) >= 3 && ev.ops[len(ev.ops)-3].kind == opNum && ev.ops[len(ev.ops)-2].kind == opNum {
			tw, tc = ev.ops[len(ev.ops)-3].f, ev.ops[len(ev.ops)-2].f
		}
		pre = notdefNum(pre, tw)
		pre = append(pre, " Tw "...)
		pre = notdefNum(pre, tc)
		pre = append(pre, " Tc T* "...)
	}
	if ev.op != "TJ" {
		elems = []operand{{kind: opStr, b: strs[0]}}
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
			if ev.size != 0 {
				adj := -(w*1000 + spacing*1000/ev.size)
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
	return notdefEdit{start: ev.start, end: ev.end, repl: out, glyphs: glyphs}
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
	found, err := d.notdefScan(ctx)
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
type NotdefOption func(*notdefConfig)

// WithNotdefScope sets the scope; the default is [NotdefInvisible].
func WithNotdefScope(s NotdefScope) NotdefOption { return func(c *notdefConfig) { c.scope = s } }

// WithNotdefDryRun reports what would be removed and changes nothing.
func WithNotdefDryRun(on bool) NotdefOption { return func(c *notdefConfig) { c.dryRun = on } }

// WithNotdefInclude limits removal to the runs the function accepts; the
// others are kept with [NotdefKeptExcluded]. The function is called once per
// run, before the scope is applied.
func WithNotdefInclude(fn func(NotdefRun) bool) NotdefOption {
	return func(c *notdefConfig) { c.include = fn }
}

// RemoveNotdefText takes the .notdef codes out of the text operators
// [Document.FindNotdefText] lists. A removed code is replaced by a TJ
// adjustment of its advance, so the text after it does not move; nothing else
// in a stream changes, and a stream with no change is left alone. A changed
// stream is stored Flate-compressed. Extracted text loses exactly the
// NotdefText of the removed runs. The document must be editable unless the
// run is a dry run.
func (d *Document) RemoveNotdefText(opts ...NotdefOption) (*NotdefRemoval, error) {
	return d.RemoveNotdefTextContext(context.Background(), opts...)
}

// RemoveNotdefTextContext is [Document.RemoveNotdefText] with cancellation.
func (d *Document) RemoveNotdefTextContext(ctx context.Context, opts ...NotdefOption) (*NotdefRemoval, error) {
	var cfg notdefConfig
	for _, o := range opts {
		if o != nil {
			o(&cfg)
		}
	}
	if !cfg.dryRun && !d.Editable() {
		return nil, ErrNotEditable
	}
	found, err := d.notdefScan(ctx)
	if err != nil {
		return nil, err
	}
	rep := &NotdefRemoval{}
	byStream := map[*Stream][]notdefEdit{}
	var order []*Stream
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
		rep.GlyphsRemoved += f.edit.glyphs
		rep.OperatorsChanged++
		if _, ok := byStream[f.run.Stream]; !ok {
			order = append(order, f.run.Stream)
		}
		byStream[f.run.Stream] = append(byStream[f.run.Stream], f.edit)
	}
	rep.StreamsChanged = len(order)
	if cfg.dryRun {
		return rep, nil
	}
	// Every new stream is computed before any is stored, so a failure leaves
	// the document as it was.
	newData := make([][]byte, len(order))
	for i, s := range order {
		data, err := s.Decode()
		if err != nil && len(data) == 0 {
			return nil, err
		}
		edits := byStream[s]
		sort.SliceStable(edits, func(a, b int) bool { return edits[a].start > edits[b].start })
		out := append([]byte(nil), data...)
		last := len(out) + 1
		for _, e := range edits {
			if e.start < 0 || e.end > len(out) || e.start > e.end || e.end > last {
				continue
			}
			out = append(out[:e.start], append(append([]byte(nil), e.repl...), out[e.end:]...)...)
			last = e.start
		}
		newData[i] = out
	}
	for i, s := range order {
		if err := s.SetData(newData[i], true); err != nil {
			return nil, err
		}
	}
	return rep, nil
}
