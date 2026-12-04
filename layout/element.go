package layout

import (
	"context"
	"fmt"
	"math"
	"recursiveai.org/go/onepdf/device"
	"recursiveai.org/go/onepdf/tag"
	"strconv"
	"strings"
)

// inf is the width or height offered to an element that may take as much
// room as it needs.
var inf = math.Inf(1)

// Constraint is the room an element is offered, in points: a width W and a
// height H, either of which may be +Inf (math.Inf(1)) when the element may take
// as much as it needs. AtTop is true when nothing sits above the element on its
// page, so a new page would not give it more room: an element that still does
// not fit then reports the overflow with [Context.Overflow]; otherwise it
// returns [NoFit] and the engine retries on the next page.
type Constraint struct {
	W, H  float64
	AtTop bool
}

// Status says how an element used the room it was offered. It is part of the
// [Result] an [Element] returns.
type Status uint8

// Statuses.
const (
	// Complete: the whole element is placed.
	Complete Status = iota
	// Partial: the start is placed and Next continues on the next page.
	Partial
	// NoFit: nothing was placed; try again with more room (a new page).
	NoFit
	// Break: the element asks for a new page. Node holds anything placed
	// before the break and Next (possibly nil) what follows it.
	Break
)

// Result is an element's answer to a [Constraint]: how much it took and the
// placed tree to draw. For Partial and Break, Next is the element that
// continues on the following page; it is a new value, the original is
// untouched, so an element may be laid out again.
//
// A Result for Complete or Partial has W and H no larger than the room
// offered and a Node whose own W and H match.
// A [NoFit] Result needs no other field. The zero Result is a Complete
// element that takes no room and draws nothing.
type Result struct {
	// Status says how the room was used.
	Status Status
	// W and H are the size the element takes.
	W, H float64
	// Node is the placed box, with its children, relative to the parent. It
	// is nil when nothing is drawn.
	Node *Node
	// Next continues the element on the following page, for Partial and
	// Break; nil otherwise.
	Next Element

	// skip marks content that is hidden: it takes no room and containers add
	// no spacing around it. skipSpace marks content drawn but reserving
	// none.
	skip, skipSpace bool
}

// Element is one thing in the tree. Layout answers one question: placed in
// this much room, what do you take? It must be deterministic and must not
// keep state between calls other than in the [Context]. An element returns
// NoFit when it cannot start in the room offered; with AtTop set it reports
// the overflow itself through [Context.Overflow].
//
// # Custom elements
//
// Any type that implements Element can be used wherever the package's own
// elements go: as a [Section]'s Content or Header, or among the Items of a
// [Column] or [Row]. The Element, [Context], [Constraint], [Result],
// [Status], [Node], [Canvas] and [MinMaxer] types are the supported
// extension surface and follow the module's compatibility promise.
//
// A leaf element measures itself and returns a [Node] whose Paint draws on a
// [Canvas] at the position the engine gives it. A container lays out each
// child through [Context.Layout], never by calling the child's Layout
// directly, so that errors name the element path and nesting depth stays
// bounded; it places the children's nodes in its own Node. Record failures
// with [Context.Fail], overflows with [Context.Overflow] and notes with
// [Context.Note]. Elements are values or pointers that layout never changes,
// so that a document can be laid out more than once.
type Element interface {
	Layout(ctx *Context, c Constraint) Result
}

// MinMaxer is implemented by elements that know their intrinsic widths:
// the narrowest width they can be set in without breaking a word or box
// (min) and the width of their natural, unwrapped layout (max). Tables and
// rows use it for automatic widths. An element without it counts as min 0 and
// max the width it takes when offered +Inf.
type MinMaxer interface {
	MinMax(ctx *Context) (min, max float64)
}

// keepWithNexter is implemented by elements and wrappers that ask to stay on
// the page of their next sibling.
type keepWithNexter interface {
	keepWithNext() bool
}

// Node is a placed box. X and Y are relative to the parent's top-left corner,
// y down. The tree is drawn with [Node.Draw] once the page is complete and
// then dropped.
type Node struct {
	X, Y, W, H float64
	// Name labels the node for debugging.
	Name string
	// Tag, when set, wraps the node's painting and children in a structure
	// element; it is skipped inside an artifact.
	Tag *Tag
	// Artifact wraps the node in an artifact of ArtifactKind.
	Artifact     bool
	ArtifactKind ArtifactKind
	// Transform maps the node's own coordinates (origin at its top-left
	// corner) to the parent's before translation by X, Y.
	Transform *device.Matrix
	// Clip clips painting to the node's box.
	Clip bool
	// Alpha, when above 0, sets the constant opacity of the node.
	Alpha float64
	// Paint draws the node's own content at the absolute position (x, y) of
	// its top-left corner (inside a Transform, relative to the transformed
	// origin).
	Paint    func(c Canvas, d *DrawState, x, y float64)
	Children []*Node
	// Text is the words the node paints itself, for descriptions of what a
	// link covers.
	Text string
	// values are the amounts and markers recorded by the node itself.
	values []valueEntry
	// tagFinal is Tag.final as it stood when the page was laid out.
	tagFinal bool
	// simple is a line of plain text painted directly, in place of a Paint closure.
	simple *simpleLine
}

// words returns the text painted by the node and its descendants, in order,
// separated by single spaces.
func (n *Node) words() string {
	var parts []string
	var walk func(*Node)
	walk = func(m *Node) {
		if t := strings.TrimSpace(m.Text); t != "" {
			parts = append(parts, t)
		}
		for _, ch := range m.Children {
			walk(ch)
		}
	}
	walk(n)
	return strings.Join(parts, " ")
}

// DrawState is what painting knows about the page being drawn.
type DrawState struct {
	Page PageInfo
	// Total is the number of pages of the document and SectionTotal those of
	// the section; both are known when a page is drawn.
	Total, SectionTotal int
	art                 int
	// env is where drawing records its notes and anchors; nil records nothing.
	env *drawEnv
	// late is true for a drawing made after the last page was laid out: held-back
	// pages and deferred page counts.
	late bool
	// deferred is true when counts are drawn through [DeferredCanvas.Deferred].
	deferred bool
	// toc is set while the page is drawn to collect the table of contents.
	toc func(ContentsEntry)
	// stack holds the transforms of the nodes being drawn, outermost first.
	stack []device.Matrix
}

// note records a diagnostic found while painting, at the path of the element
// that painted.
func (d *DrawState) note(path, format string, args ...any) {
	if d.env != nil {
		d.env.add(d.noteKey(), path, fmt.Sprintf(format, args...))
	}
}

func (d *DrawState) noteKey() int64 {
	if d.late {
		return keyLateDraw
	}
	return int64(d.Page.Index)*4 + 1
}

// engine is the engine a paint function shapes with. When pages are drawn while the next
// is laid out, drawing has an engine of its own, because an engine is not safe to share.
func (d *DrawState) engine(layout *Engine) *Engine {
	if d.env == nil || !d.env.separate {
		return layout
	}
	return d.env.engine()
}

// draw paints a box that shows a page count: at once when the counts are
// known, otherwise through the canvas's deferred drawing, which calls paint
// again with the counts (and the page this box is on) when they are. r is the
// box in the coordinates of cv; paint is given the top-left corner of the box.
func (d *DrawState) draw(cv Canvas, key string, r Frame, paint func(cv Canvas, d *DrawState, x, y float64)) {
	if dc, ok := cv.(DeferredCanvas); ok && d.deferred {
		page, env := d.Page, d.env
		dc.Deferred(key, r, func(fcv Canvas, total int, sections []int) {
			sec := 0
			if page.Section >= 0 && page.Section < len(sections) {
				sec = sections[page.Section]
			}
			paint(fcv, &DrawState{Page: page, Total: total, SectionTotal: sec, env: env, late: true}, 0, 0)
		})
		return
	}
	paint(cv, d, r.X, r.Y)
}

// pdfCanvasOf returns the PDF canvas c is or wraps, or nil.
func pdfCanvasOf(c Canvas) *pdfCanvas {
	for {
		switch v := c.(type) {
		case *pdfCanvas:
			return v
		case *noLinkCanvas:
			c = v.Canvas
		default:
			return nil
		}
	}
}

// noLinkCanvas drops the links drawn inside a rotation or scale, with a note.
type noLinkCanvas struct {
	Canvas
	d     *DrawState
	name  string
	noted bool
}

// Deferred passes a deferred drawing on, when the canvas underneath takes one.
func (c *noLinkCanvas) Deferred(key string, r Frame, paint func(cv Canvas, total int, sections []int)) {
	if dc, ok := c.Canvas.(DeferredCanvas); ok {
		dc.Deferred(key, r, paint)
	}
}

func (c *noLinkCanvas) Link(Frame, Link) {
	if !c.noted {
		c.noted = true
		c.d.note(c.name, "a link inside a rotation or scale is not recorded")
	}
}

// defineAnchor notes a name drawn a second time, which keeps its first place.
func (d *DrawState) defineAnchor(name string) {
	if d.env == nil || name == "" {
		return
	}
	if d.env.anchors == nil {
		d.env.anchors = map[string]bool{}
	}
	if d.env.anchors[name] {
		d.env.add(d.noteKey(), "Anchor", fmt.Sprintf("anchor %q is defined more than once: the first one is kept", name))
		return
	}
	d.env.anchors[name] = true
}

// linkAnchor remembers a link to a name, checked against the anchors drawn
// when the document is done.
func (d *DrawState) linkAnchor(name string) {
	if d.env != nil && name != "" {
		d.env.linked = append(d.env.linked, name)
	}
}

// listed records an entry of the table of contents, if one is being
// collected.
func (d *DrawState) listed(title string, level int, anchor string) {
	if d.toc != nil && title != "" {
		d.toc(ContentsEntry{Title: title, Level: level, Anchor: anchor})
	}
}

// PagePoint maps a point given in the coordinates a node's Paint function
// draws in to page coordinates, through the transforms of the enclosing
// nodes.
func (d *DrawState) PagePoint(x, y float64) (float64, float64) {
	for i := len(d.stack) - 1; i >= 0; i-- {
		x, y = d.stack[i].Apply(x, y)
	}
	return x, y
}

// PageFrame is the page-space bounding box of a rectangle drawn in a node's
// coordinates.
func (d *DrawState) PageFrame(r Frame) Frame {
	if len(d.stack) == 0 {
		return r
	}
	x0, y0 := d.PagePoint(r.X, r.Y)
	x1, y1 := d.PagePoint(r.X+r.W, r.Y)
	x2, y2 := d.PagePoint(r.X, r.Y+r.H)
	x3, y3 := d.PagePoint(r.X+r.W, r.Y+r.H)
	minx, maxx := min(x0, x1, x2, x3), max(x0, x1, x2, x3)
	miny, maxy := min(y0, y1, y2, y3), max(y0, y1, y2, y3)
	return Frame{X: minx, Y: miny, W: maxx - minx, H: maxy - miny}
}

// Draw paints the node and its children with the parent's top-left corner at
// (ox, oy).
func (n *Node) Draw(c Canvas, d *DrawState, ox, oy float64) {
	ax, ay := ox+n.X, oy+n.Y
	switch {
	case n.Artifact:
		c.BeginArtifact(n.ArtifactKind)
		d.art++
	case n.Tag != nil && d.art == 0:
		c.BeginTag(n.Tag)
	}
	saved := n.Transform != nil || n.Clip || n.Alpha > 0
	if saved {
		c.Save()
		if n.Clip {
			c.ClipRect(Frame{X: ax, Y: ay, W: n.W, H: n.H})
		}
		if n.Alpha > 0 {
			c.SetOpacity(n.Alpha)
		}
		if n.Transform != nil {
			m := n.Transform.Mul(device.Translate(ax, ay))
			c.Concat(m)
			if t := n.Transform; t.A != 1 || t.B != 0 || t.C != 0 || t.D != 1 {
				// A rotated or scaled link would need a quadrilateral: none is recorded.
				c = &noLinkCanvas{Canvas: c, d: d, name: n.Name}
			}
			d.stack = append(d.stack, m)
			defer func() { d.stack = d.stack[:len(d.stack)-1] }()
			ax, ay = 0, 0
		}
	}
	if n.simple != nil {
		n.simple.paint(c, d, ax, ay)
	} else if n.Paint != nil {
		n.Paint(c, d, ax, ay)
	}
	for _, ch := range n.Children {
		ch.Draw(c, d, ax, ay)
	}
	if saved {
		c.Restore()
	}
	switch {
	case n.Artifact:
		d.art--
		c.EndArtifact()
	case n.Tag != nil && d.art == 0:
		if pc := pdfCanvasOf(c); pc != nil {
			pc.final = n.tagFinal
		}
		c.EndTag()
	}
}

// Options tune the engine. The zero value is the default.
type Options struct {
	// Widows and Orphans are the fewest lines of a split paragraph left on
	// the next page and kept on the first page. Zero means 2 each; use 1 to
	// switch the rule off.
	Widows, Orphans int
	// MaxPages bounds the pages of a document; 0 means 100000.
	MaxPages int
	// MaxDepth bounds the nesting of elements during layout; 0 means 256.
	MaxDepth int
	// Untagged turns off the structure tree: no BeginTag calls are drawn and a
	// PDF written from the document is untagged. It is the only switch, and
	// output is tagged by default.
	Untagged bool
	// MaxDiagnostics bounds the diagnostics kept; 0 means 1000.
	MaxDiagnostics int
	// ColorPalette is the palette of colour glyphs in text that does not
	// choose one with [TextStyle.Palette]. The zero value is palette 0.
	ColorPalette ColorPalette
	// Debug draws the box and name of every placed element in red, as
	// artifacts, over the page.
	Debug bool
}

func (o Options) widows() int {
	if o.Widows <= 0 {
		return 2
	}
	return o.Widows
}
func (o Options) orphans() int {
	if o.Orphans <= 0 {
		return 2
	}
	return o.Orphans
}
func (o Options) maxPages() int {
	if o.MaxPages <= 0 {
		return 100000
	}
	return o.MaxPages
}
func (o Options) maxDepth() int {
	if o.MaxDepth <= 0 {
		return 256
	}
	return o.MaxDepth
}

// Diagnostic is a note the engine records instead of failing: an element
// taller than a page that had to split, a table squeezed below its narrowest
// content.
type Diagnostic struct {
	Path    string
	Message string
}

type pathEntry struct {
	name string
	idx  int
}

// Context carries the state of one layout run: the paragraph engine, options,
// the element path for errors and the first error. Elements get it in
// Layout and use it to lay out children ([Context.Layout]), shape text through
// its Engine, and report problems ([Context.Fail], [Context.Overflow],
// [Context.Note]). A Context is not safe for concurrent use, and an element
// must not keep it after Layout returns.
type Context struct {
	// Engine is the paragraph engine for this run.
	Engine *Engine
	opts   Options

	// Slabs the many small, equally long-lived tags and nodes of a run are carved from.
	tagSlab  []Tag
	nodeSlab []Node
	textSlab []textRec
	plain    plainCache

	path  []pathEntry
	depth int
	err   error
	dir   Direction
	diags []noted
	// denv collects what pages drawn with [Page.Draw] record.
	denv drawEnv
	page PageInfo

	texts  map[*TextBlock]*textCache
	tags   map[any]*Tag
	noPara int
	// noContents is above zero inside a header, footer, background,
	// foreground or table cell, where headings are not listed.
	noContents int
	lastBM     int // level of the last bookmark laid out, for the jump note
	bmNoted    map[*Bookmark]bool
	headingN   int    // headings placed so far, naming their anchors
	lang       string // language of the enclosing Language element

	// pv is what the body of the page being laid out recorded; nil while
	// the header and footer are measured, before the body is placed.
	pv         *pageData
	usesValues bool // a header or footer asked for page values
	state      pageState

	done      context.Context // the caller's context, checked every few elements
	ticks     int
	totals    bool
	listDepth int
	warnings  []string
	tableSt   map[*Table]*tableState
	// repeat is true while laying out something that repeats on a later
	// page of its section (header, footer, background, foreground) or
	// repeating table rows, for every showing after the first.
	repeat bool

	// resolve is true when the document is laid out in passes; toc holds the
	// bookmarks of the previous pass. bmNames names bookmarks without an ID.
	resolve bool
	toc     []ContentsEntry
	bmNames map[*Bookmark]string
	debug   map[string]*debugLabel
}

// NewContext returns a context for laying out elements outside a Document.
func NewContext(e *Engine, o Options) *Context {
	return &Context{Engine: e, opts: o, texts: map[*TextBlock]*textCache{}, tags: map[any]*Tag{}, tableSt: map[*Table]*tableState{}, denv: drawEnv{limit: o.noteLimit()}}
}

// Options returns the options of the run.
func (ctx *Context) Options() Options { return ctx.opts }

// Direction returns the base direction of the content being laid out; never
// Auto.
func (ctx *Context) Direction() Direction {
	if ctx.dir == RTL {
		return RTL
	}
	return LTR
}

// Err returns the first error recorded in this run.
func (ctx *Context) Err() error { return ctx.err }

// Fail records the first error of the run; elements then return NoFit and
// layout stops.
func (ctx *Context) Fail(err error) {
	if ctx.err == nil {
		ctx.err = err
	}
}

// Note records a diagnostic at the current element path.
func (ctx *Context) Note(format string, args ...any) {
	ctx.noteAt(ctx.pathString(), fmt.Sprintf(format, args...))
}

func (ctx *Context) noteAt(path, msg string) {
	if len(ctx.diags) >= ctx.opts.noteLimit() {
		return
	}
	ctx.diags = append(ctx.diags, noted{Diagnostic{Path: path, Message: msg}, int64(ctx.page.Index) * 4})
}

// Diagnostics returns the notes recorded so far, in the order a layout that draws each page
// as soon as it is laid out would record them.
func (ctx *Context) Diagnostics() []Diagnostic {
	return mergeNotes(ctx.diags, ctx.denv.notes, ctx.opts.noteLimit())
}

// Overflow records an [OverflowError] for the current element path: the
// element needed needW x needH and was offered c.
func (ctx *Context) Overflow(c Constraint, needW, needH float64) {
	ctx.Fail(&OverflowError{Path: ctx.pathString(), AvailW: c.W, AvailH: c.H, NeedW: needW, NeedH: needH})
}

func (ctx *Context) pathString() string {
	var b strings.Builder
	for i, p := range ctx.path {
		if i > 0 {
			b.WriteString(" > ")
		}
		b.WriteString(p.name)
		if p.idx >= 0 {
			b.WriteByte(' ')
			b.WriteString(strconv.Itoa(p.idx))
		}
	}
	return b.String()
}

// namer is implemented by elements that name themselves in error paths.
type namer interface{ name() string }

// enter pushes the label of the slot an element sits in (skipped when empty)
// and the element's own name, and reports how many entries it pushed; -1
// means the depth limit was hit.
func (ctx *Context) enter(label string, idx int, e Element) int {
	if ctx.depth >= ctx.opts.maxDepth() {
		ctx.Fail(fmt.Errorf("%w: elements nested deeper than %d (%s)", ErrLimit, ctx.opts.maxDepth(), ctx.pathString()))
		return -1
	}
	ctx.depth++
	n := 0
	if label != "" {
		ctx.path = append(ctx.path, pathEntry{label, idx})
		n++
	}
	if nm, ok := e.(namer); ok {
		ctx.path = append(ctx.path, pathEntry{nm.name(), -1})
		n++
	}
	return n
}

func (ctx *Context) leave(n int) {
	ctx.depth--
	ctx.path = ctx.path[:len(ctx.path)-n]
}

// Layout lays out a child. label names the slot the child sits in ("Item",
// "Header"; empty for none) and idx its number or -1; the element adds its own
// name. Container elements call it for every child so that errors name the
// element and nesting depth is bounded.
func (ctx *Context) Layout(label string, idx int, e Element, c Constraint) Result {
	if ctx.err != nil || e == nil {
		return Result{Status: NoFit}
	}
	if ctx.done != nil {
		if ctx.ticks++; ctx.ticks&127 == 0 {
			if err := ctx.done.Err(); err != nil {
				ctx.Fail(err)
				return Result{Status: NoFit}
			}
		}
	}
	n := ctx.enter(label, idx, e)
	if n < 0 {
		return Result{Status: NoFit}
	}
	r := e.Layout(ctx, c)
	ctx.leave(n)
	if r.Node != nil && r.Node.Tag != nil {
		r.Node.Tag.final = r.Status == Complete
	}
	if ctx.err != nil {
		return Result{Status: NoFit}
	}
	if ctx.opts.Debug && r.Node != nil && !r.skip {
		ctx.addDebug(&r, label, e)
	}
	return r
}

// minMax returns the intrinsic widths of an element.
func (ctx *Context) minMax(label string, idx int, e Element) (mn, mx float64) {
	if e == nil || ctx.err != nil {
		return 0, 0
	}
	if m, ok := e.(MinMaxer); ok {
		n := ctx.enter(label, idx, e)
		if n < 0 {
			return 0, 0
		}
		mn, mx = m.MinMax(ctx)
		ctx.leave(n)
		return mn, mx
	}
	r := ctx.Layout(label, idx, e, Constraint{W: inf, H: inf})
	return 0, r.W
}

// tagFor returns the one tag of an element, so the pieces of an element that
// splits over pages share it. It returns nil when tagging is off or the
// element sits inside a structure element that owns its text.
func (ctx *Context) tagFor(key any, role tag.Role) *Tag {
	if ctx.opts.Untagged {
		return nil
	}
	if t := ctx.tags[key]; t != nil {
		return t
	}
	t := ctx.allocTag(role)
	ctx.tags[key] = t
	return t
}

// allocTag carves a tag from a slab; a chunk lives while any of its tags does, which is the length of the run.
func (ctx *Context) allocTag(role tag.Role) *Tag {
	if len(ctx.tagSlab) == cap(ctx.tagSlab) {
		ctx.tagSlab = make([]Tag, 0, 128)
	}
	ctx.tagSlab = append(ctx.tagSlab, Tag{Role: role, Lang: ctx.lang})
	return &ctx.tagSlab[len(ctx.tagSlab)-1]
}

// allocNode carves a node from a slab, as allocTag does a tag.
func (ctx *Context) allocNode(n Node) *Node {
	if len(ctx.nodeSlab) == cap(ctx.nodeSlab) {
		ctx.nodeSlab = make([]Node, 0, 128)
	}
	ctx.nodeSlab = append(ctx.nodeSlab, n)
	return &ctx.nodeSlab[len(ctx.nodeSlab)-1]
}

// textRec is a plain-text node with its line, so that a line costs no allocation of its own.
type textRec struct {
	node Node
	line simpleLine
}

// allocText carves a node and its line from a slab.
func (ctx *Context) allocText(n Node, s simpleLine) *Node {
	if len(ctx.textSlab) == cap(ctx.textSlab) {
		ctx.textSlab = make([]textRec, 0, 128)
	}
	ctx.textSlab = append(ctx.textSlab, textRec{node: n, line: s})
	r := &ctx.textSlab[len(ctx.textSlab)-1]
	r.node.simple = &r.line
	return &r.node
}

// newTag returns a fresh tag, or nil when tagging is off.
func (ctx *Context) newTag(role tag.Role) *Tag {
	if ctx.opts.Untagged {
		return nil
	}
	return ctx.allocTag(role)
}

func isKeepWithNext(e Element) bool {
	if k, ok := e.(keepWithNexter); ok {
		return k.keepWithNext()
	}
	return false
}

// contResult wraps a child's result for a wrapper element: size, node
// adjustments and continuation are filled by the caller.
func finite(f float64) bool { return f < 1e300 }
