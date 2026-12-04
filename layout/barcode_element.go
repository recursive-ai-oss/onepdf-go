package layout

import (
	"fmt"
	"recursiveai.org/go/onepdf/tag"
)

// Barcode places a barcode as a figure. Modules are drawn as filled
// rectangles; the symbol never splits over pages. A bad value is an error at
// layout that wraps [ErrBarcode] and [ErrInvalid].
//
// Sizes are measured in modules, the narrowest bar (or one dark square of a
// QR Code). ModuleSize is the width of one module in points; 0 means 1 for a
// linear symbol and 2 for a QR Code. A module is never rounded. With Contain
// and no ModuleSize the module is the largest at which the symbol, quiet zone
// included, fits the width offered (and, for a QR Code, the height). A symbol
// too large for its room is shrunk to fit and a diagnostic is recorded.
// Height is the height of the bars of a linear symbol (0 means 40 modules; with
// Contain and a bounded height, what the height offered leaves) and is ignored
// by a QR Code, whose modules are square.
//
// QuietZone is the clear margin on each side in modules; 0 means the margin
// the standard asks for (4 for a QR Code; 10 for Code 128, GS1-128 and Code 39;
// 11 on the left and 7 on the right for EAN-13; 9 for UPC-A; 7 for EAN-8) and
// NoQuietZone removes it. With human-readable digits the outside digits of an
// EAN-13 or UPC-A symbol sit in the quiet zone, so that side is at least 7
// modules.
//
// The text of a linear symbol is shown under the bars with HumanReadable, and
// always for EAN and UPC unless HideText is set. It is set in Text's style
// (9 points by default) as one run for most symbologies and in the groups of
// the standard for EAN and UPC; the size shrinks, for all groups alike, when a
// group would be wider than the bars it stands under. In tagged output the
// barcode is a "Figure" with Alt; without Alt a diagnostic is recorded, and
// Decorative makes it an artifact. The text is an artifact inside it.
type Barcode struct {
	Symbology Symbology
	Value     string
	// Level is the QR error-correction level; MinVersion and MaxVersion
	// bound the QR version (0 means 1 and 40) and CharacterSet says how
	// characters beyond ASCII are written.
	Level        QRLevel
	MinVersion   int
	MaxVersion   int
	CharacterSet QRCharset
	// Code39CheckDigit adds the modulo-43 check character to a Code 39
	// symbol.
	Code39CheckDigit bool
	ModuleSize       float64
	Contain          bool
	Height           float64
	QuietZone        int
	NoQuietZone      bool
	// Color draws the dark modules (black by default is Color{}) on
	// Background, when set.
	Color         Color
	Background    *Color
	HumanReadable bool
	HideText      bool
	Text          TextStyle
	Alt           string
	Decorative    bool
}

type barcodeGeom struct {
	sym        *Symbol
	ms, bh     float64
	ql, qr, qv float64 // quiet zones left, right and (QR) top and bottom, in points
	w, h       float64 // the box without the label
	noted      bool
	guard      float64 // how much longer the guard bars of EAN and UPC are
}

// barcodeGroup is a run of human-readable digits under a span of modules
// counted from the first bar.
type barcodeGroup struct {
	text   string
	m0, m1 float64
}

func (b *Barcode) showText(sym *Symbol) bool {
	if b.Symbology == QRCode || sym.Text == "" {
		return false
	}
	switch b.Symbology {
	case EAN13, EAN8, UPCA:
		return !b.HideText
	}
	return b.HumanReadable && !b.HideText
}

// quietModules returns the quiet zones, left and right, in modules.
func (b *Barcode) quietModules(sym *Symbol) (l, r int) {
	if b.NoQuietZone {
		return 0, 0
	}
	if b.QuietZone > 0 {
		return b.QuietZone, b.QuietZone
	}
	switch b.Symbology {
	case QRCode:
		return 4, 4
	case EAN13:
		return 11, 7
	case UPCA:
		return 9, 9
	case EAN8:
		return 7, 7
	}
	return 10, 10
}

func (b *Barcode) encode() (*Symbol, error) {
	switch b.Symbology {
	case QRCode:
		if len(b.Value) > maxBarcodeValue {
			return nil, barcodeErr("value of %d bytes", len(b.Value))
		}
		return encodeQRWith(b.Value, qrOptions{Level: b.Level, MinVersion: b.MinVersion, MaxVersion: b.MaxVersion, Charset: b.CharacterSet})
	case Code39:
		if len(b.Value) > maxBarcodeValue {
			return nil, barcodeErr("value of %d bytes", len(b.Value))
		}
		return encode39(b.Value, b.Code39CheckDigit)
	}
	return EncodeBarcode(b.Symbology, b.Value, b.Level)
}

func (b *Barcode) geom(c Constraint) (barcodeGeom, error) {
	var g barcodeGeom
	sym, err := b.encode()
	if err != nil {
		return g, err
	}
	g.sym = sym
	ql, qr := b.quietModules(sym)
	if b.showText(sym) && !b.NoQuietZone && b.QuietZone <= 0 {
		switch b.Symbology {
		case EAN13:
			ql = max(ql, 7)
		case UPCA:
			ql, qr = max(ql, 7), max(qr, 7)
		}
	}
	isQR := b.Symbology == QRCode
	nw := float64(sym.Width() + ql + qr)
	nh := 0.0
	if isQR {
		nh = float64(len(sym.Modules) + 2*ql)
	}
	ms := b.ModuleSize
	if ms <= 0 {
		ms = 1
		if isQR {
			ms = 2
		}
		if b.Contain {
			if finite(c.W) {
				ms = c.W / nw
			}
			if isQR && finite(c.H) {
				ms = min(ms, c.H/nh)
			}
			if !finite(c.W) && !(isQR && finite(c.H)) {
				ms = 1
				if isQR {
					ms = 2
				}
			}
		}
	}
	// A symbol too large for its room is shrunk to fit.
	if finite(c.W) && ms*nw > c.W+fitEps {
		ms = c.W / nw
		g.noted = true
	}
	if isQR && finite(c.H) && ms*nh > c.H+fitEps {
		ms = c.H / nh
		g.noted = true
	}
	g.ms = ms
	g.ql, g.qr = float64(float64(ql)*ms), float64(float64(qr)*ms)
	g.w = float64(float64(sym.Width())*ms) + g.ql + g.qr
	if isQR {
		g.qv = float64(float64(ql) * ms)
		g.bh = float64(float64(len(sym.Modules)) * ms)
		g.h = g.bh + float64(2*g.qv)
		return g, nil
	}
	g.bh = b.Height
	if b.Symbology == EAN13 || b.Symbology == EAN8 || b.Symbology == UPCA {
		// The guard bars run five modules below the others.
		g.guard = 5 * ms
	}
	if g.bh <= 0 {
		g.bh = 40 * ms
		if b.Contain && b.ModuleSize <= 0 && finite(c.H) {
			g.bh = c.H
		}
	}
	g.h = g.bh + g.guard
	return g, nil
}

// textGroups lists the digit groups of a linear symbol under their modules,
// counted from the first bar.
func (b *Barcode) textGroups(sym *Symbol) []barcodeGroup {
	t := sym.Text
	n := float64(sym.Width())
	switch {
	case b.Symbology == EAN13 && len(t) == 13:
		return []barcodeGroup{{t[:1], -6, -1}, {t[1:7], 3, 45}, {t[7:], 50, 92}}
	case b.Symbology == UPCA && len(t) == 12:
		return []barcodeGroup{{t[:1], -8, -1}, {t[1:6], 10, 45}, {t[6:11], 50, 85}, {t[11:], n + 1, n + 8}}
	case b.Symbology == EAN8 && len(t) == 8:
		return []barcodeGroup{{t[:4], 3, 31}, {t[4:], 36, 64}}
	}
	return []barcodeGroup{{t, 0, n}}
}

// MinMax implements [MinMaxer].
func (b *Barcode) MinMax(ctx *Context) (float64, float64) {
	g, err := b.geom(Constraint{W: inf, H: inf})
	if err != nil {
		ctx.Fail(err)
		return 0, 0
	}
	return g.w, g.w
}

// Layout implements [Element].
func (b *Barcode) Layout(ctx *Context, c Constraint) Result {
	g, err := b.geom(c)
	if err != nil {
		ctx.Fail(err)
		return Result{Status: NoFit}
	}
	if g.noted {
		ctx.Note("barcode shrunk to fit the room offered (module size %g pt)", g.ms)
	}
	var labels []*Node
	var labelH float64
	if b.showText(g.sym) {
		st := b.Text
		if st.Size == 0 {
			st.Size = 9
		}
		if st.Color == nil {
			col := b.Color
			st.Color = &col
		}
		groups := b.textGroups(g.sym)
		scale := 1.0
		natural := make([]float64, len(groups))
		for i, gr := range groups {
			tb := &TextBlock{Paragraph: Paragraph{Spans: []Span{{Text: gr.text}}, Style: st}}
			ctx.noPara++
			_, natural[i] = tb.MinMax(ctx)
			ctx.noPara--
			span := (gr.m1 - gr.m0) * g.ms
			if natural[i] > span && span > 0 && b.Symbology != Code128 && b.Symbology != Code39 && b.Symbology != GS1128 {
				scale = min(scale, span/natural[i])
			}
		}
		if ctx.Err() != nil {
			return Result{Status: NoFit}
		}
		st.Size *= scale
		for _, gr := range groups {
			tb := &TextBlock{Paragraph: Paragraph{Spans: []Span{{Text: gr.text}}, Style: st, Align: AlignCenter}, Name: "BarcodeText"}
			span := (gr.m1 - gr.m0) * g.ms
			ctx.noPara++
			r := ctx.Layout("BarcodeText", -1, tb, Constraint{W: span, H: inf, AtTop: true})
			ctx.noPara--
			if ctx.Err() != nil {
				return Result{Status: NoFit}
			}
			r.Node.X = g.ql + float64(gr.m0*g.ms)
			r.Node.Y = g.h
			labels = append(labels, r.Node)
			labelH = max(labelH, r.H)
		}
	}
	totalH := g.h + labelH
	if finite(c.H) && totalH > c.H+fitEps {
		if c.AtTop {
			ctx.Overflow(c, g.w, totalH)
		}
		return Result{Status: NoFit}
	}
	node := &Node{W: g.w, H: totalH, Name: "Barcode"}
	color, bg := b.Color, b.Background
	sym := g.sym
	ms, bh := g.ms, g.bh
	q, qv := g.ql, g.qv
	wtot, htot := g.w, g.h
	isQR := b.Symbology == QRCode
	guardLen, symb := g.guard, b.Symbology
	node.Paint = func(cv Canvas, d *DrawState, x, y float64) {
		if bg != nil {
			cv.FillRect(Frame{X: x, Y: y, W: wtot, H: htot}, *bg)
		}
		oy := y
		if isQR {
			oy += qv
		}
		for r, row := range sym.Modules {
			for i := 0; i < len(row); {
				if !row[i] {
					i++
					continue
				}
				j := i
				long := guardLen > 0 && eanGuard(symb, i, len(row))
				for j < len(row) && row[j] && (guardLen == 0 || eanGuard(symb, j, len(row)) == long) {
					j++
				}
				h := bh
				if long {
					h += guardLen
				}
				ry := oy
				if isQR {
					h = ms
					ry += float64(float64(r) * ms)
				}
				cv.FillRect(Frame{X: x + q + float64(float64(i)*ms), Y: ry, W: float64(j-i) * ms, H: h}, color)
				i = j
			}
		}
	}
	if len(labels) > 0 {
		node.Children = append(node.Children, &Node{W: g.w, H: totalH, Artifact: true, Children: labels, Name: "BarcodeText"})
	}
	switch {
	case b.Decorative:
		node = &Node{W: g.w, H: totalH, Artifact: true, Children: []*Node{node}, Name: "Barcode"}
	default:
		alt := b.Alt
		if alt == "" {
			alt = b.Value
		}
		if tag := ctx.newTag(tag.Figure); tag != nil {
			tag.Alt = alt
			node.Tag = tag
		}
	}
	return Result{Status: Complete, W: g.w, H: totalH, Node: node}
}

// String describes the barcode by symbology and value, for debug output.
func (b *Barcode) String() string { return fmt.Sprintf("Barcode(%d, %q)", b.Symbology, b.Value) }

// eanGuard reports whether module j of an EAN or UPC symbol of n modules is
// part of a guard bar: the end guards and the centre guard, and in UPC-A the
// bars of the number system digit and of the check digit too (ISO/IEC 15420;
// GS1 General Specifications 5.2.3).
func eanGuard(sym Symbology, j, n int) bool {
	switch {
	case j < 3 || j >= n-3:
		return true
	case j >= n/2-2 && j <= n/2+2:
		return true
	case sym == UPCA && (j >= 3 && j < 10 || j >= n-10 && j < n-3):
		return true
	}
	return false
}
