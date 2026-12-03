package onepdf

import (
	"math"

	"recursiveai.org/go/onepdf/device"
)

// shadeFn composes a shading's /Function (or array of single-output
// functions) with the colour space's tint transform and conversion into the
// final space, so a device never evaluates PDF functions.
type shadeFn struct {
	fns []pdfFunction
	cs  *colorSpace
	nIn int
}

func (f *shadeFn) Eval(in [2]float64, out []float64) {
	var inp [8]float64
	inp[0], inp[1] = in[0], in[1]
	var o, tmp [funcMaxOut]float64
	if len(f.fns) == 1 {
		f.fns[0].eval(&inp, &o)
	} else {
		for j, fn := range f.fns {
			fn.eval(&inp, &tmp)
			o[j] = tmp[0]
		}
	}
	var fin [4]float64
	f.cs.toFinal(o[:f.cs.n], &fin)
	for i := 0; i < len(out) && i < 4; i++ {
		out[i] = fin[i]
	}
}

const (
	meshMaxTriangles = 1 << 20
	meshMaxVertices  = 1 << 21
)

func (in *interp) paintShading(s *stream, name string) {
	sd := s.res.Dict("Shading")
	if sd == nil {
		in.warn("no Shading resources for %q", name)
		return
	}
	obj := sd.Get(name)
	sh := in.shading(obj, s.res)
	if sh == nil || in.hidden > 0 || !in.spendCall() {
		return
	}
	in.dev.PaintShading(sh, &in.gs.st)
}

// shading decodes a shading dictionary or stream (ISO 32000-2 8.7.4.5); nil
// when it is unusable.
func (in *interp) shading(o Object, res *Dict) *device.Shading {
	if o == nil {
		return nil
	}
	if sh, ok := in.shadings[o]; ok {
		return sh
	}
	in.shadings[o] = nil
	sh := in.decodeShading(o, res)
	in.shadings[o] = sh
	return sh
}

func (in *interp) decodeShading(o Object, res *Dict) *device.Shading {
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
	typ := int(dict.IntOr("ShadingType", 0))
	if typ < 1 || typ > 7 {
		in.warn("shading has unknown type %d", typ)
		return nil
	}
	cs := in.parseColorSpace(dict.Raw("ColorSpace"), res, 0)
	if cs == nil || cs.kind == csPattern || cs.n == 0 || cs.n > 8 {
		in.warn("shading has no usable colour space")
		return nil
	}
	sh := &device.Shading{Type: device.ShadingType(typ), Space: cs.final, AntiAlias: dict.BoolOr("AntiAlias", false), Matrix: device.Identity}
	if bb, ok := rectOfArray(dict.Array("BBox")); ok {
		sh.BBox = &bb
	}
	if bg := numberList(dict.Array("Background")); len(bg) == cs.n {
		if c, ok := cs.color(bg); ok {
			sh.Background = append([]float64(nil), c.Comps[:cs.final.NumComps()]...)
		}
	}
	var fns []pdfFunction
	switch f := dict.Get("Function").(type) {
	case nil:
	case *Array:
		for i := 0; i < f.Len() && i < funcMaxOut; i++ {
			fn := in.doc.parseFunction(f.Raw(i), 0)
			if fn == nil {
				in.warn("shading function is not usable")
				return nil
			}
			if in.skipOverBudget(fn, "shading function") {
				return nil
			}
			fns = append(fns, fn)
		}
		if len(fns) != cs.n {
			in.warn("shading function count does not match the colour space")
			return nil
		}
	default:
		fn := in.doc.parseFunction(dict.Raw("Function"), 0)
		if fn == nil {
			in.warn("shading function is not usable")
			return nil
		}
		if in.skipOverBudget(fn, "shading function") {
			return nil
		}
		fns = append(fns, fn)
	}
	nIn := 1
	if typ == 1 {
		nIn = 2
	}
	if len(fns) > 0 {
		single := len(fns) == 1
		for _, fn := range fns {
			if fn.numIn() != nIn || (!single && fn.numOut() != 1) || (single && fn.numOut() < cs.n) {
				in.warn("shading function does not fit the colour space")
				return nil
			}
		}
		sh.Function = &shadeFn{fns: fns, cs: cs, nIn: nIn}
	}
	switch typ {
	case 1:
		if sh.Function == nil {
			return nil
		}
		sh.Domain = [4]float64{0, 1, 0, 1}
		if d := numberList(dict.Array("Domain")); len(d) == 4 {
			copy(sh.Domain[:], d)
		}
		sh.Matrix = matrixOf(dict.Array("Matrix"))
	case 2, 3:
		if sh.Function == nil {
			return nil
		}
		c := numberList(dict.Array("Coords"))
		want := 4
		if typ == 3 {
			want = 6
		}
		if len(c) < want {
			return nil
		}
		copy(sh.Coords[:], c[:want])
		sh.Domain = [4]float64{0, 1}
		if d := numberList(dict.Array("Domain")); len(d) >= 2 {
			sh.Domain[0], sh.Domain[1] = d[0], d[1]
		}
		if e := dict.Array("Extend"); e != nil && e.Len() >= 2 {
			sh.Extend = [2]bool{boolAt(e, 0), boolAt(e, 1)}
		}
	default:
		if stm == nil {
			return nil
		}
		mesh := in.decodeMesh(stm, dict, typ, cs, sh.Function != nil)
		if mesh == nil {
			return nil
		}
		sh.Mesh = mesh
	}
	return sh
}

func boolAt(a *Array, i int) bool {
	b, _ := a.Get(i).(Bool)
	return bool(b)
}

// ---- mesh shadings (types 4 to 7) ----

type bitReader struct {
	data []byte
	pos  int64 // bit position
}

func (r *bitReader) read(n int) (uint32, bool) {
	if r.pos+int64(n) > int64(len(r.data))*8 {
		return 0, false
	}
	var v uint64
	for n > 0 {
		b := r.data[r.pos>>3]
		avail := 8 - int(r.pos&7)
		take := avail
		if n < take {
			take = n
		}
		v = v<<uint(take) | uint64(b>>uint(avail-take))&(1<<uint(take)-1)
		r.pos += int64(take)
		n -= take
	}
	return uint32(v), true
}

func (r *bitReader) align() { r.pos = (r.pos + 7) &^ 7 }

type meshParams struct {
	bpc, bpcomp, bpf int
	decode           []float64
	nc               int // colour operands per vertex: 1 with a function, else the space's
	hasFn            bool
	cs               *colorSpace
}

func (p *meshParams) coordMax() float64 { return float64(uint64(1)<<uint(p.bpc) - 1) }

func (p *meshParams) readVertex(r *bitReader) (device.MeshVertex, bool) {
	var v device.MeshVertex
	xr, ok1 := r.read(p.bpc)
	yr, ok2 := r.read(p.bpc)
	if !ok1 || !ok2 {
		return v, false
	}
	cm := p.coordMax()
	v.X = p.decode[0] + float64(float64(xr)*(p.decode[1]-p.decode[0]))/cm
	v.Y = p.decode[2] + float64(float64(yr)*(p.decode[3]-p.decode[2]))/cm
	col, ok := p.readColor(r)
	if !ok {
		return v, false
	}
	v.V = col
	return v, true
}

func (p *meshParams) readColor(r *bitReader) ([4]float64, bool) {
	out, _, ok := p.readColorRaw(r)
	return out, ok
}

// readColorRaw reads one vertex colour and returns it both converted to the
// final space and as the decoded operands (or parameter) the stream holds.
func (p *meshParams) readColorRaw(r *bitReader) ([4]float64, [8]float64, bool) {
	var comps [8]float64
	cmax := float64(uint64(1)<<uint(p.bpcomp) - 1)
	for i := 0; i < p.nc; i++ {
		raw, ok := r.read(p.bpcomp)
		if !ok {
			return [4]float64{}, comps, false
		}
		lo, hi := p.decode[4+2*i], p.decode[5+2*i]
		comps[i] = lo + float64(float64(raw)*(hi-lo))/cmax
	}
	var out [4]float64
	if p.hasFn {
		out[0] = comps[0]
		return out, comps, true
	}
	p.cs.toFinal(comps[:p.cs.n], &out)
	return out, comps, true
}

func (in *interp) decodeMesh(stm *Stream, dict *Dict, typ int, cs *colorSpace, hasFn bool) *device.Mesh {
	p := &meshParams{bpc: int(dict.IntOr("BitsPerCoordinate", 0)), bpcomp: int(dict.IntOr("BitsPerComponent", 0)), bpf: int(dict.IntOr("BitsPerFlag", 0)), hasFn: hasFn, cs: cs}
	p.nc = cs.n
	if hasFn {
		p.nc = 1
	}
	if p.bpc < 1 || p.bpc > 32 || p.bpcomp < 1 || p.bpcomp > 16 {
		in.warn("mesh shading has bad bit sizes")
		return nil
	}
	if typ != 5 && (p.bpf != 2 && p.bpf != 4 && p.bpf != 8) {
		in.warn("mesh shading has a bad /BitsPerFlag")
		return nil
	}
	p.decode = numberList(dict.Array("Decode"))
	if len(p.decode) < 4+2*p.nc {
		in.warn("mesh shading has a short /Decode")
		return nil
	}
	data, err := stm.Decode()
	if err != nil && len(data) == 0 {
		return nil
	}
	r := &bitReader{data: data}
	mesh := &device.Mesh{}
	switch typ {
	case 4:
		in.meshFreeForm(r, p, mesh)
	case 5:
		per := int(dict.IntOr("VerticesPerRow", 0))
		if per < 2 {
			in.warn("lattice shading has a bad /VerticesPerRow")
			return nil
		}
		in.meshLattice(r, p, mesh, per)
	default:
		in.meshPatches(r, p, mesh, typ == 7)
	}
	return mesh
}

func (in *interp) meshFreeForm(r *bitReader, p *meshParams, m *device.Mesh) {
	read := func() (flag uint32, idx uint32, ok bool) {
		if len(m.Vertices) >= meshMaxVertices {
			return 0, 0, false
		}
		flag, ok = r.read(p.bpf)
		if !ok {
			return 0, 0, false
		}
		v, ok := p.readVertex(r)
		if !ok {
			return 0, 0, false
		}
		r.align()
		m.Vertices = append(m.Vertices, v)
		return flag, uint32(len(m.Vertices) - 1), true
	}
	var a, b, c uint32
	have := false
	for {
		flag, i0, ok := read()
		if !ok {
			return
		}
		switch {
		case flag == 0 || !have:
			// A new triangle: this vertex and the next two, whose flags are ignored.
			_, i1, ok1 := read()
			_, i2, ok2 := read()
			if !ok1 || !ok2 {
				return
			}
			a, b, c = i0, i1, i2
			have = true
		case flag == 1:
			a, b, c = b, c, i0
		default:
			b, c = c, i0
		}
		m.Triangles = append(m.Triangles, a, b, c)
		if len(m.Triangles)/3 >= meshMaxTriangles {
			m.Truncated = true
			return
		}
	}
}

func (in *interp) meshLattice(r *bitReader, p *meshParams, m *device.Mesh, per int) {
	for len(m.Vertices) < meshMaxVertices {
		v, ok := p.readVertex(r)
		if !ok {
			break
		}
		r.align()
		m.Vertices = append(m.Vertices, v)
	}
	rows := len(m.Vertices) / per
	for row := 0; row+1 < rows; row++ {
		for col := 0; col+1 < per; col++ {
			i := uint32(row*per + col)
			j := i + uint32(per)
			m.Triangles = append(m.Triangles, i, i+1, j, i+1, j+1, j)
			if len(m.Triangles)/3 >= meshMaxTriangles {
				m.Truncated = true
				return
			}
		}
	}
}

type patch struct {
	g [4][4]device.Point
	c [4][4]float64 // corner colours: (0,0), (0,1), (1,1), (1,0)
	// raw holds the decoded corner operands in the corner order of the
	// stream (the first two taken from the previous patch when the flag says so).
	raw [4][8]float64
}

// meshPatches decodes Coons (6) and tensor-product (7) patches and
// tessellates them at 8, 4 or 2 divisions per side by patch count.
func (in *interp) meshPatches(r *bitReader, p *meshParams, m *device.Mesh, tensor bool) {
	const maxPatches = meshMaxTriangles / 8
	var patches []patch
	var prev patch
	havePrev := false
	nPts := 12
	if tensor {
		nPts = 16
	}
	for len(patches) < maxPatches {
		flag, ok := r.read(p.bpf)
		if !ok {
			break
		}
		if flag > 3 || (flag != 0 && !havePrev) {
			break
		}
		var pts [16]device.Point
		var cols [4][4]float64
		var raws [4][8]float64
		start, cstart := 0, 0
		if flag != 0 {
			// The new patch shares an edge and two corner colours with the previous one (Table 84).
			e := prevEdge(&prev, int(flag))
			copy(pts[:4], e.pts[:])
			cols[0], cols[1] = e.c0, e.c1
			raws[0], raws[1] = e.r0, e.r1
			start, cstart = 4, 2
		}
		for i := start; i < nPts; i++ {
			xr, ok1 := r.read(p.bpc)
			yr, ok2 := r.read(p.bpc)
			if !ok1 || !ok2 {
				goto done
			}
			cm := p.coordMax()
			pts[i] = device.Point{
				X: p.decode[0] + float64(float64(xr)*(p.decode[1]-p.decode[0]))/cm,
				Y: p.decode[2] + float64(float64(yr)*(p.decode[3]-p.decode[2]))/cm,
			}
		}
		for i := cstart; i < 4; i++ {
			c, raw, ok := p.readColorRaw(r)
			if !ok {
				goto done
			}
			cols[i], raws[i] = c, raw
		}
		r.align()
		prev = buildPatch(&pts, &cols, tensor)
		prev.raw = raws
		havePrev = true
		patches = append(patches, prev)
	}
done:
	n := len(patches)
	div := 8
	switch {
	case n > 32768:
		div = 2
	case n > 8192:
		div = 4
	}
	m.Patches, m.Div = n, div
	ncomp := p.nc
	m.PatchPoints = make([]float64, 0, 32*n)
	m.PatchParameters = make([]float64, 0, 4*ncomp*n)
	for i := range patches {
		for r := 0; r < 4; r++ {
			for c := 0; c < 4; c++ {
				pt := patches[i].g[r][c]
				m.PatchPoints = append(m.PatchPoints, pt.X, pt.Y)
			}
		}
		for c := 0; c < 4; c++ {
			m.PatchParameters = append(m.PatchParameters, patches[i].raw[c][:ncomp]...)
		}
	}
	perPatch := 2 * div * div
	for _, pt := range patches {
		if len(m.Triangles)/3+perPatch > meshMaxTriangles {
			m.Truncated = true
			break
		}
		tessellate(m, &pt, div)
	}
	if len(patches) >= maxPatches {
		m.Truncated = true
	}
}

type edge struct {
	pts    [4]device.Point
	c0, c1 [4]float64
	r0, r1 [8]float64
}

// prevEdge returns the edge of the previous patch a flag 1, 2 or 3 patch
// continues from.
func prevEdge(p *patch, flag int) edge {
	g := &p.g
	switch flag {
	case 1:
		return edge{[4]device.Point{g[0][3], g[1][3], g[2][3], g[3][3]}, p.c[1], p.c[2], p.raw[1], p.raw[2]}
	case 2:
		return edge{[4]device.Point{g[3][3], g[3][2], g[3][1], g[3][0]}, p.c[2], p.c[3], p.raw[2], p.raw[3]}
	}
	return edge{[4]device.Point{g[3][0], g[2][0], g[1][0], g[0][0]}, p.c[3], p.c[0], p.raw[3], p.raw[0]}
}

// buildPatch arranges the stream's control points into the 4x4 grid
// g[u][v] (ISO 32000-2 8.7.4.5.7, Table 85) and, for Coons patches, derives
// the four interior points.
func buildPatch(pts *[16]device.Point, cols *[4][4]float64, tensor bool) patch {
	var q patch
	g := &q.g
	g[0][0], g[0][1], g[0][2], g[0][3] = pts[0], pts[1], pts[2], pts[3]
	g[1][3], g[2][3], g[3][3] = pts[4], pts[5], pts[6]
	g[3][2], g[3][1], g[3][0] = pts[7], pts[8], pts[9]
	g[2][0], g[1][0] = pts[10], pts[11]
	if tensor {
		g[1][1], g[1][2], g[2][2], g[2][1] = pts[12], pts[13], pts[14], pts[15]
	} else {
		coons := func(a, b1, b2, c1, c2, d1, d2, e device.Point) device.Point {
			return device.Point{
				X: (float64(-4*a.X) + float64(6*(b1.X+b2.X)) - float64(2*(c1.X+c2.X)) + float64(3*(d1.X+d2.X)) - e.X) / 9,
				Y: (float64(-4*a.Y) + float64(6*(b1.Y+b2.Y)) - float64(2*(c1.Y+c2.Y)) + float64(3*(d1.Y+d2.Y)) - e.Y) / 9,
			}
		}
		g[1][1] = coons(g[0][0], g[0][1], g[1][0], g[0][3], g[3][0], g[3][1], g[1][3], g[3][3])
		g[1][2] = coons(g[0][3], g[0][2], g[1][3], g[0][0], g[3][3], g[3][2], g[1][0], g[3][0])
		g[2][1] = coons(g[3][0], g[3][1], g[2][0], g[3][3], g[0][0], g[0][1], g[2][3], g[0][3])
		g[2][2] = coons(g[3][3], g[3][2], g[2][3], g[3][0], g[0][3], g[0][2], g[2][0], g[0][0])
	}
	q.c = *cols
	return q
}

func bern(t float64) [4]float64 {
	s := 1 - t
	return [4]float64{float64(s * s * s), float64(3 * t * s * s), float64(3 * t * t * s), float64(t * t * t)}
}

func tessellate(m *device.Mesh, p *patch, div int) {
	base := uint32(len(m.Vertices))
	for iu := 0; iu <= div; iu++ {
		u := float64(iu) / float64(div)
		bu := bern(u)
		for iv := 0; iv <= div; iv++ {
			v := float64(iv) / float64(div)
			bv := bern(v)
			var x, y float64
			for i := 0; i < 4; i++ {
				for j := 0; j < 4; j++ {
					w := float64(bu[i] * bv[j])
					x += float64(w * p.g[i][j].X)
					y += float64(w * p.g[i][j].Y)
				}
			}
			var col [4]float64
			for k := 0; k < 4; k++ {
				c00, c01, c11, c10 := p.c[0][k], p.c[1][k], p.c[2][k], p.c[3][k]
				col[k] = float64(float64((1-u)*(1-v))*c00) + float64(float64((1-u)*v)*c01) +
					float64(float64(u*v)*c11) + float64(float64(u*(1-v))*c10)
			}
			m.Vertices = append(m.Vertices, device.MeshVertex{X: x, Y: y, V: col})
		}
	}
	stride := uint32(div + 1)
	for iu := 0; iu < div; iu++ {
		for iv := 0; iv < div; iv++ {
			i := base + uint32(iu)*stride + uint32(iv)
			m.Triangles = append(m.Triangles, i, i+1, i+stride, i+1, i+stride+1, i+stride)
		}
	}
}

var _ = math.Pi
