package onepdf

import (
	"math"
	"sync"

	"recursiveai.org/go/onepdf/device"
)

func (in *interp) textOperator(s *stream, op string) {
	g := &in.gs
	switch op {
	case "Tc":
		if v, ok := s.nums(1); ok {
			g.tc = v[0]
		}
	case "Tw":
		if v, ok := s.nums(1); ok {
			g.tw = v[0]
		}
	case "Tz":
		if v, ok := s.nums(1); ok {
			g.th = v[0] / 100
		}
	case "TL":
		if v, ok := s.nums(1); ok {
			g.tl = v[0]
		}
	case "Ts":
		if v, ok := s.nums(1); ok {
			g.rise = v[0]
		}
	case "Tr":
		if v, ok := s.nums(1); ok && v[0] >= 0 && v[0] <= 7 {
			g.mode = device.RenderMode(v[0])
		}
	case "Tf":
		if len(s.ops) < 2 {
			return
		}
		n, ok := s.name(len(s.ops) - 2)
		sz := s.ops[len(s.ops)-1]
		if !ok || sz.kind != opNum || math.IsNaN(sz.f) || math.IsInf(sz.f, 0) {
			return
		}
		fd := s.res.Dict("Font").Dict(n)
		if fd == nil {
			in.warn("font %q not found", n)
			g.font = nil
		} else {
			g.font = in.fontFor(fd, n)
		}
		g.size = sz.f
	case "Td":
		if v, ok := s.nums(2); ok {
			in.moveText(s, v[0], v[1])
		}
	case "TD":
		if v, ok := s.nums(2); ok {
			g.tl = -v[1]
			in.moveText(s, v[0], v[1])
		}
	case "Tm":
		if v, ok := s.nums(6); ok {
			s.tm = device.Matrix{A: v[0], B: v[1], C: v[2], D: v[3], E: v[4], F: v[5]}
			s.tlm = s.tm
		}
	case "T*":
		in.moveText(s, 0, -g.tl)
	case "Tj":
		if len(s.ops) > 0 && s.ops[len(s.ops)-1].kind == opStr {
			in.showString(s, s.ops[len(s.ops)-1].b)
		}
	case "'":
		if len(s.ops) > 0 && s.ops[len(s.ops)-1].kind == opStr {
			in.moveText(s, 0, -g.tl)
			in.showString(s, s.ops[len(s.ops)-1].b)
		}
	case "\"":
		if len(s.ops) >= 3 && s.ops[len(s.ops)-1].kind == opStr {
			aw, ac := s.ops[len(s.ops)-3], s.ops[len(s.ops)-2]
			if aw.kind == opNum && ac.kind == opNum {
				g.tw, g.tc = aw.f, ac.f
			}
			in.moveText(s, 0, -g.tl)
			in.showString(s, s.ops[len(s.ops)-1].b)
		}
	case "TJ":
		if len(s.ops) == 0 || s.ops[len(s.ops)-1].kind != opObj {
			return
		}
		arr, _ := s.ops[len(s.ops)-1].obj.(*Array)
		if arr == nil {
			return
		}
		vertical := g.font != nil && g.font.tf.vertical()
		for i := 0; i < arr.Len(); i++ {
			switch v := arr.Get(i).(type) {
			case String:
				// One buffer serves every string; showString copies the codes of a
				// run it keeps.
				in.strBuf = append(in.strBuf[:0], v...)
				in.showString(s, in.strBuf)
			case Int, Real:
				n := toReal(v, 0)
				if math.IsNaN(n) || math.IsInf(n, 0) {
					continue
				}
				if vertical {
					s.tm = device.Translate(0, -float64(n/1000)*g.size).Mul(s.tm)
				} else {
					s.tm = device.Translate(-float64(n/1000)*g.size*g.th, 0).Mul(s.tm)
				}
			}
		}
	}
}

func (in *interp) moveText(s *stream, tx, ty float64) {
	s.tlm = device.Translate(tx, ty).Mul(s.tlm)
	s.tm = s.tlm
}

// endText closes a text object: glyphs shown in clipping modes become one
// clip (ISO 32000-2 9.3.6).
func (in *interp) endText(s *stream) {
	s.inText = false
	if len(s.textClip) > 0 {
		in.dev.ClipText(s.textClip, &in.gs.st)
		in.clipDepth++
		s.textClip = nil
	}
}

// showString shows one string with the current font and text state.
func (in *interp) showString(s *stream, b []byte) {
	g := &in.gs
	fe := g.font
	if fe == nil || len(b) == 0 {
		return
	}
	tf := fe.tf
	vert := tf.vertical()
	// The glyph budget is spent before the glyphs are built, so one string of
	// millions of characters never allocates them (ISO 32000-2 9.4.3 has no
	// bound; real pages show far fewer).
	if in.maxGlyphs > 0 && in.glyphs >= in.maxGlyphs {
		in.err = limitErr("glyphs per page", int64(in.maxGlyphs))
		return
	}
	cut := false
	if room := in.maxGlyphs - in.glyphs; in.maxGlyphs > 0 && len(b) > room {
		b, cut = b[:room], true
	}
	in.glyphs += len(b)
	// A run is valid only for the ShowText call (see device.Device), so one run
	// and one glyph buffer serve every string of the page. Clipping modes keep
	// their runs until the text object ends, and Type 3 glyph procedures run
	// nested strings while the run is still being read; both get their own.
	var run *device.GlyphRun
	var buf []device.Glyph
	if g.mode.Clips() || fe.type3 {
		run = &device.GlyphRun{}
		buf = make([]device.Glyph, 0, len(b))
		b = append([]byte(nil), b...) // the caller may reuse its buffer
	} else {
		run = &in.runBuf
		if cap(in.glyphBuf) < len(b) {
			in.glyphBuf = interpGlyphBuffer(in.glyphBuf, len(b))
		}
		buf = in.glyphBuf[:0]
	}
	*run = device.GlyphRun{
		Font: fe.dev, Size: g.size, Mode: g.mode,
		CharSpacing: g.tc, WordSpacing: g.tw, HScale: g.th, Rise: g.rise,
		Matrix: s.tm, Vertical: vert, Codes: b, Glyphs: buf,
	}
	var x, y float64
	if sf, ok := tf.(*simpleFont); ok && in.cfg.fontShown == nil {
		// One-byte codes, horizontal writing: the common case runs without the
		// interface calls and copies, with the same arithmetic as the loop below.
		run.Glyphs = run.Glyphs[:len(b)]
		for i, code := range b {
			c := uint32(code)
			e := sf.entry(c)
			w0 := e.w
			if w := sf.width(c); w >= 0 {
				w0 = w / 1000
			}
			gl := &run.Glyphs[i]
			*gl = e.g
			gl.Code = c
			gl.Width = w0
			if !in.cfg.outlines {
				gl.Outline = nil
			}
			gl.X, gl.Y = x, y
			dx := float64(w0*g.size) + g.tc
			if c == 32 {
				dx += g.tw
			}
			x += float64(dx * g.th)
		}
		b = nil // the loop below has nothing left to read
	}
	for i := 0; i < len(b); {
		code, n := tf.nextCode(b[i:])
		if n < 1 {
			n = 1
		}
		i += n
		if in.cfg.fontShown != nil {
			in.cfg.fontShown(fe.dict, code, run)
		}
		w0, w1 := tf.advance(code)
		gl := tf.glyph(code)
		gl.Code = code
		gl.Width = w0
		if !in.cfg.outlines {
			gl.Outline = nil
		}
		space := tf.isWordSpace(code, n)
		if vert {
			vx, vy := tf.verticalOrigin(code)
			gl.VX, gl.VY, gl.W1 = vx, vy, w1
			gl.X = x - float64(vx*g.size*g.th)
			gl.Y = y - float64(vy*g.size)
			dy := float64(w1*g.size) + g.tc
			if space {
				dy += g.tw
			}
			y += dy
		} else {
			gl.X, gl.Y = x, y
			dx := float64(w0*g.size) + g.tc
			if space {
				dx += g.tw
			}
			x += float64(dx * g.th)
		}
		run.Glyphs = append(run.Glyphs, gl)
	}
	run.AdvX, run.AdvY = x, y
	if run == &in.runBuf {
		in.glyphBuf = run.Glyphs[:0]
	}
	if in.hidden == 0 && in.spendCall() {
		in.dev.ShowText(run, &g.st)
	}
	if g.mode.Clips() {
		s.textClip = append(s.textClip, run)
	}
	if fe.type3 && g.mode != device.TextInvisible && in.hidden == 0 && in.cfg.outlines {
		in.type3Glyphs(s, fe, run)
	}
	s.tm = device.Translate(x, y).Mul(s.tm)
	if cut && in.err == nil {
		// The run's glyphs up to the budget were delivered.
		in.err = limitErr("glyphs per page", int64(in.maxGlyphs))
	}
}

// type3Glyphs runs the glyph procedures of a Type 3 run (ISO 32000-2 9.6.5).
func (in *interp) type3Glyphs(s *stream, fe *fontEntry, run *device.GlyphRun) {
	saved := in.gs
	ctm := saved.st.CTM
	for i := range run.Glyphs {
		if in.err != nil {
			break
		}
		gl := &run.Glyphs[i]
		proc, fm, res, ok := fe.tf.type3(gl.Code)
		if !ok || proc == nil {
			continue
		}
		if in.depth >= in.maxRec || in.active[proc] {
			in.warn("Type 3 glyph procedure is too deep or calls itself")
			continue
		}
		data, err := proc.Decode()
		if err != nil && len(data) == 0 {
			continue
		}
		in.active[proc] = true
		in.depth++
		in.gs = saved
		in.gs.st.CTM = fm.Mul(run.GlyphMatrix(i, ctm))
		if res == nil {
			res = s.res
		}
		in.dev.BeginType3Glyph(&device.Type3Glyph{
			Font: fe.dev, Code: int(gl.Code), Name: type3GlyphName(fe.dict, gl.Code),
			Advance: gl.Width, Unicode: gl.Unicode,
		}, &in.gs.st)
		in.src = streamSrc{kind: srcType3, stm: proc}
		in.runStream(data, res, false)
		in.dev.EndType3Glyph()
		in.depth--
		delete(in.active, proc)
	}
	in.gs = saved
}

// interpGlyphPool keeps glyph buffers between pages, so a document read page
// after page does not grow a new one for every page.
var interpGlyphPool sync.Pool

// interpGlyphBuffer returns a buffer with room for n glyphs, taking the pooled
// one when it is large enough and handing the too-small old one back.
func interpGlyphBuffer(old []device.Glyph, n int) []device.Glyph {
	if cap(old) > 0 {
		interpGlyphPool.Put(&old)
	}
	if p, ok := interpGlyphPool.Get().(*[]device.Glyph); ok && cap(*p) >= n {
		return (*p)[:0]
	}
	// Grow in steps so a page of short strings settles after a few runs.
	return make([]device.Glyph, 0, max(n, 512))
}

// releaseGlyphBuffer returns the page's glyph buffer to the pool.
func (in *interp) releaseGlyphBuffer() {
	if c := cap(in.glyphBuf); c > 0 && c <= 1<<16 {
		clear(in.glyphBuf[:c])
		b := in.glyphBuf[:0]
		in.glyphBuf = nil
		interpGlyphPool.Put(&b)
	}
}
