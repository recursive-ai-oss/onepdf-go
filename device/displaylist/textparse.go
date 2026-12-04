package displaylist

import (
	"errors"
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"

	"recursiveai.org/go/onepdf/device"
)

// Errors returned (wrapped in a [*ParseError]) by [ParseText].
var (
	// ErrFormat means the text is not a display list of the known grammar.
	ErrFormat = errors.New("displaylist: malformed text")
	// ErrVersion means the header names a format version this package does
	// not read; readers must reject versions they do not know.
	ErrVersion = errors.New("displaylist: unknown format version")
	// ErrLimit means the text exceeds a parser limit.
	ErrLimit = errors.New("displaylist: text exceeds a limit")
)

// ParseError reports where and why a text could not be read.
type ParseError struct {
	// Line is the one-based line number.
	Line int
	// Err is ErrFormat, ErrVersion or ErrLimit.
	Err error
	// Msg says what was wrong.
	Msg string
}

// Error returns the problem with the line it was found on.
func (e *ParseError) Error() string {
	return fmt.Sprintf("displaylist: line %d: %s", e.Line, e.Msg)
}

// Unwrap returns the category.
func (e *ParseError) Unwrap() error { return e.Err }

// Parser limits.
const (
	// MaxTextSize is the largest text ReadText accepts.
	MaxTextSize = 1 << 30
	// maxLineSize bounds one record.
	maxLineSize = 64 << 20
	// maxFrames bounds nested pattern and soft-mask definitions.
	maxFrames = 64
)

// ReadText reads a whole text (at most [MaxTextSize] bytes) and parses it.
func ReadText(r io.Reader) (*List, error) {
	data, err := io.ReadAll(io.LimitReader(r, MaxTextSize+1))
	if err != nil {
		return nil, err
	}
	if len(data) > MaxTextSize {
		return nil, &ParseError{Line: 1, Err: ErrLimit, Msg: "text is larger than MaxTextSize"}
	}
	return ParseText(data)
}

type frame struct {
	rec *Recorder
	cur device.State
	// what the frame defines; nil for the root.
	// pending is true while the last gs line has not been used by a record.
	pending bool
	pat     *device.Pattern
	mask    *device.SoftMask
	maskID  int
	shading *device.Shading
}

type parser struct {
	frames []frame
	pats   map[int]*device.Pattern
	masks  map[int]*device.SoftMask
	fonts  map[string]*device.Font
	line   int
}

// ParseText reads the text format back into a list that writes the same text
// again. The indentation is ignored.
//
// Text keeps hashes where the interpreter had pixels, glyph outlines and
// functions, so the list holds what the text says and no more: images have
// digests but no samples, meshes have counts but no vertices, shading
// functions are three-point stand-ins that reproduce the printed colours,
// glyphs have no outlines, pattern cells and soft-mask content are parsed
// lists. Such a list replays and writes faithfully but is not meant to be
// drawn.
//
// A "gs" line sets the state of the records after it; a state applies to the
// record that follows, so a "gs" with nothing after it is dropped. The input
// is untrusted: it never panics, nesting is bounded, and nothing is
// allocated from a number the text claims.
func ParseText(data []byte) (*List, error) {
	p := &parser{
		pats:   map[int]*device.Pattern{},
		masks:  map[int]*device.SoftMask{},
		fonts:  map[string]*device.Font{},
		frames: []frame{{rec: NewRecorder(), cur: device.NewState()}},
	}
	text := string(data)
	p.line = 0
	first := true
	for len(text) > 0 {
		var ln string
		if i := strings.IndexByte(text, '\n'); i >= 0 {
			ln, text = text[:i], text[i+1:]
		} else {
			ln, text = text, ""
		}
		p.line++
		if len(ln) > maxLineSize {
			return nil, p.fail(ErrLimit, "line too long")
		}
		ln = strings.TrimRight(ln, "\r")
		ln = strings.TrimLeft(ln, " ")
		if ln == "" {
			continue
		}
		if first {
			first = false
			if err := p.header(ln); err != nil {
				return nil, err
			}
			continue
		}
		if err := p.record(ln); err != nil {
			return nil, err
		}
	}
	if first {
		return nil, p.fail(ErrFormat, "empty text")
	}
	if len(p.frames) != 1 {
		return nil, p.fail(ErrFormat, "unterminated definition")
	}
	if f := p.top(); f.pending {
		f.rec.NoteState(&f.cur)
	}
	return p.frames[0].rec.List(), nil
}

func (p *parser) fail(cat error, format string, args ...any) error {
	return &ParseError{Line: p.line, Err: cat, Msg: fmt.Sprintf(format, args...)}
}

func (p *parser) header(ln string) error {
	f := strings.Fields(ln)
	if len(f) != 2 || f[0] != headerMagic {
		return p.fail(ErrFormat, "missing %q header", headerMagic)
	}
	v, err := strconv.Atoi(f[1])
	if err != nil {
		return p.fail(ErrFormat, "bad version %q", f[1])
	}
	if v != FormatVersion {
		return p.fail(ErrVersion, "format version %d is not supported (this reader reads %d)", v, FormatVersion)
	}
	return nil
}

// tokens splits a line at spaces outside brackets, parentheses and angle
// brackets, so values like "[1 2 3]", "rgb(1 0 0)" and "<</A 1>>" stay whole.
func tokens(ln string) ([]string, bool) {
	var out []string
	depth, start := 0, -1
	for i := 0; i < len(ln); i++ {
		c := ln[i]
		switch c {
		case ' ':
			if depth == 0 {
				if start >= 0 {
					out = append(out, ln[start:i])
					start = -1
				}
				continue
			}
		case '[', '(', '<':
			depth++
		case ']', ')', '>':
			if depth > 0 {
				depth--
			}
		}
		if start < 0 {
			start = i
		}
	}
	if start >= 0 {
		out = append(out, ln[start:])
	}
	return out, depth == 0
}

// kvs gathers key=value fields; tokens that do not start a key continue the
// previous value (so "box=0 0 10 10" is one value).
type kvs map[string]string

func isKeyToken(t string) (string, string, bool) {
	i := strings.IndexByte(t, '=')
	if i <= 0 {
		return "", "", false
	}
	for j := 0; j < i; j++ {
		c := t[j]
		if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-') {
			return "", "", false
		}
	}
	return t[:i], t[i+1:], true
}

func gather(toks []string) kvs {
	m := kvs{}
	key := ""
	for _, t := range toks {
		if k, v, ok := isKeyToken(t); ok {
			key = k
			m[key] = v
		} else if key != "" {
			m[key] += " " + t
		}
	}
	return m
}

func (p *parser) top() *frame { return &p.frames[len(p.frames)-1] }

func (p *parser) record(ln string) error {
	toks, ok := tokens(ln)
	if !ok || len(toks) == 0 {
		return p.fail(ErrFormat, "unbalanced brackets")
	}
	word, rest := toks[0], toks[1:]
	f := p.top()
	rec := f.rec
	if f.pending && word != "gs" && !usesState(word) {
		// A state that was stated but not used is a note, not an omission.
		rec.NoteState(&f.cur)
		f.pending = false
	}
	if usesState(word) {
		f.pending = false
	}
	switch word {
	case "page":
		return p.page(rec, rest)
	case "end-page":
		rec.EndPage()
	case "gs":
		return p.gs(f, rest)
	case "fill", "fillstroke", "clip":
		if len(rest) < 1 {
			return p.fail(ErrFormat, "%s needs a fill rule", word)
		}
		rule := device.NonZero
		switch rest[0] {
		case "nonzero":
		case "evenodd":
			rule = device.EvenOdd
		default:
			return p.fail(ErrFormat, "unknown fill rule %q", rest[0])
		}
		path, err := p.path(rest[1:])
		if err != nil {
			return err
		}
		switch word {
		case "fill":
			rec.FillPath(path, rule, &f.cur)
		case "fillstroke":
			rec.FillStrokePath(path, rule, &f.cur)
		default:
			rec.Clip(path, rule, &f.cur)
		}
	case "stroke":
		path, err := p.path(rest)
		if err != nil {
			return err
		}
		rec.StrokePath(path, &f.cur)
	case "text-clip":
		rec.ClipText(nil, &f.cur)
	case "pop-clip":
		rec.PopClip()
	case "text":
		return p.text(f, rest)
	case "image":
		return p.image(f, rest)
	case "shading":
		sh, err := p.shading(rest)
		if err != nil {
			return err
		}
		if f.pat != nil && f.pat.Kind == device.ShadingPattern {
			f.shading = sh
		} else {
			rec.PaintShading(sh, &f.cur)
		}
	case "pattern-def":
		return p.patternDef(rest)
	case "end-pattern-def":
		if f.pat == nil {
			return p.fail(ErrFormat, "end-pattern-def without pattern-def")
		}
		f.pat.Cell = nil
		if f.pat.Kind == device.ShadingPattern {
			f.pat.Shading = f.shading
		} else {
			f.pat.Cell = f.rec.List()
		}
		p.frames = p.frames[:len(p.frames)-1]
	case "begin-softmask":
		return p.beginMask(rest)
	case "end-softmask":
		if f.mask == nil {
			return p.fail(ErrFormat, "end-softmask without begin-softmask")
		}
		f.mask.Content = f.rec.List()
		p.frames = p.frames[:len(p.frames)-1]
	case "begin-group":
		kv := gather(rest)
		bb, err := p.rect(kv["bbox"])
		if err != nil {
			return err
		}
		rec.BeginGroup(&device.Group{BBox: bb, Isolated: kv["isolated"] == "1", Knockout: kv["knockout"] == "1",
			ColorSpace: object(kv["cs"])}, &f.cur)
	case "end-group":
		rec.EndGroup()
	case "begin-mc":
		if len(rest) < 1 {
			return p.fail(ErrFormat, "begin-mc needs a tag")
		}
		rec.BeginMarkedContent(&device.MarkedContent{Tag: unescapeName(rest[0]), Props: object(gather(rest[1:])["props"])})
	case "end-mc":
		rec.EndMarkedContent()
	case "begin-annot":
		return p.beginAnnot(rec, rest)
	case "end-annot":
		rec.EndAnnotation()
	case "begin-glyph":
		return p.beginGlyph(f, rest)
	case "end-glyph":
		rec.EndType3Glyph()
	default:
		return p.fail(ErrFormat, "unknown record %q", word)
	}
	return nil
}

// usesState lists the records that take the graphics state of the last gs.
func usesState(word string) bool {
	switch word {
	case "fill", "fillstroke", "stroke", "clip", "text", "image", "shading", "begin-group", "begin-glyph":
		return true
	}
	return false
}

func object(s string) string {
	if s == "null" {
		return ""
	}
	return s
}

func (p *parser) num(s string) (float64, error) {
	switch s {
	case "nan":
		return math.NaN(), nil
	case "inf":
		return math.Inf(1), nil
	case "-inf":
		return math.Inf(-1), nil
	case "huge":
		return 1e14, nil
	case "-huge":
		return -1e14, nil
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil {
		var ne *strconv.NumError
		if errors.As(err, &ne) && ne.Err == strconv.ErrRange {
			return v, nil
		}
		return 0, p.fail(ErrFormat, "bad number %q", s)
	}
	return v, nil
}

// nums parses n numbers from the space-separated s (any count if n < 0).
func (p *parser) nums(s string, n int) ([]float64, error) {
	f := strings.Fields(s)
	if n >= 0 && len(f) != n {
		return nil, p.fail(ErrFormat, "expected %d numbers, got %q", n, s)
	}
	out := make([]float64, len(f))
	for i, t := range f {
		v, err := p.num(t)
		if err != nil {
			return nil, err
		}
		out[i] = v
	}
	return out, nil
}

func (p *parser) rect(s string) (device.Rect, error) {
	v, err := p.nums(s, 4)
	if err != nil {
		return device.Rect{}, err
	}
	return device.Rect{X0: v[0], Y0: v[1], X1: v[2], Y1: v[3]}, nil
}

func (p *parser) matrix(s string) (device.Matrix, error) {
	v, err := p.bracketed(s, '[', ']', 6)
	if err != nil {
		return device.Matrix{}, err
	}
	return device.Matrix{A: v[0], B: v[1], C: v[2], D: v[3], E: v[4], F: v[5]}, nil
}

func (p *parser) bracketed(s string, open, close byte, n int) ([]float64, error) {
	if len(s) < 2 || s[0] != open || s[len(s)-1] != close {
		return nil, p.fail(ErrFormat, "expected %c...%c, got %q", open, close, s)
	}
	return p.nums(s[1:len(s)-1], n)
}

func (p *parser) integer(s string) (int, error) {
	v, err := strconv.Atoi(s)
	if err != nil {
		return 0, p.fail(ErrFormat, "bad integer %q", s)
	}
	return v, nil
}

func (p *parser) hash(s string) (uint64, error) {
	v, err := strconv.ParseUint(s, 16, 64)
	if err != nil {
		return 0, p.fail(ErrFormat, "bad hash %q", s)
	}
	return v, nil
}

func (p *parser) page(rec *Recorder, rest []string) error {
	kv := gather(rest)
	box, err := p.rect(kv["box"])
	if err != nil {
		return err
	}
	rot, err := p.integer(kv["rotate"])
	if err != nil {
		return err
	}
	unit, err := p.num(kv["unit"])
	if err != nil {
		return err
	}
	scale, err := p.num(kv["scale"])
	if err != nil {
		return err
	}
	size, err := p.nums(kv["size"], 2)
	if err != nil {
		return err
	}
	base, err := p.matrix(kv["base"])
	if err != nil {
		return err
	}
	rec.BeginPage(&device.Page{Box: box, BoxName: device.PageBox(kv["name"]), Rotate: rot, UserUnit: unit,
		Scale: scale, Width: size[0], Height: size[1], Base: base})
	return nil
}

func (p *parser) path(toks []string) (*device.Path, error) {
	path := &device.Path{}
	for i := 0; i < len(toks); {
		var n int
		var verb device.Verb
		switch toks[i] {
		case "M":
			verb, n = device.VerbMove, 2
		case "L":
			verb, n = device.VerbLine, 2
		case "C":
			verb, n = device.VerbCubic, 6
		case "Z":
			path.Close()
			i++
			continue
		default:
			return nil, p.fail(ErrFormat, "unexpected %q in path", toks[i])
		}
		if i+n >= len(toks) {
			return nil, p.fail(ErrFormat, "path segment %q is short", toks[i])
		}
		var v [6]float64
		for j := 0; j < n; j++ {
			x, err := p.num(toks[i+1+j])
			if err != nil {
				return nil, err
			}
			v[j] = x
		}
		switch verb {
		case device.VerbMove:
			path.Move(v[0], v[1])
		case device.VerbLine:
			path.Line(v[0], v[1])
		default:
			path.Cubic(v[0], v[1], v[2], v[3], v[4], v[5])
		}
		i += n + 1
	}
	return path, nil
}

func unescapeName(s string) string {
	s = strings.TrimPrefix(s, "/")
	if strings.IndexByte(s, '#') < 0 {
		return s
	}
	var b []byte
	for i := 0; i < len(s); i++ {
		if s[i] == '#' && i+2 < len(s) {
			if v, err := strconv.ParseUint(s[i+1:i+3], 16, 8); err == nil {
				b = append(b, byte(v))
				i += 2
				continue
			}
		}
		b = append(b, s[i])
	}
	return string(b)
}

// spaceFromName reads "gray", "rgb", "icc3:128:00ff..." and the like.
func (p *parser) spaceFromName(s string) (device.ColorSpace, error) {
	switch s {
	case "gray":
		return device.ColorSpace{Kind: device.Gray}, nil
	case "rgb":
		return device.ColorSpace{Kind: device.RGB}, nil
	case "cmyk":
		return device.ColorSpace{Kind: device.CMYK}, nil
	case "calgray":
		return device.ColorSpace{Kind: device.CalGray}, nil
	case "calrgb":
		return device.ColorSpace{Kind: device.CalRGB}, nil
	case "lab":
		return device.ColorSpace{Kind: device.Lab}, nil
	}
	if strings.HasPrefix(s, "icc") {
		parts := strings.Split(s[3:], ":")
		if len(parts) == 1 {
			// icc<N> alone: an image or shading space, profile not stated.
			if n, err := strconv.Atoi(parts[0]); err == nil && n >= 1 && n <= 4 {
				return device.ColorSpace{Kind: device.ICC, Profile: &device.ICCProfile{N: n}}, nil
			}
		}
		if len(parts) == 3 {
			n, e1 := strconv.Atoi(parts[0])
			size, e2 := strconv.Atoi(parts[1])
			h, e3 := strconv.ParseUint(parts[2], 16, 64)
			if e1 == nil && e2 == nil && e3 == nil {
				return device.ColorSpace{Kind: device.ICC, Profile: device.NewICCProfileDigest(n, size, h)}, nil
			}
		}
	}
	return device.ColorSpace{}, p.fail(ErrFormat, "unknown colour space %q", s)
}

func (p *parser) color(s string) (device.Color, error) {
	i := strings.IndexByte(s, '(')
	if i < 0 || s[len(s)-1] != ')' {
		return device.Color{}, p.fail(ErrFormat, "bad colour %q", s)
	}
	name, args := s[:i], s[i+1:len(s)-1]
	if name == "pattern" {
		return p.patternColor(args)
	}
	sp, err := p.spaceFromName(name)
	if err != nil {
		return device.Color{}, err
	}
	v, err := p.nums(args, -1)
	if err != nil {
		return device.Color{}, err
	}
	if len(v) > 4 {
		return device.Color{}, p.fail(ErrFormat, "colour has %d components", len(v))
	}
	c := device.Color{Space: sp}
	copy(c.Comps[:], v)
	return c, nil
}

func (p *parser) patternColor(args string) (device.Color, error) {
	f := strings.Fields(args)
	if len(f) < 2 || !strings.HasPrefix(f[0], "#") {
		return device.Color{}, p.fail(ErrFormat, "bad pattern colour %q", args)
	}
	id, err := p.integer(f[0][1:])
	if err != nil {
		return device.Color{}, err
	}
	pat := p.pats[id]
	if pat == nil {
		return device.Color{}, p.fail(ErrFormat, "pattern #%d is not defined", id)
	}
	if len(f) == 2 {
		return device.PatternColor(pat, nil), nil
	}
	sp, err := p.spaceFromName(f[2])
	if err != nil {
		return device.Color{}, err
	}
	if len(f)-3 > 4 {
		return device.Color{}, p.fail(ErrFormat, "tint has too many components")
	}
	tint := device.Color{Space: sp}
	for j, t := range f[3:] {
		v, err := p.num(t)
		if err != nil {
			return device.Color{}, err
		}
		tint.Comps[j] = v
	}
	return device.PatternColor(pat, &tint), nil
}

func (p *parser) gs(f *frame, rest []string) error {
	if f.pending {
		f.rec.NoteState(&f.cur)
	}
	kv := gather(rest)
	st := device.NewState()
	var err error
	if v, ok := kv["ctm"]; ok {
		if st.CTM, err = p.matrix(v); err != nil {
			return err
		}
	}
	if v, ok := kv["fill"]; ok {
		if st.Fill, err = p.color(v); err != nil {
			return err
		}
	}
	if v, ok := kv["stroke"]; ok {
		if st.Stroke, err = p.color(v); err != nil {
			return err
		}
	}
	setNum := func(key string, dst *float64) error {
		if v, ok := kv[key]; ok {
			x, err := p.num(v)
			if err != nil {
				return err
			}
			*dst = x
		}
		return nil
	}
	for _, e := range []struct {
		k string
		d *float64
	}{{"lw", &st.LineWidth}, {"miter", &st.MiterLimit}, {"phase", &st.DashPhase}, {"flat", &st.Flatness},
		{"fa", &st.FillAlpha}, {"sa", &st.StrokeAlpha}} {
		if err := setNum(e.k, e.d); err != nil {
			return err
		}
	}
	if v, ok := kv["cap"]; ok {
		n, err := p.integer(v)
		if err != nil {
			return err
		}
		st.Cap = device.LineCap(n)
	}
	if v, ok := kv["join"]; ok {
		n, err := p.integer(v)
		if err != nil {
			return err
		}
		st.Join = device.LineJoin(n)
	}
	if v, ok := kv["dash"]; ok {
		d, err := p.bracketed(v, '[', ']', -1)
		if err != nil {
			return err
		}
		if len(d) > 0 {
			st.Dash = d
		}
	}
	if v, ok := kv["ri"]; ok {
		var known bool
		if st.Intent, known = device.ParseRenderingIntent(v); !known {
			st.IntentName = unescapeName(v)
		}
	}
	if v, ok := kv["bm"]; ok {
		st.Blend, _ = device.ParseBlendMode(v)
	}
	if v, ok := kv["sm"]; ok {
		id, err := p.integer(v)
		if err != nil {
			return err
		}
		if id != 0 {
			m := p.masks[id]
			if m == nil {
				return p.fail(ErrFormat, "soft mask %d is not defined", id)
			}
			st.SoftMask = m
		}
	}
	st.AlphaIsShape = kv["ais"] == "1"
	if op := kv["op"]; len(op) == 3 {
		st.FillOverprint = op[0] == '1'
		st.StrokeOverprint = op[1] == '1'
		st.OverprintMode = int(op[2] - '0')
		if op[2] < '0' || op[2] > '9' {
			st.OverprintMode = 0
		}
	}
	if kv["tk"] == "0" {
		st.TextKnockout = false
	}
	f.cur = st
	f.pending = true
	return nil
}

func (p *parser) font(name string) *device.Font {
	n := unescapeName(name)
	if f := p.fonts[n]; f != nil {
		return f
	}
	f := &device.Font{Name: n}
	p.fonts[n] = f
	return f
}

func (p *parser) text(f *frame, rest []string) error {
	kv := gather(rest)
	run := &device.GlyphRun{Font: p.font(kv["font"])}
	var err error
	for _, e := range []struct {
		k string
		d *float64
	}{{"size", &run.Size}, {"tc", &run.CharSpacing}, {"tw", &run.WordSpacing}, {"th", &run.HScale}, {"rise", &run.Rise}} {
		if *e.d, err = p.num(kv[e.k]); err != nil {
			return err
		}
	}
	mode, err := p.integer(kv["mode"])
	if err != nil || mode < 0 || mode > 7 {
		return p.fail(ErrFormat, "bad text mode %q", kv["mode"])
	}
	run.Mode = device.RenderMode(mode)
	if run.Matrix, err = p.matrix(kv["tm"]); err != nil {
		return err
	}
	run.Vertical = kv["vert"] == "1"
	adv, err := p.nums(kv["adv"], 2)
	if err != nil {
		return err
	}
	run.AdvX, run.AdvY = adv[0], adv[1]
	if run.Codes, err = p.unhex(kv["codes"]); err != nil {
		return err
	}
	gl := kv["glyphs"]
	if len(gl) < 2 || gl[0] != '[' || gl[len(gl)-1] != ']' {
		return p.fail(ErrFormat, "bad glyph list")
	}
	for _, e := range strings.Fields(gl[1 : len(gl)-1]) {
		g, err := p.glyph(e)
		if err != nil {
			return err
		}
		run.Glyphs = append(run.Glyphs, g)
	}
	f.rec.ShowText(run, &f.cur)
	return nil
}

func (p *parser) unhex(s string) ([]byte, error) {
	if len(s)%2 != 0 {
		return nil, p.fail(ErrFormat, "odd hex string")
	}
	out := make([]byte, len(s)/2)
	for i := range out {
		v, err := strconv.ParseUint(s[2*i:2*i+2], 16, 8)
		if err != nil {
			return nil, p.fail(ErrFormat, "bad hex %q", s)
		}
		out[i] = byte(v)
	}
	return out, nil
}

// glyph reads <code>@<x>,<y>,<w>[:g<id>][:u<hex>][:v<vx>,<vy>,<w1>].
func (p *parser) glyph(e string) (device.Glyph, error) {
	var g device.Glyph
	parts := strings.Split(e, ":")
	head := parts[0]
	at := strings.IndexByte(head, '@')
	if at < 0 {
		return g, p.fail(ErrFormat, "bad glyph %q", e)
	}
	code, err := strconv.ParseUint(head[:at], 10, 32)
	if err != nil {
		return g, p.fail(ErrFormat, "bad glyph code %q", head[:at])
	}
	g.Code = uint32(code)
	m := strings.Split(head[at+1:], ",")
	if len(m) != 3 {
		return g, p.fail(ErrFormat, "bad glyph metrics %q", head)
	}
	for i, d := range []*float64{&g.X, &g.Y, &g.Width} {
		if *d, err = p.num(m[i]); err != nil {
			return g, err
		}
	}
	for _, part := range parts[1:] {
		if part == "" {
			return g, p.fail(ErrFormat, "bad glyph %q", e)
		}
		switch part[0] {
		case 'g':
			id, err := strconv.ParseUint(part[1:], 10, 32)
			if err != nil {
				return g, p.fail(ErrFormat, "bad glyph id %q", part)
			}
			g.GID, g.HasGID = uint32(id), true
		case 'u':
			b, err := p.unhex(part[1:])
			if err != nil {
				return g, err
			}
			g.Unicode = string(b)
		case 'v':
			v := strings.Split(part[1:], ",")
			if len(v) != 3 {
				return g, p.fail(ErrFormat, "bad vertical metrics %q", part)
			}
			for i, d := range []*float64{&g.VX, &g.VY, &g.W1} {
				if *d, err = p.num(v[i]); err != nil {
					return g, err
				}
			}
		default:
			return g, p.fail(ErrFormat, "unknown glyph field %q", part)
		}
	}
	return g, nil
}

func (p *parser) beginGlyph(f *frame, rest []string) error {
	kv := gather(rest)
	code, err := p.integer(kv["code"])
	if err != nil {
		return err
	}
	adv, err := p.num(kv["adv"])
	if err != nil {
		return err
	}
	font := p.font(kv["font"])
	font.Type3 = true
	g := &device.Type3Glyph{Font: font, Code: code, Advance: adv}
	if n := kv["name"]; n != "none" {
		g.Name = unescapeName(n)
	}
	if u, ok := kv["u"]; ok {
		b, err := p.unhex(u)
		if err != nil {
			return err
		}
		g.Unicode = string(b)
	}
	f.rec.BeginType3Glyph(g, &f.cur)
	return nil
}

func (p *parser) beginAnnot(rec *Recorder, rest []string) error {
	if len(rest) < 1 {
		return p.fail(ErrFormat, "begin-annot needs a subtype")
	}
	kv := gather(rest[1:])
	r, err := p.rect(kv["rect"])
	if err != nil {
		return err
	}
	flags, err := p.integer(kv["flags"])
	if err != nil {
		return err
	}
	rec.BeginAnnotation(&device.Annotation{Subtype: unescapeName(rest[0]), Rect: r, Flags: flags, Generated: kv["generated"] == "1"})
	return nil
}

// image reads: image <inline|/Name> bytes=<n> fnv=<h> data=<finished> dict=<object>.
func (p *parser) image(f *frame, rest []string) error {
	if len(rest) < 1 {
		return p.fail(ErrFormat, "image needs a name")
	}
	kv := gather(rest[1:])
	img := &device.Image{Dict: object(kv["dict"])}
	if rest[0] != "inline" {
		img.Name = unescapeName(rest[0])
	}
	n, err := p.integer(kv["bytes"])
	if err != nil {
		return err
	}
	h, err := p.hash(kv["fnv"])
	if err != nil {
		return err
	}
	dig := &device.Digests{Encoded: h}
	if n < 0 {
		img.Unreadable = true
	} else {
		dig.EncodedLen = n
	}
	img.Digests = dig
	data := kv["data"]
	switch {
	case data == "none":
		img.Kind = device.ImageNone
	case data == "limit":
		img.Kind = device.ImageLimit
	case strings.HasPrefix(data, "encoded:"):
		img.Kind = device.ImageEncoded
		if img.Width, img.Height, err = p.dims(data[len("encoded:"):]); err != nil {
			return err
		}
	case strings.HasPrefix(data, "stencil:"):
		img.Kind = device.ImageStencil
		w, hh, found := strings.Cut(data[len("stencil:"):], ":")
		if !found {
			return p.fail(ErrFormat, "bad stencil data %q", data)
		}
		if img.Width, img.Height, err = p.dims(w); err != nil {
			return err
		}
		if dig.Samples, err = p.hash(hh); err != nil {
			return err
		}
	case strings.HasPrefix(data, "decoded:"):
		img.Kind = device.ImageDecoded
		s := data[len("decoded:"):]
		if i := strings.LastIndex(s, ":alpha="); i >= 0 {
			a := s[i+len(":alpha="):]
			s = s[:i]
			ad, ah, found := strings.Cut(a, ":")
			if !found {
				return p.fail(ErrFormat, "bad alpha %q", a)
			}
			aw, ahh, err := p.dims(ad)
			if err != nil {
				return err
			}
			img.Alpha = &device.Plane{Width: aw, Height: ahh}
			if dig.Alpha, err = p.hash(ah); err != nil {
				return err
			}
		}
		d, rem, found := strings.Cut(s, ":")
		if !found {
			return p.fail(ErrFormat, "bad decoded data %q", data)
		}
		if img.Width, img.Height, err = p.dims(d); err != nil {
			return err
		}
		k := strings.LastIndexByte(rem, ':')
		if k < 0 {
			return p.fail(ErrFormat, "bad decoded data %q", data)
		}
		if img.Space, err = p.spaceFromName(rem[:k]); err != nil {
			return err
		}
		if dig.Samples, err = p.hash(rem[k+1:]); err != nil {
			return err
		}
	default:
		return p.fail(ErrFormat, "unknown image data %q", data)
	}
	f.rec.DrawImage(img, &f.cur)
	return nil
}

func (p *parser) dims(s string) (int, int, error) {
	a, b, ok := strings.Cut(s, "x")
	if !ok {
		return 0, 0, p.fail(ErrFormat, "bad size %q", s)
	}
	w, err := p.integer(a)
	if err != nil {
		return 0, 0, err
	}
	h, err := p.integer(b)
	return w, h, err
}

// shading reads a "shading" record. Functions are not in the text, only the
// colours they gave; a stand-in function reproduces those exactly.
func (p *parser) shading(rest []string) (*device.Shading, error) {
	truncated := false
	kept := make([]string, 0, len(rest))
	for _, t := range rest {
		if t == "truncated" {
			truncated = true
		} else {
			kept = append(kept, t)
		}
	}
	kv := gather(kept)
	t, err := p.integer(kv["type"])
	if err != nil || t < 1 || t > 7 {
		return nil, p.fail(ErrFormat, "bad shading type %q", kv["type"])
	}
	sh := &device.Shading{Type: device.ShadingType(t), Matrix: device.Identity}
	if sh.Space, err = p.spaceFromName(kv["cs"]); err != nil {
		return nil, err
	}
	hasFn := kv["fn"] == "1"
	if v := kv["bbox"]; v != "none" {
		r, err := p.rect(v)
		if err != nil {
			return nil, err
		}
		sh.BBox = &r
	}
	if v := kv["bg"]; v != "none" {
		if sh.Background, err = p.bracketed(v, '(', ')', -1); err != nil {
			return nil, err
		}
		if sh.Background == nil {
			sh.Background = []float64{}
		}
	}
	sh.AntiAlias = kv["aa"] == "1"
	switch sh.Type {
	case device.FunctionShading:
		d, err := p.bracketed(kv["domain"], '(', ')', 4)
		if err != nil {
			return nil, err
		}
		copy(sh.Domain[:], d)
		if sh.Matrix, err = p.matrix(kv["matrix"]); err != nil {
			return nil, err
		}
		c, err := p.bracketed(kv["at-centre"], '(', ')', -1)
		if err != nil {
			return nil, err
		}
		if hasFn {
			sh.Function = &knotFunc{knots: [3][]float64{c, c, c}}
		}
	case device.AxialShading, device.RadialShading:
		nc := 4
		if sh.Type == device.RadialShading {
			nc = 6
		}
		co, err := p.bracketed(kv["coords"], '(', ')', nc)
		if err != nil {
			return nil, err
		}
		copy(sh.Coords[:], co)
		d, err := p.bracketed(kv["domain"], '(', ')', 2)
		if err != nil {
			return nil, err
		}
		copy(sh.Domain[:], d)
		if e := kv["extend"]; len(e) == 2 {
			sh.Extend = [2]bool{e[0] == '1', e[1] == '1'}
		}
		if hasFn {
			var kn [3][]float64
			for i, k := range [3]string{"at-start", "at-mid", "at-end"} {
				if kn[i], err = p.bracketed(kv[k], '(', ')', -1); err != nil {
					return nil, err
				}
			}
			sh.Function = &knotFunc{t0: d[0], t1: d[1], knots: kn}
		}
	default:
		nv, err := p.integer(kv["vertices"])
		if err != nil {
			return nil, err
		}
		nt, err := p.integer(kv["triangles"])
		if err != nil {
			return nil, err
		}
		m := &device.Mesh{Counts: &device.MeshCounts{Vertices: nv, Triangles: nt}}
		if v, ok := kv["patches"]; ok {
			if m.Patches, err = p.integer(v); err != nil {
				return nil, err
			}
		}
		if v, ok := kv["div"]; ok {
			if m.Div, err = p.integer(v); err != nil {
				return nil, err
			}
		}
		m.Truncated = truncated
		sh.Mesh = m
		if hasFn {
			sh.Function = &knotFunc{}
		}
	}
	return sh, nil
}

// knotFunc is the stand-in for a shading function read from text: it passes
// through the colours the text printed at the start, middle and end of the
// domain, linearly between them.
type knotFunc struct {
	t0, t1 float64
	knots  [3][]float64
}

func (k *knotFunc) Eval(in [2]float64, out []float64) {
	u := 0.0
	if k.t1 != k.t0 {
		u = (in[0] - k.t0) / (k.t1 - k.t0)
	}
	a, b, f := k.knots[0], k.knots[1], 0.0
	switch {
	case u <= 0:
		f = 0
	case u <= 0.5:
		f = u * 2
	case u < 1:
		a, b, f = k.knots[1], k.knots[2], (u-0.5)*2
	default:
		a, b, f = k.knots[1], k.knots[2], 1
	}
	for i := range out {
		var x, y float64
		if i < len(a) {
			x = a[i]
		}
		if i < len(b) {
			y = b[i]
		}
		out[i] = float64(x*(1-f)) + float64(y*f)
	}
}

func (p *parser) patternDef(rest []string) error {
	if len(rest) < 3 || !strings.HasPrefix(rest[0], "#") {
		return p.fail(ErrFormat, "bad pattern-def")
	}
	id, err := p.integer(rest[0][1:])
	if err != nil {
		return err
	}
	if len(p.frames) >= maxFrames {
		return p.fail(ErrLimit, "definitions nested too deeply")
	}
	kv := gather(rest[3:])
	pat := &device.Pattern{Name: unescapeName(rest[1])}
	if pat.Matrix, err = p.matrix(kv["matrix"]); err != nil {
		return err
	}
	switch rest[2] {
	case "tiling":
		pat.Kind = device.TilingPattern
		if pat.PaintType, err = p.integer(kv["paint"]); err != nil {
			return err
		}
		if pat.TilingType, err = p.integer(kv["tile"]); err != nil {
			return err
		}
		if pat.BBox, err = p.rect(kv["bbox"]); err != nil {
			return err
		}
		st, err := p.nums(kv["step"], 2)
		if err != nil {
			return err
		}
		pat.XStep, pat.YStep = st[0], st[1]
	case "shading":
		pat.Kind = device.ShadingPattern
	default:
		return p.fail(ErrFormat, "unknown pattern kind %q", rest[2])
	}
	p.pats[id] = pat
	p.frames = append(p.frames, frame{rec: NewRecorder(), cur: device.NewState(), pat: pat})
	return nil
}

func (p *parser) beginMask(rest []string) error {
	kv := gather(rest)
	id, err := p.integer(kv["id"])
	if err != nil {
		return err
	}
	if len(p.frames) >= maxFrames {
		return p.fail(ErrLimit, "definitions nested too deeply")
	}
	m := &device.SoftMask{}
	switch kv["type"] {
	case "luminosity":
	case "alpha":
		m.Type = device.AlphaMask
	default:
		return p.fail(ErrFormat, "unknown mask type %q", kv["type"])
	}
	if m.BBox, err = p.rect(kv["bbox"]); err != nil {
		return err
	}
	if bc := kv["bc"]; strings.HasPrefix(bc, "[") {
		if v, err := p.bracketed(bc, '[', ']', -1); err == nil {
			m.Backdrop = v
			if m.Backdrop == nil {
				m.Backdrop = []float64{}
			}
		}
	}
	m.Transfer = object(kv["tr"])
	if t := kv["trtable"]; t != "none" {
		b, err := p.unhex(t)
		if err != nil || len(b) != 256 {
			return p.fail(ErrFormat, "trtable must be 256 bytes of hex")
		}
		var tab [256]byte
		copy(tab[:], b)
		m.Table = &tab
	}
	p.masks[id] = m
	p.frames = append(p.frames, frame{rec: NewRecorder(), cur: device.NewState(), mask: m, maskID: id})
	return nil
}
