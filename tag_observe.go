package onepdf

import (
	"bytes"
	"strconv"

	"recursiveai.org/go/onepdf/device"
	"recursiveai.org/go/onepdf/internal/pagetext"
)

// Reading a page for tagging. The interpreter runs the page with a tagObserver, which
// is its observer and its device at once: the observer knows where every operator
// sits in its stream, the device sees what the operator draws and numbers the glyphs
// exactly as text extraction does, so a glyph of an extraction is found again here by
// its source index. At the end of each stream the recorded operators are put together
// with the owners the plan gives them, and the marked-content operators are inserted.
// Nothing in the document changes while a page is read.

// tagClaim says who holds one glyph slot or area.
type tagClaim struct {
	owner int // element id (1 and up) or an artifact (see tagArtOwner)
	cref  int // index of the content entry in the owner's list, -1 for an artifact
	weak  bool
}

// tagArtOwner is the owner id of an artifact kind: 0 for plain, then -1 and down.
func tagArtOwner(k int) int { return -k }

type tagArea struct {
	r device.Rect
	c tagClaim
}

// tagPageClaims is everything the plan says about one page.
type tagPageClaims struct {
	slots  map[int]tagClaim
	areas  []tagArea
	annots map[*Dict]int // annotation dictionary to the element that holds it
	slotsN int           // glyph slots the extraction saw; -1 when unknown
	roles  []string      // structure type of each element id
}

// tagRun is one shown string seen by the device.
type tagRun struct {
	codes []byte
	spans [][2]int
	first int // the slot of its first glyph
	n     int // glyph slots it took (0 when the device skipped it)
	bad   bool
	blank []bool
}

type tagCur struct {
	name     string
	start    int
	operands []operand
	runs     []tagRun
	marks    []device.Rect
	painted  bool
}

// tagPiece is a stretch of one operator with one owner. text replaces the operator's
// bytes when the operator was split; it is empty when the operator is kept whole.
type tagPiece struct {
	owner int
	cref  int
	text  []byte
}

type tagRecKind uint8

const (
	tagRecPaint    tagRecKind = iota // an operator that paints
	tagRecBoundary                   // q, Q, BT, ET, a kept marked-content operator: no sequence crosses it
)

// tagRec is one operator of a stream, as far as sequences are concerned.
type tagRec struct {
	kind   tagRecKind
	idx    int // the first operator of the unit in the rewriter (a path's first construction operator)
	last   int // the last operator of the unit
	pieces []tagPiece
	split  bool
	copy   *tagUnit // a Do of a form that was copied: the copy
	newDo  string   // the XObject name the Do now selects, for a copy
}

// tagSeq is one marked-content sequence written.
type tagSeq struct {
	owner int
	cref  int
	mcid  int // -1 for an artifact
}

type tagNewX struct {
	name string
	unit *tagUnit
}

// tagUnit is one rewritten content stream: a page, or a copy of a form.
type tagUnit struct {
	form    *Stream // the form copied; nil for a page
	res     *Dict   // the resources the content ran with
	data    []byte
	seqs    []tagSeq
	newX    []tagNewX
	changed bool
	nextID  int
}

type tagFrame struct {
	kind   uint8
	src    streamSrc
	res    *Dict
	edit   bool
	rw     *contentRewrite
	recs   []tagRec
	cur    tagCur
	owners map[int]bool
	path   []int // rewriter indexes of the construction operators since the last paint
	mc     []bool
	child  *tagChildSum
	newX   []tagNewX
	seq    int
}

// tagChildSum is what a form that has just ended tells its caller.
type tagChildSum struct {
	owners map[int]bool
	crefs  map[int]int // the content entry of each owner's first piece
	unit   *tagUnit    // set when the form has several owners and so is copied
}

type tagObserver struct {
	*pagetext.Device
	in       *interp
	claims   *tagPageClaims
	stack    []*tagFrame
	problems string
	root     *tagUnit
	dupe     string // a mark that two areas claim
}

func (ro *tagObserver) top() *tagFrame {
	if len(ro.stack) == 0 {
		return nil
	}
	return ro.stack[len(ro.stack)-1]
}

func (ro *tagObserver) problem(msg string) {
	if ro.problems == "" {
		ro.problems = msg
	}
}

func (ro *tagObserver) beginStream(s *stream, src streamSrc, data []byte) {
	fr := &tagFrame{kind: src.kind, src: src, res: s.res, owners: map[int]bool{}}
	fr.edit = src.kind == srcPage || src.kind == srcForm
	if p := ro.top(); p != nil && !p.edit {
		fr.edit = false
	}
	if fr.edit {
		fr.rw = newContentRewrite(data)
	}
	ro.stack = append(ro.stack, fr)
}

func (ro *tagObserver) beginOp(s *stream, op string, start, kwEnd int) {
	fr := ro.top()
	if fr == nil {
		return
	}
	fr.cur = tagCur{name: op, start: start}
	if fr.edit {
		fr.cur.operands = append([]operand(nil), s.ops...)
	}
	fr.child = nil
}

// ---- the device ---------------------------------------------------------------------------------

func (ro *tagObserver) live() *tagFrame {
	if ro.Device.Skip > 0 {
		return nil
	}
	fr := ro.top()
	if fr == nil || !fr.edit {
		return nil
	}
	return fr
}

func (ro *tagObserver) mark(b device.Rect) {
	if fr := ro.live(); fr != nil {
		fr.cur.marks = append(fr.cur.marks, b.Transform(ro.Flip))
		fr.cur.painted = true
	}
}

func (ro *tagObserver) paintPath(p *device.Path, st *device.State, stroke bool) {
	if len(p.Points) == 0 {
		return
	}
	b := p.BoundsUnder(st.CTM)
	if stroke {
		w := float64(st.LineWidth / 2) // explicit conversion: no fused multiply-add
		if w > 0 {
			b = device.Rect{X0: b.X0 - w, Y0: b.Y0 - w, X1: b.X1 + w, Y1: b.Y1 + w}
		}
	}
	ro.mark(b)
}

// FillPath implements device.Device.
func (ro *tagObserver) FillPath(p *device.Path, _ device.FillRule, st *device.State) {
	ro.paintPath(p, st, false)
}

// StrokePath implements device.Device.
func (ro *tagObserver) StrokePath(p *device.Path, st *device.State) { ro.paintPath(p, st, true) }

// FillStrokePath implements device.FillStroker.
func (ro *tagObserver) FillStrokePath(p *device.Path, _ device.FillRule, st *device.State) {
	ro.paintPath(p, st, true)
}

// PaintShading implements device.Device: the shading fills the current clip.
func (ro *tagObserver) PaintShading(_ *device.Shading, _ *device.State) {
	ext := device.InfiniteRect
	for _, c := range ro.Clips {
		ext = ext.Intersect(c)
	}
	fr := ro.live()
	if fr == nil {
		return
	}
	fr.cur.marks = append(fr.cur.marks, ext)
	fr.cur.painted = true
}

// DrawImage implements device.Device.
func (ro *tagObserver) DrawImage(_ *device.Image, st *device.State) {
	ro.mark(device.Rect{X0: 0, Y0: 0, X1: 1, Y1: 1}.Transform(st.CTM))
}

// ShowText implements device.Device: the text device numbers the glyphs, then the run is noted.
func (ro *tagObserver) ShowText(run *device.GlyphRun, st *device.State) {
	before := ro.Device.Slot
	ro.Device.ShowText(run, st)
	fr := ro.live()
	if fr == nil {
		return
	}
	r := tagRun{codes: append([]byte(nil), run.Codes...), first: before, n: ro.Device.Slot - before}
	var tf textFont
	if f := ro.in.gs.font; f != nil {
		tf = f.tf
	}
	r.blank = make([]bool, len(run.Glyphs))
	for i := range run.Glyphs {
		u := run.Glyphs[i].Unicode
		r.blank[i] = u != "" && tagBlank(u)
	}
	if tf != nil {
		for i := 0; i < len(r.codes); {
			_, n := tf.nextCode(r.codes[i:])
			if n < 1 {
				n = 1
			}
			end := i + n
			if end > len(r.codes) {
				end = len(r.codes)
			}
			r.spans = append(r.spans, [2]int{i, end})
			i = end
		}
	}
	r.bad = tf == nil || len(r.spans) != len(run.Glyphs)
	fr.cur.runs = append(fr.cur.runs, r)
	fr.cur.painted = true
}

func tagBlank(s string) bool {
	for _, c := range s {
		switch c {
		case ' ', '\t', '\n', '\r', 0xa0, 0x2009, 0x200a, 0x2002, 0x2003:
		default:
			return false
		}
	}
	return true
}

// ---- operators -----------------------------------------------------------------------------------

func tagIsPathBuild(op string) bool {
	switch op {
	case "m", "l", "c", "v", "y", "h", "re":
		return true
	}
	return false
}

func tagIsPathPaint(op string) bool {
	switch op {
	case "S", "s", "f", "F", "f*", "B", "B*", "b", "b*":
		return true
	}
	return false
}

func (ro *tagObserver) endOp(s *stream, end int) {
	fr := ro.top()
	if fr == nil || !fr.edit {
		return
	}
	c := &fr.cur
	op := c.name
	idx := fr.rw.add(c.start, end, op == "BI")
	hidden := ro.in.hidden > 0
	switch {
	case tagIsPathBuild(op):
		fr.path = append(fr.path, idx)
	case tagIsPathPaint(op):
		first := idx
		if len(fr.path) > 0 {
			first = fr.path[0]
		}
		fr.path = fr.path[:0]
		if c.painted || hidden {
			ro.paintRec(fr, first, idx, ro.markOwner(fr, hidden))
		}
	case op == "n":
		fr.path = fr.path[:0]
	case op == "sh" || op == "BI":
		if c.painted || hidden {
			ro.paintRec(fr, idx, idx, ro.markOwner(fr, hidden))
		}
	case op == "Tj" || op == "TJ" || op == "'" || op == "\"":
		ro.textRec(fr, idx, hidden)
	case op == "Do":
		ro.doRec(fr, s, idx, hidden)
	case op == "q" || op == "Q" || op == "BT" || op == "ET":
		fr.recs = append(fr.recs, tagRec{kind: tagRecBoundary, idx: idx, last: idx})
	case op == "BDC" || op == "BMC":
		tag := ""
		n := len(c.operands)
		if op == "BMC" && n >= 1 && c.operands[n-1].kind == opName {
			tag = c.operands[n-1].s
		} else if op == "BDC" && n >= 2 && c.operands[n-2].kind == opName {
			tag = c.operands[n-2].s
		}
		if tag == "Artifact" {
			// Artifact sequences the file had are rebuilt from the plan (ISO 14289-1 7.1).
			fr.rw.drop(idx)
			fr.mc = append(fr.mc, true)
			return
		}
		fr.mc = append(fr.mc, false)
		fr.recs = append(fr.recs, tagRec{kind: tagRecBoundary, idx: idx, last: idx})
	case op == "EMC":
		n := len(fr.mc)
		if n > 0 {
			dissolved := fr.mc[n-1]
			fr.mc = fr.mc[:n-1]
			if dissolved {
				fr.rw.drop(idx)
				return
			}
		}
		fr.recs = append(fr.recs, tagRec{kind: tagRecBoundary, idx: idx, last: idx})
	}
}

// claimAt finds who holds a mark with these bounds, among the areas of the page.
func (ro *tagObserver) claimAt(b device.Rect) (tagClaim, bool) {
	var got tagClaim
	n := 0
	for _, a := range ro.claims.areas {
		if b.X0 >= a.r.X0 && b.X1 <= a.r.X1 && b.Y0 >= a.r.Y0 && b.Y1 <= a.r.Y1 {
			got = a.c
			n++
		}
	}
	if n > 1 {
		if ro.dupe == "" {
			ro.dupe = "a mark lies inside two graphics areas"
		}
	}
	return got, n > 0
}

// markOwner is the owner of what the operator in progress painted (not text).
func (ro *tagObserver) markOwner(fr *tagFrame, hidden bool) tagPiece {
	if hidden && !fr.cur.painted {
		return tagPiece{owner: 0, cref: -1}
	}
	for _, b := range fr.cur.marks {
		if cl, ok := ro.claimAt(b); ok {
			return tagPiece{owner: cl.owner, cref: cl.cref}
		}
	}
	return tagPiece{owner: 0, cref: -1}
}

func (ro *tagObserver) paintRec(fr *tagFrame, first, last int, p tagPiece) {
	fr.owners[p.owner] = true
	fr.recs = append(fr.recs, tagRec{kind: tagRecPaint, idx: first, last: last, pieces: []tagPiece{p}})
}

// doRec handles Do: an image is a mark, a form is a mark owned by what is in it, or a copy.
func (ro *tagObserver) doRec(fr *tagFrame, s *stream, idx int, hidden bool) {
	c := &fr.cur
	if ch := fr.child; ch != nil {
		fr.child = nil
		switch {
		case len(ch.owners) == 0:
			return
		case ch.unit == nil:
			var o int
			for k := range ch.owners {
				o = k
			}
			ro.paintRec(fr, idx, idx, tagPiece{owner: o, cref: ch.crefs[o]})
		default:
			// Several owners: the page draws a copy that carries its own marked content.
			for k := range ch.owners {
				fr.owners[k] = true
			}
			name := ""
			if len(c.operands) > 0 && c.operands[len(c.operands)-1].kind == opName {
				name = c.operands[len(c.operands)-1].s
			}
			nn := ro.newName(fr, s, name)
			fr.newX = append(fr.newX, tagNewX{name: nn, unit: ch.unit})
			fr.recs = append(fr.recs, tagRec{kind: tagRecBoundary, idx: idx, last: idx, copy: ch.unit, newDo: nn})
		}
		return
	}
	if c.painted || hidden {
		ro.paintRec(fr, idx, idx, ro.markOwner(fr, hidden))
	}
}

func (ro *tagObserver) newName(fr *tagFrame, s *stream, base string) string {
	xd := s.res.Dict("XObject")
	for {
		fr.seq++
		n := base + "Tg" + strconv.Itoa(fr.seq)
		taken := xd != nil && xd.Has(n)
		for _, x := range fr.newX {
			if x.name == n {
				taken = true
			}
		}
		if !taken {
			return n
		}
	}
}

// ---- text ------------------------------------------------------------------------------------------

// glyphOwners returns the owner and content entry of each glyph of a run.
func (ro *tagObserver) glyphOwners(r *tagRun, hidden bool) []tagPiece {
	n := len(r.spans)
	out := make([]tagPiece, n)
	got := make([]bool, n)
	for i := 0; i < n; i++ {
		if hidden || r.n == 0 {
			out[i] = tagPiece{owner: 0, cref: -1}
			got[i] = true
			continue
		}
		if cl, ok := ro.claims.slots[r.first+i]; ok {
			out[i] = tagPiece{owner: cl.owner, cref: cl.cref}
			got[i] = true
		}
	}
	// A blank glyph nobody claimed goes with the text next to it, so a paragraph is not cut up by its spaces.
	blank := func(i int) bool { return i < len(r.blank) && r.blank[i] }
	for i := 0; i < n; i++ {
		if got[i] || !blank(i) {
			continue
		}
		if i > 0 && got[i-1] {
			out[i], got[i] = out[i-1], true
			continue
		}
		for j := i + 1; j < n; j++ {
			if got[j] {
				out[i], got[i] = out[j], true
				break
			}
			if !blank(j) {
				break
			}
		}
	}
	for i := 0; i < n; i++ {
		if !got[i] {
			out[i] = tagPiece{owner: 0, cref: -1}
		}
	}
	return out
}

type tagTextItem struct {
	str  []byte
	num  float64
	isNo bool
}

func (ro *tagObserver) textRec(fr *tagFrame, idx int, hidden bool) {
	c := &fr.cur
	ops := c.operands
	var items []tagTextItem
	switch c.name {
	case "TJ":
		if len(ops) == 0 || ops[len(ops)-1].kind != opObj {
			return
		}
		arr, _ := ops[len(ops)-1].obj.(*Array)
		if arr == nil {
			return
		}
		for i := 0; i < arr.Len(); i++ {
			switch v := arr.Get(i).(type) {
			case String:
				items = append(items, tagTextItem{str: []byte(v)})
			case Int, Real:
				items = append(items, tagTextItem{num: toReal(v, 0), isNo: true})
			}
		}
	default:
		if len(ops) == 0 || ops[len(ops)-1].kind != opStr {
			return
		}
		items = []tagTextItem{{str: ops[len(ops)-1].b}}
	}
	if len(c.runs) == 0 && !hidden {
		return // nothing shown: no font, or only empty strings
	}
	// Match the strings of the operator, in order, with the runs the device saw.
	runs := make([]*tagRun, len(items))
	k := 0
	for i, it := range items {
		if it.isNo || len(it.str) == 0 || ro.in.gs.font == nil {
			continue
		}
		if k >= len(c.runs) {
			if hidden {
				break
			}
			ro.problem("a text operator whose glyphs do not match its string")
			return
		}
		r := &c.runs[k]
		k++
		if !hidden && (r.bad || !bytes.Equal(r.codes, it.str)) {
			ro.problem("a text operator whose glyphs do not match its string")
			return
		}
		runs[i] = r
	}
	// Owners per item glyph.
	type gl struct {
		item, g int
		p       tagPiece
	}
	var glyphs []gl
	for i, r := range runs {
		if r == nil {
			continue
		}
		if hidden && r.bad {
			glyphs = append(glyphs, gl{i, 0, tagPiece{owner: 0, cref: -1}})
			continue
		}
		for g, p := range ro.glyphOwners(r, hidden) {
			glyphs = append(glyphs, gl{i, g, p})
		}
	}
	if len(glyphs) == 0 {
		ro.paintRec(fr, idx, idx, tagPiece{owner: 0, cref: -1})
		return
	}
	whole := true
	for _, g := range glyphs[1:] {
		if g.p.owner != glyphs[0].p.owner {
			whole = false
		}
	}
	if whole || hidden {
		ro.paintRec(fr, idx, idx, glyphs[0].p)
		return
	}
	// Split at glyph boundaries.
	var pieces []tagPiece
	tj := c.name == "TJ"
	w := &editWriter{}
	curOwner, curCref, open := 0, 0, false
	// Kerning numbers before the first string move the first glyph, so the first piece keeps them.
	var lead []string
	startPiece := func(p tagPiece) {
		curOwner, curCref, open = p.owner, p.cref, true
		w = &editWriter{}
		if tj {
			w.raw("[")
			for _, n := range lead {
				w.raw(n)
			}
			lead = nil
		}
	}
	endPiece := func() {
		if !open {
			return
		}
		if tj {
			w.raw("]").op("TJ")
		} else {
			// A Tj holds one string, so each piece is its own operator.
			w.op("Tj")
		}
		pieces = append(pieces, tagPiece{owner: curOwner, cref: curCref, text: w.b})
		open = false
	}
	gi := 0
	for i, it := range items {
		r := runs[i]
		if r == nil {
			if it.isNo {
				if open {
					w.raw(tagNum(it.num))
				} else if gi == 0 {
					lead = append(lead, tagNum(it.num))
				}
			} else if open {
				w.raw(tagStr(it.str))
			}
			continue
		}
		start := -1
		for g := range r.spans {
			p := glyphs[gi].p
			gi++
			if open && p.owner != curOwner {
				if start >= 0 {
					w.raw(tagStr(r.codes[start:r.spans[g][0]]))
					start = -1
				}
				endPiece()
			}
			if !open {
				startPiece(p)
			}
			if start < 0 {
				start = r.spans[g][0]
			}
		}
		if start >= 0 {
			w.raw(tagStr(r.codes[start:]))
		}
	}
	endPiece()
	if c.name == "'" || c.name == "\"" {
		pre := &editWriter{}
		// Like the interpreter, take aw and ac only when both are numbers: otherwise the operator
		// sets nothing, and writing them out would change the spacing of the text.
		if c.name == "\"" && len(ops) >= 3 && ops[len(ops)-3].kind == opNum && ops[len(ops)-2].kind == opNum {
			pre.num(ops[len(ops)-3].f).op("Tw").num(ops[len(ops)-2].f).op("Tc")
		}
		pre.op("T*").line()
		pieces[0].text = append(pre.b, pieces[0].text...)
	}
	for _, p := range pieces {
		fr.owners[p.owner] = true
	}
	fr.recs = append(fr.recs, tagRec{kind: tagRecPaint, idx: idx, last: idx, pieces: pieces, split: true})
}

func tagNum(v float64) string { return strconv.FormatFloat(v, 'f', -1, 64) }

func tagStr(b []byte) string {
	w := &editWriter{}
	w.str(b)
	return string(w.b)
}
