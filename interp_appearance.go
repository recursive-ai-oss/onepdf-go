package onepdf

import (
	"math"
	"strings"

	"recursiveai.org/go/onepdf/device"
)

// Generated appearances (ISO 32000-2 12.5.5, 12.5.6, 12.7.4): when an
// annotation stores no normal appearance, one is built in memory from its
// dictionary and drawn like a stored one. Nothing is written to the document.

// appBuilder accumulates content and resources for one appearance.
type appBuilder struct {
	sb     strings.Builder
	res    *Dict
	gs     *Dict
	fonts  *Dict
	bounds device.Rect
}

func newAppBuilder() *appBuilder {
	return &appBuilder{res: NewDict(), bounds: device.EmptyRect}
}

func (b *appBuilder) num(v float64) string { return canonNumber(v) }

func (b *appBuilder) op(format string, v ...float64) {
	parts := strings.Split(format, " ")
	i := 0
	for _, p := range parts {
		if p == "%" {
			b.sb.WriteString(b.num(v[i]))
			i++
		} else {
			b.sb.WriteString(p)
		}
		b.sb.WriteByte(' ')
	}
	b.sb.WriteByte('\n')
}

func (b *appBuilder) pt(x, y float64) {
	b.bounds = b.bounds.Union(device.Rect{X0: x, Y0: y, X1: x, Y1: y})
}

func (b *appBuilder) move(x, y float64) { b.pt(x, y); b.op("% % m", x, y) }
func (b *appBuilder) line(x, y float64) { b.pt(x, y); b.op("% % l", x, y) }
func (b *appBuilder) curve(x1, y1, x2, y2, x3, y3 float64) {
	b.pt(x1, y1)
	b.pt(x2, y2)
	b.pt(x3, y3)
	b.op("% % % % % % c", x1, y1, x2, y2, x3, y3)
}
func (b *appBuilder) rect(x, y, w, h float64) {
	b.pt(x, y)
	b.pt(x+w, y+h)
	b.op("% % % % re", x, y, w, h)
}

func (b *appBuilder) color(c []float64, stroke bool) {
	var op string
	switch len(c) {
	case 1:
		op = "g"
	case 3:
		op = "rg"
	case 4:
		op = "k"
	default:
		return
	}
	if stroke {
		op = map[string]string{"g": "G", "rg": "RG", "k": "K"}[op]
	}
	for _, v := range c {
		b.sb.WriteString(b.num(clampF(v, 0, 1)) + " ")
	}
	b.sb.WriteString(op + "\n")
}

func (b *appBuilder) circle(cx, cy, rx, ry float64) {
	const k = 0.5522847498
	b.move(cx+rx, cy)
	b.curve(cx+rx, cy+float64(k*ry), cx+float64(k*rx), cy+ry, cx, cy+ry)
	b.curve(cx-float64(k*rx), cy+ry, cx-rx, cy+float64(k*ry), cx-rx, cy)
	b.curve(cx-rx, cy-float64(k*ry), cx-float64(k*rx), cy-ry, cx, cy-ry)
	b.curve(cx+float64(k*rx), cy-ry, cx+rx, cy-float64(k*ry), cx+rx, cy)
	b.sb.WriteString("h\n")
}

// extG adds an ExtGState resource and selects it.
func (b *appBuilder) extG(name string, kv map[string]Object) {
	if b.gs == nil {
		b.gs = NewDict()
		b.res.set("ExtGState", b.gs)
	}
	d := NewDict()
	for _, k := range []string{"CA", "ca", "BM"} {
		if v, ok := kv[k]; ok {
			d.set(k, v)
		}
	}
	b.gs.set(name, d)
	b.sb.WriteString("/" + name + " gs\n")
}

func (b *appBuilder) font(name, base string) {
	if b.fonts == nil {
		b.fonts = NewDict()
		b.res.set("Font", b.fonts)
	}
	if b.fonts.Has(name) {
		return
	}
	f := NewDict()
	f.set("Type", Name("Font"))
	f.set("Subtype", Name("Type1"))
	f.set("BaseFont", Name(base))
	if base != "Symbol" && base != "ZapfDingbats" {
		f.set("Encoding", Name("WinAnsiEncoding"))
	}
	b.fonts.set(name, f)
}

func (b *appBuilder) stream(bbox device.Rect, matrix *Array) *Stream {
	d := NewDict()
	d.set("Type", Name("XObject"))
	d.set("Subtype", Name("Form"))
	d.set("BBox", NewArray(Real(bbox.X0), Real(bbox.Y0), Real(bbox.X1), Real(bbox.Y1)))
	if matrix != nil {
		d.set("Matrix", matrix)
	}
	d.set("Resources", b.res)
	return NewStream(d, []byte(b.sb.String()))
}

func (in *interp) generateAppearance(p *Page, d *Dict, sub string, rect device.Rect) (*Stream, device.Rect, bool) {
	if in.depth >= in.maxRec {
		return nil, rect, false
	}
	var s *Stream
	switch sub {
	case "Widget":
		s, rect = in.widgetAppearance(p, d, rect)
	case "Square", "Circle", "Line", "Polygon", "PolyLine", "Ink", "Caret", "Highlight", "Underline", "StrikeOut", "Squiggly", "FreeText", "Text":
		s, rect = in.markupAppearance(d, sub, rect)
	default:
		if sub != "Link" {
			in.warn("annotation subtype %s has no stored appearance and none is generated", sub)
		}
		return nil, rect, false
	}
	if s == nil {
		return nil, rect, false
	}
	in.warn("Drew a generated appearance (%s)", sub)
	return s, rect, true
}

// ---- markup (12.5.6) ----

func borderWidth(d *Dict) float64 {
	if bs := d.Dict("BS"); bs != nil && bs.Has("W") {
		return math.Max(0, bs.RealOr("W", 1))
	}
	if b := d.Array("Border"); b != nil && b.Len() >= 3 {
		return math.Max(0, b.Real(2, 1))
	}
	return 1
}

func (b *appBuilder) dash(d *Dict) {
	bs := d.Dict("BS")
	if bs == nil {
		if bo := d.Array("Border"); bo != nil && bo.Len() >= 4 {
			if da := numberList(arrAt(bo, 3)); len(da) > 0 {
				b.sb.WriteString("[")
				for _, v := range da {
					b.sb.WriteString(b.num(v) + " ")
				}
				b.sb.WriteString("] 0 d\n")
			}
		}
		return
	}
	if st, _ := bs.Name("S"); st == "D" {
		da := numberList(bs.Array("D"))
		if len(da) == 0 {
			da = []float64{3}
		}
		b.sb.WriteString("[")
		for _, v := range da {
			b.sb.WriteString(b.num(v) + " ")
		}
		b.sb.WriteString("] 0 d\n")
	}
}

func (in *interp) markupAppearance(d *Dict, sub string, rect device.Rect) (*Stream, device.Rect) {
	b := newAppBuilder()
	c := numberList(d.Array("C"))
	ic := numberList(d.Array("IC"))
	w := borderWidth(d)
	ca := d.RealOr("CA", 1)
	kv := map[string]Object{}
	if ca != 1 {
		kv["CA"], kv["ca"] = Real(clampF(ca, 0, 1)), Real(clampF(ca, 0, 1))
	}
	margin := w
	strokeColor := func() {
		if len(c) == 0 {
			b.sb.WriteString("0 0 0 RG\n")
		} else {
			b.color(c, true)
		}
	}
	rd := numberList(d.Array("RD"))
	if len(rd) < 4 {
		rd = []float64{0, 0, 0, 0}
	}
	switch sub {
	case "Square", "Circle":
		if len(kv) > 0 {
			b.extG("GS0", kv)
		}
		strokeColor()
		if len(ic) > 0 {
			b.color(ic, false)
		}
		b.sb.WriteString(b.num(w) + " w\n")
		b.dash(d)
		x0, y0, x1, y1 := rect.X0+rd[0]+float64(w/2), rect.Y0+rd[1]+float64(w/2), rect.X1-rd[2]-float64(w/2), rect.Y1-rd[3]-float64(w/2)
		if x1 <= x0 || y1 <= y0 {
			return nil, rect
		}
		if sub == "Square" {
			b.rect(x0, y0, x1-x0, y1-y0)
		} else {
			b.circle(float64((x0+x1)/2), float64((y0+y1)/2), float64((x1-x0)/2), float64((y1-y0)/2))
		}
		b.paintOp(len(ic) > 0, w > 0)
	case "Line":
		l := numberList(d.Array("L"))
		if len(l) < 4 {
			return nil, rect
		}
		if len(kv) > 0 {
			b.extG("GS0", kv)
		}
		strokeColor()
		if len(ic) > 0 {
			b.color(ic, false)
		} else if len(c) > 0 {
			b.color(c, false)
		}
		b.sb.WriteString(b.num(w) + " w\n")
		b.dash(d)
		x1, y1, x2, y2 := l[0], l[1], l[2], l[3]
		dx, dy := x2-x1, y2-y1
		ln := math.Hypot(dx, dy)
		nx, ny := 0.0, 0.0
		if ln > 0 {
			nx, ny = -dy/ln, dx/ln
		}
		ll, lle, llo := d.RealOr("LL", 0), d.RealOr("LLE", 0), d.RealOr("LLO", 0)
		if ll != 0 {
			sgn := 1.0
			if ll < 0 {
				sgn = -1
			}
			for _, e := range [][2]float64{{x1, y1}, {x2, y2}} {
				b.move(e[0]+float64(nx*llo*sgn), e[1]+float64(ny*llo*sgn))
				ext := ll + float64(lle*sgn)
				b.line(e[0]+float64(nx*ext), e[1]+float64(ny*ext))
				b.sb.WriteString("S\n")
			}
			x1, y1, x2, y2 = x1+float64(nx*ll), y1+float64(ny*ll), x2+float64(nx*ll), y2+float64(ny*ll)
		}
		b.move(x1, y1)
		b.line(x2, y2)
		b.sb.WriteString("S\n")
		var ends [2]string
		if le := d.Array("LE"); le != nil {
			ends[0], ends[1] = nameAt(le, 0), nameAt(le, 1)
		}
		size := math.Max(float64(6*w), 6)
		b.lineEnding(ends[0], x1, y1, x2-x1, y2-y1, size, len(ic) > 0, true)
		b.lineEnding(ends[1], x2, y2, x1-x2, y1-y2, size, len(ic) > 0, false)
		margin = size
	case "Polygon", "PolyLine":
		v := numberList(d.Array("Vertices"))
		if len(v) < 4 {
			return nil, rect
		}
		if len(kv) > 0 {
			b.extG("GS0", kv)
		}
		strokeColor()
		if len(ic) > 0 {
			b.color(ic, false)
		}
		b.sb.WriteString(b.num(w) + " w\n")
		b.dash(d)
		for i := 0; i+1 < len(v) && i < 1<<17; i += 2 {
			if i == 0 {
				b.move(v[0], v[1])
			} else {
				b.line(v[i], v[i+1])
			}
		}
		if sub == "Polygon" {
			b.sb.WriteString("h\n")
			b.paintOp(len(ic) > 0, w > 0)
		} else {
			b.sb.WriteString("S\n")
			if le := d.Array("LE"); le != nil && len(v) >= 4 {
				n := len(v)
				size := math.Max(float64(6*w), 6)
				b.lineEnding(nameAt(le, 0), v[0], v[1], v[2]-v[0], v[3]-v[1], size, len(ic) > 0, true)
				b.lineEnding(nameAt(le, 1), v[n-2], v[n-1], v[n-4]-v[n-2], v[n-3]-v[n-1], size, len(ic) > 0, false)
				margin = size
			}
		}
	case "Ink":
		ink := d.Array("InkList")
		if ink == nil {
			return nil, rect
		}
		if len(kv) > 0 {
			b.extG("GS0", kv)
		}
		strokeColor()
		b.sb.WriteString(b.num(w) + " w\n1 J\n1 j\n")
		b.dash(d)
		for i := 0; i < ink.Len() && i < 1<<14; i++ {
			pts := numberList(arrAt(ink, i))
			for k := 0; k+1 < len(pts) && k < 1<<17; k += 2 {
				if k == 0 {
					b.move(pts[0], pts[1])
				} else {
					b.line(pts[k], pts[k+1])
				}
			}
			if len(pts) >= 2 {
				b.sb.WriteString("S\n")
			}
		}
	case "Caret":
		if len(kv) > 0 {
			b.extG("GS0", kv)
		}
		if len(c) == 0 {
			b.sb.WriteString("0 0 0 rg\n")
		} else {
			b.color(c, false)
		}
		x0, y0, x1, y1 := rect.X0+rd[0], rect.Y0+rd[1], rect.X1-rd[2], rect.Y1-rd[3]
		wd, ht := x1-x0, y1-y0
		cx := (x0 + x1) / 2
		b.move(x0, y0)
		b.curve(x0+float64(0.4*wd), y0, cx, y0+float64(0.45*ht), cx, y1)
		b.curve(cx, y0+float64(0.45*ht), x1-float64(0.4*wd), y0, x1, y0)
		b.curve(x1-float64(0.3*wd), y0+float64(0.2*ht), x0+float64(0.3*wd), y0+float64(0.2*ht), x0, y0)
		b.sb.WriteString("f\n")
	case "Highlight", "Underline", "StrikeOut", "Squiggly":
		quads := numberList(d.Array("QuadPoints"))
		if len(quads) < 8 {
			quads = []float64{rect.X0, rect.Y1, rect.X1, rect.Y1, rect.X0, rect.Y0, rect.X1, rect.Y0}
		}
		if sub == "Highlight" {
			kv["BM"] = Name("Multiply")
		}
		if len(kv) > 0 {
			b.extG("GS0", kv)
		}
		col := c
		if len(col) == 0 {
			if sub == "Highlight" {
				col = []float64{1, 1, 0}
			} else {
				col = []float64{0, 0, 0}
			}
		}
		if sub == "Highlight" {
			b.color(col, false)
		} else {
			b.color(col, true)
			b.sb.WriteString(b.num(math.Max(w, 1)) + " w\n")
		}
		maxQuads := int(bound(int64(in.doc.limits.MaxAppearanceItems)))
		if maxQuads == 0 || maxQuads > 1<<30 {
			maxQuads = 1 << 30
		}
		if len(quads)/8 > maxQuads {
			in.warn("%s has %d quadrilaterals; the generated appearance draws the first %d (MaxAppearanceItems)", sub, len(quads)/8, maxQuads)
		}
		for q := 0; q+7 < len(quads) && q/8 < maxQuads; q += 8 {
			ulx, uly, urx, ury, llx, lly, lrx, lry := quads[q], quads[q+1], quads[q+2], quads[q+3], quads[q+4], quads[q+5], quads[q+6], quads[q+7]
			switch sub {
			case "Highlight":
				b.move(llx, lly)
				b.line(lrx, lry)
				b.line(urx, ury)
				b.line(ulx, uly)
				b.sb.WriteString("h\nf\n")
			case "Underline":
				b.move(llx, lly+1)
				b.line(lrx, lry+1)
				b.sb.WriteString("S\n")
			case "StrikeOut":
				b.move(float64((ulx+llx)/2), float64((uly+lly)/2))
				b.line(float64((urx+lrx)/2), float64((ury+lry)/2))
				b.sb.WriteString("S\n")
			default:
				b.move(llx, lly)
				step, amp := 2.0, 1.0
				n := int(math.Min(math.Hypot(lrx-llx, lry-lly)/step, 4096))
				for i := 1; i <= n; i++ {
					t := float64(i) / float64(n)
					y := lly + float64(t*(lry-lly))
					if i%2 == 1 {
						y += amp
					}
					b.line(llx+float64(t*(lrx-llx)), y)
				}
				b.sb.WriteString("S\n")
			}
		}
	case "FreeText":
		return in.freeText(d, rect, b, c, w)
	case "Text":
		x0, y1 := rect.X0, rect.Y1
		if len(c) == 0 {
			c = []float64{1, 1, 0}
		}
		if len(kv) > 0 {
			b.extG("GS0", kv)
		}
		b.color(c, false)
		b.sb.WriteString("0 0 0 RG\n0.7 w\n")
		name, _ := d.Name("Name")
		switch name {
		case "Comment", "Help":
			if name == "Help" {
				b.circle(x0+10, y1-10, 9, 9)
				b.sb.WriteString("B\n")
				b.sb.WriteString("0 g\n")
				b.rect(x0+9, y1-15, 2, 2)
				b.sb.WriteString("f\n")
			} else {
				b.move(x0+2, y1-3)
				b.line(x0+18, y1-3)
				b.line(x0+18, y1-14)
				b.line(x0+9, y1-14)
				b.line(x0+4, y1-18)
				b.line(x0+5, y1-14)
				b.line(x0+2, y1-14)
				b.sb.WriteString("h\nB\n")
			}
		default:
			b.rect(x0+3, y1-18, 14, 16)
			b.sb.WriteString("B\n")
			for i := 0; i < 3; i++ {
				b.move(x0+5, y1-6-float64(4*i))
				b.line(x0+15, y1-6-float64(4*i))
				b.sb.WriteString("S\n")
			}
		}
		bb := device.Rect{X0: x0, Y0: y1 - 20, X1: x0 + 20, Y1: y1}
		return b.stream(bb, nil), bb
	}
	grown := rect
	if !b.bounds.Empty() {
		grown = rect.Union(b.bounds.Inflate(margin))
	}
	return b.stream(grown, nil), grown
}

func nameAt(a *Array, i int) string {
	n, _ := a.Name(i)
	return string(n)
}

func (b *appBuilder) paintOp(fill, stroke bool) {
	switch {
	case fill && stroke:
		b.sb.WriteString("B\n")
	case fill:
		b.sb.WriteString("f\n")
	case stroke:
		b.sb.WriteString("S\n")
	default:
		b.sb.WriteString("n\n")
	}
}

// lineEnding draws an end style (12.5.6.7, Table 180) at (x, y); (dx, dy)
// points along the line away from the end.
func (b *appBuilder) lineEnding(style string, x, y, dx, dy, size float64, filled, start bool) {
	if style == "" || style == "None" {
		return
	}
	l := math.Hypot(dx, dy)
	if l == 0 {
		return
	}
	ux, uy := dx/l, dy/l // along the line, away from the end
	px, py := -uy, ux
	h := size / 2
	op := "S"
	if filled {
		op = "b"
	}
	switch style {
	case "Square":
		b.move(x-float64(ux*h)-float64(px*h), y-float64(uy*h)-float64(py*h))
		b.line(x+float64(ux*h)-float64(px*h), y+float64(uy*h)-float64(py*h))
		b.line(x+float64(ux*h)+float64(px*h), y+float64(uy*h)+float64(py*h))
		b.line(x-float64(ux*h)+float64(px*h), y-float64(uy*h)+float64(py*h))
		b.sb.WriteString(op + "\n")
	case "Circle":
		b.circle(x, y, h, h)
		b.sb.WriteString(op + "\n")
	case "Diamond":
		b.move(x+float64(ux*h), y+float64(uy*h))
		b.line(x+float64(px*h), y+float64(py*h))
		b.line(x-float64(ux*h), y-float64(uy*h))
		b.line(x-float64(px*h), y-float64(py*h))
		b.sb.WriteString(op + "\n")
	case "OpenArrow", "ClosedArrow", "ROpenArrow", "RClosedArrow":
		s := 1.0
		if style[0] == 'R' {
			s = -1
		}
		k := float64(size * 2 * s)
		bx, by := x+float64(ux*k), y+float64(uy*k)
		b.move(bx+float64(px*size*0.6), by+float64(py*size*0.6))
		b.line(x, y)
		b.line(bx-float64(px*size*0.6), by-float64(py*size*0.6))
		if strings.HasSuffix(style, "ClosedArrow") {
			b.sb.WriteString("h\n" + op + "\n")
		} else {
			b.sb.WriteString("S\n")
		}
	case "Butt":
		b.move(x+float64(px*h), y+float64(py*h))
		b.line(x-float64(px*h), y-float64(py*h))
		b.sb.WriteString("S\n")
	case "Slash":
		b.move(x+float64(px*h*0.5)-float64(ux*h), y+float64(py*h*0.5)-float64(uy*h))
		b.line(x-float64(px*h*0.5)+float64(ux*h), y-float64(py*h*0.5)+float64(uy*h))
		b.sb.WriteString("S\n")
	}
}

// ---- text layout shared by FreeText and widgets ----

// defaultAppearance reads /DA: the font resource name, size and colour operators.
func parseDA(da string) (font string, size float64, color []float64) {
	f := strings.Fields(da)
	var stack []float64
	for _, t := range f {
		switch t {
		case "Tf":
			if len(stack) >= 1 {
				size = stack[len(stack)-1]
			}
			stack = stack[:0]
		case "g", "rg", "k":
			color = append([]float64(nil), stack...)
			stack = stack[:0]
		default:
			if t[0] == '/' {
				font = t[1:]
				continue
			}
			if v, ok := parseNumber(t); ok {
				stack = append(stack, v)
			}
		}
	}
	return
}

func parseNumber(s string) (float64, bool) {
	neg, seen, frac, div := false, false, false, 1.0
	v := 0.0
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c == '-' && i == 0:
			neg = true
		case c == '.' && !frac:
			frac = true
		case c >= '0' && c <= '9':
			seen = true
			if frac {
				div *= 10
				v += float64(c-'0') / div
			} else {
				v = float64(v*10) + float64(c-'0')
			}
		default:
			return 0, false
		}
	}
	if neg {
		v = -v
	}
	return v, seen
}

// textMeasure measures strings in a standard font through the font seam.
type textMeasure struct {
	in   *interp
	font textFont
}

func (in *interp) measurer(base string) *textMeasure {
	fd := NewDict()
	fd.set("Type", Name("Font"))
	fd.set("Subtype", Name("Type1"))
	fd.set("BaseFont", Name(base))
	if loadTextFont == nil {
		return &textMeasure{in: in}
	}
	tf, err := loadTextFont(in.doc, fd)
	if err != nil {
		return &textMeasure{in: in}
	}
	return &textMeasure{in: in, font: tf}
}

// width is the width of s in em.
func (m *textMeasure) width(s []byte) float64 {
	w := 0.0
	for i := 0; i < len(s); {
		if m.font == nil {
			w += 0.5
			i++
			continue
		}
		code, n := m.font.nextCode(s[i:])
		if n < 1 {
			n = 1
		}
		i += n
		w0, _ := m.font.advance(code)
		w += w0
	}
	return w
}

// latin1 encodes text for a WinAnsi font; characters the font cannot show are
// dropped and counted.
func interpLatin1(s string) (out []byte, dropped int) {
	for _, r := range s {
		switch {
		case r < 256:
			out = append(out, byte(r))
		case r == 0x2019:
			out = append(out, 0x92)
		case r == 0x2018:
			out = append(out, 0x91)
		case r == 0x201c:
			out = append(out, 0x93)
		case r == 0x201d:
			out = append(out, 0x94)
		case r == 0x2013:
			out = append(out, 0x96)
		case r == 0x2014:
			out = append(out, 0x97)
		case r == 0x20ac:
			out = append(out, 0x80)
		case r == 0x2022:
			out = append(out, 0x95)
		default:
			dropped++
		}
	}
	return
}

func pdfString(b []byte) string {
	var sb strings.Builder
	sb.WriteByte('(')
	for _, c := range b {
		switch {
		case c == '(' || c == ')' || c == '\\':
			sb.WriteByte('\\')
			sb.WriteByte(c)
		case c < 32 || c > 126:
			sb.WriteString("\\" + string([]byte{'0' + c>>6, '0' + c>>3&7, '0' + c&7}))
		default:
			sb.WriteByte(c)
		}
	}
	sb.WriteByte(')')
	return sb.String()
}

// wrapLines breaks text into lines that fit width at size: at CR/LF, at
// spaces, and inside words that are too long alone.
func (m *textMeasure) wrapLines(text []byte, size, width float64) [][]byte {
	var lines [][]byte
	var para [][]byte
	start := 0
	for i := 0; i <= len(text) && len(para) < 1<<14; i++ {
		if i == len(text) || text[i] == '\n' || text[i] == '\r' {
			para = append(para, text[start:i])
			if i+1 < len(text) && text[i] == '\r' && text[i+1] == '\n' {
				i++
			}
			start = i + 1
		}
	}
	for _, p := range para {
		var cur []byte
		words := splitSpaces(p)
		for _, w := range words {
			try := w
			if len(cur) > 0 {
				try = append(append(append([]byte(nil), cur...), ' '), w...)
			}
			if len(cur) == 0 || float64(m.width(try)*size) <= width {
				cur = try
				continue
			}
			lines = append(lines, cur)
			cur = w
		}
		// A word wider than the line is cut where it stops fitting.
		for len(cur) > 1 && float64(m.width(cur)*size) > width && len(lines) < 1<<14 {
			k := 1
			for k < len(cur) && float64(m.width(cur[:k+1])*size) <= width {
				k++
			}
			lines = append(lines, cur[:k])
			cur = cur[k:]
		}
		lines = append(lines, cur)
		if len(lines) >= 1<<14 {
			break
		}
	}
	return lines
}

func splitSpaces(p []byte) [][]byte {
	var out [][]byte
	start := -1
	for i := 0; i <= len(p); i++ {
		if i == len(p) || p[i] == ' ' {
			if start >= 0 {
				out = append(out, p[start:i])
				start = -1
			}
			continue
		}
		if start < 0 {
			start = i
		}
	}
	if len(out) == 0 {
		out = [][]byte{nil}
	}
	return out
}

// showText writes BT ... ET for lines in a box, aligned by q.
func (b *appBuilder) showLines(lines [][]byte, m *textMeasure, fontName string, size float64, x0, x1, top float64, q int, lead float64) {
	b.sb.WriteString("BT\n")
	b.sb.WriteString("/" + fontName + " " + b.num(size) + " Tf\n")
	prevX, prevY := 0.0, 0.0
	for i, ln := range lines {
		w := float64(m.width(ln) * size)
		x := x0
		switch q {
		case 1:
			x = float64((x0+x1)/2) - float64(w/2)
		case 2:
			x = x1 - w
		}
		y := top - float64(float64(i)*lead)
		b.pt(x, y)
		b.sb.WriteString(b.num(x-prevX) + " " + b.num(y-prevY) + " Td\n")
		b.sb.WriteString(pdfString(ln) + " Tj\n")
		prevX, prevY = x, y
	}
	b.sb.WriteString("ET\n")
}

// capText cuts text a generated appearance would show to Limits.MaxAppearanceText
// characters and records that it did, so a field value of millions of
// characters cannot make the appearance (or the page) unbounded.
func (in *interp) capText(text, what string) string {
	max := int(bound(int64(in.doc.limits.MaxAppearanceText)))
	if max == 0 || len(text) <= max { // len counts bytes: never fewer than characters
		return text
	}
	r := []rune(text)
	if len(r) <= max {
		return text
	}
	in.warn("%s is %d characters; the generated appearance shows the first %d (MaxAppearanceText)", what, len(r), max)
	return string(r[:max])
}

func (in *interp) freeText(d *Dict, rect device.Rect, b *appBuilder, c []float64, w float64) (*Stream, device.Rect) {
	if len(c) > 0 {
		b.color(c, false)
		b.rect(rect.X0, rect.Y0, rect.Width(), rect.Height())
		b.sb.WriteString("f\n")
	}
	if d.Has("BS") || d.Has("Border") {
		if w > 0 {
			b.sb.WriteString("0 0 0 RG\n" + b.num(w) + " w\n")
			b.rect(rect.X0+float64(w/2), rect.Y0+float64(w/2), rect.Width()-w, rect.Height()-w)
			b.sb.WriteString("S\n")
		}
	}
	da := ""
	if s, ok := d.Text("DA"); ok {
		da = string(s)
	}
	fontName, size, col := parseDA(da)
	if size <= 0 {
		size = 12
	}
	if len(col) == 0 {
		col = []float64{0, 0, 0}
	}
	base := standardFontFor(fontName)
	b.font("F0", base)
	m := in.measurer(base)
	text := ""
	if s, ok := d.Text("Contents"); ok {
		text = in.capText(decodeTextString(s), "a FreeText annotation")
	}
	enc, dropped := interpLatin1(text)
	if dropped > 0 {
		in.warn("%d characters of a FreeText annotation could not be encoded", dropped)
	}
	inset := w + 2
	x0, x1 := rect.X0+inset, rect.X1-inset
	lines := m.wrapLines(enc, size, x1-x0)
	b.color(col, false)
	b.showLines(lines, m, "F0", size, x0, x1, rect.Y1-inset-float64(size*0.9), int(d.IntOr("Q", 0)), float64(size*1.15))
	return b.stream(rect, nil), rect
}

func decodeTextString(s String) string {
	b := []byte(s)
	if len(b) >= 2 && b[0] == 0xfe && b[1] == 0xff {
		var sb strings.Builder
		for i := 2; i+1 < len(b); i += 2 {
			sb.WriteRune(rune(uint16(b[i])<<8 | uint16(b[i+1])))
		}
		return sb.String()
	}
	var sb strings.Builder
	for _, c := range b {
		sb.WriteRune(rune(c))
	}
	return sb.String()
}

// standardFontFor maps a /DA font alias to one of the standard 14.
func standardFontFor(alias string) string {
	switch alias {
	case "TiRo":
		return "Times-Roman"
	case "TiBo":
		return "Times-Bold"
	case "TiIt":
		return "Times-Italic"
	case "TiBI":
		return "Times-BoldItalic"
	case "Cour":
		return "Courier"
	case "CoBo":
		return "Courier-Bold"
	case "CoOb":
		return "Courier-Oblique"
	case "CoBO":
		return "Courier-BoldOblique"
	case "HeBo":
		return "Helvetica-Bold"
	case "HeOb":
		return "Helvetica-Oblique"
	case "HeBO":
		return "Helvetica-BoldOblique"
	case "Symb":
		return "Symbol"
	case "ZaDb":
		return "ZapfDingbats"
	}
	return "Helvetica"
}

func arrAt(a *Array, i int) *Array {
	v, _ := a.Get(i).(*Array)
	return v
}
