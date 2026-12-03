package onepdf

import (
	"math"
	"unicode/utf8"

	"recursiveai.org/go/onepdf/device"
	"recursiveai.org/go/onepdf/internal/fontdata"
)

// The boxes and labels drawn where content was removed. They are written
// after everything the page draws, inside their own q/Q, with the page's
// graphics state brought back to its start first so the areas, which are in
// default user space, land where they were given.

const redOverlayFont = "RdHelv"

// redOverlayItem is one area to paint.
type redOverlayItem struct {
	rect      device.Rect
	fill      []float64
	text      string
	textColor []float64
	size      float64 // 0: fit the area
}

// redOverlayPlan is everything drawn over one page.
type redOverlayPlan struct{ items []redOverlayItem }

// redEncodeLatin turns text into WinAnsi bytes for Helvetica; a character it
// cannot show becomes '?'.
func redEncodeLatin(s string) []byte {
	var out []byte
	for _, r := range s {
		switch {
		case r >= 0x20 && r < 0x7f, r >= 0xa0 && r <= 0xff:
			out = append(out, byte(r))
		case r == utf8.RuneError:
			out = append(out, '?')
		default:
			out = append(out, '?')
		}
	}
	return out
}

// redHelveticaWidth is the width of s in thousandths of an em.
func redHelveticaWidth(s []byte) float64 {
	face := fontdata.Core14Face("Helvetica")
	if face == nil {
		return float64(len(s)) * 556
	}
	var w float64
	for _, c := range s {
		name := fontdata.WinAnsiEncoding[c]
		if v, ok := face.ByName[name]; ok {
			w += v
		} else {
			w += 556
		}
	}
	return w
}

// install adds the overlay to the page frame's rewrite and resources.
func (p *redOverlayPlan) install(fr *redFrame, u *redUnit, openMC int) {
	pre := &editWriter{}
	pre.op("q").line()
	fr.rw.prefix = pre.b
	suf := &editWriter{}
	if fr.inText {
		suf.op("ET").line()
	}
	for i := 0; i < openMC; i++ {
		suf.op("EMC").line()
	}
	for i := 0; i <= fr.q; i++ {
		suf.op("Q").line()
	}
	suf.op("q").line()
	usedFont := false
	for _, it := range p.items {
		if it.fill != nil {
			suf.color(it.fill, false)
			w := it.rect.Width()
			suf.num(it.rect.X0).num(it.rect.Y0).num(w).num(it.rect.Height()).op("re").op("f").line()
		}
		if it.text == "" {
			continue
		}
		enc := redEncodeLatin(it.text)
		tw := redHelveticaWidth(enc)
		size := it.size
		if size <= 0 {
			size = 12
			if h := it.rect.Height() * 0.8; h < size {
				size = h
			}
			if tw > 0 {
				if f := it.rect.Width() * 0.95 * 1000 / tw; f < size {
					size = f
				}
			}
			if size < 1 {
				size = 1
			}
		}
		col := it.textColor
		if col == nil {
			col = []float64{1, 1, 1}
		}
		// The label starts at the left edge, a little inside it.
		tx := it.rect.X0 + math.Min(2, it.rect.Width()/10)
		ty := it.rect.Y0 + float64((it.rect.Height()-float64(size*0.72))/2)
		suf.op("BT").line()
		suf.color(col, false)
		suf.name(redOverlayFont).num(size).op("Tf").num(tx).num(ty).op("Td").str(enc).op("Tj").op("ET").line()
		usedFont = true
	}
	suf.op("Q").line()
	fr.rw.suffix = suf.b
	fr.changed = true
	if usedFont {
		f := NewDict()
		f.Set("Type", Name("Font"))
		f.Set("Subtype", Name("Type1"))
		f.Set("BaseFont", Name("Helvetica"))
		f.Set("Encoding", Name("WinAnsiEncoding"))
		u.fonts = map[string]*Dict{redOverlayFont: f}
		fr.used[redF][redOverlayFont]++
		fr.shown[redOverlayFont] = true
	}
}
