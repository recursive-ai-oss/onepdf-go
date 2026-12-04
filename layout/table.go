package layout

import (
	"fmt"
	"math"
	"recursiveai.org/go/onepdf/tag"
)

// MaxTableCells bounds the grid of one table (rows times columns).
const MaxTableCells = 1 << 22

// TableColumn sets how one column gets its width: WidthConstant takes Width points,
// WidthAuto takes the widest content of its cells when there is room and shrinks
// towards the narrowest when there is not, Relative shares what the others
// leave by weight (Width, 1 when 0), never below its narrowest content.
type TableColumn struct {
	Kind  WidthKind
	Width float64
}

// TableCell is one cell. Its content is any element. ColSpan and RowSpan
// (0 means 1) are clamped to the grid and to the section (header, body or
// footer) the cell is in.
type TableCell struct {
	Content Element
	ColSpan int
	RowSpan int
	// Padding overrides the table's cell padding; Border the table's cell
	// border (Border has Start/End sides, so a right-to-left table mirrors).
	Padding    *Insets
	Border     *Borders
	Background *Color
	// Gradient, when set, is painted over Background.
	Gradient *Gradient
	VAlign   VAlign
	// Header marks a body cell as a row header ("TH" with scope Row). Cells in
	// header rows are always column headers.
	Header bool
}

// TableRow is a row of cells. Cells fill the grid from the start and skip
// places taken by row spans above.
type TableRow struct {
	Cells []*TableCell
	// KeepTogether moves the row to the next page instead of splitting it
	// (a row taller than a page splits anyway, with a diagnostic).
	KeepTogether bool
	Background   *Color
	// Gradient, when set, is painted over Background across the row.
	Gradient *Gradient
}

// Table lays out rows and columns. Header and footer rows are laid out again
// on each page the table occupies, their height comes off every page and they
// never split. A page always holds at least the start of a body row besides
// them. Body rows split between lines of their cells; rows joined by row spans
// move as one unit, and a unit taller than a page is an overflow error.
//
// Borders are collapsed: two cells that meet share one line centred on the
// grid line, half its width in each cell's inset. The wider border wins; at
// equal width solid beats dashed beats dotted; then the cell before (above,
// or at the start side) wins. Lines on the outside of the table are drawn
// inside it. In tagged output the table is "Table" with "THead", "TBody" and
// "TFoot", "TR", "TH" and "TD"; the header rows are structure on the first
// page and artifacts where they repeat, the footer rows structure on the last
// page and artifacts before it.
//
// Column widths: a table whose columns are all constant measures no content;
// one with relative columns but no automatic one measures the header, the
// footer and the first 100 body rows; any automatic column makes every body
// row count. MeasuredRows overrides this with a number of body rows.
type Table struct {
	Columns     []TableColumn
	Header      []*TableRow
	Rows        []*TableRow
	Footer      []*TableRow
	CellPadding Insets
	CellBorder  Borders
	// RowBackground returns the background of body row i (nil: none).
	RowBackground func(i int) *Color
	MeasuredRows  int
	Name          string
}

type gcell struct {
	cell           *TableCell
	row, col       int
	cs, rs         int
	sec            int // 0 header, 1 body, 2 footer
	insT, insB     float64
	insS, insE     float64 // start and end content insets
	sT, sB, sS, sE Side    // border sides, logical (start/end)
	tag            *Tag
}

type gridRow struct {
	cells   []*gcell
	tr      *Tag
	keep    bool
	bg      *Color
	bgGrad  *Gradient
	unitEnd int // last row of the unit of rows joined by row spans
	sec     int
	secIdx  int
}

type tableState struct {
	t      *Table
	gSlab  []gcell
	pSlab  []*gcell
	cSlab  []cellNode
	nSlab  []*Node
	w      float64 // width the state was built for
	ncols  int
	widths []float64
	colX   []float64 // physical x of each column's left edge
	tableW float64
	cmin   []float64 // narrowest content of each column
	cmax   []float64
	rows   []*gridRow
	nh, nb int
	nf     int
	owner  []int32 // flat nrows*ncols: index into cells + 1
	cells  []*gcell
	rtl    bool
	hdr    []rowBox
	ftr    []rowBox
	hdrH   float64
	ftrH   float64
	// The header and footer rows as they are in a piece that continues the
	// table, where ShowOnce content is hidden and SkipOnce content shown.
	hdrR, ftrR   []rowBox
	hdrHR, ftrHR float64
	ready        bool
	tTable       *Tag
	tHead        *Tag
	tBody        *Tag
	tFoot        *Tag
}

type rowBox struct {
	row  int
	h    float64
	node *Node
}

func (st *tableState) own(r, c int) *gcell {
	if r < 0 || r >= len(st.rows) || c < 0 || c >= st.ncols {
		return nil
	}
	if i := st.owner[r*st.ncols+c]; i > 0 {
		return st.cells[i-1]
	}
	return nil
}

func (t *Table) name() string {
	if t.Name != "" {
		return t.Name
	}
	return "Table"
}

func sideRank(s LineStyle) int {
	switch s {
	case Solid:
		return 2
	case Dashed:
		return 1
	}
	return 0
}

// pickSide chooses between two meeting borders: wider wins, then solid over
// dashed over dotted, then a (the cell before).
func pickSide(a, b Side) Side {
	switch {
	case a.Width <= 0 && b.Width <= 0:
		return Side{}
	case a.Width <= 0:
		return b
	case b.Width <= 0:
		return a
	case b.Width > a.Width:
		return b
	case a.Width > b.Width:
		return a
	case sideRank(b.Style) > sideRank(a.Style):
		return b
	}
	return a
}

// build makes the grid. It reports ErrInvalid for a table with no columns or
// no cells and ErrLimit for a grid over MaxTableCells.
func (t *Table) build(ctx *Context) (*tableState, error) {
	if len(t.Columns) == 0 {
		return nil, fmt.Errorf("%w: table with no columns", ErrInvalid)
	}
	nc := len(t.Columns)
	nr := len(t.Header) + len(t.Rows) + len(t.Footer)
	if nr > 0 && nr > MaxTableCells/nc {
		return nil, fmt.Errorf("%w: table of %d rows x %d columns", ErrLimit, nr, nc)
	}
	st := &tableState{t: t, ncols: nc, rtl: ctx.Direction() == RTL, nh: len(t.Header), nb: len(t.Rows), nf: len(t.Footer)}
	st.owner = make([]int32, nr*nc)
	all := make([]*TableRow, 0, nr)
	all = append(all, t.Header...)
	all = append(all, t.Rows...)
	all = append(all, t.Footer...)
	st.rows = make([]*gridRow, nr)
	secEnd := func(r int) int {
		switch {
		case r < st.nh:
			return st.nh
		case r < st.nh+st.nb:
			return st.nh + st.nb
		}
		return nr
	}
	for r, row := range all {
		gr := &gridRow{keep: row != nil && row.KeepTogether, unitEnd: r}
		st.rows[r] = gr
		switch {
		case r < st.nh:
			gr.sec, gr.secIdx = 0, r
		case r < st.nh+st.nb:
			gr.sec, gr.secIdx = 1, r-st.nh
		default:
			gr.sec, gr.secIdx = 2, r-st.nh-st.nb
		}
		if row == nil {
			continue
		}
		gr.bg = row.Background
		if gr.bgGrad = row.Gradient; gr.bgGrad != nil {
			if err := gr.bgGrad.Validate(); err != nil {
				return nil, err
			}
		}
		if gr.bg == nil && gr.sec == 1 && t.RowBackground != nil {
			gr.bg = t.RowBackground(gr.secIdx)
		}
		col := 0
		for _, cell := range row.Cells {
			if cell == nil {
				continue
			}
			for col < nc && st.owner[r*nc+col] != 0 {
				col++
			}
			if col >= nc {
				return nil, fmt.Errorf("%w: row %d has more cells than the grid has room for", ErrInvalid, r)
			}
			cs, rs := max(cell.ColSpan, 1), max(cell.RowSpan, 1)
			cs = min(cs, nc-col)
			// A column span stops at a taken place.
			for k := 1; k < cs; k++ {
				if st.owner[r*nc+col+k] != 0 {
					cs = k
					break
				}
			}
			rs = min(rs, secEnd(r)-r)
			if len(st.gSlab) == cap(st.gSlab) {
				st.gSlab = make([]gcell, 0, 256)
			}
			st.gSlab = append(st.gSlab, gcell{cell: cell, row: r, col: col, cs: cs, rs: rs, sec: gr.sec})
			g := &st.gSlab[len(st.gSlab)-1]
			st.cells = append(st.cells, g)
			if gr.cells == nil {
				gr.cells = st.ptrs(&st.pSlab, len(row.Cells))
			}
			gr.cells = append(gr.cells, g)
			idx := int32(len(st.cells))
			for dr := 0; dr < rs; dr++ {
				for dc := 0; dc < cs; dc++ {
					st.owner[(r+dr)*nc+col+dc] = idx
				}
			}
			col += cs
		}
	}
	// Units: rows joined by row spans.
	for r := range st.rows {
		end := st.rows[r].unitEnd
		for _, g := range st.rows[r].cells {
			end = max(end, g.row+g.rs-1)
		}
		st.rows[r].unitEnd = end
	}
	for r := 0; r < nr; r++ {
		e := st.rows[r].unitEnd
		for k := r; k <= e && k < nr; k++ {
			e = max(e, st.rows[k].unitEnd)
		}
		st.rows[r].unitEnd = e
	}
	// Borders and insets.
	rtl := st.rtl
	eff := func(g *gcell) Borders {
		if g.cell.Border != nil {
			return *g.cell.Border
		}
		return t.CellBorder
	}
	logical := func(b Borders) (s, e Side) {
		l, r := b.lr(rtl)
		if rtl {
			return r, l
		}
		return l, r
	}
	for _, g := range st.cells {
		b := eff(g)
		g.sT, g.sB = b.Top, b.Bottom
		g.sS, g.sE = logical(b)
	}
	for _, g := range st.cells {
		pad := t.CellPadding
		if g.cell.Padding != nil {
			pad = *g.cell.Padding
		}
		pl, pr := pad.lr(rtl)
		ps, pe := pl, pr
		if rtl {
			ps, pe = pr, pl
		}
		// Resolved widths of the lines around the cell: half inside, or the
		// full width on the outside of the table.
		var top, bot, ss, se float64
		for c := g.col; c < g.col+g.cs; c++ {
			ab := st.own(g.row-1, c)
			s := g.sT
			if ab != nil && ab != g {
				s = pickSide(ab.sB, g.sT)
			}
			w := s.Width
			if ab != nil && ab != g {
				w /= 2
			}
			top = max(top, w)
			bl := st.own(g.row+g.rs, c)
			s = g.sB
			if bl != nil && bl != g {
				s = pickSide(g.sB, bl.sT)
			}
			w = s.Width
			if bl != nil && bl != g {
				w /= 2
			}
			bot = max(bot, w)
		}
		for r := g.row; r < g.row+g.rs; r++ {
			pv := st.own(r, g.col-1)
			s := g.sS
			if pv != nil && pv != g {
				s = pickSide(pv.sE, g.sS)
			}
			w := s.Width
			if pv != nil && pv != g {
				w /= 2
			}
			ss = max(ss, w)
			nx := st.own(r, g.col+g.cs)
			s = g.sE
			if nx != nil && nx != g {
				s = pickSide(g.sE, nx.sS)
			}
			w = s.Width
			if nx != nil && nx != g {
				w /= 2
			}
			se = max(se, w)
		}
		g.insT, g.insB = pad.Top+top, pad.Bottom+bot
		g.insS, g.insE = ps+ss, pe+se
		// Tags.
		role := tag.TD
		if g.sec == 0 || g.cell.Header {
			role = tag.TH
		}
		header := role == tag.TH
		if tag := ctx.newTag(role); tag != nil {
			if header {
				tag.Scope = "Column"
				if g.sec != 0 {
					tag.Scope = "Row"
				}
			}
			if g.cs > 1 {
				tag.ColSpan = g.cs
			}
			if g.rs > 1 {
				tag.RowSpan = g.rs
			}
			g.tag = tag
		}
	}
	for _, gr := range st.rows {
		gr.tr = ctx.newTag(tag.TR)
	}
	st.tTable, st.tHead, st.tBody, st.tFoot = ctx.newTag(tag.Table), ctx.newTag(tag.THead), ctx.newTag(tag.TBody), ctx.newTag(tag.TFoot)
	return st, nil
}

// cellW is the width of the content area of a cell for column widths w.
func (st *tableState) cellSpanW(g *gcell) float64 {
	w := 0.0
	for c := g.col; c < g.col+g.cs; c++ {
		w += st.widths[c]
	}
	return w
}

// measure computes column widths for a table width W (+Inf for natural).
func (st *tableState) measure(ctx *Context, W float64) {
	t := st.t
	nc := st.ncols
	cmin := make([]float64, nc)
	cmax := make([]float64, nc)
	st.cmin, st.cmax = cmin, cmax
	anyAuto, anyRel := false, false
	for _, c := range t.Columns {
		switch c.Kind {
		case WidthAuto:
			anyAuto = true
		case WidthRelative:
			anyRel = true
		}
	}
	limit := -1 // body rows measured; -1 all
	switch {
	case t.MeasuredRows > 0:
		limit = t.MeasuredRows
	case anyAuto:
		limit = -1
	case anyRel:
		limit = 100
	default:
		limit = 0
	}
	type span struct {
		g      *gcell
		mn, mx float64
	}
	var spans []span
	measureCell := func(g *gcell, rowName string, secIdx int) {
		if g.cell.Content == nil {
			return
		}
		ctx.push(rowName, secIdx)
		mn, mx := ctx.minMax("Cell", g.col, g.cell.Content)
		ctx.pop()
		mn += g.insS + g.insE
		mx += g.insS + g.insE
		if g.cs == 1 {
			cmin[g.col] = max(cmin[g.col], mn)
			cmax[g.col] = max(cmax[g.col], mx)
		} else {
			spans = append(spans, span{g, mn, mx})
		}
	}
	for r, gr := range st.rows {
		if gr.sec == 1 && limit >= 0 && gr.secIdx >= limit {
			continue
		}
		if limit == 0 && gr.sec != 1 && !anyAuto && !anyRel {
			continue
		}
		name := "Row"
		switch gr.sec {
		case 0:
			name = "Header Row"
		case 2:
			name = "Footer Row"
		}
		_ = r
		for _, g := range gr.cells {
			measureCell(g, name, gr.secIdx)
		}
	}
	if ctx.Err() != nil {
		return
	}
	widths := make([]float64, nc)
	grow := func(g *gcell, need float64, pool []float64) {
		have := 0.0
		for c := g.col; c < g.col+g.cs; c++ {
			have += pool[c]
		}
		if have >= need {
			return
		}
		var cand []int
		for c := g.col; c < g.col+g.cs; c++ {
			if t.Columns[c].Kind != WidthConstant {
				cand = append(cand, c)
			}
		}
		if len(cand) == 0 {
			return
		}
		d := (need - have) / float64(len(cand))
		for _, c := range cand {
			pool[c] += d
		}
	}
	for _, s := range spans {
		grow(s.g, s.mn, cmin)
		grow(s.g, s.mx, cmax)
	}
	for c, col := range t.Columns {
		if col.Kind == WidthConstant {
			widths[c] = col.Width
			cmin[c], cmax[c] = col.Width, col.Width
		}
		cmax[c] = max(cmax[c], cmin[c])
	}
	if !finite(W) {
		copy(widths, cmax)
		st.setWidths(widths)
		return
	}
	constSum := 0.0
	for _, col := range t.Columns {
		if col.Kind == WidthConstant {
			constSum += col.Width
		}
	}
	avail := max(W-constSum, 0)
	var autos, rels []int
	sumMaxAuto, minRel, minAuto := 0.0, 0.0, 0.0
	for c, col := range t.Columns {
		switch col.Kind {
		case WidthAuto:
			autos = append(autos, c)
			sumMaxAuto += cmax[c]
			minAuto += cmin[c]
		case WidthRelative:
			rels = append(rels, c)
			minRel += cmin[c]
		}
	}
	setRel := func(space float64) {
		// Share space by weight, never below the narrowest content.
		fixed := map[int]bool{}
		for iter := 0; iter <= len(rels); iter++ {
			rem := space
			wsum := 0.0
			for _, c := range rels {
				if fixed[c] {
					rem -= cmin[c]
				} else {
					wsum += relWeight(t.Columns[c])
				}
			}
			changed := false
			for _, c := range rels {
				if fixed[c] {
					widths[c] = cmin[c]
					continue
				}
				w := 0.0
				if wsum > 0 {
					w = rem * relWeight(t.Columns[c]) / wsum
				}
				if w < cmin[c] {
					fixed[c] = true
					changed = true
				}
				widths[c] = w
			}
			if !changed {
				return
			}
		}
	}
	switch {
	case sumMaxAuto+minRel <= avail:
		for _, c := range autos {
			widths[c] = cmax[c]
		}
		setRel(avail - sumMaxAuto)
	case minAuto+minRel <= avail:
		for _, c := range rels {
			widths[c] = cmin[c]
		}
		space := avail - minRel - minAuto
		spread := sumMaxAuto - minAuto
		for _, c := range autos {
			w := cmin[c]
			if spread > 0 {
				w += space * (cmax[c] - cmin[c]) / spread
			}
			widths[c] = w
		}
	default:
		// Even the narrowest contents do not fit: scale every column that
		// is not constant and let words spill.
		ctx.Note("table columns are narrower than their narrowest content")
		tot := minAuto + minRel
		for _, c := range append(append([]int(nil), autos...), rels...) {
			if tot > 0 {
				widths[c] = avail * cmin[c] / tot
			}
		}
	}
	st.setWidths(widths)
}

func relWeight(c TableColumn) float64 {
	if c.Width <= 0 {
		return 1
	}
	return c.Width
}

func (st *tableState) setWidths(w []float64) {
	st.widths = w
	total := 0.0
	for _, v := range w {
		total += v
	}
	st.tableW = total
	st.colX = make([]float64, len(w))
	x := 0.0
	for c := range w {
		if st.rtl {
			st.colX[c] = total - x - w[c]
		} else {
			st.colX[c] = x
		}
		x += w[c]
	}
}

// MinMax implements [MinMaxer]: the sum of the narrowest contents (constant
// columns at their width) and the natural width.
func (t *Table) MinMax(ctx *Context) (float64, float64) {
	st, err := t.build(ctx)
	if err != nil {
		ctx.Fail(err)
		return 0, 0
	}
	st.measure(ctx, inf)
	if ctx.Err() != nil {
		return 0, 0
	}
	mn := 0.0
	for c := range t.Columns {
		mn += st.cmin[c]
	}
	return mn, st.tableW
}

// Layout implements [Element].
func (t *Table) Layout(ctx *Context, c Constraint) Result {
	st := ctx.tableSt[t]
	if st == nil || st.w != c.W {
		var err error
		st, err = t.build(ctx)
		if err != nil {
			ctx.Fail(err)
			return Result{Status: NoFit}
		}
		st.w = c.W
		st.measure(ctx, c.W)
		if ctx.Err() != nil {
			return Result{Status: NoFit}
		}
		ctx.tableSt[t] = st
	}
	return tablePiece(ctx, c, st, 0, nil)
}

type tableCont struct {
	st      *tableState
	next    int       // body row index to continue with
	rowCont []Element // remaining content of the cells of that row, or nil
}

func (tc *tableCont) Layout(ctx *Context, c Constraint) Result {
	return tablePiece(ctx, c, tc.st, tc.next, tc.rowCont)
}

func (tc *tableCont) MinMax(ctx *Context) (float64, float64) { return tc.st.t.MinMax(ctx) }

// cellRes is a laid-out cell before row heights are known.
type cellRes struct {
	g    *gcell
	r    Result
	need float64
}

// ptrs hands out an empty slice with room for n pointers from a slab, so a row's cells cost one allocation per many rows.
func (st *tableState) ptrs(slab *[]*gcell, n int) []*gcell {
	if n > 64 {
		return make([]*gcell, 0, n)
	}
	if cap(*slab)-len(*slab) < n {
		*slab = make([]*gcell, 0, 1024)
	}
	l := len(*slab)
	*slab = (*slab)[:l+n]
	return (*slab)[l : l : l+n]
}

// nodePtrs is ptrs for child lists.
func (st *tableState) nodePtrs(n int) []*Node {
	if n > 64 {
		return make([]*Node, 0, n)
	}
	if cap(st.nSlab)-len(st.nSlab) < n {
		st.nSlab = make([]*Node, 0, 1024)
	}
	l := len(st.nSlab)
	st.nSlab = st.nSlab[:l+n]
	return st.nSlab[l : l : l+n]
}

// cellNode is a cell's node with room for its one child, so that both are one allocation.
type cellNode struct {
	Node
	kid [1]*Node
}

// layoutRows lays out global rows r0..r1 (one unit) with unlimited height,
// or, for one row with conts, with the content given. It returns the row
// boxes and false when something failed.
func (st *tableState) layoutRows(ctx *Context, r0, r1 int, H float64, conts []Element, atTop bool) (boxes []rowBox, partial bool, nextConts []Element, anyFit bool) {
	n := r1 - r0 + 1
	heights := make([]float64, n)
	nres := 0
	for r := r0; r <= r1; r++ {
		nres += len(st.rows[r].cells)
	}
	res := make([]cellRes, 0, nres)
	anyFit = false
	noFit := false
	for r := r0; r <= r1; r++ {
		gr := st.rows[r]
		name := "Row"
		switch gr.sec {
		case 0:
			name = "Header Row"
		case 2:
			name = "Footer Row"
		}
		ctx.push(name, gr.secIdx)
		for ci, g := range gr.cells {
			content := g.cell.Content
			if conts != nil && r == r0 {
				content = conts[ci]
			}
			cr := cellRes{g: g}
			if content != nil {
				w := st.cellSpanW(g) - g.insS - g.insE
				h := inf
				if finite(H) {
					h = H - g.insT
					if h < 0 {
						h = 0
					}
				}
				ctx.noContents++
				cr.r = ctx.Layout("Cell", g.col, content, Constraint{W: max(w, 0), H: h, AtTop: atTop})
				ctx.noContents--
				if ctx.Err() != nil {
					ctx.pop()
					return nil, false, nil, false
				}
				switch cr.r.Status {
				case NoFit:
					noFit = true
				default:
					anyFit = true
				}
			}
			cr.need = g.insT + cr.r.H + g.insB
			if cr.r.Status != Complete && cr.r.Node != nil {
				cr.need = g.insT + cr.r.H
			}
			res = append(res, cr)
		}
		ctx.pop()
	}
	if noFit && finite(H) {
		// Some cell could not start: the row (unit) does not fit.
		return nil, false, nil, false
	}
	for _, cr := range res {
		if cr.g.rs == 1 {
			heights[cr.g.row-r0] = max(heights[cr.g.row-r0], cr.need)
		}
		if cr.r.Status != Complete {
			partial = true
		}
	}
	for _, cr := range res {
		if cr.g.rs > 1 {
			have := 0.0
			end := min(cr.g.row+cr.g.rs-1, r1)
			for r := cr.g.row; r <= end; r++ {
				have += heights[r-r0]
			}
			if have < cr.need {
				heights[end-r0] += cr.need - have
			}
		}
	}
	boxes = make([]rowBox, n)
	for i := range boxes {
		gr := st.rows[r0+i]
		boxes[i] = rowBox{row: r0 + i, h: heights[i], node: ctx.allocNode(Node{H: heights[i], W: st.tableW, Tag: gr.tr, Name: "Row"})}
		boxes[i].node.Children = st.nodePtrs(len(gr.cells))
	}
	if partial {
		nextConts = make([]Element, len(st.rows[r0].cells))
	}
	for k, cr := range res {
		g := cr.g
		if partial && g.row == r0 && cr.r.Status != Complete && cr.r.Next != nil {
			// k counts cells over all rows; for a split row r1 == r0.
			nextConts[k] = cr.r.Next
		}
		if cr.r.Node == nil {
			continue
		}
		spanH := 0.0
		for r := g.row; r < g.row+g.rs && r <= r1; r++ {
			spanH += heights[r-r0]
		}
		dy := g.insT
		avail := spanH - g.insT - g.insB
		if cr.r.Status == Complete {
			switch g.cell.VAlign {
			case VMiddle:
				dy += float64((avail - cr.r.H) / 2)
			case VBottom:
				dy += avail - cr.r.H
			}
		}
		x0 := math.Inf(1)
		for c := g.col; c < g.col+g.cs; c++ {
			x0 = min(x0, st.colX[c])
		}
		start := g.insS
		if st.rtl {
			start = g.insE
		}
		if len(st.cSlab) == cap(st.cSlab) {
			st.cSlab = make([]cellNode, 0, 64)
		}
		st.cSlab = append(st.cSlab, cellNode{})
		cc := &st.cSlab[len(st.cSlab)-1]
		cc.kid[0] = cr.r.Node
		cc.Node = Node{X: x0 + start, Y: dy, W: cr.r.W, H: cr.r.H, Tag: g.tag, Children: cc.kid[:], Name: "Cell"}
		cn := &cc.Node
		boxes[g.row-r0].node.Children = append(boxes[g.row-r0].node.Children, cn)
	}
	return boxes, partial, nextConts, anyFit
}

func (ctx *Context) push(name string, idx int) { ctx.path = append(ctx.path, pathEntry{name, idx}) }
func (ctx *Context) pop()                      { ctx.path = ctx.path[:len(ctx.path)-1] }

// tablePiece places header rows, as many body rows as fit and footer rows.
func tablePiece(ctx *Context, c Constraint, st *tableState, next int, rowCont []Element) Result {
	t := st.t
	first := next == 0 && rowCont == nil
	// Header and footer rows are laid out twice, once as they are in the
	// piece that starts the table and once as they repeat.
	if !st.ready {
		st.ready = true
		rep := ctx.repeat
		for pass := 0; pass < 2; pass++ {
			ctx.repeat = pass == 1 || rep
			var hdr, ftr []rowBox
			var hh, fh float64
			if st.nh > 0 {
				hdr, _, _, _ = st.layoutRows(ctx, 0, st.nh-1, inf, nil, false)
				for _, b := range hdr {
					hh += b.h
				}
			}
			if st.nf > 0 {
				ftr, _, _, _ = st.layoutRows(ctx, st.nh+st.nb, st.nh+st.nb+st.nf-1, inf, nil, false)
				for _, b := range ftr {
					fh += b.h
				}
			}
			if pass == 0 {
				st.hdr, st.ftr, st.hdrH, st.ftrH = hdr, ftr, hh, fh
			} else {
				st.hdrR, st.ftrR, st.hdrHR, st.ftrHR = hdr, ftr, hh, fh
			}
		}
		ctx.repeat = rep
		if ctx.Err() != nil {
			return Result{Status: NoFit}
		}
	}
	hdr, ftr, hdrH, ftrH := st.hdr, st.ftr, st.hdrH, st.ftrH
	if !first {
		hdr, ftr, hdrH, ftrH = st.hdrR, st.ftrR, st.hdrHR, st.ftrHR
	}
	bottom := c.H
	if finite(c.H) {
		bottom = c.H - ftrH
		if hdrH+ftrH > c.H+fitEps {
			if c.AtTop {
				ctx.Overflow(c, st.tableW, hdrH+ftrH)
			}
			return Result{Status: NoFit}
		}
	}
	y := hdrH
	type placedRow struct {
		rb rowBox
		y  float64
	}
	var placed []placedRow
	yy := 0.0
	for _, b := range hdr {
		placed = append(placed, placedRow{b, yy})
		yy += b.h
	}
	bodyStart := len(placed)
	r := next
	placedBody := false
	var cont Element
	status := Complete
	for r < st.nb {
		gr := st.rows[st.nh+r]
		u := gr.unitEnd - st.nh
		if u >= st.nb {
			u = st.nb - 1
		}
		g0, g1 := st.nh+r, st.nh+u
		var conts []Element
		if r == next && rowCont != nil {
			conts = rowCont
		}
		atTop := c.AtTop && !placedBody
		boxes, _, _, _ := st.layoutRows(ctx, g0, g1, inf, conts, atTop)
		if ctx.Err() != nil {
			return Result{Status: NoFit}
		}
		uh := 0.0
		for _, b := range boxes {
			uh += b.h
		}
		if !finite(c.H) || y+uh <= bottom+fitEps {
			for _, b := range boxes {
				placed = append(placed, placedRow{b, y})
				y += b.h
			}
			placedBody = true
			r = u + 1
			continue
		}
		// Does not fit.
		single := g0 == g1
		if single && !gr.keep || single && gr.keep && c.AtTop && !placedBody {
			if single && gr.keep {
				ctx.Note("row taller than a page was split although it asks to be kept together")
			}
			room := bottom - y
			sb, partial, nconts, anyFit := st.layoutRows(ctx, g0, g1, room, conts, atTop)
			if ctx.Err() != nil {
				return Result{Status: NoFit}
			}
			if sb == nil || !anyFit {
				if !placedBody {
					if !c.AtTop {
						return Result{Status: NoFit}
					}
					ctx.push("Row", gr.secIdx)
					ctx.Overflow(Constraint{W: c.W, H: room, AtTop: true}, st.tableW, uh)
					ctx.pop()
					return Result{Status: NoFit}
				}
				status = Partial
				cont = &tableCont{st: st, next: r, rowCont: conts}
				break
			}
			placed = append(placed, placedRow{sb[0], y})
			y += sb[0].h
			placedBody = true
			status = Partial
			if partial {
				cont = &tableCont{st: st, next: r, rowCont: nconts}
			} else {
				cont = &tableCont{st: st, next: r + 1}
				if r+1 >= st.nb {
					status, cont = Complete, nil
				}
			}
			break
		}
		if !placedBody {
			if !c.AtTop {
				return Result{Status: NoFit}
			}
			ctx.push("Row", gr.secIdx)
			ctx.Overflow(Constraint{W: c.W, H: bottom - y, AtTop: true}, st.tableW, uh)
			ctx.pop()
			return Result{Status: NoFit}
		}
		status = Partial
		cont = &tableCont{st: st, next: r, rowCont: conts}
		break
	}
	if status == Complete {
		delete(ctx.tableSt, t)
	}
	// Footer.
	footFirst := len(placed)
	for _, b := range ftr {
		placed = append(placed, placedRow{b, y})
		y += b.h
	}
	// Assemble the node.
	node := &Node{W: st.tableW, H: y, Name: t.name(), Tag: st.tTable}
	rows := make([]int, len(placed))
	ry := make([]float64, len(placed))
	rh := make([]float64, len(placed))
	for i, p := range placed {
		rows[i], ry[i], rh[i] = p.rb.row, p.y, p.rb.h
	}
	decor := &Node{W: st.tableW, H: y, Artifact: true, ArtifactKind: ArtifactLayout, Name: "TableDecoration"}
	decor.Paint = func(cv Canvas, d *DrawState, x, yy float64) { st.paint(cv, x, yy, rows, ry, rh) }
	node.Children = append(node.Children, decor)
	add := func(from, to int, tag *Tag, artifact bool, name string) {
		if from >= to {
			return
		}
		g := &Node{W: st.tableW, Name: name}
		if artifact {
			g.Artifact, g.ArtifactKind = true, ArtifactPagination
		} else {
			g.Tag = tag
		}
		top := placed[from].y
		last := placed[to-1]
		g.Y, g.H = top, last.y+last.rb.h-top
		for _, p := range placed[from:to] {
			g.Children = append(g.Children, &Node{Y: p.y - top, W: st.tableW, H: p.rb.h, Children: []*Node{p.rb.node}, Name: "RowSlot"})
		}
		node.Children = append(node.Children, g)
	}
	add(0, bodyStart, st.tHead, !first, "THead")
	add(bodyStart, footFirst, st.tBody, false, "TBody")
	add(footFirst, len(placed), st.tFoot, status != Complete, "TFoot")
	if st.rtl && finite(c.W) && st.tableW < c.W {
		// Right to left: a table narrower than the room starts at the right edge.
		node.X += c.W - st.tableW
	}
	res := Result{Status: status, W: st.tableW, H: y, Node: node, Next: cont}
	if finite(c.W) && st.tableW < c.W && st.hasRelative() {
		res.W = c.W
	}
	return res
}

func (st *tableState) hasRelative() bool {
	for _, c := range st.t.Columns {
		if c.Kind == WidthRelative {
			return true
		}
	}
	return false
}

// paint draws row and cell backgrounds and the collapsed borders of the rows
// placed in a piece. rows lists global row indices in visual order with
// their y and height.
func (st *tableState) paint(cv Canvas, x, y0 float64, rows []int, ry, rh []float64) {
	nc := st.ncols
	if len(rows) == 0 {
		return
	}
	// Backgrounds.
	rowPos := map[int]int{}
	for i, r := range rows {
		rowPos[r] = i
	}
	for i, r := range rows {
		gr := st.rows[r]
		if gr.bg != nil {
			cv.FillRect(Frame{X: x, Y: y0 + ry[i], W: st.tableW, H: rh[i]}, *gr.bg)
		}
		if gr.bgGrad != nil {
			cv.FillGradient(Frame{X: x, Y: y0 + ry[i], W: st.tableW, H: rh[i]}, 0, gr.bgGrad)
		}
	}
	for i, r := range rows {
		for _, g := range st.rows[r].cells {
			if g.cell.Background == nil && g.cell.Gradient == nil {
				continue
			}
			x0 := math.Inf(1)
			for c := g.col; c < g.col+g.cs; c++ {
				x0 = min(x0, st.colX[c])
			}
			h := 0.0
			for k := i; k < len(rows) && rows[k] < g.row+g.rs; k++ {
				h += rh[k]
			}
			cr := Frame{X: x + x0, Y: y0 + ry[i], W: st.cellSpanW(g), H: h}
			if g.cell.Background != nil {
				cv.FillRect(cr, *g.cell.Background)
			}
			if g.cell.Gradient != nil {
				cv.FillGradient(cr, 0, g.cell.Gradient)
			}
		}
	}
	// Horizontal edges between visual rows.
	n := len(rows)
	for i := 0; i <= n; i++ {
		var above, below int = -1, -1
		if i > 0 {
			above = rows[i-1]
		}
		if i < n {
			below = rows[i]
		}
		yy := y0
		switch {
		case i == n:
			yy = y0 + ry[n-1] + rh[n-1]
		default:
			yy = y0 + ry[i]
		}
		var runStart = -1
		var runSide Side
		flush := func(c int) {
			if runStart >= 0 && runSide.Width > 0 {
				xa, xb := st.colX[runStart], st.colX[runStart]+st.widths[runStart]
				for k := runStart; k < c; k++ {
					xa, xb = min(xa, st.colX[k]), max(xb, st.colX[k]+st.widths[k])
				}
				ly := yy
				switch {
				case i == 0:
					ly += float64(runSide.Width / 2)
				case i == n:
					ly -= float64(runSide.Width / 2)
				}
				cv.Line(x+xa, ly, x+xb, ly, runSide.Width, runSide.Color, runSide.Style)
			}
			runStart = -1
		}
		for c := 0; c < nc; c++ {
			var a, b *gcell
			if above >= 0 {
				a = st.own(above, c)
			}
			if below >= 0 {
				b = st.own(below, c)
			}
			var s Side
			switch {
			case a != nil && a == b:
			case a != nil && b != nil:
				s = pickSide(a.sB, b.sT)
			case a != nil:
				s = a.sB
			case b != nil:
				s = b.sT
			}
			if runStart >= 0 && s != runSide {
				flush(c)
			}
			if runStart < 0 {
				runStart, runSide = c, s
			}
		}
		flush(nc)
	}
	// Vertical edges inside each row.
	for i, r := range rows {
		for k := 0; k <= nc; k++ {
			var l, rt *gcell
			if k > 0 {
				l = st.own(r, k-1)
			}
			if k < nc {
				rt = st.own(r, k)
			}
			var s Side
			switch {
			case l != nil && l == rt:
			case l != nil && rt != nil:
				s = pickSide(l.sE, rt.sS)
			case l != nil:
				s = l.sE
			case rt != nil:
				s = rt.sS
			}
			if s.Width <= 0 {
				continue
			}
			// Logical boundary k sits at the start side of column k.
			var lx float64
			switch {
			case st.rtl && k < nc:
				lx = st.colX[k] + st.widths[k]
			case st.rtl:
				lx = st.colX[nc-1]
			case k < nc:
				lx = st.colX[k]
			default:
				lx = st.colX[nc-1] + st.widths[nc-1]
			}
			switch {
			case k == 0 && !st.rtl, k == nc && st.rtl:
				lx += float64(s.Width / 2)
			case k == nc && !st.rtl, k == 0 && st.rtl:
				lx -= float64(s.Width / 2)
			}
			cv.Line(x+lx, y0+ry[i], x+lx, y0+ry[i]+rh[i], s.Width, s.Color, s.Style)
		}
	}
}
