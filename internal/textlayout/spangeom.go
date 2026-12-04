package textlayout

// spanGeometry gives the glyphs of a replaced /ActualText span the geometry the
// replacement implies: the first glyph, which carries the string, gets a box
// that covers every glyph of the span, and the rest keep zero advance at the
// first glyph's origin. A mark or a neighbouring part of a word then never opens
// a gap, and the shaped letters of an Arabic or Devanagari word stay one word
// however the font split them into glyphs.
//
// first maps each carrier span to the index of its first glyph in out.
func spanGeometry(out []Glyph, first map[int32]int) {
	// The union box of each span in its first glyph's em frame, measured before any glyph changes.
	type ext struct {
		x1, y0, y1 float64
	}
	exts := make(map[int32]*ext, len(first))
	for s, fi := range first {
		f := &out[fi]
		m := f.M
		det := float64(m[0]*m[3]) - float64(m[1]*m[2])
		if !(det > 1e-12 || det < -1e-12) {
			continue
		}
		e := &ext{}
		exts[s] = e
		_, fx1, fy0, fy1 := f.boxEm()
		e.x1, e.y0, e.y1 = fx1, fy0, fy1
		if f.Vertical {
			e.x1 = f.Advance
		}
	}
	for i := range out {
		g := &out[i]
		e := exts[g.Span]
		if e == nil || g.Span == 0 {
			continue
		}
		f := &out[first[g.Span]]
		if f.Vertical != g.Vertical {
			continue
		}
		m := f.M
		det := float64(m[0]*m[3]) - float64(m[1]*m[2])
		gx0, gx1, gy0, gy1 := g.boxEm()
		for _, c := range [4][2]float64{{gx0, gy0}, {gx1, gy0}, {gx0, gy1}, {gx1, gy1}} {
			// Corner in page space, then back into the first glyph's em frame.
			px := float64(g.M[0]*c[0]) + float64(g.M[2]*c[1]) + g.M[4] - m[4]
			py := float64(g.M[1]*c[0]) + float64(g.M[3]*c[1]) + g.M[5] - m[5]
			x := (float64(m[3]*px) - float64(m[2]*py)) / det
			y := (float64(m[0]*py) - float64(m[1]*px)) / det
			if f.Vertical {
				if -y > e.x1 {
					e.x1 = -y
				}
				continue
			}
			if x > e.x1 {
				e.x1 = x
			}
			if y < e.y0 {
				e.y0 = y
			}
			if y > e.y1 {
				e.y1 = y
			}
		}
	}
	for i := range out {
		g := &out[i]
		if g.Span == 0 {
			continue
		}
		fi, ok := first[g.Span]
		if !ok {
			continue
		}
		if i == fi {
			if e := exts[g.Span]; e != nil {
				g.Advance = e.x1
				if !g.Vertical {
					g.Ascent, g.Descent = e.y1, e.y0
				}
			}
			continue
		}
		f := &out[fi]
		g.M[4], g.M[5] = f.M[4], f.M[5]
		g.Advance = 0
	}
}
