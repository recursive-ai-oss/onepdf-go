package layout

import "fmt"

// ColumnBreak ends the current column of a [MultiColumn]. At the top of a
// column it does nothing, so no empty column appears; after the last column
// it moves on to the next page. A [PageBreak] in the flow does the same.
type ColumnBreak struct{}

// Layout implements [Element].
func (ColumnBreak) Layout(ctx *Context, c Constraint) Result { return PageBreak{}.Layout(ctx, c) }

// MultiColumn pours its items through equal columns: down the first, then
// down the next, and on to the next page after the last column. A column
// plays the part of a page: paragraphs split with the widow and orphan rules,
// tables split between rows and repeat their header rows in every column
// they reach, keep rules apply and a heading never ends a column.
//
// By default the columns of the last region, where the content ends, are
// shortened to the least height that still holds it so they end at about the
// same level (a bisection of at most 12 trial layouts, to a quarter of a
// point); content that cannot be divided stays in as few columns as it needs.
// Regions that run to the bottom of the room are not changed. In a
// right-to-left context the first column is the rightmost. With unbounded
// width there is one column and a note is recorded.
type MultiColumn struct {
	Items []Element
	// Count is the number of columns, 1 to 32; 0 means 2.
	Count int
	// Gap is the space between columns; 0 means 12 points. Use a tiny
	// positive value for none.
	Gap float64
	// Spacing is the space between items inside a column.
	Spacing float64
	// RuleWidth, when above 0, draws a line of RuleColor in the middle of
	// each gap between columns that both have content.
	RuleWidth float64
	RuleColor Color
	// Sequential fills each column to the bottom before the next one, also
	// in the last region.
	Sequential bool
	Name       string

	rest Element // continuation
}

func (m *MultiColumn) counts() (int, float64) {
	n := m.Count
	if n == 0 {
		n = 2
	}
	g := m.Gap
	if g == 0 {
		g = 12
	}
	return n, g
}

func (m *MultiColumn) flow() Element {
	if m.rest != nil {
		return m.rest
	}
	return &Column{Items: m.Items, Spacing: m.Spacing, Name: "Flow"}
}

// MinMax implements [MinMaxer].
func (m *MultiColumn) MinMax(ctx *Context) (float64, float64) {
	n, g := m.counts()
	mn, mx := ctx.minMax("Flow", -1, m.flow())
	return float64(mn*float64(n)) + float64(g*float64(n-1)), mx
}

// trial runs a layout whose failure is not an error: notes and errors it
// raises are dropped.
func (ctx *Context) trial(f func()) bool {
	nd, nw := len(ctx.diags), len(ctx.warnings)
	ctx.err = nil
	f()
	ok := ctx.err == nil
	ctx.err = nil
	ctx.diags, ctx.warnings = ctx.diags[:nd], ctx.warnings[:nw]
	return ok
}

type mcRegion struct {
	cols  []Result
	n     int // columns used
	h     float64
	done  bool    // the content ended in this region
	rest  Element // what continues on the next page
	bad   bool
	first Status
}

// fill lays the flow out in up to n columns of height h. It stops at the
// first column that ends the content.
func (m *MultiColumn) fill(ctx *Context, flow Element, n int, colW, h float64, atTop bool) mcRegion {
	var reg mcRegion
	cur := flow
	for i := 0; i < n; i++ {
		r := ctx.Layout("Column", i, cur, Constraint{W: colW, H: h, AtTop: atTop || i > 0})
		if ctx.Err() != nil {
			reg.bad = true
			return reg
		}
		if i == 0 {
			reg.first = r.Status
		}
		if r.Status == NoFit {
			if i == 0 {
				reg.bad = true
				return reg
			}
			// A column that cannot take the next item at all: the rest
			// goes on the next page.
			reg.rest = cur
			return reg
		}
		reg.cols = append(reg.cols, r)
		reg.n++
		reg.h = max(reg.h, r.H)
		if r.Status == Complete {
			reg.done = true
			return reg
		}
		cur = r.Next
		if cur == nil {
			reg.done = true
			return reg
		}
	}
	reg.rest = cur
	return reg
}

// Layout implements [Element].
func (m *MultiColumn) Layout(ctx *Context, c Constraint) Result {
	n, gap := m.counts()
	if n < 1 || n > 32 || gap < 0 || gap != gap || m.Spacing < 0 {
		ctx.Fail(fmt.Errorf("%w: multi-column with %d columns, gap %g", ErrInvalid, n, gap))
		return Result{Status: NoFit}
	}
	if !finite(c.W) && n > 1 {
		ctx.Note("multi-column in an unbounded width has one column")
		n = 1
	}
	colW := c.W
	if n > 1 || finite(c.W) {
		colW = (c.W - float64(gap*float64(n-1))) / float64(n)
	}
	if finite(c.W) && colW <= 0 {
		ctx.Fail(fmt.Errorf("%w: %d columns with a gap of %g do not fit in a width of %g", ErrInvalid, n, gap, c.W))
		return Result{Status: NoFit}
	}
	flow := m.flow()
	h := c.H
	reg := m.fill(ctx, flow, n, colW, h, c.AtTop)
	if reg.bad {
		return Result{Status: NoFit}
	}
	if reg.n == 0 {
		return Result{Status: NoFit}
	}
	if reg.done && !m.Sequential && n > 1 && finite(h) {
		// Balance: the least height that still holds the content.
		lo, hi := 0.0, reg.h
		best := reg
		for i := 0; i < 12 && hi-lo > 0.25; i++ {
			mid := (lo + hi) / 2
			var try mcRegion
			ok := ctx.trial(func() { try = m.fill(ctx, flow, n, colW, mid, true) })
			if ok && !try.bad && try.done {
				hi, best = mid, try
			} else {
				lo = mid
			}
		}
		// Lay the winner out for real so notes and tags are those of the
		// final layout.
		if best.h < reg.h {
			if final := m.fill(ctx, flow, n, colW, hi, true); !final.bad && final.done {
				reg = final
			}
		}
	}
	width := c.W
	if !finite(width) {
		width = reg.cols[0].W
	}
	if !finite(colW) {
		colW = width // one column in an unbounded width
	}
	node := &Node{W: width, H: reg.h, Name: m.name()}
	rtl := ctx.Direction() == RTL
	for i, r := range reg.cols {
		x := float64(float64(i) * (colW + gap))
		if rtl {
			x = width - colW - x // subtraction only
		}
		if r.Node != nil {
			r.Node.X += x
			node.Children = append(node.Children, r.Node)
		}
	}
	if m.RuleWidth > 0 {
		rw, rc := m.RuleWidth, m.RuleColor
		for i := 0; i+1 < len(reg.cols); i++ {
			if reg.cols[i].Node == nil || reg.cols[i+1].Node == nil {
				continue
			}
			x := float64(float64(i)*(colW+gap)) + colW + float64(gap/2)
			if rtl {
				x = width - x
			}
			h := reg.h
			node.Children = append(node.Children, &Node{X: x, W: 0, H: h, Artifact: true, ArtifactKind: ArtifactLayout, Name: "Rule",
				Paint: func(cv Canvas, d *DrawState, px, py float64) { cv.Line(px, py, px, py+h, rw, rc, Solid) }})
		}
	}
	res := Result{Status: Complete, W: width, H: reg.h, Node: node}
	if !reg.done {
		res.Status = Partial
		nm := *m
		nm.rest = reg.rest
		res.Next = &nm
	}
	return res
}

func (m *MultiColumn) name() string {
	if m.Name != "" {
		return m.Name
	}
	return "MultiColumn"
}
