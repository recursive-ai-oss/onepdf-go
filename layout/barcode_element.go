package layout

// Barcode places a barcode as a figure. Modules are drawn as filled
// rectangles; the symbol never splits over pages. A bad value is an error at
// layout that wraps [ErrBarcode] and [ErrInvalid].
//
// ModuleSize is the width of one module in points; 0 means 1 for a linear
// symbol and 2 for a QR Code. Height is the height of the bars of a linear
// symbol (0 means 40) and is ignored by a QR Code, whose modules are square.
// QuietZone is the clear margin on each side in modules; 0 means 4 for a QR
// Code and 10 for a linear symbol, and NoQuietZone removes it.
//
// With HumanReadable a linear symbol shows its text under the bars in Text's
// style (9 points by default), centred. In tagged output the barcode is a
// "Figure" with Alt; without Alt a diagnostic is recorded, and Decorative
// makes it an artifact.
type Barcode struct {
	Symbology   Symbology
	Value       string
	Level       QRLevel
	ModuleSize  float64
	Height      float64
	QuietZone   int
	NoQuietZone bool
	// Color draws the dark modules (black by default is Color{}) on
	// Background, when set.
	Color         Color
	Background    *Color
	HumanReadable bool
	Text          TextStyle
	Alt           string
	Decorative    bool
}

type barcodeGeom struct {
	sym         *Symbol
	ms, bh, q   float64
	w, h, textH float64
}

func (b *Barcode) geom(ctx *Context) (barcodeGeom, bool) {
	var g barcodeGeom
	sym, err := EncodeBarcode(b.Symbology, b.Value, b.Level)
	if err != nil {
		ctx.Fail(err)
		return g, false
	}
	g.sym = sym
	g.ms = b.ModuleSize
	if g.ms <= 0 {
		g.ms = 1
		if b.Symbology == QRCode {
			g.ms = 2
		}
	}
	q := b.QuietZone
	if q <= 0 {
		q = 10
		if b.Symbology == QRCode {
			q = 4
		}
	}
	if b.NoQuietZone {
		q = 0
	}
	g.q = float64(float64(q) * g.ms)
	g.w = float64(float64(sym.Width())*g.ms) + float64(2*g.q)
	if b.Symbology == QRCode {
		g.bh = float64(len(sym.Modules)) * g.ms
	} else {
		g.bh = b.Height
		if g.bh <= 0 {
			g.bh = 40
		}
	}
	g.h = g.bh
	if b.Symbology == QRCode {
		g.h += 2 * g.q
	}
	return g, true
}

// MinMax implements [MinMaxer].
func (b *Barcode) MinMax(ctx *Context) (float64, float64) {
	g, ok := b.geom(ctx)
	if !ok {
		return 0, 0
	}
	return g.w, g.w
}

// Layout implements [Element].
func (b *Barcode) Layout(ctx *Context, c Constraint) Result {
	g, ok := b.geom(ctx)
	if !ok {
		return Result{Status: NoFit}
	}
	var label *Node
	var labelH float64
	if b.HumanReadable && b.Symbology != QRCode && g.sym.Text != "" {
		st := b.Text
		if st.Size == 0 {
			st.Size = 9
		}
		tb := &TextBlock{Paragraph: Paragraph{Spans: []Span{{Text: g.sym.Text}}, Style: st, Align: AlignCenter}, Name: "BarcodeText"}
		ctx.noPara++
		r := ctx.Layout("BarcodeText", -1, tb, Constraint{W: g.w, H: Inf, AtTop: true})
		ctx.noPara--
		if ctx.Err() != nil {
			return Result{Status: NoFit}
		}
		label, labelH = r.Node, r.H
	}
	totalH := g.h + labelH
	if (finite(c.W) && g.w > c.W+fitEps) || (finite(c.H) && totalH > c.H+fitEps) {
		if c.AtTop {
			ctx.Overflow(c, g.w, totalH)
		}
		return Result{Status: NoFit}
	}
	node := &Node{W: g.w, H: totalH, Name: "Barcode"}
	color, bg := b.Color, b.Background
	sym := g.sym
	ms, bh, q := g.ms, g.bh, g.q
	wtot, htot := g.w, g.h
	isQR := b.Symbology == QRCode
	node.Paint = func(cv Canvas, d *DrawState, x, y float64) {
		if bg != nil {
			cv.FillRect(Rect{X: x, Y: y, W: wtot, H: htot}, *bg)
		}
		oy := y
		if isQR {
			oy += q
		}
		for r, row := range sym.Modules {
			for i := 0; i < len(row); {
				if !row[i] {
					i++
					continue
				}
				j := i
				for j < len(row) && row[j] {
					j++
				}
				h := bh
				ry := oy
				if isQR {
					h = ms
					ry += float64(float64(r) * ms)
				}
				cv.FillRect(Rect{X: x + q + float64(float64(i)*ms), Y: ry, W: float64(j-i) * ms, H: h}, color)
				i = j
			}
		}
	}
	switch {
	case b.Decorative:
		node = &Node{W: g.w, H: totalH, Artifact: true, Children: []*Node{node}, Name: "Barcode"}
	default:
		if b.Alt == "" {
			ctx.Note("barcode has no alternate text")
		}
		if tag := ctx.newTag("Figure"); tag != nil {
			tag.Alt = b.Alt
			node.Tag = tag
		}
	}
	if label != nil {
		label.Y += g.h
		node.Children = append(node.Children, label)
	}
	return Result{Status: Complete, W: g.w, H: totalH, Node: node}
}
