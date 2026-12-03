package onepdf

import (
	"encoding/hex"
	"math"
	"strconv"

	"recursiveai.org/go/onepdf/device"
	"recursiveai.org/go/onepdf/internal/textlayout"
)

// textMaxGlyphs bounds the glyphs one page may show to text extraction. A
// retained glyph costs several hundred bytes, so this keeps one page well under
// a gigabyte; one string of millions of characters stops at the limit, counted
// before each glyph is built.
const textMaxGlyphs = 1 << 19

// textDevice turns what a page shows into the glyphs the layout engine takes:
// a [device.Device] that records every shown character in upright page space.
// Text inside annotation appearances and Type 3 glyph procedures is not page
// text (a Type 3 run already carries its text).
type textDevice struct {
	device.Base

	glyphs   []textlayout.Glyph
	overflow bool

	flip    device.Matrix // output space (y down) to upright page space
	width   float64
	height  float64
	fontIDs map[*device.Font]int

	clips []device.Rect // the clip bounds in page space, innermost last
	mc    []mcFrame
	span  spanState

	skip int // depth of annotation and Type 3 content
}

type mcFrame struct {
	mcid       int
	hasMCID    bool
	isSpan     bool // the outermost sequence with /ActualText
	actualText string
}

type spanState struct {
	next    int  // number of the next span
	cur     int  // the open span, 0 for none
	pending bool // the open span's first glyph has not been shown
	text    string
}

func newTextDevice() *textDevice {
	return &textDevice{fontIDs: map[*device.Font]int{}, span: spanState{next: 1}}
}

// BeginPage learns the output size; the page's y axis points down in output
// space and up in the glyphs this device makes.
func (d *textDevice) BeginPage(p *device.Page) {
	d.width, d.height = p.Width, p.Height
	d.flip = device.Matrix{A: 1, D: -1, F: p.Height}
	d.clips = d.clips[:0]
}

func (d *textDevice) Clip(path *device.Path, _ device.FillRule, st *device.State) {
	b := path.BoundsUnder(st.CTM).Transform(d.flip)
	d.clips = append(d.clips, b)
}

// ClipText does not narrow the clip: text clips are not a reason to drop text.
func (d *textDevice) ClipText(runs []*device.GlyphRun, st *device.State) {
	d.clips = append(d.clips, device.InfiniteRect)
}

func (d *textDevice) PopClip() {
	if n := len(d.clips); n > 0 {
		d.clips = d.clips[:n-1]
	}
}

func (d *textDevice) BeginAnnotation(*device.Annotation) { d.skip++ }
func (d *textDevice) EndAnnotation() {
	if d.skip > 0 {
		d.skip--
	}
}
func (d *textDevice) BeginType3Glyph(*device.Type3Glyph, *device.State) { d.skip++ }
func (d *textDevice) EndType3Glyph() {
	if d.skip > 0 {
		d.skip--
	}
}

func (d *textDevice) BeginMarkedContent(mc *device.MarkedContent) {
	f := mcFrame{}
	if mc.Props != "" {
		pr := parseMarkedProps(mc.Props)
		f.mcid, f.hasMCID = pr.mcid, pr.hasMCID
		if pr.hasActual && d.span.cur == 0 {
			f.isSpan = true
			f.actualText = pr.actual
			d.span.cur = d.span.next
			d.span.next++
			d.span.pending = true
			d.span.text = pr.actual
		}
	}
	d.mc = append(d.mc, f)
}

func (d *textDevice) EndMarkedContent() {
	n := len(d.mc)
	if n == 0 {
		return
	}
	if d.mc[n-1].isSpan {
		d.span.cur = 0
		d.span.pending = false
	}
	d.mc = d.mc[:n-1]
}

// innermostMCID is the innermost /MCID among the open sequences.
func (d *textDevice) innermostMCID() int {
	for i := len(d.mc) - 1; i >= 0; i-- {
		if d.mc[i].hasMCID {
			return d.mc[i].mcid
		}
	}
	return -1
}

func (d *textDevice) ShowText(run *device.GlyphRun, st *device.State) {
	if d.skip > 0 || run == nil || d.overflow {
		return
	}
	size := run.Size
	if size == 0 {
		return
	}
	var clip device.Rect = device.InfiniteRect
	for _, c := range d.clips {
		clip = clip.Intersect(c)
	}
	invisible := run.Mode == device.TextInvisible || run.Mode == device.TextClip
	if !invisible {
		fillZero := st.FillAlpha == 0
		strokeZero := st.StrokeAlpha == 0
		switch {
		case run.Mode.Fills() && run.Mode.Strokes():
			invisible = fillZero && strokeZero
		case run.Mode.Fills():
			invisible = fillZero
		case run.Mode.Strokes():
			invisible = strokeZero
		}
	}
	color := textColor(&st.Fill)
	fontID := -1
	fontName := ""
	if run.Font != nil {
		id, ok := d.fontIDs[run.Font]
		if !ok {
			id = len(d.fontIDs)
			d.fontIDs[run.Font] = id
		}
		fontID = id
		fontName = stripSubsetTag(run.Font.BaseFont)
	}
	mcid := d.innermostMCID()
	for i := range run.Glyphs {
		g := &run.Glyphs[i]
		text := g.Unicode
		if text == "" {
			if !g.HasGID && g.Width == 0 {
				continue
			}
			text = "\uFFFD"
		}
		if len(d.glyphs) >= textMaxGlyphs {
			d.overflow = true
			return
		}
		m := run.GlyphMatrix(i, st.CTM)
		adv := g.Width
		if run.Vertical {
			// The box hangs from origin 1, the glyph origin plus the position
			// vector (ISO 32000-2 9.7.4.3); the advance is |w1|.
			m = device.Translate(g.VX, g.VY).Mul(m)
			adv = math.Abs(g.W1)
		}
		m = m.Mul(d.flip)
		if !m.IsFinite() || math.Hypot(m.C, m.D) == 0 {
			continue
		}
		tg := textlayout.Glyph{
			Text: text, M: [6]float64{m.A, m.B, m.C, m.D, m.E, m.F}, Advance: adv,
			Vertical: run.Vertical, RenderMode: int(run.Mode), Invisible: invisible,
			Color: color, MCID: mcid, FontID: fontID, Font: fontName,
		}
		b := tg.Bounds()
		if len(d.clips) > 0 && (clip.Empty() || !clip.Intersects(device.Rect{X0: b[0], Y0: b[1], X1: b[2], Y1: b[3]})) {
			// A conservative test: the box misses every clip's bounds. A rotated
			// or curved clip never removes more than it should.
			tg.Clipped = true
		}
		if d.span.cur != 0 {
			tg.Span = d.span.cur
			if d.span.pending {
				tg.ActualText, tg.HasActualText = d.span.text, true
				d.span.pending = false
			}
		}
		d.glyphs = append(d.glyphs, tg)
	}
}

// textColor is the fill colour as 0xRRGGBB for gray, RGB and CMYK (naively
// converted) and spaces with the same component count; -1 for patterns and Lab.
func textColor(c *device.Color) int32 {
	n := c.Space.NumComps()
	if c.Space.Kind == device.PatternSpace || c.Space.Kind == device.Lab || n == 0 {
		return -1
	}
	b := func(v float64) int32 {
		v = math.RoundToEven(float64(255 * v))
		if v < 0 {
			v = 0
		}
		if v > 255 {
			v = 255
		}
		return int32(v)
	}
	switch n {
	case 1:
		g := b(c.Comps[0])
		return g<<16 | g<<8 | g
	case 3:
		return b(c.Comps[0])<<16 | b(c.Comps[1])<<8 | b(c.Comps[2])
	case 4:
		k := 1 - c.Comps[3]
		return b(float64((1-c.Comps[0])*k))<<16 | b(float64((1-c.Comps[1])*k))<<8 | b(float64((1-c.Comps[2])*k))
	}
	return -1
}

// stripSubsetTag drops the six-capital-letter prefix of a subset font name
// (ISO 32000-2 9.6.4).
func stripSubsetTag(s string) string {
	if len(s) > 7 && s[6] == '+' {
		for i := 0; i < 6; i++ {
			if s[i] < 'A' || s[i] > 'Z' {
				return s
			}
		}
		return s[7:]
	}
	return s
}

type markedProps struct {
	mcid      int
	hasMCID   bool
	actual    string
	hasActual bool
}

// parseMarkedProps reads /MCID and /ActualText from a property list in the
// canonical object form (keys sorted, strings as hexadecimal). It scans once
// without recursion, and reads only the top-level entries.
func parseMarkedProps(s string) markedProps {
	var out markedProps
	i, n := 0, len(s)
	skipWS := func() {
		for i < n && (s[i] == ' ' || s[i] == '\n' || s[i] == '\t' || s[i] == '\r') {
			i++
		}
	}
	// token returns the next token and its kind: 'n' name, 'h' hex string,
	// 'o' open (<< or [), 'c' close, 'w' word (number, keyword, ...).
	token := func() (string, byte) {
		skipWS()
		if i >= n {
			return "", 0
		}
		switch c := s[i]; {
		case c == '/':
			j := i + 1
			for j < n && !isPropDelim(s[j]) {
				j++
			}
			t := s[i+1 : j]
			i = j
			return t, 'n'
		case c == '<' && i+1 < n && s[i+1] == '<':
			i += 2
			return "<<", 'o'
		case c == '<':
			j := i + 1
			for j < n && s[j] != '>' {
				j++
			}
			t := s[i+1 : j]
			if j < n {
				j++
			}
			i = j
			return t, 'h'
		case c == '>' && i+1 < n && s[i+1] == '>':
			i += 2
			return ">>", 'c'
		case c == '[':
			i++
			return "[", 'o'
		case c == ']':
			i++
			return "]", 'c'
		default:
			j := i
			for j < n && !isPropDelim(s[j]) && s[j] != ' ' {
				j++
			}
			if j == i {
				j = i + 1
			}
			t := s[i:j]
			i = j
			return t, 'w'
		}
	}
	t, k := token()
	if k != 'o' || t != "<<" {
		return out
	}
	for {
		key, kk := token()
		if kk != 'n' {
			return out
		}
		val, vk := token()
		switch vk {
		case 'o':
			depth := 1
			for depth > 0 {
				_, k2 := token()
				switch k2 {
				case 'o':
					depth++
				case 'c':
					depth--
				case 0:
					return out
				}
			}
		case 'c', 0:
			return out
		case 'w':
			// A reference is "n g R".
			if _, err := strconv.Atoi(val); err == nil {
				save := i
				a, ak := token()
				b, bk := token()
				if _, e := strconv.Atoi(a); !(ak == 'w' && bk == 'w' && e == nil && b == "R") {
					i = save
				}
			}
			if key == "MCID" {
				if v, err := strconv.Atoi(val); err == nil {
					out.mcid, out.hasMCID = v, true
				}
			}
		case 'h':
			if key == "ActualText" {
				if b, err := hex.DecodeString(val); err == nil {
					out.actual, out.hasActual = String(b).Text(), true
				}
			}
		}
		skipWS()
		if i < n && s[i] == '>' {
			return out
		}
		if i >= n {
			return out
		}
	}
}

func isPropDelim(c byte) bool {
	switch c {
	case ' ', '\n', '\t', '\r', '/', '<', '>', '[', ']', '(', ')':
		return true
	}
	return false
}
