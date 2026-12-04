package onepdf

import (
	"bytes"
	"encoding/json"
	"io"
	"math"
	"recursiveai.org/go/onepdf/device"
	"strconv"
	"unicode/utf8"
)

// Identification of the extraction JSON form: a language-neutral rendering of
// a page's glyphs, words, lines and blocks, shared by every OnePDF library.
const (
	TextJSONFormat  = "onepdf.extraction"
	TextJSONVersion = 1
)

// TextJSONOption configures [WriteTextJSON] and [TextJSON].
type TextJSONOption interface {
	applyTextJSON(*textJSONConfig)
}

type textJSONOpt func(*textJSONConfig)

func (f textJSONOpt) applyTextJSON(c *textJSONConfig) { f(c) }

type textJSONConfig struct {
	glyphs bool
	indent bool
}

// WithJSONGlyphs sets whether the page's "glyphs" array is written. Default
// true. Without glyphs, each word's glyph indices still refer to the glyph
// list the page had.
func WithJSONGlyphs(on bool) TextJSONOption {
	return textJSONOpt(func(c *textJSONConfig) { c.glyphs = on })
}

// WithJSONIndent writes the JSON indented by two spaces. Default false.
func WithJSONIndent() TextJSONOption {
	return textJSONOpt(func(c *textJSONConfig) { c.indent = true })
}

// TextJSON returns the extraction JSON of pages (see [WriteTextJSON]).
func TextJSON(pages []*PageText, opts ...TextJSONOption) []byte {
	cfg := textJSONConfig{glyphs: true}
	for _, o := range opts {
		o.applyTextJSON(&cfg)
	}
	b := jsonBuilder{}
	b.str(`{"format":"` + TextJSONFormat + `","version":` + strconv.Itoa(TextJSONVersion) + `,"pageCount":` + strconv.Itoa(len(pages)) + `,"pages":[`)
	for i, p := range pages {
		if i > 0 {
			b.str(",")
		}
		b.page(p, cfg.glyphs)
	}
	b.str("]}")
	if !cfg.indent {
		return b.buf.Bytes()
	}
	var out bytes.Buffer
	if err := json.Indent(&out, b.buf.Bytes(), "", "  "); err != nil {
		return b.buf.Bytes()
	}
	return out.Bytes()
}

// WriteTextJSON writes the extraction JSON of pages to w: UTF-8 without a
// byte-order mark, numbers rounded to three decimals (ties to even) and
// written without exponent or trailing zeros, members in the documented
// order. All coordinates are in upright page space: points, origin at the
// bottom left, y up, with the page's rotation and box applied; a box is
// [left, bottom, right, top]. Glyphs are included unless [WithJSONGlyphs]
// says otherwise.
func WriteTextJSON(w io.Writer, pages []*PageText, opts ...TextJSONOption) error {
	_, err := w.Write(TextJSON(pages, opts...))
	return err
}

type jsonBuilder struct{ buf bytes.Buffer }

func (b *jsonBuilder) str(s string) { b.buf.WriteString(s) }

func (b *jsonBuilder) num(v float64) {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		b.buf.WriteByte('0')
		return
	}
	s := strconv.FormatFloat(v, 'f', 3, 64)
	if i := len(s); i > 0 {
		// Trim trailing zeros and a dangling point.
		for s[i-1] == '0' {
			i--
		}
		if s[i-1] == '.' {
			i--
		}
		s = s[:i]
	}
	if s == "-0" || s == "" {
		s = "0"
	}
	b.buf.WriteString(s)
}

func (b *jsonBuilder) boolean(v bool) {
	if v {
		b.buf.WriteString("true")
	} else {
		b.buf.WriteString("false")
	}
}

func (b *jsonBuilder) quote(s string) {
	b.buf.WriteByte('"')
	for i := 0; i < len(s); {
		c := s[i]
		switch {
		case c == '"':
			b.buf.WriteString(`\"`)
			i++
		case c == '\\':
			b.buf.WriteString(`\\`)
			i++
		case c == '\n':
			b.buf.WriteString(`\n`)
			i++
		case c == '\r':
			b.buf.WriteString(`\r`)
			i++
		case c == '\t':
			b.buf.WriteString(`\t`)
			i++
		case c < 0x20:
			b.buf.WriteString(`\u00`)
			b.buf.WriteByte("0123456789abcdef"[c>>4])
			b.buf.WriteByte("0123456789abcdef"[c&15])
			i++
		case c < utf8.RuneSelf:
			b.buf.WriteByte(c)
			i++
		default:
			r, n := utf8.DecodeRuneInString(s[i:])
			if r == utf8.RuneError && n == 1 {
				b.buf.WriteString(`\ufffd`)
			} else if r == 0x2028 || r == 0x2029 {
				b.buf.WriteString(`\u202`)
				b.buf.WriteByte("0123456789abcdef"[r&15])
			} else {
				b.buf.WriteString(s[i : i+n])
			}
			i += n
		}
	}
	b.buf.WriteByte('"')
}

func (b *jsonBuilder) rect(r [4]float64) {
	b.buf.WriteByte('[')
	for i, v := range r {
		if i > 0 {
			b.buf.WriteByte(',')
		}
		b.num(v)
	}
	b.buf.WriteByte(']')
}

func (b *jsonBuilder) page(p *PageText, glyphs bool) {
	b.str(`{"index":` + strconv.Itoa(p.Index) + `,"width":`)
	b.num(p.Width)
	b.str(`,"height":`)
	b.num(p.Height)
	b.str(`,"usedStructureTree":`)
	b.boolean(p.UsedStructureTree)
	b.str(`,"diagnostics":[`)
	for i, d := range p.Diagnostics {
		if i > 0 {
			b.str(",")
		}
		b.quote(d.Message)
	}
	b.str(`],"text":`)
	b.quote(p.readingTextAll())
	b.str(`,"blocks":[`)
	for i := range p.Blocks {
		if i > 0 {
			b.str(",")
		}
		b.block(&p.Blocks[i])
	}
	b.str("]")
	if glyphs {
		b.str(`,"glyphs":[`)
		for i := range p.glyphs {
			if i > 0 {
				b.str(",")
			}
			b.glyph(&p.glyphs[i])
		}
		b.str("]")
	}
	b.str("}")
}

var roleNames = [...]string{"body", "header", "footer"}

func (b *jsonBuilder) block(bl *TextBlock) {
	role := "body"
	if int(bl.Role) < len(roleNames) {
		role = roleNames[bl.Role]
	}
	b.str(`{"role":"` + role + `","table":`)
	b.boolean(bl.Table)
	b.str(`,"bounds":`)
	b.rect(rectArr(bl.Bounds))
	b.str(`,"lines":[`)
	for i := range bl.Lines {
		if i > 0 {
			b.str(",")
		}
		l := &bl.Lines[i]
		dir := "ltr"
		if l.RTL {
			dir = "rtl"
		}
		b.str(`{"direction":"` + dir + `","vertical":`)
		b.boolean(l.Vertical)
		b.str(`,"bounds":`)
		b.rect(rectArr(l.Bounds))
		b.str(`,"cells":[`)
		for k, c := range l.CellStarts {
			if k > 0 {
				b.str(",")
			}
			b.str(strconv.Itoa(c))
		}
		b.str(`],"text":`)
		b.quote(l.text)
		b.str(`,"words":[`)
		for k := range l.Words {
			if k > 0 {
				b.str(",")
			}
			w := &l.Words[k]
			b.str(`{"text":`)
			b.quote(w.Text)
			b.str(`,"bounds":`)
			b.rect(rectArr(w.Bounds))
			b.str(`,"visible":`)
			b.boolean(w.Visible)
			b.str(`,"glyphs":[`)
			for m, g := range w.Glyphs {
				if m > 0 {
					b.str(",")
				}
				b.str(strconv.Itoa(g))
			}
			b.str("]}")
		}
		b.str("]}")
	}
	b.str("]}")
}

func rectArr(r device.Rect) [4]float64 { return [4]float64{r.X0, r.Y0, r.X1, r.Y1} }

func (b *jsonBuilder) glyph(g *TextGlyph) {
	b.str(`{"text":`)
	b.quote(g.Text)
	b.str(`,"font":`)
	if g.Font == "" {
		b.str("null")
	} else {
		b.quote(g.Font)
	}
	b.str(`,"fontId":` + strconv.Itoa(g.FontID) + `,"size":`)
	b.num(g.Size())
	b.str(`,"matrix":[`)
	for i, v := range [6]float64{g.Matrix.A, g.Matrix.B, g.Matrix.C, g.Matrix.D, g.Matrix.E, g.Matrix.F} {
		if i > 0 {
			b.str(",")
		}
		b.num(v)
	}
	b.str(`],"advance":`)
	b.num(g.Advance)
	b.str(`,"bounds":`)
	b.rect(rectArr(g.Bounds()))
	b.str(`,"vertical":`)
	b.boolean(g.Vertical)
	b.str(`,"color":`)
	if g.Color < 0 {
		b.str("null")
	} else {
		const hexd = "0123456789abcdef"
		c := uint32(g.Color)
		b.str(`"#` + string([]byte{hexd[c>>20&15], hexd[c>>16&15], hexd[c>>12&15], hexd[c>>8&15], hexd[c>>4&15], hexd[c&15]}) + `"`)
	}
	b.str(`,"renderMode":` + strconv.Itoa(g.RenderMode) + `,"visible":`)
	b.boolean(!g.Invisible)
	b.str(`,"mcid":` + strconv.Itoa(g.MCID) + `}`)
}

// readingTextAll is the page's reading-order text, which the JSON always
// carries whatever mode the page was extracted with.
func (p *PageText) readingTextAll() string { return p.TextIn(TextReadingOrder) }
