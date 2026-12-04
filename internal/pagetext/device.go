package pagetext

import (
	"encoding/hex"
	"math"
	"strconv"

	"recursiveai.org/go/onepdf/device"
	"recursiveai.org/go/onepdf/internal/pdfstr"
	"recursiveai.org/go/onepdf/internal/textlayout"
)

// DefaultMaxGlyphs bounds the glyphs one page may show to text extraction. A
// retained glyph costs several hundred bytes, so this keeps one page well under
// a gigabyte; one string of millions of characters stops at the limit, counted
// before each glyph is built.
const DefaultMaxGlyphs = 1 << 19

// Device turns what a page shows into the glyphs the layout engine takes:
// a [device.Device] that records every shown character in upright page space.
// Text inside annotation appearances and Type 3 glyph procedures is not page
// text (a Type 3 run already carries its text).
type Device struct {
	MaxGlyphs int // glyphs one page may show; 0 means no bound
	device.Base

	glyphs   []textlayout.Glyph
	overflow bool

	Flip    device.Matrix // output space (y down) to upright page space
	width   float64
	height  float64
	fontIDs map[*device.Font]int
	side    textlayout.Side // font names and /ActualText strings the glyphs index
	lastFnt *device.Font    // the font of the previous run, whose id is lastID
	lastID  int32

	Clips []device.Rect // the clip bounds in page space, innermost last
	mc    []mcFrame
	span  spanState

	Skip int // depth of annotation and Type 3 content
	Slot int // glyph slots counted so far: one per glyph of every run that is read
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

// Result returns what the device recorded: the glyphs in content order, the page size in
// points, and whether the page showed more glyphs than MaxGlyphs.
func (d *Device) Result() (glyphs []textlayout.Glyph, width, height float64, overflow bool) {
	return d.glyphs, d.width, d.height, d.overflow
}

// Side returns the tables the recorded glyphs refer to; it is nil when no
// glyph refers to one.
func (d *Device) Side() *textlayout.Side {
	if len(d.side.Names) == 0 && len(d.side.Actuals) == 0 {
		return nil
	}
	return &d.side
}

// UseBuffer makes the device record into buf's storage, from its start, so that
// a caller extracting page after page does not allocate the glyphs each time.
func (d *Device) UseBuffer(buf []textlayout.Glyph) { d.glyphs = buf[:0] }

// TakeBuffer returns the storage the device recorded into (grown as needed)
// and detaches it; the device records nothing after that.
func (d *Device) TakeBuffer() []textlayout.Glyph {
	buf := d.glyphs
	d.glyphs = nil
	return buf
}

func NewDevice() *Device {
	return &Device{MaxGlyphs: DefaultMaxGlyphs, fontIDs: map[*device.Font]int{}, span: spanState{next: 1}}
}

// BeginPage learns the output size; the page's y axis points down in output
// space and up in the glyphs this device makes.
func (d *Device) BeginPage(p *device.Page) {
	d.width, d.height = p.Width, p.Height
	d.Flip = device.Matrix{A: 1, D: -1, F: p.Height}
	d.Clips = d.Clips[:0]
}

func (d *Device) Clip(path *device.Path, _ device.FillRule, st *device.State) {
	b := path.BoundsUnder(st.CTM).Transform(d.Flip)
	d.Clips = append(d.Clips, b)
}

// ClipText does not narrow the clip: text clips are not a reason to drop text.
func (d *Device) ClipText(runs []*device.GlyphRun, st *device.State) {
	d.Clips = append(d.Clips, device.InfiniteRect)
}

func (d *Device) PopClip() {
	if n := len(d.Clips); n > 0 {
		d.Clips = d.Clips[:n-1]
	}
}

func (d *Device) BeginAnnotation(*device.Annotation) { d.Skip++ }
func (d *Device) EndAnnotation() {
	if d.Skip > 0 {
		d.Skip--
	}
}
func (d *Device) BeginType3Glyph(*device.Type3Glyph, *device.State) { d.Skip++ }
func (d *Device) EndType3Glyph() {
	if d.Skip > 0 {
		d.Skip--
	}
}

func (d *Device) BeginMarkedContent(mc *device.MarkedContent) {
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

func (d *Device) EndMarkedContent() {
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
func (d *Device) innermostMCID() int {
	for i := len(d.mc) - 1; i >= 0; i-- {
		if d.mc[i].hasMCID {
			return d.mc[i].mcid
		}
	}
	return -1
}

func (d *Device) ShowText(run *device.GlyphRun, st *device.State) {
	if d.Skip > 0 || run == nil || d.overflow {
		return
	}
	size := run.Size
	if size == 0 {
		return
	}
	var clip device.Rect = device.InfiniteRect
	for _, c := range d.Clips {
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
	var fontID int32 = -1
	if run.Font != nil {
		if run.Font == d.lastFnt {
			fontID = d.lastID
		} else {
			id, ok := d.fontIDs[run.Font]
			if !ok {
				id = len(d.fontIDs)
				d.fontIDs[run.Font] = id
				// Font ids count up from zero, so a font's name is Names[id].
				d.side.Names = append(d.side.Names, pdfstr.StripSubsetTag(run.Font.BaseFont))
			}
			fontID = int32(id)
			d.lastFnt, d.lastID = run.Font, fontID
		}
	}
	nameIdx := fontID + 1
	mcid := int32(d.innermostMCID())
	first := d.Slot
	d.Slot += len(run.Glyphs)
	// Within a horizontal run only each glyph's offset changes, so the four
	// linear terms of the glyph-to-page matrix are worked out once. The offset
	// goes through the same products and sums, in the same order, as
	// GlyphMatrix followed by the multiplication with Flip.
	rm, ctm, flip := run.Matrix, st.CTM, d.Flip
	lin := device.Matrix{A: float64(run.Size * run.HScale), D: run.Size}.Mul(rm).Mul(ctm).Mul(flip)
	// A horizontal glyph's four linear terms are the run's, so they are checked
	// once; a glyph's own check is then its offset only.
	linOK := lin.A-lin.A == 0 && lin.B-lin.B == 0 && lin.C-lin.C == 0 && lin.D-lin.D == 0 && (lin.C != 0 || lin.D != 0)
	for i := range run.Glyphs {
		g := &run.Glyphs[i]
		text := g.Unicode
		if text == "" {
			if !g.HasGID && g.Width == 0 {
				continue
			}
			text = "\uFFFD"
		}
		if d.MaxGlyphs > 0 && len(d.glyphs) >= d.MaxGlyphs {
			d.overflow = true
			return
		}
		var m device.Matrix
		adv := g.Width
		if run.Vertical {
			// The box hangs from origin 1, the glyph origin plus the position
			// vector (ISO 32000-2 9.7.4.3); the advance is |w1|.
			m = device.Translate(g.VX, g.VY).Mul(run.GlyphMatrix(i, st.CTM))
			adv = math.Abs(g.W1)
			m = m.Mul(flip)
		} else {
			e0, f0 := g.X, g.Y+run.Rise
			e1 := float64(e0*rm.A) + float64(f0*rm.C) + rm.E
			f1 := float64(e0*rm.B) + float64(f0*rm.D) + rm.F
			e2 := float64(e1*ctm.A) + float64(f1*ctm.C) + ctm.E
			f2 := float64(e1*ctm.B) + float64(f1*ctm.D) + ctm.F
			m = lin
			m.E = float64(e2*flip.A) + float64(f2*flip.C) + flip.E
			m.F = float64(e2*flip.B) + float64(f2*flip.D) + flip.F
		}
		if run.Vertical {
			if !m.IsFinite() || (m.C == 0 && m.D == 0) { // the y axis has no length
				continue
			}
		} else if !linOK || m.E-m.E != 0 || m.F-m.F != 0 {
			continue
		}
		// The glyph is built where it will stay.
		d.glyphs = append(d.glyphs, textlayout.Glyph{
			Text: text, M: [6]float64{m.A, m.B, m.C, m.D, m.E, m.F}, Advance: adv,
			Vertical: run.Vertical, RenderMode: int8(run.Mode), Invisible: invisible,
			Color: color, MCID: mcid, FontID: fontID, Name: nameIdx, Source: int32(first + i),
		})
		tg := &d.glyphs[len(d.glyphs)-1]
		// The glyph origin lies on the glyph's box, so an origin inside the clip
		// settles the common case without measuring the box.
		if len(d.Clips) > 0 && !(m.E >= clip.X0 && m.E <= clip.X1 && m.F >= clip.Y0 && m.F <= clip.Y1) {
			b := tg.Bounds()
			if clip.Empty() || !clip.Intersects(device.Rect{X0: b[0], Y0: b[1], X1: b[2], Y1: b[3]}) {
				// A conservative test: the box misses every clip's bounds. A rotated
				// or curved clip never removes more than it should.
				tg.Clipped = true
			}
		}
		if d.span.cur != 0 {
			tg.Span = int32(d.span.cur)
			if d.span.pending {
				d.side.Actuals = append(d.side.Actuals, d.span.text)
				tg.Actual = int32(len(d.side.Actuals))
				d.span.pending = false
			}
		}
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
					out.actual, out.hasActual = pdfstr.Decode(string(b)), true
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
