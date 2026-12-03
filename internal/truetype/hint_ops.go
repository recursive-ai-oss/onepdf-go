package truetype

func b2i(b bool) int64 {
	if b {
		return 1
	}
	return 0
}

func isqrt64(v int64) int64 {
	if v <= 0 {
		return 0
	}
	x := v
	y := (x + 1) / 2
	for y < x {
		x = y
		y = (x + v/x) / 2
	}
	return x
}

// vecTo sets (x, y) to the unit vector from p2 to p1 as 2.14 numbers.
func unit(dx, dy int64) (int64, int64) {
	l := isqrt64(dx*dx + dy*dy)
	if l == 0 {
		return 0x4000, 0
	}
	return dx * 0x4000 / l, dy * 0x4000 / l
}

// step runs one instruction that needs no control flow.
func (h *hinter) step(op byte, _ []byte) error {
	switch {
	case op <= 0x01: // SVTCA
		h.setAxis(op == 0, true, true, true)
	case op <= 0x03: // SPVTCA
		h.setAxis(op == 2, true, false, true)
	case op <= 0x05: // SFVTCA
		h.setAxis(op == 4, false, true, false)
	case op == 0x06 || op == 0x07 || op == 0x08 || op == 0x09: // SPVTL, SFVTL
		v, err := h.popN(2)
		if err != nil {
			return err
		}
		z1, z2 := h.zoneOf(2), h.zoneOf(1)
		a, ok1 := h.ptOK(z1, v[1])
		b, ok2 := h.ptOK(z2, v[0])
		if !ok1 || !ok2 {
			return errHint
		}
		dx, dy := int64(z1.x[a]-z2.x[b]), int64(z1.y[a]-z2.y[b])
		if op&1 == 1 {
			dx, dy = -dy, dx
		}
		ux, uy := unit(dx, dy)
		if op <= 0x07 {
			h.pvx, h.pvy, h.dvx, h.dvy = ux, uy, ux, uy
		} else {
			h.fvx, h.fvy = ux, uy
		}
	case op == 0x0A || op == 0x0B: // SPVFS, SFVFS
		v, err := h.popN(2)
		if err != nil {
			return err
		}
		x, y := int64(int16(v[0])), int64(int16(v[1]))
		ux, uy := unit(x, y)
		if x == 0 && y == 0 {
			ux, uy = 0x4000, 0
		}
		if op == 0x0A {
			h.pvx, h.pvy, h.dvx, h.dvy = ux, uy, ux, uy
		} else {
			h.fvx, h.fvy = ux, uy
		}
	case op == 0x0C:
		return h.pushAll(h.pvx, h.pvy)
	case op == 0x0D:
		return h.pushAll(h.fvx, h.fvy)
	case op == 0x0E: // SFVTPV
		h.fvx, h.fvy = h.pvx, h.pvy
	case op == 0x0F: // ISECT
		v, err := h.popN(5)
		if err != nil {
			return err
		}
		z0, z1 := h.zoneOf(2), h.zoneOf(1)
		z0b := h.zoneOf(0)
		p, ok := h.ptOK(z0, v[0])
		a0, ok1 := h.ptOK(z1, v[1])
		a1, ok2 := h.ptOK(z1, v[2])
		b0, ok3 := h.ptOK(z0b, v[3])
		b1, ok4 := h.ptOK(z0b, v[4])
		if !(ok && ok1 && ok2 && ok3 && ok4) {
			return errHint
		}
		dax, day := int64(z1.x[a1]-z1.x[a0]), int64(z1.y[a1]-z1.y[a0])
		dbx, dby := int64(z0b.x[b1]-z0b.x[b0]), int64(z0b.y[b1]-z0b.y[b0])
		den := dax*dby - day*dbx
		if den == 0 {
			z0.x[p] = int32((int64(z1.x[a0]) + int64(z1.x[a1]) + int64(z0b.x[b0]) + int64(z0b.x[b1])) / 4)
			z0.y[p] = int32((int64(z1.y[a0]) + int64(z1.y[a1]) + int64(z0b.y[b0]) + int64(z0b.y[b1])) / 4)
		} else {
			t := (int64(z0b.x[b0]-z1.x[a0])*dby - int64(z0b.y[b0]-z1.y[a0])*dbx)
			z0.x[p] = int32(int64(z1.x[a0]) + t*dax/den)
			z0.y[p] = int32(int64(z1.y[a0]) + t*day/den)
		}
		z0.touch[p] = 3
	case op >= 0x10 && op <= 0x12: // SRP0-2
		v, err := h.pop()
		if err != nil {
			return err
		}
		h.rp[op-0x10] = int(v)
	case op >= 0x13 && op <= 0x16: // SZP0, SZP1, SZP2, SZPS
		v, err := h.pop()
		if err != nil || (v != 0 && v != 1) {
			return errHint
		}
		if op == 0x16 {
			h.zp = [3]int{int(v), int(v), int(v)}
		} else {
			h.zp[op-0x13] = int(v)
		}
	case op == 0x17: // SLOOP
		v, err := h.pop()
		if err != nil || v < 0 || v > 1<<14 {
			return errHint
		}
		h.loop = int(v)
	case op == 0x18:
		h.roundMode = 0
	case op == 0x19:
		h.roundMode = 1
	case op == 0x3D:
		h.roundMode = 2
	case op == 0x7C:
		h.roundMode = 4
	case op == 0x7D:
		h.roundMode = 3
	case op == 0x7A:
		h.roundMode = 5
	case op == 0x76 || op == 0x77: // SROUND, S45ROUND
		if _, err := h.pop(); err != nil {
			return err
		}
		h.roundMode = 0
	case op == 0x1A: // SMD
		v, err := h.pop()
		if err != nil {
			return err
		}
		h.minDist = v
	case op == 0x1D: // SCVTCI
		v, err := h.pop()
		if err != nil {
			return err
		}
		h.cvtCut = v
	case op == 0x1E: // SSWCI
		v, err := h.pop()
		if err != nil {
			return err
		}
		h.swCut = v
	case op == 0x1F: // SSW
		v, err := h.pop()
		if err != nil {
			return err
		}
		h.sw = v * 64
	case op == 0x4D:
		h.autoFlip = true
	case op == 0x4E:
		h.autoFlip = false
	case op == 0x7E || op == 0x5E || op == 0x5F || op == 0x85 || op == 0x8D || op == 0x8E: // SANGW SDB SDS SCANCTRL SCANTYPE INSTCTRL
		if op == 0x8E {
			if _, err := h.popN(2); err != nil {
				return err
			}
			return nil
		}
		if _, err := h.pop(); err != nil {
			return err
		}
	case op == 0x7F: // AA
		_, err := h.pop()
		return err
	case op == 0x4F: // DEBUG
		_, err := h.pop()
		return err
	case op == 0x20: // DUP
		v, err := h.pop()
		if err != nil {
			return err
		}
		return h.pushAll(v, v)
	case op == 0x21: // POP
		_, err := h.pop()
		return err
	case op == 0x22:
		h.stack = h.stack[:0]
	case op == 0x23: // SWAP
		v, err := h.popN(2)
		if err != nil {
			return err
		}
		return h.pushAll(v[1], v[0])
	case op == 0x24:
		return h.push(int64(len(h.stack)))
	case op == 0x25: // CINDEX
		i, err := h.pop()
		if err != nil || i < 1 || int(i) > len(h.stack) {
			return errHint
		}
		return h.push(h.stack[len(h.stack)-int(i)])
	case op == 0x26: // MINDEX
		i, err := h.pop()
		if err != nil || i < 1 || int(i) > len(h.stack) {
			return errHint
		}
		k := len(h.stack) - int(i)
		v := h.stack[k]
		copy(h.stack[k:], h.stack[k+1:])
		h.stack[len(h.stack)-1] = v
	case op == 0x8A: // ROLL
		v, err := h.popN(3)
		if err != nil {
			return err
		}
		return h.pushAll(v[1], v[2], v[0])
	case op == 0x27: // ALIGNPTS
		v, err := h.popN(2)
		if err != nil {
			return err
		}
		z1, z0 := h.zoneOf(1), h.zoneOf(0)
		a, ok1 := h.ptOK(z1, v[0])
		b, ok2 := h.ptOK(z0, v[1])
		if !ok1 || !ok2 {
			return errHint
		}
		d := h.project(int64(z0.x[b]-z1.x[a]), int64(z0.y[b]-z1.y[a])) / 2
		h.move(z1, a, d, true)
		h.move(z0, b, -d, true)
	case op == 0x29: // UTP
		p, err := h.pop()
		if err != nil {
			return err
		}
		z := h.zoneOf(0)
		i, ok := h.ptOK(z, p)
		if !ok {
			return errHint
		}
		z.touch[i] = 0
	case op == 0x2E || op == 0x2F: // MDAP
		p, err := h.pop()
		if err != nil {
			return err
		}
		z := h.zoneOf(0)
		i, ok := h.ptOK(z, p)
		if !ok {
			return errHint
		}
		var d int64
		if op == 0x2F {
			cur := h.project(int64(z.x[i]), int64(z.y[i]))
			d = h.round(cur) - cur
		}
		h.move(z, i, d, true)
		h.rp[0], h.rp[1] = i, i
	case op == 0x30 || op == 0x31: // IUP
		h.iup(op == 0x31)
	case op == 0x32 || op == 0x33: // SHP
		return h.shp(op == 0x33, func(z *zone, p int, dx, dy int64) { h.shift(z, p, dx, dy) })
	case op == 0x34 || op == 0x35: // SHC
		c, err := h.pop()
		if err != nil {
			return err
		}
		rz, rp := h.refPoint(op == 0x35)
		dx, dy, ok := h.refShift(rz, rp)
		if !ok {
			return errHint
		}
		z := h.zoneOf(2)
		start := 0
		for ci, e := range h.ends {
			if int64(ci) == c && h.zp[2] == 1 {
				for p := start; p <= e && p < len(z.x); p++ {
					if !(rz == z && p == rp) {
						h.shift(z, p, dx, dy)
					}
				}
			}
			start = e + 1
		}
	case op == 0x36 || op == 0x37: // SHZ
		v, err := h.pop()
		if err != nil {
			return err
		}
		_ = v
		rz, rp := h.refPoint(op == 0x37)
		dx, dy, ok := h.refShift(rz, rp)
		if !ok {
			return errHint
		}
		z := h.zoneOf(2)
		lim := len(z.x)
		if h.zp[2] == 1 {
			lim = h.npts
		}
		for p := 0; p < lim; p++ {
			if !(rz == z && p == rp) {
				h.shift(z, p, dx, dy)
			}
		}
	case op == 0x38: // SHPIX
		d, err := h.pop()
		if err != nil {
			return err
		}
		z := h.zoneOf(2)
		dx := d * h.fvx / 0x4000
		dy := d * h.fvy / 0x4000
		for ; h.loop > 0; h.loop-- {
			p, err := h.pop()
			if err != nil {
				return err
			}
			i, ok := h.ptOK(z, p)
			if !ok {
				return errHint
			}
			h.shift(z, i, dx, dy)
		}
		h.loop = 1
	case op == 0x39: // IP
		return h.ip()
	case op == 0x3A || op == 0x3B: // MSIRP
		v, err := h.popN(2)
		if err != nil {
			return err
		}
		z1, z0 := h.zoneOf(1), h.zoneOf(0)
		p, ok := h.ptOK(z1, v[0])
		r, ok2 := h.ptOK(z0, int64(h.rp[0]))
		if !ok || !ok2 {
			return errHint
		}
		cur := h.project(int64(z1.x[p]-z0.x[r]), int64(z1.y[p]-z0.y[r]))
		h.move(z1, p, v[1]-cur, true)
		h.rp[1], h.rp[2] = h.rp[0], p
		if op == 0x3B {
			h.rp[0] = p
		}
	case op == 0x3C: // ALIGNRP
		z1, z0 := h.zoneOf(1), h.zoneOf(0)
		r, ok := h.ptOK(z0, int64(h.rp[0]))
		if !ok {
			return errHint
		}
		for ; h.loop > 0; h.loop-- {
			p, err := h.pop()
			if err != nil {
				return err
			}
			i, ok := h.ptOK(z1, p)
			if !ok {
				return errHint
			}
			h.move(z1, i, -h.project(int64(z1.x[i]-z0.x[r]), int64(z1.y[i]-z0.y[r])), true)
		}
		h.loop = 1
	case op == 0x3E || op == 0x3F: // MIAP
		v, err := h.popN(2)
		if err != nil {
			return err
		}
		if v[1] < 0 || int(v[1]) >= len(h.cvt) {
			return errHint
		}
		z := h.zoneOf(0)
		i, ok := h.ptOK(z, v[0])
		if !ok {
			return errHint
		}
		d := h.cvt[v[1]]
		if h.zp[0] == 0 {
			z.ox[i], z.oy[i] = int32(d*h.fvx/0x4000), int32(d*h.fvy/0x4000)
			z.x[i], z.y[i] = z.ox[i], z.oy[i]
		}
		cur := h.project(int64(z.x[i]), int64(z.y[i]))
		if op == 0x3F {
			if abs64(d-cur) > h.cvtCut {
				d = cur
			}
			d = h.round(d)
		}
		h.move(z, i, d-cur, true)
		h.rp[0], h.rp[1] = i, i
	case op == 0x42: // WS
		v, err := h.popN(2)
		if err != nil || v[0] < 0 || int(v[0]) >= len(h.storage) {
			return errHint
		}
		h.storage[v[0]] = v[1]
	case op == 0x43: // RS
		i, err := h.pop()
		if err != nil || i < 0 || int(i) >= len(h.storage) {
			return errHint
		}
		return h.push(h.storage[i])
	case op == 0x44 || op == 0x70: // WCVTP, WCVTF
		v, err := h.popN(2)
		if err != nil || v[0] < 0 || int(v[0]) >= len(h.cvt) {
			return errHint
		}
		h.cvt[v[0]] = v[1]
		if op == 0x70 {
			h.cvt[v[0]] = v[1] * 64
		}
	case op == 0x45: // RCVT
		i, err := h.pop()
		if err != nil || i < 0 || int(i) >= len(h.cvt) {
			return errHint
		}
		return h.push(h.cvt[i])
	case op == 0x46 || op == 0x47: // GC
		p, err := h.pop()
		if err != nil {
			return err
		}
		z := h.zoneOf(2)
		i, ok := h.ptOK(z, p)
		if !ok {
			return errHint
		}
		if op == 0x46 {
			return h.push(h.project(int64(z.x[i]), int64(z.y[i])))
		}
		return h.push(h.dproject(int64(z.ox[i]), int64(z.oy[i])))
	case op == 0x48: // SCFS
		v, err := h.popN(2)
		if err != nil {
			return err
		}
		z := h.zoneOf(2)
		i, ok := h.ptOK(z, v[0])
		if !ok {
			return errHint
		}
		h.move(z, i, v[1]-h.project(int64(z.x[i]), int64(z.y[i])), true)
	case op == 0x49 || op == 0x4A: // MD
		v, err := h.popN(2)
		if err != nil {
			return err
		}
		z0, z1 := h.zoneOf(1), h.zoneOf(0)
		a, ok1 := h.ptOK(z0, v[0])
		b, ok2 := h.ptOK(z1, v[1])
		if !ok1 || !ok2 {
			return errHint
		}
		if op == 0x49 {
			return h.push(h.project(int64(z0.x[a]-z1.x[b]), int64(z0.y[a]-z1.y[b])))
		}
		return h.push(h.dproject(int64(z0.ox[a]-z1.ox[b]), int64(z0.oy[a]-z1.oy[b])))
	case op == 0x4B: // MPPEM
		return h.push(int64(h.f.UnitsPerEm))
	case op == 0x4C: // MPS
		return h.push(int64(h.f.UnitsPerEm))
	case op >= 0x50 && op <= 0x55:
		v, err := h.popN(2)
		if err != nil {
			return err
		}
		a, b := v[0], v[1]
		return h.push(b2i([]bool{a < b, a <= b, a > b, a >= b, a == b, a != b}[op-0x50]))
	case op == 0x56 || op == 0x57: // ODD, EVEN
		v, err := h.pop()
		if err != nil {
			return err
		}
		r := h.round(v) / 64
		return h.push(b2i((r&1 == 1) == (op == 0x56)))
	case op == 0x5A || op == 0x5B:
		v, err := h.popN(2)
		if err != nil {
			return err
		}
		if op == 0x5A {
			return h.push(b2i(v[0] != 0 && v[1] != 0))
		}
		return h.push(b2i(v[0] != 0 || v[1] != 0))
	case op == 0x5C:
		v, err := h.pop()
		if err != nil {
			return err
		}
		return h.push(b2i(v == 0))
	case op == 0x5D || op == 0x71 || op == 0x72: // DELTAP
		n, err := h.pop()
		if err != nil || n < 0 || int(n)*2 > len(h.stack) {
			return errHint
		}
		h.stack = h.stack[:len(h.stack)-int(n)*2]
	case op >= 0x73 && op <= 0x75: // DELTAC
		n, err := h.pop()
		if err != nil || n < 0 || int(n)*2 > len(h.stack) {
			return errHint
		}
		h.stack = h.stack[:len(h.stack)-int(n)*2]
	case op >= 0x60 && op <= 0x65 || op == 0x66 || op == 0x67 || op == 0x8B || op == 0x8C:
		return h.arith(op)
	case op >= 0x68 && op <= 0x6B: // ROUND
		v, err := h.pop()
		if err != nil {
			return err
		}
		return h.push(h.round(v))
	case op >= 0x6C && op <= 0x6F: // NROUND
		_, err := h.pop()
		if err != nil {
			return err
		}
		return nil
	case op == 0x80: // FLIPPT
		z := h.zoneOf(0)
		_ = z
		for ; h.loop > 0; h.loop-- {
			if _, err := h.pop(); err != nil {
				return err
			}
		}
		h.loop = 1
	case op == 0x81 || op == 0x82: // FLIPRGON, FLIPRGOFF
		if _, err := h.popN(2); err != nil {
			return err
		}
	case op == 0x86 || op == 0x87: // SDPVTL
		v, err := h.popN(2)
		if err != nil {
			return err
		}
		z1, z2 := h.zoneOf(2), h.zoneOf(1)
		a, ok1 := h.ptOK(z1, v[1])
		b, ok2 := h.ptOK(z2, v[0])
		if !ok1 || !ok2 {
			return errHint
		}
		dx, dy := int64(z1.ox[a]-z2.ox[b]), int64(z1.oy[a]-z2.oy[b])
		if op&1 == 1 {
			dx, dy = -dy, dx
		}
		h.dvx, h.dvy = unit(dx, dy)
		dx, dy = int64(z1.x[a]-z2.x[b]), int64(z1.y[a]-z2.y[b])
		if op&1 == 1 {
			dx, dy = -dy, dx
		}
		h.pvx, h.pvy = unit(dx, dy)
	case op == 0x88: // GETINFO
		sel, err := h.pop()
		if err != nil {
			return err
		}
		var r int64
		if sel&1 != 0 {
			r = 35 // interpreter version 35: movement along both axes
		}
		return h.push(r)
	case op == 0x91: // GETVARIATION is not defined for these fonts
		return errHint
	case op >= 0xC0 && op <= 0xDF:
		return h.mdrp(op)
	case op >= 0xE0:
		return h.mirp(op)
	default:
		return errHint
	}
	return nil
}

func abs64(v int64) int64 {
	if v < 0 {
		return -v
	}
	return v
}

func (h *hinter) pushAll(v ...int64) error {
	for _, x := range v {
		if err := h.push(x); err != nil {
			return err
		}
	}
	return nil
}

func (h *hinter) setAxis(y, pv, fv, dv bool) {
	var x, yy int64 = 0x4000, 0
	if y {
		x, yy = 0, 0x4000
	}
	if pv {
		h.pvx, h.pvy, h.dvx, h.dvy = x, yy, x, yy
	}
	if fv {
		h.fvx, h.fvy = x, yy
	}
}

func (h *hinter) arith(op byte) error {
	switch op {
	case 0x64, 0x65, 0x66, 0x67:
		v, err := h.pop()
		if err != nil {
			return err
		}
		switch op {
		case 0x64:
			v = abs64(v)
		case 0x65:
			v = -v
		case 0x66:
			v = v &^ 63
		case 0x67:
			v = (v + 63) &^ 63
		}
		return h.push(v)
	}
	v, err := h.popN(2)
	if err != nil {
		return err
	}
	a, b := v[0], v[1]
	switch op {
	case 0x60:
		return h.push(a + b)
	case 0x61:
		return h.push(a - b)
	case 0x62:
		if b == 0 {
			return errHint
		}
		return h.push(a * 64 / b)
	case 0x63:
		return h.push(a * b / 64)
	case 0x8B:
		return h.push(max(a, b))
	}
	return h.push(min(a, b))
}

func (h *hinter) shift(z *zone, p int, dx, dy int64) {
	if h.fvx != 0 {
		z.x[p] += int32(dx)
		z.touch[p] |= 1
	}
	if h.fvy != 0 {
		z.y[p] += int32(dy)
		z.touch[p] |= 2
	}
}

// refPoint picks the reference point of SHP, SHC and SHZ: rp1 in zp0 when
// the opcode's low bit is set, else rp2 in zp1.
func (h *hinter) refPoint(useRP1 bool) (*zone, int) {
	if useRP1 {
		return h.zoneOf(0), h.rp[1]
	}
	return h.zoneOf(1), h.rp[2]
}

func (h *hinter) refShift(z *zone, p int) (dx, dy int64, ok bool) {
	if p < 0 || p >= len(z.x) {
		return 0, 0, false
	}
	d := h.project(int64(z.x[p]-z.ox[p]), int64(z.y[p]-z.oy[p]))
	dot := (h.fvx*h.pvx + h.fvy*h.pvy) >> 14
	if dot == 0 {
		return 0, 0, true
	}
	return d * h.fvx / dot, d * h.fvy / dot, true
}

func (h *hinter) shp(useRP1 bool, _ func(*zone, int, int64, int64)) error {
	rz, rp := h.refPoint(useRP1)
	dx, dy, ok := h.refShift(rz, rp)
	if !ok {
		return errHint
	}
	z := h.zoneOf(2)
	for ; h.loop > 0; h.loop-- {
		p, err := h.pop()
		if err != nil {
			return err
		}
		i, ok := h.ptOK(z, p)
		if !ok {
			return errHint
		}
		h.shift(z, i, dx, dy)
	}
	h.loop = 1
	return nil
}

func (h *hinter) ip() error {
	z0, z1, z2 := h.zoneOf(0), h.zoneOf(1), h.zoneOf(2)
	r1, ok1 := h.ptOK(z0, int64(h.rp[1]))
	r2, ok2 := h.ptOK(z1, int64(h.rp[2]))
	if !ok1 || !ok2 {
		return errHint
	}
	oldRange := h.dproject(int64(z1.ox[r2]-z0.ox[r1]), int64(z1.oy[r2]-z0.oy[r1]))
	curRange := h.project(int64(z1.x[r2]-z0.x[r1]), int64(z1.y[r2]-z0.y[r1]))
	for ; h.loop > 0; h.loop-- {
		p, err := h.pop()
		if err != nil {
			return err
		}
		i, ok := h.ptOK(z2, p)
		if !ok {
			return errHint
		}
		oldD := h.dproject(int64(z2.ox[i]-z0.ox[r1]), int64(z2.oy[i]-z0.oy[r1]))
		curD := h.project(int64(z2.x[i]-z0.x[r1]), int64(z2.y[i]-z0.y[r1]))
		var newD int64
		if oldRange != 0 {
			newD = oldD * curRange / oldRange
		} else {
			newD = oldD
		}
		h.move(z2, i, newD-curD, true)
	}
	h.loop = 1
	return nil
}

// iup interpolates untouched points between touched ones, per contour (IUP).
func (h *hinter) iup(xAxis bool) {
	z := h.glyph
	if h.zp[2] == 0 {
		return
	}
	start := 0
	for _, e := range h.ends {
		if e >= h.npts || e < start {
			break
		}
		mask := uint8(2)
		if xAxis {
			mask = 1
		}
		var cur, org []int32
		if xAxis {
			cur, org = z.x, z.ox
		} else {
			cur, org = z.y, z.oy
		}
		first := -1
		for i := start; i <= e; i++ {
			if z.touch[i]&mask != 0 {
				first = i
				break
			}
		}
		if first >= 0 {
			prev := first
			for i := first + 1; i <= e+1; i++ {
				ii := i
				if ii > e {
					ii = first
				}
				if z.touch[ii]&mask == 0 && i <= e {
					continue
				}
				// interpolate (prev, ii) exclusive
				for k := prev + 1; k != ii; k++ {
					if k > e {
						k = start
						if k == ii {
							break
						}
					}
					cur[k] = interp(org[k], org[prev], org[ii], cur[prev], cur[ii])
				}
				prev = ii
			}
		}
		start = e + 1
	}
}

func interp(o, o1, o2, c1, c2 int32) int32 {
	lo, hi := o1, o2
	cl, ch := c1, c2
	if lo > hi {
		lo, hi, cl, ch = hi, lo, ch, cl
	}
	switch {
	case o <= lo:
		return o + (cl - lo)
	case o >= hi:
		return o + (ch - hi)
	case hi == lo:
		return cl
	}
	return int32(int64(cl) + int64(o-lo)*int64(ch-cl)/int64(hi-lo))
}

func (h *hinter) mdrp(op byte) error {
	p, err := h.pop()
	if err != nil {
		return err
	}
	z1, z0 := h.zoneOf(1), h.zoneOf(0)
	i, ok := h.ptOK(z1, p)
	r, ok2 := h.ptOK(z0, int64(h.rp[0]))
	if !ok || !ok2 {
		return errHint
	}
	orgD := h.dproject(int64(z1.ox[i]-z0.ox[r]), int64(z1.oy[i]-z0.oy[r]))
	if abs64(orgD-h.sw) < h.swCut {
		orgD = signed(h.sw, orgD)
	}
	d := orgD
	if op&4 != 0 {
		d = h.round(d)
	}
	if op&8 != 0 {
		d = minDistance(d, h.minDist)
	}
	cur := h.project(int64(z1.x[i]-z0.x[r]), int64(z1.y[i]-z0.y[r]))
	h.move(z1, i, d-cur, true)
	h.rp[1], h.rp[2] = h.rp[0], i
	if op&16 != 0 {
		h.rp[0] = i
	}
	return nil
}

func signed(mag, sign int64) int64 {
	if sign < 0 {
		return -abs64(mag)
	}
	return abs64(mag)
}

func minDistance(d, md int64) int64 {
	if d >= 0 {
		if d < md {
			return md
		}
		return d
	}
	if d > -md {
		return -md
	}
	return d
}

func (h *hinter) mirp(op byte) error {
	v, err := h.popN(2)
	if err != nil {
		return err
	}
	z1, z0 := h.zoneOf(1), h.zoneOf(0)
	i, ok := h.ptOK(z1, v[0])
	r, ok2 := h.ptOK(z0, int64(h.rp[0]))
	if !ok || !ok2 || v[1] < -1 || int(v[1]) >= len(h.cvt) {
		return errHint
	}
	cv := h.sw
	if v[1] >= 0 {
		cv = h.cvt[v[1]]
	}
	if abs64(cv-h.sw) < h.swCut {
		cv = signed(h.sw, cv)
	}
	if h.zp[1] == 0 {
		z1.ox[i] = z0.ox[r] + int32(cv*h.fvx/0x4000)
		z1.oy[i] = z0.oy[r] + int32(cv*h.fvy/0x4000)
		z1.x[i], z1.y[i] = z1.ox[i], z1.oy[i]
	}
	orgD := h.dproject(int64(z1.ox[i]-z0.ox[r]), int64(z1.oy[i]-z0.oy[r]))
	cur := h.project(int64(z1.x[i]-z0.x[r]), int64(z1.y[i]-z0.y[r]))
	if h.autoFlip && (orgD^cv) < 0 {
		cv = -cv
	}
	d := cv
	if op&4 != 0 {
		if h.zp[1] == z0Index(h) && abs64(cv-orgD) > h.cvtCut {
			cv = orgD
		}
		d = h.round(cv)
	}
	if op&8 != 0 {
		d = minDistance(d, h.minDist)
	}
	h.move(z1, i, d-cur, true)
	h.rp[1], h.rp[2] = h.rp[0], i
	if op&16 != 0 {
		h.rp[0] = i
	}
	return nil
}

func z0Index(h *hinter) int { return h.zp[0] }
