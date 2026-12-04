package layout

import (
	"fmt"
	"math"
	"recursiveai.org/go/onepdf/tag"
	"strconv"
	"strings"
)

// Anchor records a named destination at the top-left corner of its child, for
// [Link] targets ([Linked], styled text links, a table of contents). Names
// are the caller's; a name used twice points at the first one drawn.
type Anchor struct {
	Name  string
	Child Element
}

// Layout implements [Element].
func (a Anchor) Layout(ctx *Context, c Constraint) Result {
	r := ctx.Layout("Anchor", -1, a.Child, c)
	if r.Status == NoFit || r.skip {
		return r
	}
	name := a.Name
	r.Node = &Node{W: r.W, H: r.H, Children: nodeList(r.Node), Name: "Anchor",
		Paint: func(cv Canvas, d *DrawState, x, y float64) {
			px, py := d.PagePoint(x, y)
			d.defineAnchor(name)
			cv.Anchor(name, px, py)
		}}
	// Only the first piece carries the anchor.
	return r
}

// MinMax implements [MinMaxer].
func (a Anchor) MinMax(ctx *Context) (float64, float64) { return ctx.minMax("Anchor", -1, a.Child) }
func (a Anchor) keepWithNext() bool                     { return isKeepWithNext(a.Child) }

func nodeList(n *Node) []*Node {
	if n == nil {
		return nil
	}
	return []*Node{n}
}

// Linked makes the box of its child a link annotation to a URI or an
// [Anchor]. A child that splits over pages gets one annotation per piece.
// Inside a rotation or non-uniform scale the annotation covers the bounding
// box of the transformed rectangle.
type Linked struct {
	Link  Link
	Child Element

	tag *Tag
}

// Layout implements [Element]. In tagged output the child's text sits in one
// Link element that also holds the annotation (ISO 32000-2 14.8.4.4.2), and
// the annotation's /Contents is the text it covers unless the Link sets one
// (ISO 14289-1 7.18.5).
func (l Linked) Layout(ctx *Context, c Constraint) Result {
	lt := l.tag
	if lt == nil {
		lt = ctx.newTag(tag.Link)
	}
	ctx.noPara++
	r := ctx.Layout("Linked", -1, l.Child, c)
	ctx.noPara--
	if r.Status == NoFit || r.skip || r.Node == nil {
		if r.Next != nil {
			r.Next = Linked{l.Link, r.Next, lt}
		}
		return r
	}
	link := l.Link
	if link.Contents == "" {
		link.Contents = r.Node.words()
	}
	w, h := r.W, r.H
	r.Node = &Node{W: w, H: h, Children: []*Node{r.Node}, Name: "Linked", Tag: lt,
		Paint: func(cv Canvas, d *DrawState, x, y float64) {
			d.linkAnchor(link.Anchor)
			cv.Link(d.PageFrame(Frame{X: x, Y: y, W: w, H: h}), link)
		}}
	if r.Next != nil {
		r.Next = Linked{l.Link, r.Next, lt}
	}
	return r
}

// MinMax implements [MinMaxer].
func (l Linked) MinMax(ctx *Context) (float64, float64) { return ctx.minMax("Linked", -1, l.Child) }
func (l Linked) keepWithNext() bool                     { return isKeepWithNext(l.Child) }

// Bookmark adds an outline entry that points at the top-left corner of its
// child, and an anchor of its own. A table of contents lists the bookmarks
// of the document. It must be used by pointer: the pointer names the anchor.
type Bookmark struct {
	Title string
	// Level starts at 1; 0 means 1.
	Level int
	// ID names the anchor; when empty the engine picks "bookmark-N" by order
	// of appearance.
	ID    string
	Child Element
}

// Layout implements [Element].
func (b *Bookmark) Layout(ctx *Context, c Constraint) Result {
	r := ctx.Layout("Bookmark", -1, b.Child, c)
	if r.Status == NoFit || r.skip || strings.TrimSpace(b.Title) == "" {
		return r
	}
	name := ctx.bookmarkName(b)
	level := max(b.Level, 1)
	title := b.Title
	if level > ctx.lastBM+1 && !ctx.bmNoted[b] {
		// The outline can only go one level deeper at a time.
		if ctx.bmNoted == nil {
			ctx.bmNoted = map[*Bookmark]bool{}
		}
		ctx.bmNoted[b] = true
		ctx.Note("bookmark %q is at level %d after level %d: lifted to level %d", title, level, ctx.lastBM, ctx.lastBM+1)
	}
	ctx.lastBM = min(level, ctx.lastBM+1)
	r.Node = &Node{W: r.W, H: r.H, Children: nodeList(r.Node), Name: "Bookmark",
		Paint: func(cv Canvas, d *DrawState, x, y float64) {
			px, py := d.PagePoint(x, y)
			d.defineAnchor(name)
			cv.Anchor(name, px, py)
			cv.Bookmark(title, level, px, py)
		}}
	return r
}

// MinMax implements [MinMaxer].
func (b *Bookmark) MinMax(ctx *Context) (float64, float64) {
	return ctx.minMax("Bookmark", -1, b.Child)
}
func (b *Bookmark) keepWithNext() bool { return isKeepWithNext(b.Child) }

func (ctx *Context) bookmarkName(b *Bookmark) string {
	if b.ID != "" {
		return b.ID
	}
	if ctx.bmNames == nil {
		ctx.bmNames = map[*Bookmark]string{}
	}
	if n, ok := ctx.bmNames[b]; ok {
		return n
	}
	n := "bookmark-" + strconv.Itoa(len(ctx.bmNames)+1)
	ctx.bmNames[b] = n
	return n
}

// TocEntry lists its child in the table of contents under Title at Level
// (1 when zero), as a link to the child's top-left corner, and adds no
// outline entry. Inside a header, footer, background, foreground or table
// cell it lists nothing.
type TocEntry struct {
	Title string
	Level int
	Child Element
}

// Layout implements [Element].
func (t *TocEntry) Layout(ctx *Context, c Constraint) Result {
	r := ctx.Layout("TocEntry", -1, t.Child, c)
	if r.Status == NoFit || r.skip || ctx.noContents > 0 || strings.TrimSpace(t.Title) == "" {
		return r
	}
	ctx.headingN++
	name := "heading-" + strconv.Itoa(ctx.headingN)
	level, title := max(t.Level, 1), t.Title
	r.Node = &Node{W: r.W, H: r.H, Children: nodeList(r.Node), Name: "TocEntry",
		Paint: func(cv Canvas, d *DrawState, x, y float64) {
			px, py := d.PagePoint(x, y)
			d.defineAnchor(name)
			cv.Anchor(name, px, py)
			d.listed(title, level, name)
		}}
	return r
}

// MinMax implements [MinMaxer].
func (t *TocEntry) MinMax(ctx *Context) (float64, float64) {
	return ctx.minMax("TocEntry", -1, t.Child)
}
func (t *TocEntry) keepWithNext() bool { return isKeepWithNext(t.Child) }

// DynamicText is a line of text whose content is made when it is laid out,
// from the page it starts on: a running header, a section title, a figure
// number. Make is called once per layout of the element with the page and
// must be deterministic. The text is an ordinary paragraph that wraps and
// splits like [TextBlock]; when Make returns an empty string nothing is
// placed.
type DynamicText struct {
	Make func(PageInfo) string
	// MakeValues, when set, is used instead of Make and also sees what the
	// page's content recorded with [Accumulate] and [Marker]. The text is
	// made twice on a page that has it: once to measure the header or footer
	// before the content is placed, with no recorded values, and again when
	// they are known; keep the text's height the same.
	MakeValues func(PageValues) string
	Style      TextStyle
	Align      Alignment
	// Sample is a typical text, which sizes the line in a slot that offers no
	// width (an auto-sized row item); empty means "0". The line is always one
	// line: a text wider than its box is condensed to it, with a note.
	Sample string
}

func (d DynamicText) text(ctx *Context) (string, bool) {
	if d.MakeValues != nil {
		if ctx.pv == nil {
			ctx.usesValues = true
		}
		return d.MakeValues(PageValues{PageInfo: ctx.page, pg: ctx.pv}), true
	}
	if d.Make == nil {
		return "", false
	}
	return d.Make(ctx.page), true
}

// Layout implements [Element].
func (d DynamicText) Layout(ctx *Context, c Constraint) Result {
	s, ok := d.text(ctx)
	if !ok || s == "" {
		return hidden()
	}
	measure := s
	if !finite(c.W) {
		measure = d.sample()
	}
	return ctx.oneLine(oneLine{name: "DynamicText", style: d.Style, align: d.Align, noteWhat: "dynamic text", measure: measure,
		text: func(*DrawState) string { return s }}, c)
}

// sample is the text that sizes the line in a slot that offers no width.
func (d DynamicText) sample() string {
	if d.Sample == "" {
		return "0"
	}
	return d.Sample
}

// MinMax implements [MinMaxer]. A dynamic text is sized by its sample, so it
// is as wide as the sample at every size.
func (d DynamicText) MinMax(ctx *Context) (float64, float64) {
	s, ok := d.text(ctx)
	if !ok || s == "" {
		return 0, 0
	}
	r := ctx.Layout("DynamicText", -1, d, Constraint{W: inf, H: inf})
	return r.W, r.W
}

// ContentsEntry is one line of a table of contents: a [Bookmark] as the
// previous layout of the document placed it.
type ContentsEntry struct {
	Title string
	Level int
	// Anchor is the bookmark's destination name and Page the label of the
	// page it is on.
	Anchor string
	Page   string
}

// TableOfContents lists the bookmarks of the document with their page labels,
// one line each: the title at an indent by level, a leader and the page label
// at the end edge, as a link to the bookmark. It needs [Document.ResolveContents]
// because the page labels are known only after the document is laid out.
type TableOfContents struct {
	// MinLevel and MaxLevel limit the levels shown. The zero values mean the
	// default range, levels 1 to 3; a larger MaxLevel lists deeper headings.
	MinLevel int
	MaxLevel int
	// Indent is the extra start indent per level below the first. Zero means
	// the default of 14 points; a negative value means no indent.
	Indent float64
	// Leader is the filler between title and page label: 0 means '.', a
	// space means no leader.
	Leader rune
	// Gap is the room kept either side of the leader; 0 means 6 points.
	Gap float64
	// Spacing is the vertical gap between entries. Zero means the default of
	// 3 points; a negative value means no gap.
	Spacing float64
	// Style is the text style of every entry; LevelStyle, when set, returns
	// the style of an entry of that level instead (it overrides Style).
	Style      TextStyle
	LevelStyle func(level int) TextStyle
	// LevelSpaceBefore, when set, returns extra room above the entries of a
	// level, in points. The first entry of the list has none.
	LevelSpaceBefore func(level int) float64
}

// Layout implements [Element].
func (t *TableOfContents) Layout(ctx *Context, c Constraint) Result {
	if !ctx.resolve {
		ctx.Fail(fmt.Errorf("%w: a table of contents needs Document.ResolveContents", ErrInvalid))
		return Result{Status: NoFit}
	}
	spacing := t.Spacing
	switch {
	case spacing == 0:
		spacing = 3
	case spacing < 0:
		spacing = 0
	}
	minLevel, maxLevel := max(t.MinLevel, 1), t.MaxLevel
	if maxLevel == 0 {
		maxLevel = 3
	}
	col := &Column{Spacing: spacing, Name: "Contents"}
	for i := range ctx.toc {
		e := ctx.toc[i]
		if e.Level > maxLevel || e.Level < minLevel {
			continue
		}
		col.Items = append(col.Items, &tocLine{t: t, e: e, first: len(col.Items) == 0})
	}
	if len(col.Items) == 0 {
		return hidden()
	}
	return ctx.Layout("TableOfContents", -1, Tagged{Role: tag.TOC, Child: col}, c)
}

// MinMax implements [MinMaxer].
func (t *TableOfContents) MinMax(ctx *Context) (float64, float64) { return 0, 0 }

type tocLine struct {
	t     *TableOfContents
	e     ContentsEntry
	first bool
}

func (l *tocLine) style() TextStyle {
	if l.t.LevelStyle != nil {
		return l.t.LevelStyle(l.e.Level)
	}
	return l.t.Style
}

// MinMax implements [MinMaxer].
func (l *tocLine) MinMax(ctx *Context) (float64, float64) { return 0, 0 }

// Layout implements [Element].
func (l *tocLine) Layout(ctx *Context, c Constraint) Result {
	if !finite(c.W) {
		ctx.Fail(fmt.Errorf("%w: a table of contents needs a bounded width", ErrInvalid))
		return Result{Status: NoFit}
	}
	st := l.style()
	rtl := ctx.Direction() == RTL
	dir := LTR
	if rtl {
		dir = RTL
	}
	shape := func(s string) *Shaped {
		p := Paragraph{Spans: []Span{{Text: strings.ReplaceAll(s, "\n", " "), Style: st}}, Direction: dir}
		sp, err := ctx.Engine.Shape(&p)
		if err != nil {
			ctx.Fail(err)
			return nil
		}
		return sp
	}
	num := shape(l.e.Page)
	title := shape(l.e.Title)
	if num == nil || title == nil {
		return Result{Status: NoFit}
	}
	gap := l.t.Gap
	if gap == 0 {
		gap = 6
	}
	step := l.t.Indent
	switch {
	case step == 0:
		step = 14
	case step < 0:
		step = 0
	}
	indent := float64(float64(max(l.e.Level-1, 0)) * step)
	before := 0.0
	if l.t.LevelSpaceBefore != nil && !l.first {
		before = max(l.t.LevelSpaceBefore(l.e.Level), 0)
	}
	numW := num.MaxContent()
	titleW := max(c.W-indent-numW-gap, 1)
	tl := title.Layout(titleW)
	nl := num.Layout(inf)
	if len(tl.Lines) == 0 || len(nl.Lines) == 0 {
		return hidden()
	}
	last := tl.Lines[len(tl.Lines)-1]
	h := max(tl.Height, last.Top+nl.Height) + before
	if finite(c.H) && h > c.H+fitEps {
		if c.AtTop {
			ctx.Overflow(c, c.W, h)
		}
		return Result{Status: NoFit}
	}
	// Leader: as many marks as fit between the end of the last title line
	// and the number, right-aligned so the marks of all entries line up.
	var lead *ParagraphLayout
	leaderW := 0.0
	r := l.t.Leader
	if r == 0 {
		r = '.'
	}
	if r != ' ' {
		dot := shape(string(r))
		if dot != nil && dot.MaxContent() > 0 {
			dw := dot.MaxContent()
			room := c.W - indent - numW - gap - (last.X + last.Width) - gap
			if rtl {
				room = c.W - indent - titleW + last.X - numW - 2*gap
			}
			if k := int(math.Floor(room / dw)); k > 0 && k < 10000 {
				if ls := shape(strings.Repeat(string(r), k)); ls != nil {
					lead = ls.Layout(inf)
					leaderW = ls.MaxContent()
				}
			}
		}
	}
	node := &Node{W: c.W, H: h, Name: "ContentsLine"}
	anchor := l.e.Anchor
	tag := ctx.newTag(tag.TOCI)
	if tag != nil {
		node.Tag = tag
	}
	node.Paint = func(cv Canvas, d *DrawState, x, y float64) {
		tx := x + indent
		nx := x + c.W - numW
		lx := nx - gap - leaderW
		if rtl {
			tx = x + c.W - indent - titleW
			nx = x
			lx = nx + numW + gap
		}
		y += before
		tl.Draw(cv, tx, y, 0, len(tl.Lines))
		nl.Draw(cv, nx, y+last.Top+last.Baseline-nl.Lines[0].Baseline, 0, len(nl.Lines))
		if lead != nil {
			lead.Draw(cv, lx, y+last.Top+last.Baseline-lead.Lines[0].Baseline, 0, len(lead.Lines))
		}
		if anchor != "" {
			cv.Link(d.PageFrame(Frame{X: x, Y: y, W: c.W, H: h - before}), Link{Anchor: anchor})
		}
	}
	return Result{Status: Complete, W: c.W, H: h, Node: node}
}
