package truetype

import "errors"

// A budgeted TrueType instruction interpreter (OpenType specification,
// "TrueType instruction set"), run at one pixel per font unit so that
// rounding to the grid moves a point by at most one unit. It exists only for
// the few fonts whose composite glyphs are placed by their own programs.

var errHint = errors.New("truetype: glyph program failed")

const (
	hintMaxProgramOps = 1 << 20
	hintMaxGlyphOps   = 1 << 18
	hintMaxCallDepth  = 32
	hintMaxPoints     = 1 << 14
	hintMaxFuncs      = 1 << 12
)

type zone struct {
	x, y, ox, oy []int32
	touch        []uint8
}

func newZone(n int) *zone {
	return &zone{make([]int32, n), make([]int32, n), make([]int32, n), make([]int32, n), make([]uint8, n)}
}

type fn struct {
	prog       []byte
	start, end int
}

type hinter struct {
	f        *Font
	stack    []int64
	maxStack int
	storage  []int64
	cvt      []int64
	funcs    map[int]fn
	twilight *zone
	glyph    *zone
	ready    bool
	budget   int // instructions left for the glyph being hinted

	// graphics state
	rp        [3]int
	zp        [3]int // zone pointers: zp0, zp1, zp2
	pvx, pvy  int64
	fvx, fvy  int64
	dvx, dvy  int64
	loop      int
	minDist   int64
	cvtCut    int64
	swCut     int64
	sw        int64
	roundMode int // 0 grid,1 half,2 double,3 down,4 up,5 off
	autoFlip  bool
	ends      []int
	npts      int
}

func (f *Font) hintGlyph(gid int) (*outline, error) {
	h, err := f.hinterInit()
	if err != nil {
		return nil, err
	}
	h.budget = hintMaxProgramOps
	l := &loader{f: f}
	var firstErr error
	l.run = func(o *outline, composite bool, g int) error {
		if err := h.runGlyph(o, g); err != nil {
			if firstErr == nil {
				firstErr = err
			}
			if err == errBudget {
				return err
			}
		}
		return nil
	}
	o, err := l.load(gid, 0)
	if err != nil {
		return nil, err
	}
	if firstErr != nil && !f.warned {
		f.warned = true
		if f.Warn != nil {
			f.Warn("glyph program failed; the glyph keeps its plain outline: " + firstErr.Error())
		}
	}
	if firstErr == errBudget {
		return nil, firstErr
	}
	return o, nil
}

var errBudget = errors.New("truetype: instruction budget spent")

func (f *Font) hinterInit() (*hinter, error) {
	if f.hinter != nil {
		if !f.hinter.ready {
			return nil, errHint
		}
		return f.hinter, nil
	}
	h := &hinter{f: f, funcs: map[int]fn{}}
	f.hinter = h
	maxp := f.tab("maxp")
	h.maxStack = 256
	nStore, nTwi := 64, 64
	if len(maxp) >= 32 {
		h.maxStack = min(max(be16(maxp, 24)+32, 64), 1<<14)
		nStore = min(be16(maxp, 18), 1<<14)
		nTwi = min(be16(maxp, 16)+4, 1<<14)
		if nFn := be16(maxp, 20); nFn > hintMaxFuncs {
			return nil, errHint
		}
	}
	h.storage = make([]int64, nStore)
	h.twilight = newZone(nTwi)
	cv := f.tab("cvt ")
	for i := 0; i+2 <= len(cv) && i < 1<<16; i += 2 {
		h.cvt = append(h.cvt, int64(be16s(cv, i))*64)
	}
	h.budget = hintMaxProgramOps
	h.defaults()
	h.glyph = newZone(4)
	if fp := f.tab("fpgm"); len(fp) > 0 {
		if err := h.exec(fp, false); err != nil {
			return nil, err
		}
	}
	h.budget = hintMaxProgramOps
	h.defaults()
	if pr := f.tab("prep"); len(pr) > 0 {
		if err := h.exec(pr, false); err != nil {
			return nil, err
		}
	}
	h.ready = true
	return h, nil
}

func (h *hinter) defaults() {
	h.rp = [3]int{}
	h.zp = [3]int{1, 1, 1}
	h.pvx, h.pvy, h.fvx, h.fvy, h.dvx, h.dvy = 0x4000, 0, 0x4000, 0, 0x4000, 0
	h.loop = 1
	h.minDist = 64
	h.cvtCut = 68
	h.swCut = 0
	h.sw = 0
	h.roundMode = 0
	h.autoFlip = true
	h.stack = h.stack[:0]
}

func (h *hinter) zoneOf(i int) *zone {
	if h.zp[i] == 0 {
		return h.twilight
	}
	return h.glyph
}

// runGlyph executes the program of a glyph on its points (already in 26.6 pixels).
func (h *hinter) runGlyph(o *outline, gid int) error {
	if len(o.pts) > hintMaxPoints {
		return errHint
	}
	n := len(o.pts)
	z := newZone(n + 4)
	for i, p := range o.pts {
		z.x[i], z.y[i], z.ox[i], z.oy[i] = p.x, p.y, p.x, p.y
	}
	// Phantom points: the origin and advance (ISO/OpenType glyf "phantom points").
	adv := int32(0)
	if hm := h.f.tab("hmtx"); h.f.numHMetrics > 0 {
		i := min(gid, h.f.numHMetrics-1)
		adv = int32(be16(hm, i*4)) * 64
	}
	xmin := int32(0)
	if d := h.f.glyphData(gid); len(d) >= 10 {
		xmin = int32(be16s(d, 2)) * 64
	}
	lsb := xmin
	if hm := h.f.tab("hmtx"); h.f.numHMetrics > 0 {
		if gid < h.f.numHMetrics {
			lsb = int32(be16s(hm, gid*4+2)) * 64
		} else if off := h.f.numHMetrics*4 + (gid-h.f.numHMetrics)*2; off+2 <= len(hm) {
			lsb = int32(be16s(hm, off)) * 64
		}
	}
	p1 := xmin - lsb
	z.x[n], z.ox[n] = p1, p1
	z.x[n+1], z.ox[n+1] = p1+adv, p1+adv
	save := append([]int32(nil), z.x...)
	saveY := append([]int32(nil), z.y...)
	h.defaults()
	h.glyph = z
	h.ends = o.ends
	h.npts = n
	if err := h.exec(o.instr, true); err != nil {
		if err == errBudget {
			return err
		}
		return err // the caller keeps the unhinted points
	}
	_ = save
	_ = saveY
	for i := 0; i < n; i++ {
		o.pts[i].x, o.pts[i].y = z.x[i], z.y[i]
	}
	return nil
}

func (h *hinter) push(v int64) error {
	if len(h.stack) >= h.maxStack {
		return errHint
	}
	h.stack = append(h.stack, v)
	return nil
}

func (h *hinter) pop() (int64, error) {
	n := len(h.stack)
	if n == 0 {
		return 0, errHint
	}
	v := h.stack[n-1]
	h.stack = h.stack[:n-1]
	return v, nil
}

func (h *hinter) popN(n int) ([]int64, error) {
	if len(h.stack) < n {
		return nil, errHint
	}
	s := h.stack[len(h.stack)-n:]
	h.stack = h.stack[:len(h.stack)-n]
	return s, nil
}

func (h *hinter) project(dx, dy int64) int64  { return (dx*h.pvx + dy*h.pvy) >> 14 }
func (h *hinter) dproject(dx, dy int64) int64 { return (dx*h.dvx + dy*h.dvy) >> 14 }

// moveAlong moves point p of zone z by d along the projection vector, in the freedom direction.
func (h *hinter) move(z *zone, p int, d int64, touch bool) {
	dot := (h.fvx*h.pvx + h.fvy*h.pvy) >> 14
	if dot == 0 {
		return
	}
	if h.fvx != 0 {
		z.x[p] += int32(d * h.fvx / dot)
		if touch {
			z.touch[p] |= 1
		}
	}
	if h.fvy != 0 {
		z.y[p] += int32(d * h.fvy / dot)
		if touch {
			z.touch[p] |= 2
		}
	}
}

func (h *hinter) round(v int64) int64 {
	switch h.roundMode {
	case 1: // half grid
		if v >= 0 {
			return (v &^ 63) + 32
		}
		return -((-v)&^63 + 32)
	case 2: // double grid
		if v >= 0 {
			return (v + 16) &^ 31
		}
		return -((-v + 16) &^ 31)
	case 3: // down to grid
		if v >= 0 {
			return v &^ 63
		}
		return -((-v) &^ 63)
	case 4: // up to grid
		if v >= 0 {
			return (v + 63) &^ 63
		}
		return -((-v + 63) &^ 63)
	case 5:
		return v
	}
	if v >= 0 {
		return (v + 32) &^ 63
	}
	return -((-v + 32) &^ 63)
}

func (h *hinter) ptOK(z *zone, p int64) (int, bool) {
	return int(p), p >= 0 && int(p) < len(z.x)
}

// exec runs a program with an explicit call stack.
func (h *hinter) exec(prog []byte, glyphMode bool) error {
	type frame struct {
		prog  []byte
		pc    int
		loops int
		fnEnd int
	}
	frames := []frame{{prog: prog, loops: 1}}
	h.stack = h.stack[:0]
	count := 0
	skipTo := func(fr *frame, stopElse bool) error {
		depth := 1
		for fr.pc < len(fr.prog) {
			op := fr.prog[fr.pc]
			n := instrLen(fr.prog, fr.pc)
			fr.pc += n
			switch op {
			case 0x58:
				depth++
			case 0x1B:
				if depth == 1 && stopElse {
					return nil
				}
			case 0x59:
				depth--
				if depth == 0 {
					return nil
				}
			}
		}
		return errHint
	}
	for len(frames) > 0 {
		fr := &frames[len(frames)-1]
		if fr.pc >= len(fr.prog) {
			if len(frames) > 1 {
				return errHint // ran off the end of a function
			}
			return nil
		}
		count++
		h.budget--
		if h.budget < 0 {
			return errBudget
		}
		if glyphMode && count > hintMaxGlyphOps {
			return errHint
		}
		op := fr.prog[fr.pc]
		ln := instrLen(fr.prog, fr.pc)
		if fr.pc+ln > len(fr.prog) {
			return errHint
		}
		data := fr.prog[fr.pc+1 : fr.pc+ln]
		fr.pc += ln
		var err error
		switch {
		case op == 0x40: // NPUSHB
			for _, b := range data[1:] {
				if err = h.push(int64(b)); err != nil {
					return err
				}
			}
		case op == 0x41: // NPUSHW
			for i := 1; i+1 < len(data); i += 2 {
				if err = h.push(int64(int16(uint16(data[i])<<8 | uint16(data[i+1])))); err != nil {
					return err
				}
			}
		case op >= 0xB0 && op <= 0xB7:
			for _, b := range data {
				if err = h.push(int64(b)); err != nil {
					return err
				}
			}
		case op >= 0xB8 && op <= 0xBF:
			for i := 0; i+1 < len(data); i += 2 {
				if err = h.push(int64(int16(uint16(data[i])<<8 | uint16(data[i+1])))); err != nil {
					return err
				}
			}
		case op == 0x58: // IF
			c, e := h.pop()
			if e != nil {
				return e
			}
			if c == 0 {
				if err = skipTo(fr, true); err != nil {
					return err
				}
			}
		case op == 0x1B: // ELSE reached while executing the true branch
			if err = skipTo(fr, false); err != nil {
				return err
			}
		case op == 0x59: // EIF
		case op == 0x1C: // JMPR
			o, e := h.pop()
			if e != nil {
				return e
			}
			np := int64(fr.pc-1) + o
			if np < 0 || np > int64(len(fr.prog)) {
				return errHint
			}
			fr.pc = int(np)
		case op == 0x78 || op == 0x79: // JROT, JROF
			v, e := h.popN(2)
			if e != nil {
				return e
			}
			if (v[1] != 0) == (op == 0x78) {
				np := int64(fr.pc-1) + v[0]
				if np < 0 || np > int64(len(fr.prog)) {
					return errHint
				}
				fr.pc = int(np)
			}
		case op == 0x2C: // FDEF
			id, e := h.pop()
			if e != nil || id < 0 || id > hintMaxFuncs {
				return errHint
			}
			start := fr.pc
			for fr.pc < len(fr.prog) {
				o := fr.prog[fr.pc]
				fr.pc += instrLen(fr.prog, fr.pc)
				if o == 0x2D {
					h.funcs[int(id)] = fn{fr.prog, start, fr.pc - 1}
					break
				}
				if o == 0x2C || o == 0x89 {
					return errHint
				}
			}
		case op == 0x89: // IDEF: instruction definitions are not supported; skip the body
			if _, e := h.pop(); e != nil {
				return e
			}
			for fr.pc < len(fr.prog) {
				o := fr.prog[fr.pc]
				fr.pc += instrLen(fr.prog, fr.pc)
				if o == 0x2D {
					break
				}
			}
		case op == 0x2D: // ENDF
			fr.loops--
			if fr.loops > 0 {
				fr.pc = fr.fnEnd
				continue
			}
			frames = frames[:len(frames)-1]
		case op == 0x2B || op == 0x2A: // CALL, LOOPCALL
			id, e := h.pop()
			if e != nil {
				return e
			}
			times := int64(1)
			if op == 0x2A {
				if times, e = h.pop(); e != nil {
					return e
				}
			}
			f, ok := h.funcs[int(id)]
			if !ok {
				return errHint
			}
			if times <= 0 {
				continue
			}
			if len(frames) >= hintMaxCallDepth {
				return errHint
			}
			if times > hintMaxProgramOps {
				return errBudget
			}
			frames = append(frames, frame{prog: f.prog[:f.end+1], pc: f.start, loops: int(times), fnEnd: f.start})
		default:
			if err = h.step(op, data); err != nil {
				return err
			}
		}
	}
	return nil
}

// instrLen is the byte length of the instruction at pc, operands included.
func instrLen(p []byte, pc int) int {
	op := p[pc]
	switch {
	case op == 0x40:
		if pc+1 >= len(p) {
			return 1
		}
		return 2 + int(p[pc+1])
	case op == 0x41:
		if pc+1 >= len(p) {
			return 1
		}
		return 2 + 2*int(p[pc+1])
	case op >= 0xB0 && op <= 0xB7:
		return 1 + int(op-0xB0) + 1
	case op >= 0xB8 && op <= 0xBF:
		return 1 + 2*(int(op-0xB8)+1)
	}
	return 1
}
