package layout

import (
	"fmt"
	"math"
	"strconv"
	"strings"
)

func hasInherit(attrs map[string]string) bool {
	for _, v := range attrs {
		if len(v) >= 7 && len(v) <= 16 && asciiLower(strings.TrimSpace(v)) == "inherit" {
			return true
		}
	}
	return false
}

// svgTextStyle reads the text properties of an element into st.
func svgTextStyle(st *svgStyle, attrs map[string]string) {
	if v, ok := attrs["font-family"]; ok {
		var fam []string
		for _, f := range strings.Split(v, ",") {
			f = strings.Trim(strings.TrimSpace(f), "\"'")
			if f != "" {
				fam = append(fam, f)
			}
		}
		st.families = fam
	}
	if v, ok := attrs["font-size"]; ok {
		if f, ok := parseLength(v); ok && f > 0 && f < 1e6 {
			st.fontSize = f
		}
	}
	if v, ok := attrs["font-weight"]; ok {
		switch w := asciiLower(strings.TrimSpace(v)); w {
		case "bold", "bolder":
			st.weight = 700
		case "normal", "lighter":
			st.weight = 400
		default:
			if n, err := strconv.Atoi(w); err == nil && n >= 1 && n <= 1000 {
				st.weight = n
			}
		}
	}
	if v, ok := attrs["font-style"]; ok {
		switch asciiLower(strings.TrimSpace(v)) {
		case "italic", "oblique":
			st.italic = true
		case "normal":
			st.italic = false
		}
	}
	if v, ok := attrs["text-anchor"]; ok {
		switch a := asciiLower(strings.TrimSpace(v)); a {
		case "start", "middle", "end":
			st.anchor = a
		}
	}
	if v, ok := attrs["letter-spacing"]; ok {
		if f, ok := parseLength(v); ok {
			st.letterSp = f
		}
	}
	if v, ok := attrs["text-decoration"]; ok {
		v = asciiLower(v)
		st.underline = strings.Contains(v, "underline")
		st.strike = strings.Contains(v, "line-through")
	}
}

// isLayer reports whether an element makes a transparency layer: group
// opacity, a mask or a blend mode.
func (rd *svgRender) isLayer(n *svgNode) bool {
	if v, ok := n.attrs["opacity"]; ok {
		if f, err := strconv.ParseFloat(strings.TrimSpace(v), 64); err == nil && f < 1 {
			return true
		}
	}
	if v, ok := n.attrs["mask"]; ok && strings.TrimSpace(v) != "none" {
		return true
	}
	if v, ok := n.attrs["mix-blend-mode"]; ok && strings.TrimSpace(v) != "normal" {
		return true
	}
	return false
}

type svgChunk struct {
	x, y  float64
	spans []Span
}

// collapseSpace folds runs of white space to one space, as xml:space="default".
func collapseSpace(s string) string {
	var b strings.Builder
	sp := false
	for _, r := range s {
		if r == ' ' || r == '\n' || r == '\r' || r == '\t' {
			sp = true
			continue
		}
		if sp {
			b.WriteByte(' ')
			sp = false
		}
		b.WriteRune(r)
	}
	if sp {
		b.WriteByte(' ')
	}
	return b.String()
}

func firstNumber(s string) (float64, bool) {
	v := parseNumbers(s)
	if len(v) > 0 {
		return v[0], true
	}
	f, ok := parseLength(s)
	return f, ok
}

type svgTextFrame struct {
	n    *svgNode
	st   svgStyle
	next int
}

// text draws a text element: the text and its tspans, one run of lines per
// chunk (a tspan with its own position starts a chunk).
func (rd *svgRender) text(n *svgNode, st svgStyle) {
	x, _ := firstNumber(n.attrs["x"])
	y, _ := firstNumber(n.attrs["y"])
	if dx, ok := firstNumber(n.attrs["dx"]); ok {
		x += dx
	}
	if dy, ok := firstNumber(n.attrs["dy"]); ok {
		y += dy
	}
	cur := &svgChunk{x: x, y: y}
	var chunks []*svgChunk
	var styles []svgStyle // style per span of the current chunk, parallel to spans
	type styled struct {
		c  *svgChunk
		st []svgStyle
	}
	var all []styled
	flush := func() {
		if len(cur.spans) > 0 {
			chunks = append(chunks, cur)
			all = append(all, styled{cur, styles})
		}
		styles = nil
	}
	stack := []svgTextFrame{{n: n, st: st}}
	for len(stack) > 0 && rd.err == nil {
		f := &stack[len(stack)-1]
		if f.next >= len(f.n.children) {
			stack = stack[:len(stack)-1]
			continue
		}
		c := f.n.children[f.next]
		f.next++
		switch c.name {
		case "#text":
			t := collapseSpace(c.text)
			if t == "" {
				continue
			}
			if rd.chars += len([]rune(t)); rd.chars > rd.img.limits.MaxTextCharacters {
				rd.fail(fmt.Errorf("%w: %w: more than %d characters of text", ErrSVG, ErrLimit, rd.img.limits.MaxTextCharacters))
				return
			}
			cur.spans = append(cur.spans, Span{Text: t})
			styles = append(styles, f.st)
		case "tspan", "a":
			if len(stack) >= 64 {
				continue
			}
			cs := rd.style(c, f.st)
			_, hx := c.attrs["x"]
			_, hy := c.attrs["y"]
			if hx || hy {
				flush()
				nx, ny := cur.x, cur.y
				if v, ok := firstNumber(c.attrs["x"]); ok {
					nx = v
				}
				if v, ok := firstNumber(c.attrs["y"]); ok {
					ny = v
				}
				cur = &svgChunk{x: nx, y: ny}
			}
			if dx, ok := firstNumber(c.attrs["dx"]); ok {
				cur.x += dx
			}
			if dy, ok := firstNumber(c.attrs["dy"]); ok {
				cur.y += dy
			}
			stack = append(stack, svgTextFrame{n: c, st: cs})
		}
	}
	flush()
	if rd.eng == nil || rd.err != nil {
		return
	}
	for _, a := range all {
		rd.drawChunk(a.c, a.st)
	}
}

func (rd *svgRender) drawChunk(c *svgChunk, sts []svgStyle) {
	if len(c.spans) == 0 {
		return
	}
	// Trim the white space at the ends of the chunk and fold the doubled
	// space between spans; each span takes its own style.
	spans := make([]Span, 0, len(c.spans))
	var first svgStyle
	prevSpace := true
	for i, sp := range c.spans {
		t := sp.Text
		if prevSpace {
			t = strings.TrimLeft(t, " ")
		}
		if t == "" {
			continue
		}
		prevSpace = strings.HasSuffix(t, " ")
		if len(spans) == 0 {
			first = sts[i]
		}
		st := sts[i]
		spans = append(spans, Span{Text: t, Style: rd.textStyle(&st)})
	}
	if len(spans) == 0 {
		return
	}
	spans[len(spans)-1].Text = strings.TrimRight(spans[len(spans)-1].Text, " ")
	m := first.m
	scale := math.Sqrt(math.Abs(float64(m.A*m.D) - float64(m.B*m.C)))
	if !(scale > 0) {
		return
	}
	if math.Abs(m.B) > 1e-9 || math.Abs(m.C) > 1e-9 {
		rd.img.noteOnce("SVG: text under a rotation or skew is drawn upright")
	}
	dx, dy := m.Apply(c.x, c.y)
	p := Paragraph{Spans: spans, Direction: Auto}
	sp, err := rd.eng.Shape(&p)
	for try := 0; err != nil && try < 2; try++ {
		// A registry without the generic serif family: use what the author named,
		// then the document's own default.
		for i := range p.Spans {
			f := p.Spans[i].Style.Families
			if try == 0 && len(f) > 0 {
				p.Spans[i].Style.Families = f[:len(f)-1]
			} else {
				p.Spans[i].Style.Families = nil
			}
		}
		sp, err = rd.eng.Shape(&p)
	}
	if err != nil {
		rd.fail(fmt.Errorf("%w: text: %v", ErrSVG, err))
		return
	}
	pl := sp.Layout(inf)
	if len(pl.Lines) == 0 {
		return
	}
	ln := pl.Lines[0]
	x0 := dx
	switch first.anchor {
	case "middle":
		x0 -= float64(ln.Width / 2)
	case "end":
		x0 -= ln.Width
	}
	y0 := dy - ln.Top - ln.Baseline
	rd.cv.Save()
	rd.cv.SetOpacity(first.fillOp * first.op)
	pl.Draw(rd.cv, x0-ln.X, y0, 0, 1)
	rd.cv.Restore()
}

// textStyle converts the computed SVG text style to a layout style, in points.
func (rd *svgRender) textStyle(st *svgStyle) TextStyle {
	scale := math.Sqrt(math.Abs(float64(st.m.A*st.m.D) - float64(st.m.B*st.m.C)))
	// Text with no family set is serif, as an SVG viewer's default; the generic
	// serif family also stands in for any character the author's fonts lack.
	fam := append(append([]string(nil), st.families...), "serif")
	ts := TextStyle{Families: fam, Size: st.fontSize * scale, Weight: st.weight, Italic: st.italic,
		LetterSpacing: st.letterSp * scale, Underline: st.underline, Strike: st.strike, LineHeight: 1}
	if st.fill.set && !st.fill.none {
		col := st.fill.col
		if st.fill.url != "" {
			rd.img.noteOnce("SVG: gradients and patterns on text are drawn as one solid colour")
		}
		ts.Color = &col
	}
	return ts
}

// picture draws an image element whose data: picture was loaded.
func (rd *svgRender) picture(n *svgNode, st svgStyle) {
	data := rd.img.images[n]
	if data == nil || rd.eng == nil && false {
		return
	}
	pw, ph, err := ImageSize(data)
	if err != nil {
		return
	}
	at := func(k string) float64 { v, _ := parseLength(n.attrs[k]); return v }
	x, y, w, h := at("x"), at("y"), at("width"), at("height")
	if !(w > 0) {
		w = float64(pw)
	}
	if !(h > 0) {
		h = float64(ph)
	}
	par := strings.Fields(n.attrs["preserveaspectratio"])
	align, slice := "xMidYMid", false
	if len(par) > 0 && par[0] == "defer" {
		par = par[1:]
	}
	if len(par) > 0 {
		align = par[0]
	}
	if len(par) > 1 && par[1] == "slice" {
		slice = true
	}
	dx, dy, dw, dh := x, y, w, h
	if align != "none" {
		s := min(w/float64(pw), h/float64(ph))
		if slice {
			s = max(w/float64(pw), h/float64(ph))
		}
		dw, dh = float64(float64(pw)*s), float64(float64(ph)*s)
		switch {
		case strings.Contains(align, "xMin"):
		case strings.Contains(align, "xMax"):
			dx += w - dw
		default:
			dx += float64((w - dw) / 2)
		}
		switch {
		case strings.Contains(align, "YMin"):
		case strings.Contains(align, "YMax"):
			dy += h - dh
		default:
			dy += float64((h - dh) / 2)
		}
	}
	m := st.m
	if math.Abs(m.B) > 1e-9 || math.Abs(m.C) > 1e-9 {
		rd.img.noteOnce("SVG: pictures under a rotation or skew are drawn upright")
	}
	ax, ay := m.Apply(dx, dy)
	bx, by := m.Apply(dx+dw, dy+dh)
	dev := Frame{X: min(ax, bx), Y: min(ay, by), W: math.Abs(bx - ax), H: math.Abs(by - ay)}
	cx, cy := m.Apply(x, y)
	ex, ey := m.Apply(x+w, y+h)
	clip := Frame{X: min(cx, ex), Y: min(cy, ey), W: math.Abs(ex - cx), H: math.Abs(ey - cy)}
	rd.drawn++
	rd.cv.Save()
	rd.cv.ClipRect(clip)
	rd.cv.SetOpacity(st.op)
	rd.cv.Image(data, dev)
	rd.cv.Restore()
}
