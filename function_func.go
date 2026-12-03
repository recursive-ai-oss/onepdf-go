package onepdf

import (
	"math"
)

// pdfFunction is a PDF function (ISO 32000-2 7.10) of m inputs and n outputs.
// eval writes n outputs to out, which has room for them; in has m values.
// eval never allocates and is safe for concurrent use.
//
// It is a concrete type, not an interface, so evaluating it keeps its scratch
// arrays on the caller's stack.
type pdfFunction = *function

type function struct {
	s *sampledFunc
	e *expFunc
	t *stitchFunc
	p *psFunc
}

func (f *function) numIn() int {
	switch {
	case f.s != nil:
		return f.s.m
	case f.p != nil:
		return f.p.m
	}
	return 1
}

func (f *function) numOut() int {
	switch {
	case f.s != nil:
		return f.s.n
	case f.e != nil:
		return len(f.e.c0)
	case f.t != nil:
		return f.t.n
	}
	return f.p.n
}

// eval computes the outputs; in holds numIn inputs, out receives numOut.
func (f *function) eval(in *[8]float64, out *[funcMaxOut]float64) {
	switch {
	case f.s != nil:
		f.s.eval(in, out)
	case f.e != nil:
		f.e.eval(in, out)
	case f.t != nil:
		f.t.eval(in, out)
	default:
		f.p.eval(in, out, f.p.budget)
	}
}

// overBudget reports a Type 4 function that may run past its per-evaluation
// operation budget (Limits.MaxFunctionOps). Its outputs are not reliable.
func (f *function) overBudget() bool {
	switch {
	case f == nil:
	case f.p != nil:
		return f.p.over
	case f.t != nil:
		for _, sub := range f.t.fns {
			if sub.overBudget() {
				return true
			}
		}
	}
	return false
}

// maxFuncDepth bounds how deep stitching functions nest.
const maxFuncDepth = 16

// funcMaxOut is the most outputs any function here produces; wider ones are
// refused so evaluation can use fixed scratch arrays.
const funcMaxOut = 32

func numberList(a *Array) []float64 {
	if a == nil {
		return nil
	}
	out := make([]float64, 0, a.Len())
	for i := 0; i < a.Len(); i++ {
		out = append(out, a.Real(i, 0))
	}
	return out
}

func clampF(v, lo, hi float64) float64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	if v != v {
		return lo
	}
	return v
}

// parseFunction reads a function object. It returns nil when the object is
// not a usable function. maxOps is the operation budget of Type 4 functions.
func (d *Document) parseFunction(o Object, depth int) pdfFunction {
	if depth > maxFuncDepth {
		return nil
	}
	o = d.Resolve(o)
	var dict *Dict
	var stm *Stream
	switch v := o.(type) {
	case *Dict:
		dict = v
	case *Stream:
		stm, dict = v, v.Dict()
	default:
		return nil
	}
	domain := numberList(dict.Array("Domain"))
	if len(domain) < 2 || len(domain)%2 != 0 || len(domain)/2 > 8 {
		return nil
	}
	rng := numberList(dict.Array("Range"))
	if len(rng)%2 != 0 {
		rng = nil
	}
	switch dict.IntOr("FunctionType", -1) {
	case 0:
		if stm == nil {
			return nil
		}
		if x := d.parseSampled(stm, domain, rng); x != nil {
			return &function{s: x}
		}
		return nil
	case 2:
		if e := parseExponential(dict, domain, rng); e != nil {
			return &function{e: e}
		}
		return nil
	case 3:
		if x := d.parseStitching(dict, domain, rng, depth); x != nil {
			return &function{t: x}
		}
		return nil
	case 4:
		if stm == nil {
			return nil
		}
		if x := d.parsePostScript(stm, domain, rng); x != nil {
			return &function{p: x}
		}
		return nil
	}
	return nil
}

func clipOut(out []float64, rng []float64) {
	for j := 0; j*2+1 < len(rng) && j < len(out); j++ {
		out[j] = clampF(out[j], rng[2*j], rng[2*j+1])
	}
}

// ---- Type 0: sampled ----

type sampledFunc struct {
	m, n   int
	domain []float64
	rng    []float64
	size   []int
	encode []float64
	decode []float64
	bps    int
	data   []byte
	maxV   float64
}

func (d *Document) parseSampled(s *Stream, domain, rng []float64) *sampledFunc {
	dict := s.Dict()
	m := len(domain) / 2
	if len(rng) < 2 || len(rng)/2 > funcMaxOut {
		return nil
	}
	n := len(rng) / 2
	sizeArr := numberList(dict.Array("Size"))
	if len(sizeArr) != m {
		return nil
	}
	f := &sampledFunc{m: m, n: n, domain: domain, rng: rng, bps: int(dict.IntOr("BitsPerSample", 0))}
	switch f.bps {
	case 1, 2, 4, 8, 12, 16, 24, 32:
	default:
		return nil
	}
	total := int64(n)
	for _, sz := range sizeArr {
		if sz < 1 || sz > 1<<24 {
			return nil
		}
		f.size = append(f.size, int(sz))
		total *= int64(sz)
		if total > 1<<28 {
			return nil
		}
	}
	f.encode = numberList(dict.Array("Encode"))
	if len(f.encode) != 2*m {
		f.encode = f.encode[:0]
		for _, sz := range f.size {
			f.encode = append(f.encode, 0, float64(sz-1))
		}
	}
	f.decode = numberList(dict.Array("Decode"))
	if len(f.decode) != 2*n {
		f.decode = rng
	}
	data, err := s.Decode()
	if err != nil && len(data) == 0 {
		return nil
	}
	if int64(len(data))*8 < total*int64(f.bps) {
		// Short data: missing samples read as zero, as a lenient reader would.
		padded := make([]byte, (total*int64(f.bps)+7)/8)
		copy(padded, data)
		data = padded
	}
	f.data = data
	f.maxV = float64(uint64(1)<<uint(f.bps) - 1)
	return f
}

func (f *sampledFunc) sample(idx int64, j int) float64 {
	bit := (idx*int64(f.n) + int64(j)) * int64(f.bps)
	switch f.bps {
	case 8:
		return float64(f.data[bit>>3])
	case 16:
		b := bit >> 3
		return float64(uint32(f.data[b])<<8 | uint32(f.data[b+1]))
	case 32:
		b := bit >> 3
		return float64(uint64(f.data[b])<<24 | uint64(f.data[b+1])<<16 | uint64(f.data[b+2])<<8 | uint64(f.data[b+3]))
	}
	var v uint64
	for k := 0; k < f.bps; k++ {
		p := bit + int64(k)
		v = v<<1 | uint64(f.data[p>>3]>>(7-uint(p&7))&1)
	}
	return float64(v)
}

func (f *sampledFunc) eval(in *[8]float64, out *[funcMaxOut]float64) {
	var e0 [8]int64
	var frac [8]float64
	for i := 0; i < f.m; i++ {
		x := in[i]
		d0, d1 := f.domain[2*i], f.domain[2*i+1]
		x = clampF(x, d0, d1)
		var e float64
		if d1 == d0 {
			e = f.encode[2*i]
		} else {
			e = f.encode[2*i] + float64((x-d0)*(f.encode[2*i+1]-f.encode[2*i]))/(d1-d0)
		}
		e = clampF(e, 0, float64(f.size[i]-1))
		fl := math.Floor(e)
		e0[i] = int64(fl)
		frac[i] = e - fl
		if e0[i] >= int64(f.size[i])-1 {
			e0[i] = int64(f.size[i]) - 1
			frac[i] = 0
		}
	}
	for j := 0; j < f.n; j++ {
		var acc float64
		// Multilinear interpolation over the 2^m corners of the cell.
		for corner := 0; corner < 1<<uint(f.m); corner++ {
			w := 1.0
			var idx, stride int64 = 0, 1
			for i := 0; i < f.m; i++ {
				c := e0[i]
				if corner>>uint(i)&1 == 1 {
					w *= frac[i]
					if c+1 < int64(f.size[i]) {
						c++
					}
				} else {
					w *= 1 - frac[i]
				}
				idx += c * stride
				stride *= int64(f.size[i])
			}
			if w == 0 {
				continue
			}
			acc += float64(w * f.sample(idx, j))
		}
		v := f.decode[2*j] + float64(acc*(f.decode[2*j+1]-f.decode[2*j]))/f.maxV
		out[j] = clampF(v, math.Min(f.rng[2*j], f.rng[2*j+1]), math.Max(f.rng[2*j], f.rng[2*j+1]))
	}
}

// ---- Type 2: exponential ----

type expFunc struct {
	c0, c1 []float64
	n      float64
	domain []float64
	rng    []float64
}

func parseExponential(dict *Dict, domain, rng []float64) *expFunc {
	f := &expFunc{domain: domain[:2], rng: rng, n: dict.RealOr("N", 1)}
	f.c0 = numberList(dict.Array("C0"))
	f.c1 = numberList(dict.Array("C1"))
	if len(f.c0) == 0 {
		f.c0 = []float64{0}
	}
	if len(f.c1) == 0 {
		f.c1 = []float64{1}
	}
	if len(f.c1) != len(f.c0) || len(f.c0) > funcMaxOut {
		return nil
	}
	return f
}

func (f *expFunc) eval(in *[8]float64, out *[funcMaxOut]float64) {
	x := in[0]
	x = clampF(x, f.domain[0], f.domain[1])
	p := x
	if f.n != 1 {
		p = math.Pow(x, f.n)
	}
	for j := range f.c0 {
		v := f.c0[j] + float64(p*(f.c1[j]-f.c0[j]))
		if v != v || math.IsInf(v, 0) {
			v = f.c0[j]
		}
		out[j] = v
	}
	clipOut(out[:len(f.c0)], f.rng)
}

// ---- Type 3: stitching ----

type stitchFunc struct {
	fns    []pdfFunction
	bounds []float64
	encode []float64
	domain []float64
	rng    []float64
	n      int
}

func (d *Document) parseStitching(dict *Dict, domain, rng []float64, depth int) *stitchFunc {
	arr := dict.Array("Functions")
	if arr == nil || arr.Len() == 0 || arr.Len() > 1<<16 {
		return nil
	}
	f := &stitchFunc{domain: domain[:2], rng: rng, bounds: numberList(dict.Array("Bounds")), encode: numberList(dict.Array("Encode"))}
	k := arr.Len()
	if len(f.bounds) != k-1 || len(f.encode) < 2*k {
		return nil
	}
	for i := 0; i < k; i++ {
		sub := d.parseFunction(arr.Raw(i), depth+1)
		if sub == nil || sub.numIn() != 1 {
			return nil
		}
		if i == 0 {
			f.n = sub.numOut()
		} else if sub.numOut() != f.n {
			return nil
		}
		f.fns = append(f.fns, sub)
	}
	return f
}

func (f *stitchFunc) eval(in *[8]float64, out *[funcMaxOut]float64) {
	x := in[0]
	d0, d1 := f.domain[0], f.domain[1]
	x = clampF(x, d0, d1)
	k := len(f.fns)
	i := 0
	for i < k-1 && x >= f.bounds[i] {
		i++
	}
	lo, hi := d0, d1
	if i > 0 {
		lo = f.bounds[i-1]
	}
	if i < k-1 {
		hi = f.bounds[i]
	}
	e0, e1 := f.encode[2*i], f.encode[2*i+1]
	var t float64
	if hi == lo {
		t = e0
	} else {
		t = e0 + float64((x-lo)*(e1-e0))/(hi-lo)
	}
	var sub [8]float64
	sub[0] = t
	f.fns[i].eval(&sub, out)
	clipOut(out[:f.n], f.rng)
}
