package onepdf

import (
	"math"

	"recursiveai.org/go/onepdf/device"
)

type csKind uint8

const (
	csGray csKind = iota
	csRGB
	csCMYK
	csCalGray
	csCalRGB
	csLab
	csICC
	csIndexed
	csSeparation
	csDeviceN
	csPattern
)

// colorSpace is a PDF colour space (ISO 32000-2 8.6) resolved far enough to
// turn colour operands into a colour in a final space, which is what a
// device receives.
type colorSpace struct {
	kind csKind
	// n is the number of colour operands.
	n int
	// final is the space the colours come out in. For Indexed, Separation
	// and DeviceN it is the base or alternate space's final space.
	final device.ColorSpace
	// base is the base (Indexed, Pattern) or alternate (Separation, DeviceN) space.
	base   *colorSpace
	fn     pdfFunction
	hival  int
	lookup []byte
	// rng is the Lab a/b range (4 values) or an ICC /Range (2n values).
	rng []float64
	// canon is the canonical object form the display list prints for a group.
	canon string
}

var (
	csDeviceGray  = &colorSpace{kind: csGray, n: 1, final: device.ColorSpace{Kind: device.Gray}, canon: "/DeviceGray"}
	csDeviceRGB   = &colorSpace{kind: csRGB, n: 3, final: device.ColorSpace{Kind: device.RGB}, canon: "/DeviceRGB"}
	csDeviceCMYK  = &colorSpace{kind: csCMYK, n: 4, final: device.ColorSpace{Kind: device.CMYK}, canon: "/DeviceCMYK"}
	csPatternBare = &colorSpace{kind: csPattern, final: device.ColorSpace{Kind: device.PatternSpace}, canon: "/Pattern"}
)

// initial is the colour a space starts with (8.6.5.1 and the per-family rules).
func (cs *colorSpace) initial() device.Color {
	var comps [8]float64
	switch cs.kind {
	case csCMYK:
		comps[3] = 1
	case csSeparation, csDeviceN:
		for i := range comps {
			comps[i] = 1
		}
	case csLab:
		comps[1] = clampF(0, cs.rng[0], cs.rng[1])
		comps[2] = clampF(0, cs.rng[2], cs.rng[3])
	case csICC:
		if cs.n == 4 {
			// An ICC CMYK colour starts at zero like any other; only the
			// device CMYK space starts at black.
			comps[3] = 0
		}
	case csPattern:
		return device.Color{Space: cs.final}
	}
	c, _ := cs.color(comps[:cs.n])
	return c
}

// color builds the colour for the operands, false when their count is wrong.
func (cs *colorSpace) color(ops []float64) (device.Color, bool) {
	if cs.kind == csPattern || len(ops) != cs.n || cs.n > 8 {
		return device.Color{}, false
	}
	var out [4]float64
	cs.toFinal(ops, &out)
	return device.Color{Space: cs.final, Comps: out}, true
}

func (cs *colorSpace) toFinal(ops []float64, out *[4]float64) {
	switch cs.kind {
	case csGray, csRGB, csCMYK, csCalGray, csCalRGB:
		for i := 0; i < cs.n && i < 4; i++ {
			out[i] = clampF(ops[i], 0, 1)
		}
	case csLab:
		out[0] = clampF(ops[0], 0, 100)
		out[1] = clampF(ops[1], cs.rng[0], cs.rng[1])
		out[2] = clampF(ops[2], cs.rng[2], cs.rng[3])
	case csICC:
		for i := 0; i < cs.n && i < 4; i++ {
			lo, hi := 0.0, 1.0
			if len(cs.rng) >= 2*cs.n {
				lo, hi = cs.rng[2*i], cs.rng[2*i+1]
			}
			out[i] = clampF(ops[i], lo, hi)
		}
	case csIndexed:
		idx := int(math.Floor(clampF(ops[0], 0, float64(cs.hival)) + 0.5))
		if idx > cs.hival {
			idx = cs.hival
		}
		var comps [8]float64
		b := cs.base
		for i := 0; i < b.n && i < 8; i++ {
			at := idx*b.n + i
			v := 0.0
			if at < len(cs.lookup) {
				v = float64(cs.lookup[at]) / 255
			}
			switch {
			case b.kind == csLab && i == 0:
				v *= 100
			case b.kind == csLab:
				v = b.rng[2*(i-1)] + float64(v*(b.rng[2*(i-1)+1]-b.rng[2*(i-1)]))
			case b.kind == csICC && len(b.rng) >= 2*b.n:
				v = b.rng[2*i] + float64(v*(b.rng[2*i+1]-b.rng[2*i]))
			}
			comps[i] = v
		}
		b.toFinal(comps[:b.n], out)
	case csSeparation, csDeviceN:
		var in [8]float64
		copy(in[:], ops)
		var o [funcMaxOut]float64
		if cs.fn != nil {
			cs.fn.eval(&in, &o)
		}
		cs.base.toFinal(o[:cs.base.n], out)
	}
}

// parseColorSpace reads a colour-space object. res is the current resource
// dictionary, used for names that refer to a /ColorSpace resource; nil when
// there is none. It returns nil for an unusable space.
func (in *interp) parseColorSpace(o Object, res *Dict, depth int) *colorSpace {
	if depth > 8 {
		return nil
	}
	d := in.doc
	canon := canonObject(o)
	switch v := d.Resolve(o).(type) {
	case Name:
		switch v {
		case "DeviceGray", "G", "CalGray":
			return csDeviceGray
		case "DeviceRGB", "RGB", "CalRGB":
			return csDeviceRGB
		case "DeviceCMYK", "CMYK":
			return csDeviceCMYK
		case "Pattern":
			return csPatternBare
		}
		if res != nil {
			if cd := res.Dict("ColorSpace"); cd != nil && cd.Has(string(v)) {
				return in.namedColorSpace(res, string(v), depth+1)
			}
		}
		return nil
	case *Array:
		if v.Len() == 0 {
			return nil
		}
		fam, _ := v.Name(0)
		switch fam {
		case "DeviceGray", "G", "DeviceRGB", "RGB", "DeviceCMYK", "CMYK":
			return in.parseColorSpace(fam, res, depth+1)
		case "Pattern":
			cs := &colorSpace{kind: csPattern, final: device.ColorSpace{Kind: device.PatternSpace}, canon: canon}
			if v.Len() > 1 {
				if b := in.parseColorSpace(v.Raw(1), res, depth+1); b != nil && b.kind != csPattern {
					cs.base = b
				}
			}
			return cs
		case "CalGray":
			return &colorSpace{kind: csCalGray, n: 1, final: device.ColorSpace{Kind: device.CalGray, CIE: in.readCIE(v, device.CalGray)}, canon: canon}
		case "CalRGB":
			return &colorSpace{kind: csCalRGB, n: 3, final: device.ColorSpace{Kind: device.CalRGB, CIE: in.readCIE(v, device.CalRGB)}, canon: canon}
		case "Lab":
			cs := &colorSpace{kind: csLab, n: 3, final: device.ColorSpace{Kind: device.Lab, CIE: in.readCIE(v, device.Lab)}, canon: canon}
			r := cs.final.CIE.Range
			cs.rng = r[:]
			return cs
		case "ICCBased":
			return in.parseICC(v, canon, res, depth)
		case "Indexed", "I":
			if v.Len() < 4 {
				return nil
			}
			base := in.parseColorSpace(v.Raw(1), res, depth+1)
			if base == nil || base.kind == csPattern || base.kind == csIndexed {
				return nil
			}
			cs := &colorSpace{kind: csIndexed, n: 1, base: base, final: base.final, canon: canon}
			cs.hival = int(clampF(float64(v.Int(2, 0)), 0, 255))
			switch t := d.Resolve(v.Raw(3)).(type) {
			case String:
				cs.lookup = []byte(t)
			case *Stream:
				cs.lookup, _ = t.Decode()
			}
			return cs
		case "Separation":
			if v.Len() < 4 {
				return nil
			}
			return in.parseTint(v, 1, 2, 3, canon, res, depth)
		case "DeviceN":
			if v.Len() < 4 {
				return nil
			}
			names, _ := d.Resolve(v.Raw(1)).(*Array)
			if names == nil || names.Len() < 1 || names.Len() > 8 {
				return nil
			}
			return in.parseTint(v, names.Len(), 2, 3, canon, res, depth)
		}
	}
	return nil
}

func (in *interp) parseTint(v *Array, n, altIdx, fnIdx int, canon string, res *Dict, depth int) *colorSpace {
	alt := in.parseColorSpace(v.Raw(altIdx), res, depth+1)
	if alt == nil || alt.kind == csPattern || alt.kind == csIndexed || alt.n == 0 {
		return nil
	}
	kind := csSeparation
	if n != 1 || func() bool { f, _ := v.Name(0); return f == "DeviceN" }() {
		kind = csDeviceN
	}
	fn := in.doc.parseFunction(v.Raw(fnIdx), 0)
	if fn != nil && (fn.numIn() != n || fn.numOut() < alt.n) {
		fn = nil
	}
	// The colours of a transform that can run out of operations are not
	// reliable; paint in the space goes on, with the warning (an error in a
	// strict document) that says so.
	in.skipOverBudget(fn, "tint transform")
	return &colorSpace{kind: kind, n: n, base: alt, fn: fn, final: alt.final, canon: canon}
}

func (in *interp) parseICC(v *Array, canon string, res *Dict, depth int) *colorSpace {
	d := in.doc
	stm, ok := d.Resolve(v.Raw(1)).(*Stream)
	if !ok {
		return csDeviceRGB
	}
	dict := stm.Dict()
	n := int(dict.IntOr("N", 0))
	if n != 1 && n != 3 && n != 4 {
		if alt := dict.Get("Alternate"); alt != nil {
			if a := in.parseColorSpace(alt, res, depth+1); a != nil && (a.n == 1 || a.n == 3 || a.n == 4) {
				n = a.n
			}
		}
		if n != 1 && n != 3 && n != 4 {
			return csDeviceRGB
		}
	}
	dev := func() *colorSpace {
		switch n {
		case 1:
			return csDeviceGray
		case 4:
			return csDeviceCMYK
		}
		return csDeviceRGB
	}
	// A profile that cannot be read or does not fit stands in as its
	// /Alternate when that is a space of the same size that is neither a
	// pattern, an Indexed nor another ICCBased space (ISO 32000-2 Table 66),
	// else as the device space with n components.
	unusable := func() *colorSpace {
		if alt := dict.Get("Alternate"); alt != nil {
			if a := in.parseColorSpace(alt, res, depth+1); a != nil && a.n == n && a.kind != csPattern && a.kind != csIndexed && a.kind != csICC {
				return a
			}
		}
		return dev()
	}
	data, err := stm.Decode()
	if err != nil && len(data) == 0 {
		return unusable()
	}
	if !iccValid(data, n) {
		return unusable()
	}
	cs := &colorSpace{kind: csICC, n: n, final: device.ColorSpace{Kind: device.ICC, Profile: device.NewICCProfile(n, data)}, canon: canon}
	if r := numberList(dict.Array("Range")); len(r) == 2*n {
		cs.rng = r
	}
	return cs
}

// iccValid checks the profile header (ICC.1 clause 7.2): the 128-byte header,
// the "acsp" signature and a data colour space that matches n.
func iccValid(b []byte, n int) bool {
	if len(b) < 128 || string(b[36:40]) != "acsp" {
		return false
	}
	switch string(b[16:20]) {
	case "GRAY":
		return n == 1
	case "RGB ", "Lab ", "XYZ ":
		return n == 3
	case "CMYK":
		return n == 4
	}
	return false
}

// namedColorSpace resolves a /ColorSpace resource, caching by dictionary and name.
func (in *interp) namedColorSpace(res *Dict, name string, depth int) *colorSpace {
	cd := res.Dict("ColorSpace")
	if cd == nil {
		return nil
	}
	key := csKey{cd, name}
	if cs, ok := in.csCache[key]; ok {
		return cs
	}
	in.csCache[key] = nil // a space that names itself resolves to nothing
	cs := in.parseColorSpace(cd.Raw(name), res, depth)
	in.csCache[key] = cs
	return cs
}

type csKey struct {
	dict *Dict
	name string
}

// readCIE reads the dictionary of a CalGray, CalRGB or Lab space (ISO 32000-2
// 8.6.5.2 to 8.6.5.4). Entries that are missing or malformed take the
// standard's defaults; a Lab /Range is put in ascending order.
func (in *interp) readCIE(v *Array, kind device.Space) *device.CIE {
	c := device.DefaultCIE()
	dd, ok := in.doc.Resolve(v.Raw(1)).(*Dict)
	if !ok {
		return &c
	}
	if w := numberList(dd.Array("WhitePoint")); len(w) >= 3 && finiteAll(w[:3]) && w[1] > 0 && w[0] >= 0 && w[2] >= 0 {
		copy(c.WhitePoint[:], w)
	}
	if b := numberList(dd.Array("BlackPoint")); len(b) >= 3 && finiteAll(b[:3]) && b[0] >= 0 && b[1] >= 0 && b[2] >= 0 {
		copy(c.BlackPoint[:], b)
	}
	switch kind {
	case device.CalGray:
		switch g := dd.Get("Gamma").(type) {
		case Int:
			if g > 0 {
				c.Gamma = [3]float64{float64(g), float64(g), float64(g)}
			}
		case Real:
			if f := float64(g); f > 0 && finiteAll([]float64{f}) {
				c.Gamma = [3]float64{f, f, f}
			}
		}
	case device.CalRGB:
		if g := numberList(dd.Array("Gamma")); len(g) >= 3 && finiteAll(g[:3]) && g[0] > 0 && g[1] > 0 && g[2] > 0 {
			copy(c.Gamma[:], g)
		}
		if m := numberList(dd.Array("Matrix")); len(m) >= 9 && finiteAll(m[:9]) {
			copy(c.Matrix[:], m)
		}
	case device.Lab:
		if r := numberList(dd.Array("Range")); len(r) >= 4 && finiteAll(r[:4]) {
			c.Range = [4]float64{math.Min(r[0], r[1]), math.Max(r[0], r[1]), math.Min(r[2], r[3]), math.Max(r[2], r[3])}
		}
	}
	return &c
}

func finiteAll(v []float64) bool {
	for _, x := range v {
		if math.IsNaN(x) || math.IsInf(x, 0) {
			return false
		}
	}
	return true
}
