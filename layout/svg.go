package layout

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"math"
	"recursiveai.org/go/onepdf/device"
	"strconv"
	"strings"
)

// SVGLimits bound what [ParseSVG] accepts and what drawing does. A zero field
// takes its default from [DefaultSVGLimits]; exceeding one is an error
// wrapping [ErrLimit]. Every bound is checked before the work it guards.
type SVGLimits struct {
	// MaxBytes is the size of the document (default 32 MiB).
	MaxBytes int
	// MaxElements is the number of elements (default 500000).
	MaxElements int
	// MaxDepth is the nesting of elements (default 256).
	MaxDepth int
	// MaxAttributesPerElement bounds the attributes of one element (default
	// 1024).
	MaxAttributesPerElement int
	// MaxNameLength bounds an element or attribute name in bytes (default
	// 256).
	MaxNameLength int
	// MaxNamespaceBindings bounds the xmlns declarations of the document
	// (default 256).
	MaxNamespaceBindings int
	// MaxInstances is the number of elements instantiated through use
	// (default 500000).
	MaxInstances int
	// MaxUseNesting is how deep references (use, gradients' href, patterns,
	// markers) may chain (default 32).
	MaxUseNesting int
	// MaxLayerDepth is how deep groups with opacity, a mask or a blend mode
	// may nest (default 32).
	MaxLayerDepth int
	// MaxPathSegments is the number of path segments over the picture,
	// after arcs are turned into curves (default 4000000).
	MaxPathSegments int
	// MaxCSSBytes, MaxCSSRules and MaxCSSMatchSteps bound the style sheets:
	// their size (default 1 MiB), the rules (default 20000) and the
	// selector matching steps (default 5000000).
	MaxCSSBytes      int
	MaxCSSRules      int
	MaxCSSMatchSteps int
	// MaxImageBytes bounds one embedded picture and MaxTotalImageBytes all
	// of them (default 16 MiB and 64 MiB).
	MaxImageBytes      int
	MaxTotalImageBytes int
	// MaxTextCharacters bounds the characters of text drawn, counted again
	// for each use copy (default 1000000).
	MaxTextCharacters int
	// MaxDrawn is the number of shapes drawn, use expansions counted
	// (default 500000).
	MaxDrawn int
}

// DefaultSVGLimits returns the default limits.
func DefaultSVGLimits() SVGLimits {
	return SVGLimits{MaxBytes: 32 << 20, MaxElements: 500000, MaxDepth: 256, MaxAttributesPerElement: 1024, MaxNameLength: 256,
		MaxNamespaceBindings: 256, MaxInstances: 500000, MaxUseNesting: 32, MaxLayerDepth: 32, MaxPathSegments: 4000000,
		MaxCSSBytes: 1 << 20, MaxCSSRules: 20000, MaxCSSMatchSteps: 5000000, MaxImageBytes: 16 << 20, MaxTotalImageBytes: 64 << 20,
		MaxTextCharacters: 1000000, MaxDrawn: 500000}
}

func (l SVGLimits) filled() SVGLimits {
	d := DefaultSVGLimits()
	pick := func(v *int, def int) {
		if *v <= 0 {
			*v = def
		}
	}
	pick(&l.MaxBytes, d.MaxBytes)
	pick(&l.MaxElements, d.MaxElements)
	pick(&l.MaxDepth, d.MaxDepth)
	pick(&l.MaxAttributesPerElement, d.MaxAttributesPerElement)
	pick(&l.MaxNameLength, d.MaxNameLength)
	pick(&l.MaxNamespaceBindings, d.MaxNamespaceBindings)
	pick(&l.MaxInstances, d.MaxInstances)
	pick(&l.MaxUseNesting, d.MaxUseNesting)
	pick(&l.MaxLayerDepth, d.MaxLayerDepth)
	pick(&l.MaxPathSegments, d.MaxPathSegments)
	pick(&l.MaxCSSBytes, d.MaxCSSBytes)
	pick(&l.MaxCSSRules, d.MaxCSSRules)
	pick(&l.MaxCSSMatchSteps, d.MaxCSSMatchSteps)
	pick(&l.MaxImageBytes, d.MaxImageBytes)
	pick(&l.MaxTotalImageBytes, d.MaxTotalImageBytes)
	pick(&l.MaxTextCharacters, d.MaxTextCharacters)
	pick(&l.MaxDrawn, d.MaxDrawn)
	return l
}

// ErrSVG is wrapped by the errors of [ParseSVG].
var ErrSVG = errors.New("layout: invalid SVG")

type svgNode struct {
	name     string
	attrs    map[string]string
	children []*svgNode
	// text is the character data of a "#text" node, kept only inside text,
	// tspan, title, desc and style elements.
	text           string
	parent         *svgNode
	index          int // position among the parent's element children
	nElems         int
	prevEl, lastEl *svgNode // the previous element sibling, and the last element child
	// important lists the properties a style sheet set with !important.
	important map[string]bool
}

// SVGImage is a parsed SVG picture. It is immutable and may be placed any
// number of times.
//
// Supported: svg with viewBox and preserveAspectRatio, g, defs, use, rect,
// circle, ellipse, line, polyline, polygon, path (every command, arcs
// included), linear and radial gradients (objectBoundingBox and
// userSpaceOnUse; gradientTransform and spreadMethod are ignored), the
// presentation attributes fill, stroke, stroke-width, stroke-linecap,
// stroke-linejoin, stroke-miterlimit, stroke-dasharray, stroke-dashoffset,
// fill-rule, fill-opacity, stroke-opacity, opacity, color and transform, and
// the style attribute. Text, images, filters, masks, clip paths and CSS
// style sheets are not drawn. Group opacity is applied to each shape instead
// of to the group as a whole. The text content is never run or fetched:
// scripts and external references are ignored.
type SVGImage struct {
	// Width and Height are the natural size in points, a CSS pixel being
	// 0.75 pt: the width and height attributes when set (percentages are not
	// resolved), else the viewBox size, else 100 by 100 pixels.
	Width, Height float64

	// Title and Description come from the root's title and desc elements.
	Title, Description string

	pxW, pxH  float64  // the size in CSS pixels
	notes     []string // what parsing dropped or approximated
	root      *svgNode
	vb        [4]float64
	hasVB     bool
	par       string
	ids       map[string]*svgNode
	limits    SVGLimits
	nodeCnt   int
	textBytes int
	images    map[*svgNode][]byte // decoded data: pictures
}

// ParseSVG reads an SVG document under the given limits (nil means
// [DefaultSVGLimits]). Errors wrap [ErrSVG], and [ErrLimit] when a limit was
// hit. It never reads files or the network.
func ParseSVG(data []byte, limits *SVGLimits) (*SVGImage, error) {
	var lim SVGLimits
	if limits != nil {
		lim = *limits
	}
	lim = lim.filled()
	if len(data) > lim.MaxBytes {
		return nil, fmt.Errorf("%w: %w: %d bytes", ErrSVG, ErrLimit, len(data))
	}
	dec := xml.NewDecoder(bytes.NewReader(data))
	dec.Strict = true
	dec.Entity = nil
	dec.CharsetReader = func(label string, in io.Reader) (io.Reader, error) { return in, nil }
	img := &SVGImage{ids: map[string]*svgNode{}, limits: lim, images: map[*svgNode][]byte{}}
	var stack []*svgNode
	bindings, textKeep := 0, 0
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("%w: %v", ErrSVG, err)
		}
		switch t := tok.(type) {
		case xml.Directive:
			// A DTD can declare entities that expand into one another; none is read.
			return nil, fmt.Errorf("%w: document type declarations and entities are refused", ErrSVG)
		case xml.CharData:
			if textKeep > 0 && len(stack) > 0 {
				if img.textBytes += len(t); img.textBytes > lim.MaxBytes {
					return nil, fmt.Errorf("%w: %w: text beyond %d bytes", ErrSVG, ErrLimit, lim.MaxBytes)
				}
				p := stack[len(stack)-1]
				p.children = append(p.children, &svgNode{name: "#text", text: string(t), parent: p, index: -1})
			}
		case xml.StartElement:
			if len(stack) >= lim.MaxDepth {
				return nil, fmt.Errorf("%w: %w: nesting deeper than %d", ErrSVG, ErrLimit, lim.MaxDepth)
			}
			img.nodeCnt++
			if img.nodeCnt > lim.MaxElements {
				return nil, fmt.Errorf("%w: %w: more than %d elements", ErrSVG, ErrLimit, lim.MaxElements)
			}
			if len(t.Name.Local) > lim.MaxNameLength {
				return nil, fmt.Errorf("%w: %w: an element name of %d bytes", ErrSVG, ErrLimit, len(t.Name.Local))
			}
			if len(t.Attr) > lim.MaxAttributesPerElement {
				return nil, fmt.Errorf("%w: %w: %d attributes on one element", ErrSVG, ErrLimit, len(t.Attr))
			}
			n := &svgNode{name: asciiLower(t.Name.Local), attrs: map[string]string{}}
			for _, a := range t.Attr {
				if len(a.Name.Local) > lim.MaxNameLength {
					return nil, fmt.Errorf("%w: %w: an attribute name of %d bytes", ErrSVG, ErrLimit, len(a.Name.Local))
				}
				if a.Name.Space == "xmlns" || a.Name.Space == "" && a.Name.Local == "xmlns" {
					if bindings++; bindings > lim.MaxNamespaceBindings {
						return nil, fmt.Errorf("%w: %w: more than %d namespace declarations", ErrSVG, ErrLimit, lim.MaxNamespaceBindings)
					}
				}
				name := asciiLower(a.Name.Local)
				if a.Name.Space != "" && a.Name.Space != "http://www.w3.org/1999/xlink" && a.Name.Space != "xmlns" && name != "href" {
					continue
				}
				n.attrs[name] = a.Value
			}
			if id := n.attrs["id"]; id != "" {
				if _, dup := img.ids[id]; !dup {
					img.ids[id] = n
				}
			}
			if len(stack) == 0 {
				if img.root != nil {
					return nil, fmt.Errorf("%w: more than one root element", ErrSVG)
				}
				img.root = n
			} else {
				p := stack[len(stack)-1]
				n.parent = p
				n.index = p.nElems
				p.nElems++
				n.prevEl, p.lastEl = p.lastEl, n
				p.children = append(p.children, n)
			}
			switch n.name {
			case "text", "tspan", "title", "desc", "style":
				textKeep++
			}
			img.noteElement(n)
			stack = append(stack, n)
		case xml.EndElement:
			if len(stack) > 0 {
				switch stack[len(stack)-1].name {
				case "text", "tspan", "title", "desc", "style":
					textKeep--
				}
				stack = stack[:len(stack)-1]
			}
		}
	}
	if img.root == nil || img.root.name != "svg" {
		return nil, fmt.Errorf("%w: the root element is not svg", ErrSVG)
	}
	r := img.root
	if vb := parseNumbers(r.attrs["viewbox"]); len(vb) == 4 && vb[2] > 0 && vb[3] > 0 {
		copy(img.vb[:], vb)
		img.hasVB = true
	}
	img.par = strings.TrimSpace(r.attrs["preserveaspectratio"])
	w, okw := parseLength(r.attrs["width"])
	h, okh := parseLength(r.attrs["height"])
	switch {
	case okw && okh:
	case img.hasVB && okw:
		h = w * img.vb[3] / img.vb[2]
	case img.hasVB && okh:
		w = h * img.vb[2] / img.vb[3]
	case img.hasVB:
		w, h = img.vb[2], img.vb[3]
	default:
		w, h = 100, 100
	}
	if !(w > 0 && h > 0 && w < 1e6 && h < 1e6) {
		return nil, fmt.Errorf("%w: size %g x %g", ErrSVG, w, h)
	}
	img.pxW, img.pxH = w, h
	img.Width, img.Height = float64(w*0.75), float64(h*0.75)
	img.Title, img.Description = img.rootText("title"), img.rootText("desc")
	if err := img.applyStyleSheets(); err != nil {
		return nil, err
	}
	if err := img.loadImages(); err != nil {
		return nil, err
	}
	// Draw once on a canvas that paints nothing, so every bound on drawing
	// (shapes, path segments, instances, layers, references, text) is met or
	// refused here, before layout.
	rd := &svgRender{img: img, cv: nullCanvas{}}
	st := defaultSvgStyle()
	st.m = device.Identity
	rd.node(img.root, st, 0, 0)
	if rd.err != nil {
		return nil, rd.err
	}
	return img, nil
}

func asciiLower(s string) string {
	b := []byte(s)
	for i, c := range b {
		if c >= 'A' && c <= 'Z' {
			b[i] = c + 32
		}
	}
	return string(b)
}

// parseLength reads a number with an optional unit (px, pt, in, cm, mm, pc) as
// CSS pixels, the unit of user space;
// a percentage or em is not a length here.
func parseLength(s string) (float64, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, false
	}
	units := []struct {
		u string
		k float64
	}{{"px", 1}, {"pt", 96.0 / 72}, {"in", 96}, {"cm", 96 / 2.54}, {"mm", 96 / 25.4}, {"pc", 16}}
	k := 1.0
	for _, u := range units {
		if strings.HasSuffix(s, u.u) {
			s, k = strings.TrimSpace(s[:len(s)-2]), u.k
			break
		}
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
		return 0, false
	}
	return v * k, true
}

// parseNumbers reads a list of numbers separated by spaces and commas.
func parseNumbers(s string) []float64 {
	var out []float64
	sc := &numScanner{s: s}
	for {
		v, ok := sc.number()
		if !ok {
			return out
		}
		out = append(out, v)
		if len(out) > 1<<16 {
			return out
		}
	}
}

type numScanner struct {
	s string
	i int
}

func (n *numScanner) skipSep() {
	for n.i < len(n.s) && (n.s[n.i] == ' ' || n.s[n.i] == ',' || n.s[n.i] == '\t' || n.s[n.i] == '\n' || n.s[n.i] == '\r') {
		n.i++
	}
}

// number reads one number, in the compact forms path data allows ("1.5.5",
// "-1-2", "1e-3").
func (n *numScanner) number() (float64, bool) {
	n.skipSep()
	st := n.i
	s := n.s
	i := n.i
	if i < len(s) && (s[i] == '+' || s[i] == '-') {
		i++
	}
	digits := 0
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		i++
		digits++
	}
	if i < len(s) && s[i] == '.' {
		i++
		for i < len(s) && s[i] >= '0' && s[i] <= '9' {
			i++
			digits++
		}
	}
	if digits == 0 {
		return 0, false
	}
	if i < len(s) && (s[i] == 'e' || s[i] == 'E') {
		j := i + 1
		if j < len(s) && (s[j] == '+' || s[j] == '-') {
			j++
		}
		if j < len(s) && s[j] >= '0' && s[j] <= '9' {
			for j < len(s) && s[j] >= '0' && s[j] <= '9' {
				j++
			}
			i = j
		}
	}
	v, err := strconv.ParseFloat(s[st:i], 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
		return 0, false
	}
	n.i = i
	return v, true
}

// ---- rendering ----

type svgPaint struct {
	set  bool
	none bool
	col  Color
	url  string
}

type svgStyle struct {
	fill, stroke         svgPaint
	strokeW              float64
	cap                  device.LineCap
	join                 device.LineJoin
	miter                float64
	dash                 []float64
	dashOff              float64
	evenOdd              bool
	fillOp, strokeOp, op float64
	color                Color
	m                    device.Matrix
	// Text properties; sizes are in user units.
	families  []string
	fontSize  float64
	weight    int
	italic    bool
	anchor    string
	letterSp  float64
	underline bool
	strike    bool
}

func defaultSvgStyle() svgStyle {
	return svgStyle{fill: svgPaint{set: true, col: Color{}}, stroke: svgPaint{none: true}, strokeW: 1, miter: 4, fillOp: 1, strokeOp: 1, op: 1, m: device.Identity, fontSize: 16, weight: 400}
}

// svgRender is one drawing of an image onto a canvas.
type svgRender struct {
	img   *SVGImage
	cv    Canvas
	drawn int
	segs  int
	err   error
	// eng shapes text; nil counts it without drawing.
	eng       *Engine
	chars     int
	instances int
	layers    int
}

// Draw paints the picture into r on the canvas: scaled by the viewBox and
// preserveAspectRatio to r and clipped to it. A limit hit while drawing
// (shapes or path segments) stops the drawing and is returned as an error
// wrapping [ErrLimit].
func (img *SVGImage) Draw(cv Canvas, r Frame) error { return img.draw(cv, r, img.par, nil) }

// DrawWith is Draw with fonts: text is shaped by the engine, with its
// default style and the fonts of its registry, and drawn as text. Draw, which
// has no fonts, leaves text out.
func (img *SVGImage) DrawWith(cv Canvas, r Frame, e *Engine) error {
	return img.draw(cv, r, img.par, e)
}

// draw paints into r with the given preserveAspectRatio value.
func (img *SVGImage) draw(cv Canvas, r Frame, par string, eng *Engine) error {
	rd := &svgRender{img: img, cv: cv, eng: eng}
	cv.Save()
	cv.ClipRect(r)
	st := defaultSvgStyle()
	st.m = img.viewTransform(r, par)
	rd.node(img.root, st, 0, 0)
	cv.Restore()
	return rd.err
}

func (img *SVGImage) viewTransform(r Frame, parAttr string) device.Matrix {
	vx, vy, vw, vh := 0.0, 0.0, img.pxW, img.pxH
	if img.hasVB {
		vx, vy, vw, vh = img.vb[0], img.vb[1], img.vb[2], img.vb[3]
	}
	sx, sy := r.W/vw, r.H/vh
	par := strings.Fields(parAttr)
	if len(par) > 0 && par[0] == "defer" {
		par = par[1:]
	}
	align := "xMidYMid"
	slice := false
	if len(par) > 0 {
		align = par[0]
	}
	if len(par) > 1 && par[1] == "slice" {
		slice = true
	}
	if align == "none" {
		return device.Matrix{A: sx, D: sy, E: r.X - float64(vx*sx), F: r.Y - float64(vy*sy)}
	}
	s := min(sx, sy)
	if slice {
		s = max(sx, sy)
	}
	tx, ty := r.X-float64(vx*s), r.Y-float64(vy*s)
	extraX, extraY := r.W-float64(vw*s), r.H-float64(vh*s)
	switch {
	case strings.Contains(align, "xMid"):
		tx += float64(extraX / 2)
	case strings.Contains(align, "xMax"):
		tx += extraX
	}
	switch {
	case strings.Contains(align, "YMid"):
		ty += float64(extraY / 2)
	case strings.Contains(align, "YMax"):
		ty += extraY
	}
	return device.Matrix{A: s, D: s, E: tx, F: ty}
}

func (rd *svgRender) fail(err error) {
	if rd.err == nil {
		rd.err = err
	}
}

// node draws an element and its children. use is the nesting of use
// elements being expanded; depth bounds the recursion by the parser's limit.
func (rd *svgRender) node(n *svgNode, parent svgStyle, use, depth int) {
	if rd.err != nil || depth > rd.img.limits.MaxDepth+rd.img.limits.MaxUseNesting*rd.img.limits.MaxDepth {
		return
	}
	switch n.name {
	case "defs", "lineargradient", "radialgradient", "clippath", "mask", "symbol", "style", "script", "title", "desc", "metadata", "filter", "pattern", "marker", "foreignobject", "#text":
		return
	}
	if use > 0 {
		if rd.instances++; rd.instances > rd.img.limits.MaxInstances {
			rd.fail(fmt.Errorf("%w: %w: more than %d elements instantiated by use", ErrSVG, ErrLimit, rd.img.limits.MaxInstances))
			return
		}
	}
	st := rd.style(n, parent)
	if rd.isLayer(n) {
		if rd.layers++; rd.layers > rd.img.limits.MaxLayerDepth {
			rd.fail(fmt.Errorf("%w: %w: groups with opacity, a mask or a blend mode nested deeper than %d", ErrSVG, ErrLimit, rd.img.limits.MaxLayerDepth))
			return
		}
		defer func() { rd.layers-- }()
	}
	switch n.name {
	case "svg", "g", "a", "switch":
		for _, c := range n.children {
			rd.node(c, st, use, depth+1)
		}
	case "text":
		rd.text(n, st)
	case "image":
		rd.picture(n, st)
	case "use":
		if use >= rd.img.limits.MaxUseNesting {
			rd.fail(fmt.Errorf("%w: %w: references nested deeper than %d", ErrSVG, ErrLimit, rd.img.limits.MaxUseNesting))
			return
		}
		ref := strings.TrimPrefix(strings.TrimSpace(n.attrs["href"]), "#")
		t := rd.img.ids[ref]
		if t == nil {
			return
		}
		x, _ := parseLength(n.attrs["x"])
		y, _ := parseLength(n.attrs["y"])
		st.m = device.Matrix{A: 1, D: 1, E: x, F: y}.Mul(st.m)
		rd.node(t, st, use+1, depth+1)
	default:
		if p := rd.shape(n); p != nil {
			rd.paint(p, &st)
		}
	}
}

func (rd *svgRender) style(n *svgNode, parent svgStyle) svgStyle {
	st := parent
	attrs := n.attrs
	if css, ok := attrs["style"]; ok {
		merged := map[string]string{}
		for k, v := range attrs {
			merged[k] = v
		}
		for _, d := range parseDecls(css) {
			if !n.important[d.prop] {
				merged[d.prop] = d.val
			}
		}
		attrs = merged
	}
	if hasInherit(attrs) {
		m := make(map[string]string, len(attrs))
		for k, v := range attrs {
			if asciiLower(strings.TrimSpace(v)) != "inherit" {
				m[k] = v
			}
		}
		attrs = m
	}
	num := func(k string, dst *float64) {
		if v, ok := attrs[k]; ok {
			if f, err := strconv.ParseFloat(strings.TrimSpace(v), 64); err == nil && f >= 0 && f <= 1e9 {
				*dst = f
			}
		}
	}
	if v, ok := attrs["color"]; ok {
		if c, ok := parseSvgColor(v, st.color); ok {
			st.color = c
		}
	}
	if v, ok := attrs["fill"]; ok {
		st.fill = parseSvgPaint(v, st.color, st.fill)
	}
	if v, ok := attrs["stroke"]; ok {
		st.stroke = parseSvgPaint(v, st.color, st.stroke)
	}
	if v, ok := attrs["stroke-width"]; ok {
		if f, ok := parseLength(v); ok && f >= 0 {
			st.strokeW = f
		}
	}
	switch attrs["stroke-linecap"] {
	case "round":
		st.cap = device.RoundCap
	case "square":
		st.cap = device.ProjectingCap
	case "butt":
		st.cap = device.ButtCap
	}
	switch attrs["stroke-linejoin"] {
	case "round":
		st.join = device.RoundJoin
	case "bevel":
		st.join = device.BevelJoin
	case "miter":
		st.join = device.MiterJoin
	}
	num("stroke-miterlimit", &st.miter)
	if v, ok := attrs["stroke-dasharray"]; ok {
		d := parseNumbers(v)
		sum := 0.0
		for _, f := range d {
			if f < 0 {
				sum = -1
				break
			}
			sum += f
		}
		if sum > 0 {
			if len(d)%2 == 1 {
				d = append(d, d...)
			}
			st.dash = d
		} else {
			st.dash = nil
		}
	}
	if v, ok := attrs["stroke-dashoffset"]; ok {
		if f, ok := parseLength(v); ok {
			st.dashOff = f
		}
	}
	switch attrs["fill-rule"] {
	case "evenodd":
		st.evenOdd = true
	case "nonzero":
		st.evenOdd = false
	}
	num("fill-opacity", &st.fillOp)
	num("stroke-opacity", &st.strokeOp)
	if v, ok := attrs["opacity"]; ok {
		if f, err := strconv.ParseFloat(strings.TrimSpace(v), 64); err == nil && f >= 0 {
			st.op *= min(f, 1)
		}
	}
	st.fillOp, st.strokeOp = min(st.fillOp, 1), min(st.strokeOp, 1)
	svgTextStyle(&st, attrs)
	if v, ok := attrs["transform"]; ok {
		st.m = parseSvgTransform(v).Mul(st.m)
	}
	return st
}

func parseSvgPaint(v string, cur Color, old svgPaint) svgPaint {
	v = strings.TrimSpace(v)
	switch {
	case v == "none":
		return svgPaint{none: true}
	case strings.HasPrefix(v, "url("):
		end := strings.IndexByte(v, ')')
		if end < 0 {
			return old
		}
		id := strings.Trim(strings.TrimSpace(v[4:end]), "'\"")
		p := svgPaint{set: true, url: strings.TrimPrefix(id, "#")}
		// A fallback colour after the reference is used when it is missing.
		if c, ok := parseSvgColor(strings.TrimSpace(v[end+1:]), cur); ok {
			p.col = c
		}
		return p
	}
	if c, ok := parseSvgColor(v, cur); ok {
		return svgPaint{set: true, col: c}
	}
	return old
}

var svgNamedColors = map[string]Color{
	"black": {0, 0, 0}, "white": {255, 255, 255}, "red": {255, 0, 0}, "green": {0, 128, 0}, "blue": {0, 0, 255},
	"yellow": {255, 255, 0}, "cyan": {0, 255, 255}, "aqua": {0, 255, 255}, "magenta": {255, 0, 255}, "fuchsia": {255, 0, 255},
	"gray": {128, 128, 128}, "grey": {128, 128, 128}, "silver": {192, 192, 192}, "maroon": {128, 0, 0}, "olive": {128, 128, 0},
	"lime": {0, 255, 0}, "teal": {0, 128, 128}, "navy": {0, 0, 128}, "purple": {128, 0, 128}, "orange": {255, 165, 0},
	"pink": {255, 192, 203}, "brown": {165, 42, 42}, "gold": {255, 215, 0}, "darkgray": {169, 169, 169}, "darkgrey": {169, 169, 169},
	"lightgray": {211, 211, 211}, "lightgrey": {211, 211, 211}, "darkred": {139, 0, 0}, "darkgreen": {0, 100, 0}, "darkblue": {0, 0, 139},
	"lightblue": {173, 216, 230}, "lightgreen": {144, 238, 144}, "indigo": {75, 0, 130}, "violet": {238, 130, 238}, "coral": {255, 127, 80},
	"crimson": {220, 20, 60}, "tomato": {255, 99, 71}, "turquoise": {64, 224, 208}, "tan": {210, 180, 140}, "beige": {245, 245, 220},
}

func parseSvgColor(v string, current Color) (Color, bool) {
	v = asciiLower(strings.TrimSpace(v))
	switch {
	case v == "currentcolor":
		return current, true
	case strings.HasPrefix(v, "#"):
		h := v[1:]
		hex := func(s string) (uint8, bool) {
			n, err := strconv.ParseUint(s, 16, 8)
			return uint8(n), err == nil
		}
		switch len(h) {
		case 3, 4:
			r, ok1 := hex(strings.Repeat(h[0:1], 2))
			g, ok2 := hex(strings.Repeat(h[1:2], 2))
			b, ok3 := hex(strings.Repeat(h[2:3], 2))
			return Color{r, g, b}, ok1 && ok2 && ok3
		case 6, 8:
			r, ok1 := hex(h[0:2])
			g, ok2 := hex(h[2:4])
			b, ok3 := hex(h[4:6])
			return Color{r, g, b}, ok1 && ok2 && ok3
		}
		return Color{}, false
	case strings.HasPrefix(v, "rgb(") || strings.HasPrefix(v, "rgba("):
		in := v[strings.IndexByte(v, '(')+1:]
		in = strings.TrimSuffix(in, ")")
		parts := strings.FieldsFunc(in, func(r rune) bool { return r == ',' || r == ' ' || r == '/' })
		if len(parts) < 3 {
			return Color{}, false
		}
		var c [3]uint8
		for i := 0; i < 3; i++ {
			p := parts[i]
			pct := strings.HasSuffix(p, "%")
			f, err := strconv.ParseFloat(strings.TrimSuffix(p, "%"), 64)
			if err != nil || math.IsNaN(f) {
				return Color{}, false
			}
			if pct {
				f = f * 255 / 100
			}
			c[i] = uint8(math.Round(min(max(f, 0), 255)))
		}
		return Color{c[0], c[1], c[2]}, true
	}
	c, ok := svgNamedColors[v]
	return c, ok
}

// parseSvgTransform reads a transform list.
func parseSvgTransform(s string) device.Matrix {
	m := device.Identity
	for len(s) > 0 {
		s = strings.TrimLeft(s, " ,\t\r\n")
		open := strings.IndexByte(s, '(')
		cl := strings.IndexByte(s, ')')
		if open < 0 || cl < open {
			break
		}
		name := asciiLower(strings.TrimSpace(s[:open]))
		a := parseNumbers(s[open+1 : cl])
		s = s[cl+1:]
		var t device.Matrix
		ok := true
		switch {
		case name == "translate" && len(a) >= 1:
			t = device.Matrix{A: 1, D: 1, E: a[0]}
			if len(a) > 1 {
				t.F = a[1]
			}
		case name == "scale" && len(a) >= 1:
			t = device.Matrix{A: a[0], D: a[0]}
			if len(a) > 1 {
				t.D = a[1]
			}
		case name == "rotate" && len(a) >= 1:
			r := a[0] * math.Pi / 180
			c, sn := math.Cos(r), math.Sin(r)
			t = device.Matrix{A: c, B: sn, C: -sn, D: c}
			if len(a) >= 3 {
				t = device.Matrix{A: 1, D: 1, E: -a[1], F: -a[2]}.Mul(t).Mul(device.Matrix{A: 1, D: 1, E: a[1], F: a[2]})
			}
		case name == "skewx" && len(a) >= 1:
			t = device.Matrix{A: 1, C: math.Tan(a[0] * math.Pi / 180), D: 1}
		case name == "skewy" && len(a) >= 1:
			t = device.Matrix{A: 1, B: math.Tan(a[0] * math.Pi / 180), D: 1}
		case name == "matrix" && len(a) == 6:
			t = device.Matrix{A: a[0], B: a[1], C: a[2], D: a[3], E: a[4], F: a[5]}
		default:
			ok = false
		}
		if ok {
			// A list applies right to left: later items act first.
			m = t.Mul(m)
		}
	}
	return m
}

// shape builds the path of a basic shape or path element, in user space.
func (rd *svgRender) shape(n *svgNode) *device.Path {
	at := func(k string) float64 { v, _ := parseLength(n.attrs[k]); return v }
	p := &device.Path{}
	switch n.name {
	case "rect":
		x, y, w, h := at("x"), at("y"), at("width"), at("height")
		if !(w > 0 && h > 0) {
			return nil
		}
		rx, okx := parseLength(n.attrs["rx"])
		ry, oky := parseLength(n.attrs["ry"])
		switch {
		case okx && !oky:
			ry = rx
		case oky && !okx:
			rx = ry
		}
		rx, ry = min(max(rx, 0), w/2), min(max(ry, 0), h/2)
		if rx == 0 || ry == 0 {
			p.Move(x, y)
			p.Line(x+w, y)
			p.Line(x+w, y+h)
			p.Line(x, y+h)
			p.Close()
			return p
		}
		const k = 0.5522847498307936
		p.Move(x+rx, y)
		p.Line(x+w-rx, y)
		p.Cubic(x+w-rx+float64(rx*k), y, x+w, y+ry-float64(ry*k), x+w, y+ry)
		p.Line(x+w, y+h-ry)
		p.Cubic(x+w, y+h-ry+float64(ry*k), x+w-rx+float64(rx*k), y+h, x+w-rx, y+h)
		p.Line(x+rx, y+h)
		p.Cubic(x+rx-float64(rx*k), y+h, x, y+h-ry+float64(ry*k), x, y+h-ry)
		p.Line(x, y+ry)
		p.Cubic(x, y+ry-float64(ry*k), x+rx-float64(rx*k), y, x+rx, y)
		p.Close()
	case "circle", "ellipse":
		cx, cy := at("cx"), at("cy")
		rx, ry := at("r"), at("r")
		if n.name == "ellipse" {
			rx, ry = at("rx"), at("ry")
		}
		if !(rx > 0 && ry > 0) {
			return nil
		}
		const k = 0.5522847498307936
		p.Move(cx+rx, cy)
		p.Cubic(cx+rx, cy+float64(ry*k), cx+float64(rx*k), cy+ry, cx, cy+ry)
		p.Cubic(cx-float64(rx*k), cy+ry, cx-rx, cy+float64(ry*k), cx-rx, cy)
		p.Cubic(cx-rx, cy-float64(ry*k), cx-float64(rx*k), cy-ry, cx, cy-ry)
		p.Cubic(cx+float64(rx*k), cy-ry, cx+rx, cy-float64(ry*k), cx+rx, cy)
		p.Close()
	case "line":
		p.Move(at("x1"), at("y1"))
		p.Line(at("x2"), at("y2"))
	case "polyline", "polygon":
		pts := parseNumbers(n.attrs["points"])
		if len(pts) < 4 {
			return nil
		}
		for i := 0; i+1 < len(pts); i += 2 {
			if i == 0 {
				p.Move(pts[0], pts[1])
			} else {
				p.Line(pts[i], pts[i+1])
			}
		}
		if n.name == "polygon" {
			p.Close()
		}
	case "path":
		rd.pathData(n.attrs["d"], p)
	default:
		return nil
	}
	rd.segs += len(p.Verbs)
	if rd.segs > rd.img.limits.MaxPathSegments {
		rd.fail(fmt.Errorf("%w: %w: more than %d path segments", ErrSVG, ErrLimit, rd.img.limits.MaxPathSegments))
		return nil
	}
	if len(p.Verbs) == 0 {
		return nil
	}
	return p
}

// pathData parses the d attribute (SVG 1.1 section 8.3) into p; a syntax
// error ends the path at the last good segment, as the specification asks.
func (rd *svgRender) pathData(d string, p *device.Path) {
	sc := &numScanner{s: d}
	var cx, cy, sx, sy float64 // current point and subpath start
	var lcx, lcy float64       // last control point for S and T
	var prev byte              // previous command
	var cmd byte
	count := 0
	for {
		sc.skipSep()
		if sc.i >= len(d) {
			return
		}
		c := d[sc.i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') {
			cmd = c
			sc.i++
			if cmd == 'z' || cmd == 'Z' {
				p.Close()
				cx, cy = sx, sy
				prev = 'z'
				continue
			}
		} else if cmd == 0 || cmd == 'z' || cmd == 'Z' {
			return
		} else if cmd == 'M' {
			cmd = 'L'
		} else if cmd == 'm' {
			cmd = 'l'
		}
		rel := cmd >= 'a'
		up := cmd &^ 0x20
		args := map[byte]int{'M': 2, 'L': 2, 'H': 1, 'V': 1, 'C': 6, 'S': 4, 'Q': 4, 'T': 2, 'A': 7}[up]
		if args == 0 {
			return
		}
		var a [7]float64
		for i := 0; i < args; i++ {
			if up == 'A' && (i == 3 || i == 4) {
				sc.skipSep()
				if sc.i >= len(d) || (d[sc.i] != '0' && d[sc.i] != '1') {
					return
				}
				a[i] = float64(d[sc.i] - '0')
				sc.i++
				continue
			}
			v, ok := sc.number()
			if !ok {
				return
			}
			a[i] = v
		}
		ox, oy := 0.0, 0.0
		if rel {
			ox, oy = cx, cy
		}
		count++
		if count > rd.img.limits.MaxPathSegments {
			rd.fail(fmt.Errorf("%w: %w: more than %d path segments", ErrSVG, ErrLimit, rd.img.limits.MaxPathSegments))
			return
		}
		switch up {
		case 'M':
			cx, cy = a[0]+ox, a[1]+oy
			sx, sy = cx, cy
			p.Move(cx, cy)
		case 'L':
			cx, cy = a[0]+ox, a[1]+oy
			p.Line(cx, cy)
		case 'H':
			cx = a[0] + ox
			p.Line(cx, cy)
		case 'V':
			cy = a[0] + oy
			p.Line(cx, cy)
		case 'C':
			p.Cubic(a[0]+ox, a[1]+oy, a[2]+ox, a[3]+oy, a[4]+ox, a[5]+oy)
			lcx, lcy = a[2]+ox, a[3]+oy
			cx, cy = a[4]+ox, a[5]+oy
		case 'S':
			x1, y1 := cx, cy
			if prev == 'C' || prev == 'S' {
				x1, y1 = 2*cx-lcx, 2*cy-lcy
			}
			p.Cubic(x1, y1, a[0]+ox, a[1]+oy, a[2]+ox, a[3]+oy)
			lcx, lcy = a[0]+ox, a[1]+oy
			cx, cy = a[2]+ox, a[3]+oy
		case 'Q', 'T':
			var qx, qy, ex, ey float64
			if up == 'Q' {
				qx, qy, ex, ey = a[0]+ox, a[1]+oy, a[2]+ox, a[3]+oy
			} else {
				qx, qy = cx, cy
				if prev == 'Q' || prev == 'T' {
					qx, qy = 2*cx-lcx, 2*cy-lcy
				}
				ex, ey = a[0]+ox, a[1]+oy
			}
			p.Cubic(cx+2*(qx-cx)/3, cy+2*(qy-cy)/3, ex+2*(qx-ex)/3, ey+2*(qy-ey)/3, ex, ey)
			lcx, lcy = qx, qy
			cx, cy = ex, ey
		case 'A':
			ex, ey := a[5]+ox, a[6]+oy
			svgArc(p, cx, cy, a[0], a[1], a[2], a[3] != 0, a[4] != 0, ex, ey)
			cx, cy = ex, ey
		}
		prev = up
		if len(p.Verbs) > 4*rd.img.limits.MaxPathSegments {
			rd.fail(fmt.Errorf("%w: %w: more than %d path segments", ErrSVG, ErrLimit, rd.img.limits.MaxPathSegments))
			return
		}
	}
}

// svgArc appends an elliptical arc from (x0, y0) to (x, y) as cubic curves,
// by the endpoint to centre conversion of SVG 1.1 appendix F.6.
func svgArc(p *device.Path, x0, y0, rx, ry, rotDeg float64, large, sweep bool, x, y float64) {
	if x0 == x && y0 == y {
		return
	}
	rx, ry = math.Abs(rx), math.Abs(ry)
	if rx == 0 || ry == 0 {
		p.Line(x, y)
		return
	}
	phi := rotDeg * math.Pi / 180
	cp, sp := math.Cos(phi), math.Sin(phi)
	dx, dy := (x0-x)/2, (y0-y)/2
	x1 := float64(cp*dx) + float64(sp*dy)
	y1 := float64(-sp*dx) + float64(cp*dy)
	lam := float64(x1*x1)/float64(rx*rx) + float64(y1*y1)/float64(ry*ry)
	if lam > 1 {
		s := math.Sqrt(lam)
		rx, ry = rx*s, ry*s
	}
	num := float64(float64(rx*rx)*float64(ry*ry)) - float64(float64(rx*rx)*float64(y1*y1)) - float64(float64(ry*ry)*float64(x1*x1))
	den := float64(float64(rx*rx)*float64(y1*y1)) + float64(float64(ry*ry)*float64(x1*x1))
	co := 0.0
	if den != 0 && num > 0 {
		co = math.Sqrt(num / den)
	}
	if large == sweep {
		co = -co
	}
	cxp, cyp := co*rx*y1/ry, -co*ry*x1/rx
	cx := float64(cp*cxp) - float64(sp*cyp) + float64((x0+x)/2)
	cy := float64(sp*cxp) + float64(cp*cyp) + float64((y0+y)/2)
	ang := func(ux, uy, vx, vy float64) float64 {
		return math.Atan2(float64(ux*vy)-float64(uy*vx), float64(ux*vx)+float64(uy*vy))
	}
	t1 := ang(1, 0, (x1-cxp)/rx, (y1-cyp)/ry)
	dt := ang((x1-cxp)/rx, (y1-cyp)/ry, (-x1-cxp)/rx, (-y1-cyp)/ry)
	if !sweep && dt > 0 {
		dt -= 2 * math.Pi
	} else if sweep && dt < 0 {
		dt += 2 * math.Pi
	}
	n := int(math.Ceil(math.Abs(dt)/(math.Pi/2) - 1e-9))
	n = max(n, 1)
	step := dt / float64(n)
	k := 4.0 / 3 * math.Tan(step/4)
	pt := func(t float64) (float64, float64, float64, float64) {
		c, s := math.Cos(t), math.Sin(t)
		// Point and derivative on the unit circle, mapped to the ellipse.
		px := float64(float64(rx*c)*cp) - float64(float64(ry*s)*sp) + cx
		py := float64(float64(rx*c)*sp) + float64(float64(ry*s)*cp) + cy
		dx := -float64(float64(rx*s)*cp) - float64(float64(ry*c)*sp)
		dy := -float64(float64(rx*s)*sp) + float64(float64(ry*c)*cp)
		return px, py, dx, dy
	}
	t := t1
	for i := 0; i < n; i++ {
		ax, ay, adx, ady := pt(t)
		bx, by, bdx, bdy := pt(t + step)
		if i == n-1 {
			bx, by = x, y
		}
		p.Cubic(ax+float64(k*adx), ay+float64(k*ady), bx-float64(k*bdx), by-float64(k*bdy), bx, by)
		t += step
	}
}

// paint draws a shape with the computed style.
func (rd *svgRender) paint(p *device.Path, st *svgStyle) {
	rd.drawn++
	if rd.drawn > rd.img.limits.MaxDrawn {
		rd.fail(fmt.Errorf("%w: %w: more than %d shapes drawn", ErrSVG, ErrLimit, rd.img.limits.MaxDrawn))
		return
	}
	dev := p.Transform(st.m)
	scale := math.Sqrt(math.Abs(float64(st.m.A*st.m.D) - float64(st.m.B*st.m.C)))
	cv := rd.cv
	// Fill.
	if st.fill.set && !st.fill.none && st.fillOp*st.op > 0 {
		cv.Save()
		cv.SetOpacity(st.fillOp * st.op)
		if g, bbox, ok := rd.gradient(st.fill, p, st.m); ok {
			cv.ClipPath(dev, st.evenOdd)
			cv.FillGradient(bbox, 0, g)
		} else if st.fill.url == "" || st.fill.col != (Color{}) {
			col := st.fill.col
			cv.DrawPath(dev, &PathStyle{Fill: &col, EvenOdd: st.evenOdd})
		}
		cv.Restore()
	}
	if st.stroke.set && !st.stroke.none && st.strokeW > 0 && st.strokeOp*st.op > 0 {
		cv.Save()
		cv.SetOpacity(st.strokeOp * st.op)
		col := st.stroke.col
		if g, _, ok := rd.gradient(st.stroke, p, st.m); ok && len(g.Stops) > 0 {
			col = g.Stops[0].Color
		}
		ps := &PathStyle{Stroke: &col, Width: st.strokeW * scale, Cap: st.cap, Join: st.join, MiterLimit: st.miter}
		for _, d := range st.dash {
			ps.Dash = append(ps.Dash, d*scale)
		}
		ps.DashPhase = st.dashOff * scale
		cv.DrawPath(dev, ps)
		cv.Restore()
	}
}

// gradient resolves a paint that refers to a gradient. It returns the
// gradient in the fractions of the shape's device-space bounding box and that
// box, which is the rectangle to fill after clipping to the shape. The
// bounding box is of the transformed path; a rotated shape gets the gradient
// across its device-space box.
func (rd *svgRender) gradient(pt svgPaint, p *device.Path, m device.Matrix) (*Gradient, Frame, bool) {
	if pt.url == "" {
		return nil, Frame{}, false
	}
	n := rd.img.ids[pt.url]
	if n == nil || (n.name != "lineargradient" && n.name != "radialgradient") {
		return nil, Frame{}, false
	}
	bb, ok := pathFrame(p)
	if !ok || bb.W <= 0 || bb.H <= 0 {
		return nil, Frame{}, false
	}
	stops := rd.stops(n, 0)
	if len(stops) == 0 {
		return nil, Frame{}, false
	}
	if len(stops) == 1 {
		stops = append(stops, GradientStop{Pos: 1, Color: stops[0].Color})
	}
	start := n
	attr := func(k string) (string, bool) {
		cur := start
		for hop := 0; hop < 8 && cur != nil; hop++ {
			if v, ok := cur.attrs[k]; ok {
				return v, true
			}
			cur = rd.img.ids[strings.TrimPrefix(cur.attrs["href"], "#")]
		}
		return "", false
	}
	dev := p.Transform(m)
	db, _ := pathFrame(dev)
	units, _ := attr("gradientunits")
	user := units == "userSpaceOnUse"
	coord := func(name string, def float64, horizontal bool) float64 {
		v, ok := attr(name)
		if !ok {
			return def
		}
		v = strings.TrimSpace(v)
		pct := strings.HasSuffix(v, "%")
		f, err := strconv.ParseFloat(strings.TrimSuffix(v, "%"), 64)
		if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
			return def
		}
		if pct {
			f /= 100
			if user {
				return f // fraction of the viewport, approximated by the shape box below
			}
		}
		if !user && !pct {
			return f
		}
		if user {
			// Map a user-space position to a fraction of the shape's box.
			if horizontal {
				return (f - bb.X) / bb.W
			}
			return (f - bb.Y) / bb.H
		}
		return f
	}
	g := &Gradient{Stops: stops}
	if start.name == "lineargradient" {
		g.Points = &[4]float64{coord("x1", 0, true), coord("y1", 0, false), coord("x2", 1, true), coord("y2", 0, false)}
	} else {
		cx, cy := coord("cx", 0.5, true), coord("cy", 0.5, false)
		r := coord("r", 0.5, true)
		g.Kind = GradientRadial
		g.Center = &[2]float64{cx, cy}
		// Position 1 lies at distance Extent times the farthest corner.
		far := math.Hypot(max(cx, 1-cx)*db.W, max(cy, 1-cy)*db.H)
		if far > 0 {
			g.Extent = r * db.W / far
		}
		if g.Extent <= 0 {
			g.Extent = 1
		}
	}
	if g.Validate() != nil {
		return nil, Frame{}, false
	}
	return g, db, true
}

// stops reads the stops of a gradient, following href for a gradient that
// has none of its own.
func (rd *svgRender) stops(n *svgNode, hop int) []GradientStop {
	var out []GradientStop
	prev := 0.0
	for _, c := range n.children {
		if c.name != "stop" {
			continue
		}
		off := 0.0
		if v := strings.TrimSpace(c.attrs["offset"]); v != "" {
			pct := strings.HasSuffix(v, "%")
			if f, err := strconv.ParseFloat(strings.TrimSuffix(v, "%"), 64); err == nil {
				off = f
				if pct {
					off /= 100
				}
			}
		}
		off = min(max(off, prev), 1)
		prev = off
		col := Color{}
		style := c.attrs["style"]
		sc := c.attrs["stop-color"]
		for _, decl := range strings.Split(style, ";") {
			if k, v, ok := strings.Cut(decl, ":"); ok && strings.TrimSpace(k) == "stop-color" {
				sc = v
			}
		}
		if cc, ok := parseSvgColor(sc, Color{}); ok {
			col = cc
		}
		out = append(out, GradientStop{Pos: off, Color: col})
		if len(out) > 256 {
			break
		}
	}
	if len(out) == 0 && hop < 8 {
		if ref := rd.img.ids[strings.TrimPrefix(n.attrs["href"], "#")]; ref != nil && ref != n {
			return rd.stops(ref, hop+1)
		}
	}
	return out
}

// pathFrame is the box of every point of p, control points included. It is
// false for an empty path or one with a coordinate that is not finite.
func pathFrame(p *device.Path) (Frame, bool) {
	if p.Empty() {
		return Frame{}, false
	}
	r := p.Bounds()
	if !r.IsFinite() {
		return Frame{}, false
	}
	return Frame{X: r.X0, Y: r.Y0, W: r.X1 - r.X0, H: r.Y1 - r.Y0}, true
}
