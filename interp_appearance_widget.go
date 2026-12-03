package onepdf

import (
	"math"
	"strings"

	"recursiveai.org/go/onepdf/device"
)

// fieldAttr reads an inheritable field attribute (ISO 32000-2 12.7.4.1,
// Table 226) up the /Parent chain, with a bound.
func (in *interp) fieldAttr(d *Dict, key string) Object {
	n := d
	for i := 0; i < in.maxRec+1 && n != nil; i++ {
		if n.Has(key) {
			return n.Get(key)
		}
		n, _ = n.Get("Parent").(*Dict)
	}
	return nil
}

func (in *interp) acroForm() *Dict {
	if cat := in.doc.Catalog(); cat != nil {
		return cat.Dict("AcroForm")
	}
	return nil
}

// widgetValueString reads /V as text: a string, a name or a text stream.
func widgetValueString(o Object) string {
	switch v := o.(type) {
	case String:
		return decodeTextString(v)
	case Name:
		return string(v)
	case *Stream:
		b, _ := v.Decode()
		return decodeTextString(String(b))
	}
	return ""
}

func (in *interp) widgetAppearance(p *Page, d *Dict, rect device.Rect) (*Stream, device.Rect) {
	ft, _ := in.fieldAttr(d, "FT").(Name)
	if ft == "Sig" {
		in.warn("signature fields get no generated appearance")
		return nil, rect
	}
	if ft != "Tx" && ft != "Ch" && ft != "Btn" {
		return nil, rect
	}
	ff := int64(0)
	switch v := in.fieldAttr(d, "Ff").(type) {
	case Int:
		ff = int64(v)
	}
	af := in.acroForm()
	mk := d.Dict("MK")
	rot := 0
	if mk != nil {
		rot = int(mk.IntOr("R", 0)) % 360
		if rot < 0 {
			rot += 360
		}
		rot = rot / 90 * 90
	}
	w, h := rect.Width(), rect.Height()
	if w <= 0 || h <= 0 || w > 1e6 || h > 1e6 {
		in.warn("widget rectangle is unusable")
		return nil, rect
	}
	lw, lh := w, h
	var matrix *Array
	switch rot {
	case 90:
		lw, lh = h, w
		matrix = NewArray(Int(0), Int(1), Int(-1), Int(0), Real(w), Int(0))
	case 180:
		matrix = NewArray(Int(-1), Int(0), Int(0), Int(-1), Real(w), Real(h))
	case 270:
		lw, lh = h, w
		matrix = NewArray(Int(0), Int(-1), Int(1), Int(0), Int(0), Real(h))
	}
	b := newAppBuilder()
	bw := 0.0
	var bc, bg []float64
	if mk != nil {
		bc, bg = numberList(mk.Array("BC")), numberList(mk.Array("BG"))
	}
	if len(bc) > 0 {
		bw = borderWidth(d)
	}
	radio := ft == "Btn" && ff&(1<<15) != 0 && ff&(1<<16) == 0
	if len(bg) > 0 {
		b.color(bg, false)
		if radio {
			b.circle(float64(lw/2), float64(lh/2), float64(lw/2), float64(lh/2))
		} else {
			b.rect(0, 0, lw, lh)
		}
		b.sb.WriteString("f\n")
	}
	if len(bc) > 0 && bw > 0 {
		b.color(bc, true)
		b.sb.WriteString(b.num(bw) + " w\n")
		b.dash(d)
		if radio {
			b.circle(float64(lw/2), float64(lh/2), float64(lw/2)-float64(bw/2), float64(lh/2)-float64(bw/2))
		} else {
			b.rect(float64(bw/2), float64(bw/2), lw-bw, lh-bw)
		}
		b.sb.WriteString("S\n[] 0 d\n")
	}
	daObj := in.fieldAttr(d, "DA")
	if daObj == nil && af != nil {
		daObj = af.Get("DA")
	}
	da, _ := daObj.(String)
	fontAlias, size, col := parseDA(string(da))
	if len(col) == 0 {
		col = []float64{0, 0, 0}
	}
	q := 0
	if v, ok := in.fieldAttr(d, "Q").(Int); ok {
		q = int(v)
	} else if af != nil {
		q = int(af.IntOr("Q", 0))
	}
	fontName, m := in.widgetFont(b, d, af, fontAlias)
	switch ft {
	case "Tx", "Ch":
		in.widgetText(b, d, ft, ff, m, fontName, size, col, q, lw, lh, bw, bc)
	case "Btn":
		in.widgetButton(b, d, mk, ff, m, fontName, size, col, lw, lh, bw, radio)
	}
	return b.stream(device.Rect{X1: lw, Y1: lh}, matrix), rect
}

// widgetFont picks the /DA font: the field's or form's own simple font
// dictionary when it names one, else a standard 14 face by alias.
func (in *interp) widgetFont(b *appBuilder, d *Dict, af *Dict, alias string) (string, *textMeasure) {
	if alias != "" {
		var drs []*Dict
		if dr, ok := in.fieldAttr(d, "DR").(*Dict); ok {
			drs = append(drs, dr)
		}
		if af != nil {
			if dr := af.Dict("DR"); dr != nil {
				drs = append(drs, dr)
			}
		}
		for _, dr := range drs {
			if fd := dr.Dict("Font").Dict(alias); fd != nil {
				if st, _ := fd.Name("Subtype"); st == "Type1" || st == "TrueType" || st == "MMType1" {
					if b.fonts == nil {
						b.fonts = NewDict()
						b.res.set("Font", b.fonts)
					}
					b.fonts.set(alias, fd)
					m := &textMeasure{in: in}
					if loadTextFont != nil {
						if tf, err := loadTextFont(in.doc, fd); err == nil {
							m.font = tf
						}
					}
					return alias, m
				}
			}
		}
	}
	base := standardFontFor(alias)
	b.font("F0", base)
	return "F0", in.measurer(base)
}

func (in *interp) widgetText(b *appBuilder, d *Dict, ft Name, ff int64, m *textMeasure, fontName string, size float64, col []float64, q int, lw, lh, bw float64, bc []float64) {
	val := in.capText(widgetValueString(in.fieldAttr(d, "V")), "a field value")
	multiline := ft == "Tx" && ff&(1<<12) != 0
	password := ft == "Tx" && ff&(1<<13) != 0
	maxLen := 0
	if v, ok := in.fieldAttr(d, "MaxLen").(Int); ok && v > 0 {
		maxLen = int(v)
	}
	comb := ft == "Tx" && ff&(1<<24) != 0 && maxLen > 0 && !multiline && !password
	list := ft == "Ch" && ff&(1<<17) == 0
	opts := in.choiceOptions(d)
	if ft == "Ch" && !list {
		for _, o := range opts {
			if o.export == val {
				val = o.display
				break
			}
		}
	}
	if password {
		n := len([]rune(val))
		val = strings.Repeat("*", n)
	}
	if ft == "Tx" && maxLen > 0 {
		if r := []rune(val); len(r) > maxLen {
			val = string(r[:maxLen])
		}
	}
	// ISO 32000-2 12.7.4.3: the text sits inside the border. Without a border
	// (no /MK /BC) bw is 0, so the clip is the whole widget and nothing is inset.
	pad := bw + 2
	x0, x1 := pad, lw-pad
	innerH := lh - 2*bw
	b.sb.WriteString("/Tx BMC\nq\n")
	b.rect(bw, bw, lw-2*bw, innerH)
	b.sb.WriteString("W n\n")
	b.color(col, false)
	enc, dropped := interpLatin1(val)
	if dropped > 0 {
		in.warn("%d characters of a field value could not be encoded", dropped)
	}
	switch {
	case list:
		rowSize := size
		if rowSize <= 0 {
			rowSize = 12
		}
		row := float64(rowSize * 1.15)
		sel := in.selectedRows(d, opts)
		ti := int(in.intAttr(d, "TI"))
		for i := ti; i < len(opts) && i >= 0; i++ {
			top := lh - bw - float64(float64(i-ti)*row)
			if top < bw {
				break
			}
			if sel[i] {
				b.sb.WriteString("0.6 0.75 0.85 rg\n")
				b.rect(bw, top-row, lw-2*bw, row)
				b.sb.WriteString("f\n")
				b.color(col, false)
			}
			e, _ := interpLatin1(opts[i].display)
			b.showLines([][]byte{e}, m, fontName, rowSize, x0, x1, fieldBaseline(top-row, row, rowSize), q, row)
		}
	case comb:
		sz := size
		if sz <= 0 {
			sz = math.Max(4, math.Min(float64(0.75*innerH), 12))
		}
		// Cells divide the width inside the border (12.7.4.3, Comb).
		cw := (lw - 2*bw) / float64(maxLen)
		base := fieldBaseline(0, lh, sz)
		b.sb.WriteString("BT\n/" + fontName + " " + b.num(sz) + " Tf\n")
		px, py := 0.0, 0.0
		for i := 0; i < len(enc) && i < maxLen; i++ {
			cwid := float64(m.width(enc[i:i+1]) * sz)
			x := bw + float64(float64(i)*cw) + float64((cw-cwid)/2)
			b.pt(x, base)
			b.sb.WriteString(b.num(x-px) + " " + b.num(base-py) + " Td\n" + pdfString(enc[i:i+1]) + " Tj\n")
			px, py = x, base
		}
		b.sb.WriteString("ET\n")
		// Cell separators belong to the border: a field with no border colour
		// or a zero border width has none.
		if len(bc) > 0 && bw > 0 {
			b.color(bc, true)
			b.sb.WriteString("1 w\n")
			for i := 1; i < maxLen; i++ {
				x := bw + float64(float64(i)*cw)
				b.move(x, bw)
				b.line(x, lh-bw)
			}
			b.sb.WriteString("S\n")
		}
	case multiline:
		sz := size
		if sz <= 0 {
			sz = 12
			for sz > 4 {
				if float64(len(m.wrapLines(enc, sz, x1-x0)))*float64(sz*1.15) <= innerH {
					break
				}
				sz--
			}
		}
		lines := m.wrapLines(enc, sz, x1-x0)
		b.showLines(lines, m, fontName, sz, x0, x1, lh-pad-float64(sz*0.9), q, float64(sz*1.15))
	default:
		sz := size
		if sz <= 0 {
			sz = math.Max(4, float64(0.75*innerH))
			if wd := m.width(enc); wd > 0 && float64(wd*sz) > x1-x0 {
				sz = math.Max(4, (x1-x0)/wd)
			}
		}
		base := fieldBaseline(0, lh, sz)
		if len(enc) > 0 {
			b.showLines([][]byte{enc}, m, fontName, sz, x0, x1, base, q, 0)
		}
	}
	b.sb.WriteString("Q\nEMC\n")
}

type choiceOpt struct{ export, display string }

func (in *interp) choiceOptions(d *Dict) []choiceOpt {
	arr, _ := in.fieldAttr(d, "Opt").(*Array)
	if arr == nil {
		return nil
	}
	var out []choiceOpt
	for i := 0; i < arr.Len() && i < 1<<14; i++ {
		switch v := arr.Get(i).(type) {
		case String:
			s := decodeTextString(v)
			out = append(out, choiceOpt{s, s})
		case *Array:
			out = append(out, choiceOpt{widgetValueString(v.Get(0)), widgetValueString(v.Get(1))})
		}
	}
	return out
}

func (in *interp) intAttr(d *Dict, key string) int64 {
	if v, ok := in.fieldAttr(d, key).(Int); ok {
		return int64(v)
	}
	return 0
}

// selectedRows marks the options a list box shows selected: /I indices, else
// the /V values.
func (in *interp) selectedRows(d *Dict, opts []choiceOpt) map[int]bool {
	sel := map[int]bool{}
	if idx, ok := in.fieldAttr(d, "I").(*Array); ok {
		for i := 0; i < idx.Len() && i < 1<<14; i++ {
			sel[int(idx.Int(i, -1))] = true
		}
		return sel
	}
	var vals []string
	switch v := in.fieldAttr(d, "V").(type) {
	case *Array:
		for i := 0; i < v.Len() && i < 1<<14; i++ {
			vals = append(vals, widgetValueString(v.Get(i)))
		}
	case nil:
	default:
		vals = append(vals, widgetValueString(v))
	}
	for _, s := range vals {
		for i, o := range opts {
			if o.export == s || o.display == s {
				sel[i] = true
			}
		}
	}
	return sel
}

func (in *interp) widgetButton(b *appBuilder, d *Dict, mk *Dict, ff int64, m *textMeasure, fontName string, size float64, col []float64, lw, lh, bw float64, radio bool) {
	push := ff&(1<<16) != 0
	caption := ""
	if mk != nil {
		if s, ok := mk.Text("CA"); ok {
			caption = decodeTextString(s)
		}
	}
	if push {
		enc, dropped := interpLatin1(caption)
		if dropped > 0 {
			in.warn("%d characters of a button caption could not be encoded", dropped)
		}
		if len(enc) == 0 {
			return
		}
		sz := size
		if sz <= 0 {
			sz = math.Min(12, float64(0.75*(lh-2*bw)))
			if wd := m.width(enc); wd > 0 && float64(wd*sz) > lw-2*bw-2 {
				sz = math.Max(4, (lw-2*bw-2)/wd)
			}
		}
		b.color(col, false)
		b.showLines([][]byte{enc}, m, fontName, sz, bw+1, lw-bw-1, fieldBaseline(0, lh, sz), 1, 0)
		return
	}
	on := false
	if as, ok := d.Name("AS"); ok {
		on = as != "Off"
	} else if v, ok := in.fieldAttr(d, "V").(Name); ok {
		on = v != "Off"
	}
	if !on {
		return
	}
	ch := "4"
	if radio {
		ch = "l"
	}
	if caption != "" {
		ch = caption[:1]
	}
	b.color(col, false)
	cx, cy := float64(lw/2), float64(lh/2)
	r := math.Max(float64(math.Min(lw, lh)/2)-bw-1.5, 1)
	switch ch {
	case "4":
		b.move(cx-float64(r*0.7), cy)
		b.line(cx-float64(r*0.2), cy-float64(r*0.6))
		b.line(cx+float64(r*0.75), cy+float64(r*0.7))
		b.line(cx-float64(r*0.2), cy-float64(r*0.15))
		b.sb.WriteString("h\nf\n")
	case "8":
		b.sb.WriteString(b.num(math.Max(r*0.25, 0.5)) + " w\n")
		b.col(col)
		b.move(cx-r, cy-r)
		b.line(cx+r, cy+r)
		b.move(cx-r, cy+r)
		b.line(cx+r, cy-r)
		b.sb.WriteString("S\n")
	case "l":
		b.circle(cx, cy, r*0.6, r*0.6)
		b.sb.WriteString("f\n")
	case "u":
		b.move(cx, cy+r)
		b.line(cx+r, cy)
		b.line(cx, cy-r)
		b.line(cx-r, cy)
		b.sb.WriteString("h\nf\n")
	case "n":
		b.rect(cx-float64(r*0.6), cy-float64(r*0.6), float64(r*1.2), float64(r*1.2))
		b.sb.WriteString("f\n")
	default:
		b.font("ZaDb", "ZapfDingbats")
		sz := math.Max(4, float64(0.75*(lh-2*bw)))
		zm := in.measurer("ZapfDingbats")
		b.showLines([][]byte{[]byte(ch)}, zm, "ZaDb", sz, bw+1, lw-bw-1, float64((lh-sz)/2)+float64(0.22*sz), 1, 0)
	}
}

func (b *appBuilder) col(c []float64) { b.color(c, true) }

// fieldBaseline is the baseline of one line of size sz centred in a band that
// starts at bottom and is h tall. The line is centred on a cap height of
// 0.72 em, which for the usual text faces puts the baseline 0.14 em above the
// centre of an em box.
func fieldBaseline(bottom, h, sz float64) float64 {
	return bottom + float64((h-sz)/2) + float64(0.14*sz)
}
