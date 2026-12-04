package layout

import (
	"recursiveai.org/go/onepdf/tag"
	"strconv"
)

// NumberStyle is how a number is written in list markers and page labels.
type NumberStyle uint8

// Number styles. Decimal is the zero value.
const (
	Decimal NumberStyle = iota
	LowerAlpha
	UpperAlpha
	LowerRoman
	UpperRoman
)

// FormatNumber writes n in the style: 1, 2, 3; a, b, ..., z, aa, ab; i, ii,
// iii. Numbers below 1 are written in decimal (alphabetic and roman numerals
// have no zero), and roman numerals above 3999 too.
func FormatNumber(n int, s NumberStyle) string {
	if n < 1 {
		return strconv.Itoa(n)
	}
	switch s {
	case LowerAlpha, UpperAlpha:
		base := byte('a')
		if s == UpperAlpha {
			base = 'A'
		}
		var buf [16]byte
		i := len(buf)
		for n > 0 && i > 0 {
			n--
			i--
			buf[i] = base + byte(n%26)
			n /= 26
		}
		return string(buf[i:])
	case LowerRoman, UpperRoman:
		if n > 3999 {
			return strconv.Itoa(n)
		}
		vals := []int{1000, 900, 500, 400, 100, 90, 50, 40, 10, 9, 5, 4, 1}
		syms := []string{"m", "cm", "d", "cd", "c", "xc", "l", "xl", "x", "ix", "v", "iv", "i"}
		out := ""
		for i, v := range vals {
			for n >= v {
				out += syms[i]
				n -= v
			}
		}
		if s == UpperRoman {
			out = string(asciiUpper([]byte(out)))
		}
		return out
	}
	return strconv.Itoa(n)
}

func asciiUpper(b []byte) []byte {
	for i, c := range b {
		if 'a' <= c && c <= 'z' {
			b[i] = c - 'a' + 'A'
		}
	}
	return b
}

// List is a bulleted or numbered list. Every item's marker sits in one column
// as wide as the widest marker, ending at the same place, so the contents line
// up on a hanging indent; a continued item repeats no marker. Lists nest by
// putting a List in an item's content. In tagged output the list is "L", each
// item "LI" with "Lbl" and "LBody".
type List struct {
	Items []ListItem
	// Numbered selects numbers (in Style, from Start, followed by Suffix)
	// instead of bullets.
	Numbered bool
	Style    NumberStyle
	// Start is the first number; 0 means 1.
	Start int
	// Suffix follows a number; "." when empty. Set NoSuffix for none.
	Suffix string
	// NoSuffix writes numbers with nothing after them.
	NoSuffix bool
	// Bullet is the marker of a bulleted list; by default a bullet at depth 0
	// and an en dash at depth 1, alternating.
	Bullet string
	// MarkerFormat, when set, writes the marker of item n (1-based, counted
	// from Start) in place of Style and Suffix.
	MarkerFormat func(n int) string
	// MarkerStyle styles the markers; it inherits the document default.
	MarkerStyle TextStyle
	// MarkerWidth sets the marker column's width; 0 measures the markers.
	MarkerWidth float64
	// MarkerGap is the space between marker and content; 0 means 6 pt.
	MarkerGap float64
	Spacing   float64
}

// ListItem is one entry of a [List]. A Marker overrides the list's marker for
// the item.
type ListItem struct {
	Content Element
	Marker  string
}

// MinMax implements [MinMaxer].
func (l *List) MinMax(ctx *Context) (float64, float64) {
	items, mw, gap, _ := l.build(ctx)
	var mn, mx float64
	for i, it := range items {
		a, b := ctx.minMax("Item", i, it.content)
		mn, mx = max(mn, a), max(mx, b)
	}
	return mn + mw + gap, mx + mw + gap
}

func (l *List) markerText(ctx *Context, i int) string {
	if m := l.Items[i].Marker; m != "" {
		return m
	}
	start := l.Start
	if start == 0 {
		start = 1
	}
	n := start + i
	if l.MarkerFormat != nil {
		return l.MarkerFormat(n)
	}
	if l.Numbered {
		suf := l.Suffix
		if l.NoSuffix {
			suf = ""
		} else if suf == "" {
			suf = "."
		}
		return FormatNumber(n, l.Style) + suf
	}
	if l.Bullet != "" {
		return l.Bullet
	}
	if ctx.listDepth%2 == 1 {
		return "\u2013"
	}
	return "\u2022"
}

type listItem struct {
	marker  *TextBlock
	mw, gap float64
	content Element
	cont    bool
	li      *Tag
	lbl     *Tag
	body    *Tag
}

func (l *List) build(ctx *Context) (items []*listItem, mw, gap float64, lt *Tag) {
	gap = l.MarkerGap
	if gap == 0 {
		gap = 6
	}
	items = make([]*listItem, len(l.Items))
	for i := range l.Items {
		tb := &TextBlock{Role: tag.Lbl, Paragraph: Paragraph{Spans: []Span{{Text: l.markerText(ctx, i)}}, Style: l.MarkerStyle, Align: AlignEnd}}
		items[i] = &listItem{marker: tb, content: l.Items[i].Content, gap: gap}
		if l.MarkerWidth == 0 {
			ctx.noPara++
			_, m := tb.MinMax(ctx)
			ctx.noPara--
			mw = max(mw, m)
		}
	}
	if l.MarkerWidth > 0 {
		mw = l.MarkerWidth
	}
	for _, it := range items {
		it.mw = mw
		it.li = ctx.newTag(tag.LI)
		it.lbl = ctx.newTag(tag.Lbl)
		it.body = ctx.newTag(tag.LBody)
	}
	lt = ctx.newTag(tag.L)
	if lt != nil {
		lt.ListNumbering = l.numbering(ctx)
	}
	return items, mw, gap, lt
}

// numbering is the list's /ListNumbering (ISO 32000-2 Table 380).
func (l *List) numbering(ctx *Context) string {
	switch {
	case l.MarkerFormat != nil:
		return "Ordered"
	case l.Numbered:
		switch l.Style {
		case LowerRoman:
			return "LowerRoman"
		case UpperRoman:
			return "UpperRoman"
		case LowerAlpha:
			return "LowerAlpha"
		case UpperAlpha:
			return "UpperAlpha"
		}
		return "Decimal"
	case l.Bullet == "" && ctx.listDepth%2 == 0:
		return "Disc"
	}
	return "Unordered"
}

// Layout implements [Element].
func (l *List) Layout(ctx *Context, c Constraint) Result {
	items, _, _, lt := l.build(ctx)
	col := &Column{Spacing: l.Spacing, Name: "List"}
	col.Items = make([]Element, len(items))
	for i, it := range items {
		col.Items[i] = it
	}
	var e Element = col
	if lt != nil {
		e = &tagWrap{child: col, tag: lt}
	}
	return ctx.Layout("List", -1, e, c)
}

func (it *listItem) MinMax(ctx *Context) (float64, float64) {
	a, b := ctx.minMax("Content", -1, it.content)
	return a + it.mw + it.gap, b + it.mw + it.gap
}

func (it *listItem) keepWithNext() bool { return false }

func (it *listItem) Layout(ctx *Context, c Constraint) Result {
	rtl := ctx.Direction() == RTL
	cw := c.W
	off := it.mw + it.gap
	if finite(cw) {
		cw = max(cw-off, 0)
	}
	ctx.listDepth++
	cr := ctx.Layout("Content", -1, it.content, Constraint{W: cw, H: c.H, AtTop: c.AtTop})
	ctx.listDepth--
	if cr.Status == NoFit {
		return cr
	}
	node := &Node{Name: "ListItem", Tag: it.li}
	h := cr.H
	cx := off
	if rtl {
		cx = 0
	}
	if !it.cont && it.marker != nil {
		ctx.noPara++
		mr := ctx.Layout("Marker", -1, it.marker, Constraint{W: it.mw, H: inf})
		ctx.noPara--
		if mr.Node != nil {
			mx := 0.0
			if rtl {
				mx = cw + it.gap
				if !finite(c.W) {
					mx = cr.W + it.gap
				}
			}
			mr.Node.X += mx
			mr.Node.Tag = it.lbl
			node.Children = append(node.Children, mr.Node)
			h = max(h, mr.H)
		}
	}
	if cr.Node != nil {
		body := &Node{X: cx, W: cr.W, H: cr.H, Tag: it.body, Children: []*Node{cr.Node}, Name: "LBody"}
		node.Children = append(node.Children, body)
	}
	w := cr.W + off
	if finite(c.W) {
		w = c.W
	}
	node.W, node.H = w, h
	out := Result{Status: cr.Status, W: w, H: h, Node: node}
	if cr.Next != nil {
		n := *it
		n.cont = true
		n.content = cr.Next
		out.Next = &n
	}
	return out
}

// tagWrap wraps a child's nodes in one structure element; the continuation
// keeps the same tag so that the pieces are one element.
type tagWrap struct {
	child Element
	tag   *Tag
}

func (t *tagWrap) Layout(ctx *Context, c Constraint) Result {
	r := ctx.Layout("Tag", -1, t.child, c)
	if r.Node != nil {
		r.Node = &Node{W: r.W, H: r.H, Tag: t.tag, Children: []*Node{r.Node}, Name: t.tag.Role.String()}
	}
	if r.Next != nil {
		r.Next = &tagWrap{child: r.Next, tag: t.tag}
	}
	return r
}
func (t *tagWrap) MinMax(ctx *Context) (float64, float64) { return ctx.minMax("Tag", -1, t.child) }
func (t *tagWrap) keepWithNext() bool                     { return isKeepWithNext(t.child) }
