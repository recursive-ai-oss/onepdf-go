package layout

import (
	"fmt"
	"recursiveai.org/go/onepdf/tag"
	"slices"
	"sort"
	"strconv"
	"strings"
)

// TextBlock is the paragraph element: styled inline text that fills the width
// it is offered and splits over pages between lines, by the widow and orphan
// rules of [Options]. In tagged output it is a "P" unless it sits inside a
// [Heading], a list marker or another element that owns its text.
type TextBlock struct {
	Paragraph Paragraph
	// Role overrides the structure type (tag.P by default). The zero value
	// means the default.
	Role tag.Role
	// Alt is not used by text; Lang is the BCP 47 language of the tag when it
	// differs from the surroundings.
	Lang string
	// Name labels the element in error paths.
	Name string
}

// Text returns a text element of one unstyled span.
func Text(s string) *TextBlock { return &TextBlock{Paragraph: NewParagraph(s)} }

type textCache struct {
	sp *Shaped
	pl *ParagraphLayout
	// p is the paragraph as shaped: a copy of the block's, with the defaults filled in. The
	// Shaped keeps pointing at it, so it lives as long as the cache entry does.
	p Paragraph
}

// DefaultLineHeight is the line height, in ems, of a [TextBlock] whose style
// and surrounding default style set none: 1.2, so a 10 pt line is 12 pt tall.
// The paragraph engine on its own uses the font's own ascent, descent and line
// gap instead.
const DefaultLineHeight = 1.2

func (t *TextBlock) shaped(ctx *Context) (*Shaped, bool) {
	if tc := ctx.texts[t]; tc != nil {
		return tc.sp, true
	}
	tc := &textCache{p: t.Paragraph}
	p := &tc.p
	if p.Style.LineHeight == 0 && ctx.Engine.Defaults.LineHeight == 0 {
		p.Style.LineHeight = DefaultLineHeight
	}
	// The base direction of text in a document is the direction of its
	// surroundings (left to right unless the document or an enclosing element
	// says otherwise), not the first strong character of each line.
	if p.Direction == Auto {
		p.Direction = ctx.Direction()
	}
	sp, err := ctx.Engine.Shape(p)
	if err != nil {
		ctx.Fail(err)
		return nil, false
	}
	for _, w := range sp.Warnings {
		if len(ctx.warnings) < 64 && !containsStr(ctx.warnings, w) {
			ctx.warnings = append(ctx.warnings, w)
		}
	}
	for _, n := range sp.Notes {
		ctx.Note("%s", n)
	}
	tc.sp = sp
	ctx.texts[t] = tc
	return sp, true
}

// MinMax implements [MinMaxer].
func (t *TextBlock) MinMax(ctx *Context) (float64, float64) {
	sp, ok := t.shaped(ctx)
	if !ok {
		return 0, 0
	}
	return sp.MinContent(), sp.MaxContent()
}

// Layout implements [Element].
func (t *TextBlock) Layout(ctx *Context, c Constraint) Result {
	sp, ok := t.shaped(ctx)
	if !ok {
		return Result{Status: NoFit}
	}
	tc := ctx.texts[t]
	if tc.pl == nil || tc.pl.Width != c.W {
		tc.pl = sp.Layout(c.W)
	}
	return textPiece(ctx, c, t, sp, tc.pl, true)
}

func (t *TextBlock) name() string {
	if t.Name != "" {
		return t.Name
	}
	return "Text"
}

func (t *TextBlock) role() tag.Role {
	if t.Role != 0 {
		return t.Role
	}
	return tag.P
}

// textPiece places as many lines of pl as fit and builds the continuation.
func textPiece(ctx *Context, c Constraint, t *TextBlock, sp *Shaped, pl *ParagraphLayout, firstPiece bool) Result {
	n := len(pl.Lines)
	var w float64
	if finite(c.W) {
		w = c.W
	} else {
		for i := range pl.Lines {
			w = max(w, pl.Lines[i].X+pl.Lines[i].Width)
		}
	}
	if n == 0 {
		delete(ctx.texts, t)
		return Result{Status: Complete, W: w}
	}
	k := n
	if finite(c.H) && pl.Height > c.H+fitEps {
		k = sort.Search(n, func(i int) bool { return pl.Lines[i].Top+pl.Lines[i].Height > c.H+fitEps })
		o, wd := ctx.opts.orphans(), ctx.opts.widows()
		if firstPiece {
			if n < o+wd {
				k = 0 // too short to split: all or nothing
			}
		}
		if n-k < wd {
			k = n - wd
		}
		if firstPiece && k < o {
			k = 0
		}
		if k < 1 {
			if !c.AtTop {
				return Result{Status: NoFit}
			}
			// At the top of a page the rules cannot help: place what fits.
			k = sort.Search(n, func(i int) bool { return pl.Lines[i].Top+pl.Lines[i].Height > c.H+fitEps })
			if k < 1 {
				ctx.Overflow(c, w, pl.Lines[0].Height)
				return Result{Status: NoFit}
			}
		}
	}
	first, rest := pl, (*ParagraphLayout)(nil)
	if k < n {
		first, rest = pl.Split(k)
	}
	node := ctx.allocNode(Node{W: w, H: first.Height, Name: "Text", Tag: ctx.paraTag(t)})
	node.Text = first.words()
	if sp.totals {
		ctx.totals = true
	}
	single := firstPiece && rest == nil && n == 1
	node.Paint = func(cv Canvas, d *DrawState, x, y float64) {
		sp.ds, sp.single = d, single
		first.Draw(cv, x, y, 0, len(first.Lines))
		sp.ds, sp.single = nil, false
	}
	if rest == nil {
		delete(ctx.texts, t)
		delete(ctx.tags, t)
		return Result{Status: Complete, W: w, H: first.Height, Node: node}
	}
	return Result{Status: Partial, W: w, H: first.Height, Node: node, Next: &textCont{t: t, sp: sp, pl: rest}}
}

func (ctx *Context) paraTag(t *TextBlock) *Tag {
	if ctx.noPara > 0 && t.Role == 0 {
		return nil
	}
	tag := ctx.tagFor(t, t.role())
	if tag != nil && t.Lang != "" {
		tag.Lang = t.Lang
	}
	return tag
}

// textCont is the rest of a paragraph after a page break.
type textCont struct {
	t  *TextBlock
	sp *Shaped
	pl *ParagraphLayout
}

func (tc *textCont) MinMax(ctx *Context) (float64, float64) { return tc.t.MinMax(ctx) }

func (tc *textCont) Layout(ctx *Context, c Constraint) Result {
	pl := tc.pl
	if pl.Width != c.W && len(pl.Lines) > 0 {
		// A different width: break the rest again from where it starts.
		pl = tc.sp.layoutFrom(c.W, pl.Lines[0].Start)
	}
	return textPiece(ctx, c, tc.t, tc.sp, pl, false)
}

// Spacer is empty space of a fixed size. A width of 0 takes the width offered.
type Spacer struct{ W, H float64 }

// Layout implements [Element].
func (s Spacer) Layout(ctx *Context, c Constraint) Result {
	w := s.W
	if w == 0 && finite(c.W) {
		w = c.W
	}
	if finite(c.H) && s.H > c.H+fitEps {
		if c.AtTop {
			ctx.Overflow(c, w, s.H)
		}
		return Result{Status: NoFit}
	}
	return Result{Status: Complete, W: w, H: s.H}
}

// MinMax implements [MinMaxer].
func (s Spacer) MinMax(*Context) (float64, float64) { return s.W, s.W }

// PageBreak ends the page. At the top of a page it does nothing.
type PageBreak struct{}

// Layout implements [Element].
func (PageBreak) Layout(ctx *Context, c Constraint) Result {
	if c.AtTop {
		return Result{Status: Complete}
	}
	return Result{Status: Break}
}

// KeepTogether moves its child to the next page rather than split it. A
// child taller than a page splits anyway and a diagnostic is recorded.
type KeepTogether struct{ Child Element }

// Layout implements [Element].
func (k KeepTogether) Layout(ctx *Context, c Constraint) Result {
	r := ctx.Layout("KeepTogether", -1, k.Child, c)
	if r.Status == Partial || r.Status == Break {
		if !c.AtTop {
			return Result{Status: NoFit}
		}
		ctx.Note("element taller than a page was split although it asks to be kept together")
	}
	return r
}

// MinMax implements [MinMaxer].
func (k KeepTogether) MinMax(ctx *Context) (float64, float64) {
	return ctx.minMax("KeepTogether", -1, k.Child)
}
func (k KeepTogether) keepWithNext() bool { return isKeepWithNext(k.Child) }

// EnsureSpace starts a new page when less than Height remains, then lays out
// the child.
type EnsureSpace struct {
	Height float64
	Child  Element
}

// Layout implements [Element].
func (e EnsureSpace) Layout(ctx *Context, c Constraint) Result {
	if !c.AtTop && finite(c.H) && c.H+fitEps < e.Height {
		return Result{Status: NoFit}
	}
	r := ctx.Layout("EnsureSpace", -1, e.Child, c)
	return r
}

// MinMax implements [MinMaxer].
func (e EnsureSpace) MinMax(ctx *Context) (float64, float64) {
	return ctx.minMax("EnsureSpace", -1, e.Child)
}
func (e EnsureSpace) keepWithNext() bool { return isKeepWithNext(e.Child) }

// KeepWithNext asks to be placed on the page of the next sibling: a
// container places it only if it and the chain of keep-with-next siblings
// after it, up to the first sibling without the flag, fit whole and that
// sibling at least begins. At the top of a page the rule cannot help.
type KeepWithNext struct{ Child Element }

// Layout implements [Element].
func (k KeepWithNext) Layout(ctx *Context, c Constraint) Result {
	return ctx.Layout("KeepWithNext", -1, k.Child, c)
}

// MinMax implements [MinMaxer].
func (k KeepWithNext) MinMax(ctx *Context) (float64, float64) {
	return ctx.minMax("KeepWithNext", -1, k.Child)
}
func (k KeepWithNext) keepWithNext() bool { return true }

// Heading tags its child as H1 to H6 and keeps it with the next sibling, so a
// heading never ends a page. Text inside it is the heading's own content.
type Heading struct {
	Level int
	// NoContents leaves the heading out of the table of contents. By default
	// a heading is listed there, at its level, under its text. A heading
	// inside a header, footer, background, foreground or table cell is never
	// listed.
	NoContents bool
	// ListedAs is the text the table of contents lists the heading under,
	// when it is not the heading's own text.
	ListedAs string
	Child    Element

	tag  *Tag
	cont bool
}

// Layout implements [Element].
func (h Heading) Layout(ctx *Context, c Constraint) Result {
	lvl := clampInt(h.Level, 1, 6)
	ht := h.tag
	if ht == nil {
		ht = ctx.newTag(tag.H1 + tag.Role(lvl-1))
	}
	ctx.noPara++
	r := ctx.Layout("Heading", -1, h.Child, c)
	ctx.noPara--
	if r.Node != nil {
		r.Node = &Node{W: r.W, H: r.H, Tag: ht, Children: []*Node{r.Node}, Name: "Heading"}
		if !h.cont && r.Status != NoFit && !r.skip {
			// The heading is a bookmark under its own text; a table of
			// contents lists it under that text or ListedAs. Its anchor is
			// named by order.
			ctx.headingN++
			name, title := "heading-"+strconv.Itoa(ctx.headingN), strings.TrimSpace(r.Node.words())
			listed := h.ListedAs
			if listed == "" {
				listed = title
			}
			list := !h.NoContents && ctx.noContents == 0
			r.Node.Paint = func(cv Canvas, d *DrawState, x, y float64) {
				px, py := d.PagePoint(x, y)
				d.defineAnchor(name)
				cv.Anchor(name, px, py)
				cv.Bookmark(title, lvl, px, py)
				if list {
					d.listed(listed, lvl, name)
				}
			}
		}
	}
	if r.Next != nil {
		r.Next = Heading{Level: h.Level, NoContents: h.NoContents, ListedAs: h.ListedAs, Child: r.Next, tag: ht, cont: true}
	}
	return r
}

// MinMax implements [MinMaxer].
func (h Heading) MinMax(ctx *Context) (float64, float64) { return ctx.minMax("Heading", -1, h.Child) }
func (h Heading) keepWithNext() bool                     { return true }

func clampInt(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

// Artifact marks its child's content as decoration: no structure, whatever it
// holds.
type Artifact struct {
	Child Element
	Kind  ArtifactKind
}

// Layout implements [Element].
func (a Artifact) Layout(ctx *Context, c Constraint) Result {
	r := ctx.Layout("Artifact", -1, a.Child, c)
	if r.Node != nil {
		r.Node = &Node{W: r.W, H: r.H, Artifact: true, ArtifactKind: a.Kind, Children: []*Node{r.Node}, Name: "Artifact"}
	}
	if r.Next != nil {
		r.Next = Artifact{Child: r.Next, Kind: a.Kind}
	}
	return r
}

// MinMax implements [MinMaxer].
func (a Artifact) MinMax(ctx *Context) (float64, float64) { return ctx.minMax("Artifact", -1, a.Child) }
func (a Artifact) keepWithNext() bool                     { return isKeepWithNext(a.Child) }

// Tagged wraps its child in a structure element of the given role, for
// roles the engine does not derive itself (tag.Figure with Alt, tag.Div,
// tag.Link). A zero Role is an error wrapping [ErrInvalid].
type Tagged struct {
	Role      tag.Role
	Alt, Lang string
	Child     Element

	tag *Tag
}

// Layout implements [Element].
func (t Tagged) Layout(ctx *Context, c Constraint) Result {
	tg := t.tag
	if tg == nil {
		if t.Role == 0 {
			ctx.Fail(fmt.Errorf("%w: Tagged has no Role", ErrInvalid))
			return Result{Status: NoFit}
		}
		if tg = ctx.newTag(t.Role); tg != nil {
			tg.Alt = t.Alt
			if t.Lang != "" {
				tg.Lang = t.Lang
			}
		}
	}
	ctx.noPara++
	r := ctx.Layout("Tagged", -1, t.Child, c)
	ctx.noPara--
	if r.Node != nil && tg != nil {
		r.Node = &Node{W: r.W, H: r.H, Tag: tg, Children: []*Node{r.Node}, Name: "Tagged"}
	}
	if r.Next != nil {
		r.Next = Tagged{t.Role, t.Alt, t.Lang, r.Next, tg}
	}
	return r
}

// MinMax implements [MinMaxer].
func (t Tagged) MinMax(ctx *Context) (float64, float64) { return ctx.minMax("Tagged", -1, t.Child) }
func (t Tagged) keepWithNext() bool                     { return isKeepWithNext(t.Child) }

// Language sets the language, a BCP 47 tag, of the structure elements made
// inside it. It adds no element of its own; the tag is left out of an element
// when it equals the document language.
type Language struct {
	Tag   string
	Child Element
}

// Layout implements [Element].
func (l Language) Layout(ctx *Context, c Constraint) Result {
	prev := ctx.lang
	ctx.lang = l.Tag
	r := ctx.Layout("Language", -1, l.Child, c)
	ctx.lang = prev
	if r.Next != nil {
		r.Next = Language{l.Tag, r.Next}
	}
	return r
}

// MinMax implements [MinMaxer].
func (l Language) MinMax(ctx *Context) (float64, float64) { return ctx.minMax("Language", -1, l.Child) }
func (l Language) keepWithNext() bool                     { return isKeepWithNext(l.Child) }

// StructureGroups returns the grouping types [Group] takes (ISO 32000-2
// 14.8.4.3). tag.Aside, tag.FENote and tag.Title exist in PDF 2.0 only, so a
// PDF/UA-1 save refuses them.
func StructureGroups() []tag.Role {
	return []tag.Role{tag.Div, tag.Part, tag.Sect, tag.BlockQuote, tag.Aside, tag.FENote, tag.Title}
}

// Group is a layout element and has nothing to do with [device.Group], the
// transparency group of a content stream. It wraps its child in a grouping structure element of the given Role,
// one of [StructureGroups]. The paragraphs, lists and tables inside keep their
// own elements and become the group's children. Any other Role is an error
// wrapping [ErrInvalid].
type Group struct {
	Role  tag.Role
	Child Element

	tag *Tag
}

// Layout implements [Element].
func (g Group) Layout(ctx *Context, c Constraint) Result {
	gt := g.tag
	if gt == nil {
		if !slices.Contains(StructureGroups(), g.Role) {
			ctx.Fail(fmt.Errorf("%w: %v is not a structure group", ErrInvalid, g.Role))
			return Result{Status: NoFit}
		}
		gt = ctx.newTag(g.Role)
	}
	if g.Role == tag.Title {
		ctx.noPara++ // the title's own text is its content
	}
	r := ctx.Layout("Group", -1, g.Child, c)
	if g.Role == tag.Title {
		ctx.noPara--
	}
	if r.Node != nil && gt != nil {
		r.Node = &Node{W: r.W, H: r.H, Tag: gt, Children: []*Node{r.Node}, Name: "Group"}
	}
	if r.Next != nil {
		r.Next = Group{g.Role, r.Next, gt}
	}
	return r
}

// MinMax implements [MinMaxer].
func (g Group) MinMax(ctx *Context) (float64, float64) { return ctx.minMax("Group", -1, g.Child) }
func (g Group) keepWithNext() bool                     { return isKeepWithNext(g.Child) }

func containsStr(l []string, s string) bool {
	for _, x := range l {
		if x == s {
			return true
		}
	}
	return false
}
