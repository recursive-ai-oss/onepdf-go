package layout

import "sort"

// Column stacks its items top to bottom with Spacing between them. It is the
// pagination core: items go in order; a Partial item ends the page and its
// continuation starts the next; a keep-with-next item is placed only with
// the chain of items after it; a [PageBreak] ends the page; an item that
// does not fit moves to the next page. Spacing is never added at the top of a
// page, and an item whose gap alone would pass the bottom starts the next
// page. The widow and orphan rules are the text element's.
type Column struct {
	Items   []Element
	Spacing float64
	// ItemAlign positions items narrower than the column.
	ItemAlign HAlign
	Name      string

	start int     // first item not yet placed
	head  Element // continuation of the item before start
}

func (col *Column) name() string {
	if col.Name != "" {
		return col.Name
	}
	return "Column"
}

// MinMax implements [MinMaxer].
func (col *Column) MinMax(ctx *Context) (mn, mx float64) {
	if col.head != nil {
		a, b := ctx.minMax("Item", col.start-1, col.head)
		mn, mx = a, b
	}
	for i := col.start; i < len(col.Items); i++ {
		a, b := ctx.minMax("Item", i, col.Items[i])
		mn, mx = max(mn, a), max(mx, b)
	}
	return
}

func (col *Column) keepWithNext() bool {
	if col.head != nil {
		return isKeepWithNext(col.head)
	}
	if col.start < len(col.Items) {
		return isKeepWithNext(col.Items[col.start])
	}
	return false
}

func (col *Column) item(i int) Element {
	if i == col.start-1 {
		return col.head
	}
	return col.Items[i]
}

func (col *Column) cont(start int, head Element) Element {
	n := *col
	n.start, n.head = start, head
	return &n
}

// Layout implements [Element].
func (col *Column) Layout(ctx *Context, c Constraint) Result {
	rtl := ctx.Direction() == RTL
	var nodes []*Node
	y, maxW := 0.0, 0.0
	placed := false
	first := col.start
	if col.head != nil {
		first = col.start - 1
	}
	n := len(col.Items)
	var pre []Result // results laid out ahead by a keep-with-next check
	preAt := 0
	finish := func(st Status, next Element) Result {
		w := maxW
		if finite(c.W) {
			w = c.W
		}
		var node *Node
		if len(nodes) > 0 {
			node = &Node{W: w, H: y, Children: nodes, Name: col.name()}
		}
		return Result{Status: st, W: w, H: y, Node: node, Next: next}
	}
	for i := first; i < n; i++ {
		it := col.item(i)
		if it == nil {
			continue
		}
		gap := 0.0
		if placed {
			gap = col.Spacing
		}
		if finite(c.H) && y+gap > c.H+fitEps {
			if !placed {
				return Result{Status: NoFit}
			}
			return finish(Partial, col.contFrom(i))
		}
		atTop := c.AtTop && !placed
		var r Result
		if preAt < len(pre) {
			r = pre[preAt]
			preAt++
		} else {
			if !atTop && isKeepWithNext(it) {
				chain, ok := col.keepChain(ctx, c, i, y+gap, rtl)
				if ctx.Err() != nil {
					return Result{Status: NoFit}
				}
				if !ok {
					if !placed {
						return Result{Status: NoFit}
					}
					return finish(Partial, col.contFrom(i))
				}
				pre, preAt = chain, 1
				r = chain[0]
			} else {
				r = ctx.Layout("Item", i, it, Constraint{W: c.W, H: c.H - y - gap, AtTop: atTop})
			}
		}
		if ctx.Err() != nil {
			return Result{Status: NoFit}
		}
		switch r.Status {
		case NoFit:
			if atTop {
				ctx.Overflow(Constraint{W: c.W, H: c.H - y - gap, AtTop: true}, r.W, r.H)
				return Result{Status: NoFit}
			}
			if !placed {
				return Result{Status: NoFit}
			}
			return finish(Partial, col.contFrom(i))
		case Complete, Partial, Break:
			if r.skip {
				continue
			}
			if r.skipSpace {
				if r.Node != nil {
					r.Node.X += col.xOffset(c.W, r.W, rtl)
					r.Node.Y += y + gap
					nodes = append(nodes, r.Node)
				}
				continue
			}
			if r.Node != nil {
				r.Node.X += col.xOffset(c.W, r.W, rtl)
				r.Node.Y += y + gap
				nodes = append(nodes, r.Node)
			}
			maxW = max(maxW, r.W)
			if r.Node != nil || r.H > 0 {
				placed = true
			}
			y += gap + r.H
			if r.Status != Complete {
				st := Partial
				if r.Status == Break {
					st = Break
				}
				// Break with nothing before it on the page is a Complete
				// no-op from PageBreak itself, so a Break always ends a page.
				return finish(st, col.cont(i+1, r.Next))
			}
		}
	}
	return finish(Complete, nil)
}

// contFrom continues with item i as it stands (it was not placed).
func (col *Column) contFrom(i int) Element {
	if col.head != nil && i == col.start-1 {
		return col.cont(col.start, col.head)
	}
	return col.cont(i, nil)
}

func (col *Column) xOffset(cw, w float64, rtl bool) float64 {
	return alignOffset(col.ItemAlign, rtl, cw, w)
}

// keepChain lays out item i and the keep-with-next items after it, from y
// down, and reports whether the chain fits: every member whole, and the first
// member without the flag at least begun.
func (col *Column) keepChain(ctx *Context, c Constraint, i int, y float64, rtl bool) ([]Result, bool) {
	var out []Result
	for j := i; j < len(col.Items); j++ {
		it := col.item(j)
		if it == nil {
			continue
		}
		gap := 0.0
		if j > i {
			gap = col.Spacing
		}
		if finite(c.H) && y+gap > c.H+fitEps {
			return nil, false
		}
		r := ctx.Layout("Item", j, it, Constraint{W: c.W, H: c.H - y - gap})
		if ctx.Err() != nil {
			return nil, false
		}
		out = append(out, r)
		if !isKeepWithNext(it) {
			return out, r.Status != NoFit
		}
		if r.Status != Complete {
			return nil, false
		}
		y += gap + r.H
	}
	return out, true
}

// RowItem is one cell of a [Row].
type RowItem struct {
	Element Element
	// Kind says how the width is set: WidthAuto takes the element's natural
	// width, WidthConstant takes Width points, WidthRelative shares what is left by
	// weight (Width, 1 when 0).
	Kind  WidthKind
	Width float64
}

// WidthKind is how a row item or table column gets its width.
type WidthKind uint8

// Width kinds.
const (
	WidthRelative WidthKind = iota
	WidthConstant
	WidthAuto
)

// Row places items side by side. In a right-to-left context the first item is
// at the right. A row ends its page when any item continues; items that are
// complete leave nothing on the next page.
type Row struct {
	Items   []RowItem
	Spacing float64
	// Align places shorter items vertically in a row that is complete.
	Align VAlign
	// Compact makes the row only as wide as its items and gaps instead of
	// the width it is offered, so a box around it can align it. It has no
	// effect when an item is relative.
	Compact bool
	Name    string

	conts []Element // per item: what remains (nil: finished)
	cont  bool
}

func (r *Row) name() string {
	if r.Name != "" {
		return r.Name
	}
	return "Row"
}

func (r *Row) elem(i int) Element {
	if r.cont {
		return r.conts[i]
	}
	return r.Items[i].Element
}

// MinMax implements [MinMaxer].
func (r *Row) MinMax(ctx *Context) (mn, mx float64) {
	for i, it := range r.Items {
		a, b := 0.0, 0.0
		switch {
		case it.Kind == WidthConstant:
			a, b = it.Width, it.Width
		default:
			a, b = ctx.minMax("Item", i, r.elem(i))
		}
		mn += a
		mx += b
	}
	sp := float64(r.Spacing * float64(max(len(r.Items)-1, 0)))
	return mn + sp, mx + sp
}

// Layout implements [Element].
func (r *Row) Layout(ctx *Context, c Constraint) Result {
	n := len(r.Items)
	if n == 0 {
		return Result{Status: Complete, W: 0}
	}
	rtl := ctx.Direction() == RTL
	widths := make([]float64, n)
	used := r.Spacing * float64(n-1)
	weights := 0.0
	var maxes []float64
	for i, it := range r.Items {
		switch it.Kind {
		case WidthConstant:
			widths[i] = it.Width
			used += it.Width
		case WidthAuto:
			_, mx := ctx.minMax("Item", i, r.elem(i))
			widths[i] = mx
			used += mx
		default:
			w := it.Width
			if w <= 0 {
				w = 1
			}
			weights += w
		}
	}
	if weights > 0 {
		if finite(c.W) {
			rest := max(c.W-used, 0)
			for i, it := range r.Items {
				if it.Kind == WidthRelative {
					w := it.Width
					if w <= 0 {
						w = 1
					}
					widths[i] = rest * w / weights
				}
			}
		} else {
			maxes = make([]float64, n)
			for i, it := range r.Items {
				if it.Kind == WidthRelative {
					_, widths[i] = ctx.minMax("Item", i, r.elem(i))
				}
			}
		}
	}
	_ = maxes
	// Auto items must not take more than there is.
	if finite(c.W) {
		total := used - r.Spacing*float64(n-1)
		for i := range r.Items {
			if r.Items[i].Kind == WidthRelative {
				total += widths[i] - 0
			}
		}
	}
	results := make([]Result, n)
	h := 0.0
	any := false
	partial := false
	for i := 0; i < n; i++ {
		e := r.elem(i)
		if e == nil {
			continue
		}
		res := ctx.Layout("Item", i, e, Constraint{W: widths[i], H: c.H, AtTop: c.AtTop})
		if ctx.Err() != nil {
			return Result{Status: NoFit}
		}
		if res.Status == NoFit {
			if c.AtTop {
				ctx.Overflow(c, widths[i], res.H)
			}
			return Result{Status: NoFit}
		}
		results[i] = res
		h = max(h, res.H)
		any = true
		if res.Status != Complete {
			partial = true
		}
	}
	if !any {
		return Result{Status: Complete}
	}
	totalW := 0.0
	x := 0.0
	node := &Node{H: h, Name: r.name()}
	for k := 0; k < n; k++ {
		i := k
		if rtl {
			i = n - 1 - k
		}
		if k > 0 {
			x += r.Spacing
		}
		res := results[i]
		if res.Node != nil {
			dy := 0.0
			if !partial {
				switch r.Align {
				case VMiddle:
					dy = (h - res.H) / 2
				case VBottom:
					dy = h - res.H
				}
			}
			res.Node.X += x
			res.Node.Y += dy
			node.Children = append(node.Children, res.Node)
		}
		x += widths[i]
	}
	totalW = x
	if finite(c.W) && !(r.Compact && weights == 0) {
		totalW = c.W
		if rtl && x < c.W {
			// Right to left: the row starts at the right edge.
			for _, ch := range node.Children {
				ch.X += c.W - x
			}
		}
	}
	node.W = totalW
	out := Result{Status: Complete, W: totalW, H: h, Node: node}
	if partial {
		out.Status = Partial
		conts := make([]Element, n)
		for i := range results {
			if results[i].Status != Complete {
				conts[i] = results[i].Next
			}
		}
		nr := *r
		nr.cont = true
		nr.conts = conts
		out.Next = &nr
	}
	return out
}

// Layers draws its items on top of one another in order, the last on top.
// The item at Primary sets the size and may split over pages; the others are
// laid out at that size on every page the primary occupies (and are cut off
// with a note if they are taller).
type Layers struct {
	Items   []Element
	Primary int
	Name    string
}

func (l *Layers) name() string {
	if l.Name != "" {
		return l.Name
	}
	return "Layers"
}

// MinMax implements [MinMaxer].
func (l *Layers) MinMax(ctx *Context) (float64, float64) {
	if l.Primary < 0 || l.Primary >= len(l.Items) {
		return 0, 0
	}
	return ctx.minMax("Primary", l.Primary, l.Items[l.Primary])
}

// Layout implements [Element].
func (l *Layers) Layout(ctx *Context, c Constraint) Result {
	if l.Primary < 0 || l.Primary >= len(l.Items) {
		ctx.Fail(ErrInvalid)
		return Result{Status: NoFit}
	}
	pr := ctx.Layout("Primary", l.Primary, l.Items[l.Primary], c)
	if pr.Status == NoFit {
		return pr
	}
	node := &Node{W: pr.W, H: pr.H, Name: l.name()}
	for i, it := range l.Items {
		if i == l.Primary {
			if pr.Node != nil {
				node.Children = append(node.Children, pr.Node)
			}
			continue
		}
		r := ctx.Layout("Layer", i, it, Constraint{W: pr.W, H: pr.H, AtTop: true})
		if r.Status != Complete && r.Status != NoFit {
			ctx.Note("layer taller than the primary layer was cut off")
		}
		if r.Node != nil {
			node.Children = append(node.Children, r.Node)
		}
	}
	out := Result{Status: pr.Status, W: pr.W, H: pr.H, Node: node}
	if pr.Next != nil {
		nl := *l
		nl.Items = append([]Element(nil), l.Items...)
		nl.Items[l.Primary] = pr.Next
		out.Next = &nl
	}
	return out
}

// WithDirection sets the base direction of its child: rows, tables and
// boxes mirror and text takes it as its paragraph direction when that is
// Auto. Elements inside a right-to-left document may switch back to LTR.
type WithDirection struct {
	Dir   Direction
	Child Element
}

// Layout implements [Element].
func (d WithDirection) Layout(ctx *Context, c Constraint) Result {
	old := ctx.dir
	ctx.dir = d.Dir
	r := ctx.Layout("Direction", -1, d.Child, c)
	ctx.dir = old
	if r.Next != nil {
		r.Next = WithDirection{d.Dir, r.Next}
	}
	return r
}

// MinMax implements [MinMaxer].
func (d WithDirection) MinMax(ctx *Context) (float64, float64) {
	old := ctx.dir
	ctx.dir = d.Dir
	a, b := ctx.minMax("Direction", -1, d.Child)
	ctx.dir = old
	return a, b
}
func (d WithDirection) keepWithNext() bool { return isKeepWithNext(d.Child) }

var _ = sort.Ints
