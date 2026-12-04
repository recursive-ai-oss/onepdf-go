package tag

import (
	"context"
	"math"
	"strings"

	"recursiveai.org/go/onepdf/text"
)

// Text returns the text of the element's marked content and of everything below
// it, in the order the tree lists it. Each marked-content reference is read from
// text extraction of its page, where every glyph knows its MCID; spaces are
// inferred from glyph positions (a gap of more than 0.15 em, or a new line).
// Content in form XObjects is matched by identifier alone, because extraction
// does not say which stream a glyph came from. It returns "" for an element with
// no readable content.
func (e *Elem) Text() string {
	s, _ := e.TextContext(context.Background())
	return s
}

// TextContext is Text that stops when ctx is done, between pages, and returns
// ctx's error with the text read so far. Reading the text of a page is the
// costly step; each page is read once per call.
func (e *Elem) TextContext(ctx context.Context) (string, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	t := e.tree()
	if t == nil {
		return "", nil
	}
	type frame struct {
		kids []Node
		i    int
	}
	var order []Node
	fr := []frame{{e.Children, 0}}
	for len(fr) > 0 && len(order) < structWalkCap {
		f := &fr[len(fr)-1]
		if f.i >= len(f.kids) {
			fr = fr[:len(fr)-1]
			continue
		}
		c := f.kids[f.i]
		f.i++
		switch c.Kind {
		case NodeElement:
			fr = append(fr, frame{c.Elem.Children, 0})
		case NodeContent:
			order = append(order, c)
		}
	}
	glyphs := map[int][]text.Glyph{}
	var sb strings.Builder
	for _, c := range order {
		if c.Page < 0 || c.MCID < 0 {
			continue
		}
		gs, ok := glyphs[c.Page]
		if !ok {
			if err := ctx.Err(); err != nil {
				return strings.TrimSpace(sb.String()), err
			}
			if p, err := t.doc.Page(c.Page); err == nil {
				if pt, err := text.PageContext(ctx, p, text.WithUseStructureTree(false), text.WithDetectHeadersAndFooters(false), text.WithRetainGlyphs(true)); err == nil {
					gs = pt.Glyphs()
				}
			}
			glyphs[c.Page] = gs
		}
		var prev *text.Glyph
		for i := range gs {
			g := &gs[i]
			if g.MCID != c.MCID || g.Text == "" {
				continue
			}
			if prev != nil && structGap(prev, g) && !strings.HasSuffix(sb.String(), " ") && !strings.HasPrefix(g.Text, " ") {
				sb.WriteByte(' ')
			}
			sb.WriteString(g.Text)
			prev = g
		}
		if sb.Len() > 0 && !strings.HasSuffix(sb.String(), " ") {
			sb.WriteByte(' ')
		}
	}
	return strings.TrimSpace(sb.String()), nil
}

// structGap reports whether a space belongs between two consecutive glyphs of one run.
func structGap(a, b *text.Glyph) bool {
	size := a.Size()
	if size <= 0 {
		return false
	}
	ax, ay := a.Origin()
	bx, by := b.Origin()
	if math.Abs(by-ay) > 0.5*size {
		return true
	}
	return bx-(ax+float64(a.Advance*size)) > 0.15*size
}
