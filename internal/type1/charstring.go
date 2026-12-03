package type1

import (
	"recursiveai.org/go/onepdf/device"
	"recursiveai.org/go/onepdf/internal/fontdata"
)

// interp runs Type 1 charstrings (Type 1 Font Format chapter 6). Subroutine
// calls use an explicit frame stack bounded by maxCallDepth.
type interp struct {
	f *Font

	path     device.Path
	x, y     float64 // current point, font units
	sbx, sby float64
	wx       float64
	open     bool
	stack    [64]float64
	sp       int
	ps       [maxPSStack]float64 // PostScript stack for callothersubr results
	psn      int
	inFlex   bool
	flex     [flexPointCount][2]float64
	nflex    int
	ops      int
	done     bool
	seacDone bool
	ox, oy   float64 // origin offset applied to points (accent placement)
}

type frame struct {
	code []byte
	pos  int
}

func (in *interp) push(v float64) {
	if in.sp < len(in.stack) {
		in.stack[in.sp] = v
		in.sp++
	}
}

func (in *interp) clear() { in.sp = 0 }

func (in *interp) begin() {
	if !in.open {
		in.path.Move(in.ox+in.x, in.oy+in.y)
		in.open = true
	}
}

func (in *interp) moveTo(dx, dy float64) {
	in.x += dx
	in.y += dy
	if in.inFlex {
		if in.nflex < flexPointCount {
			in.flex[in.nflex] = [2]float64{in.x, in.y}
			in.nflex++
		}
		return
	}
	if in.open {
		in.path.Close()
		in.open = false
	}
}

func (in *interp) lineTo(dx, dy float64) {
	in.begin()
	in.x += dx
	in.y += dy
	in.path.Line(in.ox+in.x, in.oy+in.y)
}

func (in *interp) curveTo(dx1, dy1, dx2, dy2, dx3, dy3 float64) {
	in.begin()
	x1, y1 := in.x+dx1, in.y+dy1
	x2, y2 := x1+dx2, y1+dy2
	in.x, in.y = x2+dx3, y2+dy3
	in.path.Cubic(in.ox+x1, in.oy+y1, in.ox+x2, in.oy+y2, in.ox+in.x, in.oy+in.y)
}

// run interprets a charstring with an explicit call stack.
func (in *interp) run(code []byte) {
	frames := make([]frame, 1, maxCallDepth+1)
	frames[0] = frame{code: code}
	for len(frames) > 0 && !in.done {
		fr := &frames[len(frames)-1]
		if fr.pos >= len(fr.code) {
			frames = frames[:len(frames)-1]
			continue
		}
		in.ops++
		if in.ops > maxCharOps {
			in.done = true
			return
		}
		b := fr.code[fr.pos]
		fr.pos++
		switch {
		case b >= 32 && b <= 246:
			in.push(float64(int(b) - 139))
			continue
		case b >= 247 && b <= 250:
			if fr.pos >= len(fr.code) {
				return
			}
			in.push(float64((int(b)-247)*256 + int(fr.code[fr.pos]) + 108))
			fr.pos++
			continue
		case b >= 251 && b <= 254:
			if fr.pos >= len(fr.code) {
				return
			}
			in.push(float64(-(int(b)-251)*256 - int(fr.code[fr.pos]) - 108))
			fr.pos++
			continue
		case b == 255:
			if fr.pos+4 > len(fr.code) {
				return
			}
			c := fr.code[fr.pos : fr.pos+4]
			in.push(float64(int32(uint32(c[0])<<24 | uint32(c[1])<<16 | uint32(c[2])<<8 | uint32(c[3]))))
			fr.pos += 4
			continue
		}
		s := in.stack[:in.sp]
		n := len(s)
		switch b {
		case 1, 3: // hstem, vstem
			in.clear()
		case 4: // vmoveto
			if n >= 1 {
				in.moveTo(0, s[n-1])
			}
			in.clear()
		case 5: // rlineto
			if n >= 2 {
				in.lineTo(s[n-2], s[n-1])
			}
			in.clear()
		case 6:
			if n >= 1 {
				in.lineTo(s[n-1], 0)
			}
			in.clear()
		case 7:
			if n >= 1 {
				in.lineTo(0, s[n-1])
			}
			in.clear()
		case 8:
			if n >= 6 {
				in.curveTo(s[n-6], s[n-5], s[n-4], s[n-3], s[n-2], s[n-1])
			}
			in.clear()
		case 9: // closepath
			if in.open {
				in.path.Close()
				in.open = false
			}
			in.clear()
		case 10: // callsubr
			if n >= 1 {
				idx := int(s[n-1])
				in.sp--
				if idx >= 0 && idx < len(in.f.subrs) && in.f.subrs[idx] != nil && len(frames) <= maxCallDepth {
					frames = append(frames, frame{code: in.f.subrs[idx]})
				}
			}
		case 11: // return
			frames = frames[:len(frames)-1]
		case 13: // hsbw
			if n >= 2 {
				in.sbx, in.sby, in.wx = s[n-2], 0, s[n-1]
				in.x, in.y = in.sbx, 0
			}
			in.clear()
		case 14: // endchar
			if in.open {
				in.path.Close()
				in.open = false
			}
			in.done = true
		case 21:
			if n >= 2 {
				in.moveTo(s[n-2], s[n-1])
			}
			in.clear()
		case 22:
			if n >= 1 {
				in.moveTo(s[n-1], 0)
			}
			in.clear()
		case 30: // vhcurveto
			if n >= 4 {
				in.curveTo(0, s[n-4], s[n-3], s[n-2], s[n-1], 0)
			}
			in.clear()
		case 31: // hvcurveto
			if n >= 4 {
				in.curveTo(s[n-4], 0, s[n-3], s[n-2], 0, s[n-1])
			}
			in.clear()
		case 12:
			if fr.pos >= len(fr.code) {
				return
			}
			e := fr.code[fr.pos]
			fr.pos++
			in.escape(e)
		default:
			in.clear()
		}
	}
}

func (in *interp) escape(e byte) {
	s := in.stack[:in.sp]
	n := len(s)
	switch e {
	case 6: // seac: asb adx ady bchar achar
		if n >= 5 && !in.seacDone {
			in.seac(s[n-5], s[n-4], s[n-3], int(s[n-2]), int(s[n-1]))
		}
		in.clear()
		in.done = true
	case 7: // sbw
		if n >= 4 {
			in.sbx, in.sby, in.wx = s[n-4], s[n-3], s[n-2]
			in.x, in.y = in.sbx, in.sby
		}
		in.clear()
	case 12: // div
		if n >= 2 {
			if d := s[n-1]; d != 0 {
				s[n-2] /= d
			}
			in.sp--
		}
	case 16: // callothersubr: arg1 .. argn n othersubr#
		if n >= 2 {
			idx, cnt := int(s[n-1]), int(s[n-2])
			if cnt < 0 || cnt > n-2 {
				cnt = max(0, n-2)
			}
			args := append([]float64(nil), s[n-2-cnt:n-2]...)
			in.sp = n - 2 - cnt
			in.otherSubr(idx, args)
		} else {
			in.clear()
		}
	case 17: // pop
		if in.psn > 0 {
			in.psn--
			in.push(in.ps[in.psn])
		}
	case 33: // setcurrentpoint
		if n >= 2 {
			in.x, in.y = s[n-2], s[n-1]
		}
		in.clear()
	default: // dotsection, vstem3, hstem3 and the unknown
		in.clear()
	}
}

func (in *interp) pushPS(v float64) {
	if in.psn < len(in.ps) {
		in.ps[in.psn] = v
		in.psn++
	}
}

// otherSubr handles flex (0, 1, 2) and hint replacement (3); any other
// procedure just leaves its arguments for pop (Type 1 Font Format 8.3).
func (in *interp) otherSubr(idx int, args []float64) {
	switch idx {
	case 1:
		in.inFlex = true
		in.nflex = 0
	case 2:
		// the point was recorded by the rmoveto before this call
	case 0:
		if in.inFlex && in.nflex == flexPointCount {
			p := in.flex
			// p[0] is the reference point; the curves run through p[1..6].
			in.begin()
			in.path.Cubic(in.ox+p[1][0], in.oy+p[1][1], in.ox+p[2][0], in.oy+p[2][1], in.ox+p[3][0], in.oy+p[3][1])
			in.path.Cubic(in.ox+p[4][0], in.oy+p[4][1], in.ox+p[5][0], in.oy+p[5][1], in.ox+p[6][0], in.oy+p[6][1])
			in.x, in.y = p[6][0], p[6][1]
		}
		in.inFlex = false
		in.psn = 0
		if len(args) >= 3 {
			in.pushPS(args[2])
			in.pushPS(args[1])
		}
	case 3:
		in.psn = 0
		if len(args) >= 1 {
			in.pushPS(args[0])
		} else {
			in.pushPS(3)
		}
	default:
		in.psn = 0
		for i := len(args) - 1; i >= 0; i-- {
			in.pushPS(args[i])
		}
	}
}

// seac builds an accented character from two glyphs of the standard
// encoding (Type 1 Font Format 6.4). The accent is placed at adx - asb + sbx.
func (in *interp) seac(asb, adx, ady float64, bchar, achar int) {
	if bchar < 0 || bchar > 255 || achar < 0 || achar > 255 {
		return
	}
	bn, an := fontdata.StandardEncoding[bchar], fontdata.StandardEncoding[achar]
	sbx, wx := in.sbx, in.wx
	if in.open {
		in.path.Close()
		in.open = false
	}
	part := func(name string, ox, oy float64) {
		cs, ok := in.f.glyphs[name]
		if !ok {
			return
		}
		sub := &interp{f: in.f, seacDone: true, ops: in.ops, ox: ox, oy: oy}
		sub.run(cs)
		in.ops = sub.ops
		if sub.open {
			sub.path.Close()
		}
		in.path.Verbs = append(in.path.Verbs, sub.path.Verbs...)
		in.path.Points = append(in.path.Points, sub.path.Points...)
	}
	part(bn, 0, 0)
	part(an, sbx-asb+adx, ady)
	in.wx = wx
}

// finish scales the path by the font matrix into em space.
func (in *interp) finish() Glyph {
	m := in.f.Matrix
	p := &in.path
	if in.open {
		p.Close()
		in.open = false
	}
	for i, pt := range p.Points {
		p.Points[i] = device.Point{
			X: float64(m[0]*pt.X) + float64(m[2]*pt.Y) + m[4],
			Y: float64(m[1]*pt.X) + float64(m[3]*pt.Y) + m[5],
		}
	}
	return Glyph{Path: &in.path, Width: float64(m[0] * in.wx)}
}
