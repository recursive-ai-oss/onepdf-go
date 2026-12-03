package cff

import (
	"math"

	"recursiveai.org/go/onepdf/internal/fontdata"

	"recursiveai.org/go/onepdf/device"
)

const (
	maxCallDepth = 10
	maxOps       = 1 << 20
	maxT2Stack   = 192
)

// t2 interprets one Type 2 charstring (Technical Note 5177).
type t2 struct {
	f  *Font
	pd *privateDict

	path      device.Path
	x, y      float64
	open      bool
	stack     [maxT2Stack]float64
	sp        int
	stems     int
	width     float64
	haveWidth bool
	ops       int
	done      bool
	transient [32]float64
	seac      bool
}

type frame struct {
	code []byte
	pos  int
}

func bias(n int) int {
	switch {
	case n < 1240:
		return 107
	case n < 33900:
		return 1131
	}
	return 32768
}

func (t *t2) push(v float64) {
	if t.sp < len(t.stack) {
		t.stack[t.sp] = v
		t.sp++
	}
}

// checkWidth takes the optional width operand off the bottom of the stack
// when the operator has one operand more than it needs (5177 section 3.2).
func (t *t2) checkWidth(extra bool) {
	if t.haveWidth {
		return
	}
	t.haveWidth = true
	if extra && t.sp > 0 {
		t.width = t.pd.nominalWidth + t.stack[0]
		copy(t.stack[:], t.stack[1:t.sp])
		t.sp--
	}
}

func (t *t2) closePath() {
	if t.open {
		t.path.Close()
		t.open = false
	}
}

func (t *t2) moveTo(dx, dy float64) {
	t.closePath()
	t.x += dx
	t.y += dy
	t.path.Move(t.x, t.y)
	t.open = true
}

func (t *t2) lineTo(dx, dy float64) {
	t.x += dx
	t.y += dy
	t.path.Line(t.x, t.y)
}

func (t *t2) curveTo(a, b, c, d, e, f float64) {
	x1, y1 := t.x+a, t.y+b
	x2, y2 := x1+c, y1+d
	t.x, t.y = x2+e, y2+f
	t.path.Cubic(x1, y1, x2, y2, t.x, t.y)
}

func (t *t2) run(code []byte) {
	frames := make([]frame, 1, maxCallDepth+1)
	frames[0] = frame{code: code}
	for len(frames) > 0 && !t.done {
		fr := &frames[len(frames)-1]
		if fr.pos >= len(fr.code) {
			frames = frames[:len(frames)-1]
			continue
		}
		t.ops++
		if t.ops > maxOps {
			t.done = true
			return
		}
		b := int(fr.code[fr.pos])
		fr.pos++
		switch {
		case b == 28:
			if fr.pos+2 > len(fr.code) {
				return
			}
			t.push(float64(int16(uint16(fr.code[fr.pos])<<8 | uint16(fr.code[fr.pos+1]))))
			fr.pos += 2
			continue
		case b >= 32 && b <= 246:
			t.push(float64(b - 139))
			continue
		case b >= 247 && b <= 250:
			if fr.pos >= len(fr.code) {
				return
			}
			t.push(float64((b-247)*256 + int(fr.code[fr.pos]) + 108))
			fr.pos++
			continue
		case b >= 251 && b <= 254:
			if fr.pos >= len(fr.code) {
				return
			}
			t.push(float64(-(b-251)*256 - int(fr.code[fr.pos]) - 108))
			fr.pos++
			continue
		case b == 255:
			if fr.pos+4 > len(fr.code) {
				return
			}
			c := fr.code[fr.pos:]
			t.push(float64(int32(uint32(c[0])<<24|uint32(c[1])<<16|uint32(c[2])<<8|uint32(c[3]))) / 65536)
			fr.pos += 4
			continue
		}
		s := t.stack[:t.sp]
		n := len(s)
		switch b {
		case 1, 3, 18, 23: // hstem, vstem, hstemhm, vstemhm
			t.checkWidth(n%2 == 1)
			t.stems += t.sp / 2
			t.sp = 0
		case 19, 20: // hintmask, cntrmask
			t.checkWidth(n%2 == 1)
			t.stems += t.sp / 2
			t.sp = 0
			fr.pos += (t.stems + 7) / 8
		case 21: // rmoveto
			t.checkWidth(n > 2)
			s = t.stack[:t.sp]
			if len(s) >= 2 {
				t.moveTo(s[len(s)-2], s[len(s)-1])
			}
			t.sp = 0
		case 22: // hmoveto
			t.checkWidth(n > 1)
			s = t.stack[:t.sp]
			if len(s) >= 1 {
				t.moveTo(s[len(s)-1], 0)
			}
			t.sp = 0
		case 4: // vmoveto
			t.checkWidth(n > 1)
			s = t.stack[:t.sp]
			if len(s) >= 1 {
				t.moveTo(0, s[len(s)-1])
			}
			t.sp = 0
		case 5: // rlineto
			for i := 0; i+2 <= n; i += 2 {
				t.lineTo(s[i], s[i+1])
			}
			t.sp = 0
		case 6, 7: // hlineto, vlineto: alternating
			horiz := b == 6
			for i := 0; i < n; i++ {
				if horiz {
					t.lineTo(s[i], 0)
				} else {
					t.lineTo(0, s[i])
				}
				horiz = !horiz
			}
			t.sp = 0
		case 8: // rrcurveto
			for i := 0; i+6 <= n; i += 6 {
				t.curveTo(s[i], s[i+1], s[i+2], s[i+3], s[i+4], s[i+5])
			}
			t.sp = 0
		case 24: // rcurveline
			i := 0
			for ; i+6 <= n-2; i += 6 {
				t.curveTo(s[i], s[i+1], s[i+2], s[i+3], s[i+4], s[i+5])
			}
			if i+2 <= n {
				t.lineTo(s[i], s[i+1])
			}
			t.sp = 0
		case 25: // rlinecurve
			i := 0
			for ; i+2 <= n-6; i += 2 {
				t.lineTo(s[i], s[i+1])
			}
			if i+6 <= n {
				t.curveTo(s[i], s[i+1], s[i+2], s[i+3], s[i+4], s[i+5])
			}
			t.sp = 0
		case 26: // vvcurveto
			i := 0
			dx1 := 0.0
			if n%4 == 1 {
				dx1 = s[0]
				i = 1
			}
			for ; i+4 <= n; i += 4 {
				t.curveTo(dx1, s[i], s[i+1], s[i+2], 0, s[i+3])
				dx1 = 0
			}
			t.sp = 0
		case 27: // hhcurveto
			i := 0
			dy1 := 0.0
			if n%4 == 1 {
				dy1 = s[0]
				i = 1
			}
			for ; i+4 <= n; i += 4 {
				t.curveTo(s[i], dy1, s[i+1], s[i+2], s[i+3], 0)
				dy1 = 0
			}
			t.sp = 0
		case 30, 31: // vhcurveto, hvcurveto
			horiz := b == 31
			i := 0
			for ; i+4 <= n; i += 4 {
				last := 0.0
				if n-i == 5 {
					last = s[i+4]
				}
				if horiz {
					t.curveTo(s[i], 0, s[i+1], s[i+2], last, s[i+3])
				} else {
					t.curveTo(0, s[i], s[i+1], s[i+2], s[i+3], last)
				}
				horiz = !horiz
			}
			t.sp = 0
		case 10, 29: // callsubr, callgsubr
			if n < 1 {
				break
			}
			idx := int(s[n-1])
			t.sp--
			var sub index
			if b == 10 {
				sub = t.pd.subrs
			} else {
				sub = t.f.gsubrs
			}
			idx += bias(sub.count())
			if body := sub.get(idx); body != nil && len(frames) <= maxCallDepth {
				frames = append(frames, frame{code: body})
			}
		case 11: // return
			frames = frames[:len(frames)-1]
		case 14: // endchar
			t.checkWidth(n == 1 || n == 5)
			s = t.stack[:t.sp]
			if len(s) >= 4 && !t.seac {
				t.seacChar(s[len(s)-4], s[len(s)-3], int(s[len(s)-2]), int(s[len(s)-1]))
			}
			t.closePath()
			t.done = true
		case 12:
			if fr.pos >= len(fr.code) {
				return
			}
			e := fr.code[fr.pos]
			fr.pos++
			t.escape(e)
		default:
			t.sp = 0
		}
	}
}

// seacChar is the deprecated endchar form that composes an accented
// character from two standard-encoding glyphs (5177 appendix C).
func (t *t2) seacChar(adx, ady float64, bchar, achar int) {
	t.closePath()
	for i, ch := range [2]int{bchar, achar} {
		name := ""
		if ch >= 0 && ch < 256 {
			name = fontdata.StandardEncoding[ch]
		}
		gid, ok := t.f.GIDByName(name)
		if !ok {
			continue
		}
		sub := &t2{f: t.f, pd: t.pd, seac: true, ops: t.ops}
		if i == 1 {
			sub.x, sub.y = adx, ady
		}
		sub.run(t.f.charStr.get(gid))
		sub.closePath()
		t.ops = sub.ops
		t.path.Verbs = append(t.path.Verbs, sub.path.Verbs...)
		t.path.Points = append(t.path.Points, sub.path.Points...)
	}
}

func (t *t2) escape(e byte) {
	s := t.stack[:t.sp]
	n := len(s)
	pop2 := func() (float64, float64, bool) {
		if n < 2 {
			return 0, 0, false
		}
		a, b := s[n-2], s[n-1]
		t.sp -= 2
		return a, b, true
	}
	switch e {
	case 34: // hflex
		if n >= 7 {
			t.curveTo(s[0], 0, s[1], s[2], s[3], 0)
			t.curveTo(s[4], 0, s[5], -s[2], s[6], 0)
		}
		t.sp = 0
	case 35: // flex
		if n >= 12 {
			t.curveTo(s[0], s[1], s[2], s[3], s[4], s[5])
			t.curveTo(s[6], s[7], s[8], s[9], s[10], s[11])
		}
		t.sp = 0
	case 36: // hflex1
		if n >= 9 {
			t.curveTo(s[0], s[1], s[2], s[3], s[4], 0)
			t.curveTo(s[5], 0, s[6], s[7], s[8], -(s[1] + s[3] + s[7]))
		}
		t.sp = 0
	case 37: // flex1
		if n >= 11 {
			dx := s[0] + s[2] + s[4] + s[6] + s[8]
			dy := s[1] + s[3] + s[5] + s[7] + s[9]
			t.curveTo(s[0], s[1], s[2], s[3], s[4], s[5])
			if math.Abs(dx) > math.Abs(dy) {
				t.curveTo(s[6], s[7], s[8], s[9], s[10], -dy)
			} else {
				t.curveTo(s[6], s[7], s[8], s[9], -dx, s[10])
			}
		}
		t.sp = 0
	case 3: // and
		if a, b, ok := pop2(); ok {
			t.push(b2f(a != 0 && b != 0))
		}
	case 4: // or
		if a, b, ok := pop2(); ok {
			t.push(b2f(a != 0 || b != 0))
		}
	case 5: // not
		if n >= 1 {
			s[n-1] = b2f(s[n-1] == 0)
		}
	case 9: // abs
		if n >= 1 {
			s[n-1] = math.Abs(s[n-1])
		}
	case 10: // add
		if a, b, ok := pop2(); ok {
			t.push(a + b)
		}
	case 11: // sub
		if a, b, ok := pop2(); ok {
			t.push(a - b)
		}
	case 12: // div
		if a, b, ok := pop2(); ok {
			if b != 0 {
				t.push(a / b)
			} else {
				t.push(0)
			}
		}
	case 14: // neg
		if n >= 1 {
			s[n-1] = -s[n-1]
		}
	case 15: // eq
		if a, b, ok := pop2(); ok {
			t.push(b2f(a == b))
		}
	case 18: // drop
		if n >= 1 {
			t.sp--
		}
	case 20: // put
		if a, b, ok := pop2(); ok && b >= 0 && int(b) < len(t.transient) {
			t.transient[int(b)] = a
		}
	case 21: // get
		if n >= 1 {
			i := int(s[n-1])
			if i >= 0 && i < len(t.transient) {
				s[n-1] = t.transient[i]
			} else {
				s[n-1] = 0
			}
		}
	case 22: // ifelse
		if n >= 4 {
			v := s[n-4]
			if s[n-2] > s[n-1] {
				v = s[n-3]
			}
			t.sp -= 3
			s[n-4] = v
		}
	case 23: // random
		t.push(0.5)
	case 24: // mul
		if a, b, ok := pop2(); ok {
			t.push(a * b)
		}
	case 26: // sqrt
		if n >= 1 {
			s[n-1] = math.Sqrt(math.Abs(s[n-1]))
		}
	case 27: // dup
		if n >= 1 {
			t.push(s[n-1])
		}
	case 28: // exch
		if n >= 2 {
			s[n-1], s[n-2] = s[n-2], s[n-1]
		}
	case 29: // index
		if n >= 1 {
			i := int(s[n-1])
			if i < 0 {
				i = 0
			}
			if n-2-i >= 0 {
				s[n-1] = s[n-2-i]
			}
		}
	case 30: // roll
		if a, b, ok := pop2(); ok {
			cnt, sh := int(a), int(b)
			if cnt > 0 && cnt <= t.sp {
				seg := t.stack[t.sp-cnt : t.sp]
				sh = ((sh % cnt) + cnt) % cnt
				tmp := make([]float64, cnt)
				for i := range seg {
					tmp[(i+sh)%cnt] = seg[i]
				}
				copy(seg, tmp)
			}
		}
	default: // dotsection and the undefined
		t.sp = 0
	}
}

func b2f(b bool) float64 {
	if b {
		return 1
	}
	return 0
}
