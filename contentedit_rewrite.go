package onepdf

import (
	"math"
	"strconv"

	"recursiveai.org/go/onepdf/internal/writer"
)

// The content-stream rewriter. A caller that has found the operators of a
// stream (each as a byte span: its operands, the operator, and for an inline
// image everything up to EI) registers them here in order, then drops,
// replaces or surrounds some of them. The result is the stream written
// again: every untouched operator keeps its exact bytes, operators are
// separated by a line feed, and comments and the bytes between spans are
// gone (a comment can hold text from the page, and bytes after the last
// operator were never checked).
//
// Because every operator is written as a whole token run followed by a line
// feed, an edit can never glue two tokens together (ISO 32000-2 7.8.2: a
// token never spans operators; here nothing the caller writes touches the
// token before or after it).

// contentSeg is one registered operator.
type contentSeg struct {
	start, end int
	inline     bool // an inline image: copied verbatim, its data may hold any byte
	dropped    bool
	repl       []byte
	hasRepl    bool
	before     []byte
	after      []byte
}

// contentRewrite accumulates the edits of one content stream.
type contentRewrite struct {
	src    []byte
	segs   []contentSeg
	prefix []byte
	suffix []byte
}

func newContentRewrite(src []byte) *contentRewrite { return &contentRewrite{src: src} }

// add registers the operator occupying src[start:end] and returns its index.
// Spans must come in ascending order and not overlap, which the interpreter's
// reading order guarantees.
func (r *contentRewrite) add(start, end int, inline bool) int {
	if start < 0 {
		start = 0
	}
	if end > len(r.src) {
		end = len(r.src)
	}
	if end < start {
		end = start
	}
	r.segs = append(r.segs, contentSeg{start: start, end: end, inline: inline})
	return len(r.segs) - 1
}

// drop removes operator i.
func (r *contentRewrite) drop(i int) { r.segs[i].dropped = true }

// replace writes text in place of operator i. text is a run of complete
// tokens; it may be empty.
func (r *contentRewrite) replace(i int, text []byte) {
	r.segs[i].repl, r.segs[i].hasRepl, r.segs[i].dropped = text, true, false
}

// insertBefore writes text ahead of operator i.
func (r *contentRewrite) insertBefore(i int, text []byte) {
	r.segs[i].before = append(r.segs[i].before, text...)
}

// insertAfter writes text after operator i.
func (r *contentRewrite) insertAfter(i int, text []byte) {
	r.segs[i].after = append(r.segs[i].after, text...)
}

// changed reports whether anything was dropped, replaced or inserted.
func (r *contentRewrite) changed() bool {
	if len(r.prefix) > 0 || len(r.suffix) > 0 {
		return true
	}
	for i := range r.segs {
		s := &r.segs[i]
		if s.dropped || s.hasRepl || len(s.before) > 0 || len(s.after) > 0 {
			return true
		}
	}
	return false
}

// bytes writes the stream.
func (r *contentRewrite) bytes() []byte {
	out := make([]byte, 0, len(r.src)+len(r.prefix)+len(r.suffix)+64)
	out = contentAppendLine(out, r.prefix)
	for i := range r.segs {
		s := &r.segs[i]
		out = contentAppendLine(out, s.before)
		switch {
		case s.dropped:
		case s.hasRepl:
			out = contentAppendLine(out, s.repl)
		case s.inline:
			out = contentAppendLine(out, r.src[s.start:s.end])
		default:
			out = contentAppendLine(out, contentStripComments(r.src[s.start:s.end]))
		}
		out = contentAppendLine(out, s.after)
	}
	return contentAppendLine(out, r.suffix)
}

// contentAppendLine appends text and ends it with a line feed; empty text adds nothing.
func contentAppendLine(dst, text []byte) []byte {
	if len(text) == 0 {
		return dst
	}
	dst = append(dst, text...)
	if c := text[len(text)-1]; c != '\n' {
		dst = append(dst, '\n')
	}
	return dst
}

// contentStripComments returns span without its comments. It follows the
// token rules that matter for finding them: a % inside a literal string
// (balanced parentheses, backslash escapes) or a hexadecimal string is text.
// A comment ends at the next carriage return or line feed, which is kept.
func contentStripComments(span []byte) []byte {
	has := false
	for _, c := range span {
		if c == '%' {
			has = true
			break
		}
	}
	if !has {
		return span
	}
	out := make([]byte, 0, len(span))
	depth := 0
	for i := 0; i < len(span); i++ {
		c := span[i]
		switch {
		case depth > 0:
			out = append(out, c)
			switch c {
			case '\\':
				if i+1 < len(span) {
					i++
					out = append(out, span[i])
				}
			case '(':
				depth++
			case ')':
				depth--
			}
		case c == '(':
			depth = 1
			out = append(out, c)
		case c == '<' && i+1 < len(span) && span[i+1] != '<':
			j := i
			for j < len(span) && span[j] != '>' {
				j++
			}
			if j < len(span) {
				j++
			}
			out = append(out, span[i:j]...)
			i = j - 1
		case c == '<' || c == '>':
			out = append(out, c)
			if i+1 < len(span) && span[i+1] == c {
				i++
				out = append(out, c)
			}
		case c == '%':
			for i+1 < len(span) && span[i+1] != '\n' && span[i+1] != '\r' {
				i++
			}
			out = append(out, ' ')
		default:
			out = append(out, c)
		}
	}
	return out
}

// contentNumber formats a number for a content stream: no exponent, at most
// five decimals, no trailing zeros, never "-0".
func contentNumber(v float64) string {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return "0"
	}
	s := strconv.FormatFloat(v, 'f', 5, 64)
	if i := len(s) - 1; s[i] == '0' {
		for s[i] == '0' {
			i--
		}
		if s[i] == '.' {
			i--
		}
		s = s[:i+1]
	}
	if s == "-0" {
		return "0"
	}
	return s
}

// contentWriter builds a run of tokens, one space between them.
type contentWriter struct{ b []byte }

func (w *contentWriter) sep() {
	if n := len(w.b); n > 0 && w.b[n-1] != '\n' && w.b[n-1] != ' ' {
		w.b = append(w.b, ' ')
	}
}

// num writes a number.
func (w *contentWriter) num(v float64) *contentWriter {
	w.sep()
	w.b = append(w.b, contentNumber(v)...)
	return w
}

// op writes an operator keyword.
func (w *contentWriter) op(name string) *contentWriter {
	w.sep()
	w.b = append(w.b, name...)
	return w
}

// name writes /name.
func (w *contentWriter) name(n string) *contentWriter {
	w.sep()
	w.b = writer.AppendName(w.b, n)
	return w
}

// str writes a literal string.
func (w *contentWriter) str(s []byte) *contentWriter {
	w.sep()
	w.b = writer.AppendString(w.b, string(s))
	return w
}

// raw writes a prepared run of tokens.
func (w *contentWriter) raw(s string) *contentWriter {
	w.sep()
	w.b = append(w.b, s...)
	return w
}

// line ends the current line.
func (w *contentWriter) line() *contentWriter {
	if n := len(w.b); n > 0 && w.b[n-1] != '\n' {
		w.b = append(w.b, '\n')
	}
	return w
}

// contentColorOp returns the colour-setting operands and operator for a 1, 3
// or 4 component colour (DeviceGray, DeviceRGB, DeviceCMYK).
func (w *contentWriter) color(c []float64, stroke bool) bool {
	var op string
	switch len(c) {
	case 1:
		op = "g"
	case 3:
		op = "rg"
	case 4:
		op = "k"
	default:
		return false
	}
	for _, v := range c {
		w.num(math.Min(1, math.Max(0, v)))
	}
	if stroke {
		op = map[string]string{"g": "G", "rg": "RG", "k": "K"}[op]
	}
	w.op(op).line()
	return true
}
