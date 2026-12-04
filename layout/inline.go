package layout

import (
	"fmt"
	"recursiveai.org/go/onepdf/tag"
)

// InlineAlign says where an inline object sits on its line.
type InlineAlign uint8

// Inline alignments.
const (
	// InlineBaseline puts the bottom of the object on the baseline.
	InlineBaseline InlineAlign = iota
	// InlineMiddle centres the object on the middle of the lower-case
	// letters of the span's font.
	InlineMiddle
	// InlineTop and InlineBottom put the object against the top or bottom
	// of the line box; a line box grows to hold a taller object.
	InlineTop
	InlineBottom
	// InlineTextTop and InlineTextBottom put the top of the object at the
	// font's ascent and its bottom at the font's descent, the font being
	// that of the text the object is in.
	InlineTextTop
	InlineTextBottom
)

// InlineObject is a box of fixed size that sits in a line of text like a
// character: an icon, a badge, a drawn check box. It is the Inline of a
// [Span]. It never splits and takes part in line breaking as one unit.
type InlineObject struct {
	Width, Height float64
	Align         InlineAlign
	// Paint draws the object in r, in the coordinates of the page (it may
	// call any Canvas method). A nil Paint leaves the box empty.
	Paint func(c Canvas, r Frame)
	// Alt is the alternate text of the object; a non-empty Alt draws the
	// object inside a "Figure" structure element. An object with no Alt, or
	// with Artifact set, is drawn as an artifact.
	Alt      string
	Artifact bool
	// AltAsText also puts Alt in the page's text at the object (an empty
	// glyph under /ActualText), for a picture, which has no text of its own;
	// an object that draws its own text leaves it off.
	AltAsText bool
	// BaselineOffset raises a baseline-aligned object (lowers it when
	// negative). InnerBaseline is the height of the object's own baseline
	// above its bottom edge (0: the bottom edge is the baseline), as for an
	// element that holds text.
	BaselineOffset float64
	InnerBaseline  float64
	// FixedLine keeps the object from growing the line it is on: the line is
	// as tall as its text, and a taller object overhangs it.
	FixedLine bool
	// KeepWithNeighbours forbids a line break before and after the object.
	KeepWithNeighbours bool
	// Number, when set, makes the object a page number: it draws the number
	// in the font of its span and the other fields are ignored.
	Number *PageNumberSlot
	// Note is a diagnostic recorded once when the object is shaped, for
	// example that a picture has no alternate text.
	Note string

	tag *Tag
}

// extent returns how far the object reaches above and below the baseline of
// its line, for the baseline alignments; ok is false for Top and Bottom.
func (o *InlineObject) extent(asc, desc float64) (above, below float64, ok bool) {
	switch o.Align {
	case InlineTop, InlineBottom:
		return 0, 0, false
	case InlineMiddle:
		m := float64((asc - desc) / 2)
		half := float64(o.Height / 2)
		return half + m, max(half-m, 0), true
	case InlineTextTop:
		return asc, max(o.Height-asc, 0), true
	case InlineTextBottom:
		return max(o.Height-desc, 0), desc, true
	}
	above = o.Height - o.InnerBaseline + o.BaselineOffset
	below = max(o.InnerBaseline-o.BaselineOffset, 0)
	return above, below, true
}

// top returns the top edge of the object on a line.
func (o *InlineObject) top(baseY, lineTop, lineH, asc, desc float64) float64 {
	switch o.Align {
	case InlineTop:
		return lineTop
	case InlineBottom:
		return lineTop + lineH - o.Height
	case InlineMiddle:
		return baseY - float64((asc-desc)/2) - float64(o.Height/2)
	case InlineTextTop:
		return baseY - asc
	case InlineTextBottom:
		return baseY + desc - o.Height
	}
	return baseY - o.BaselineOffset + o.InnerBaseline - o.Height
}

func (o *InlineObject) draw(c Canvas, r Frame, alt *GlyphRun) {
	if o.Paint == nil {
		return
	}
	if o.Alt == "" || o.Artifact {
		c.BeginArtifact(ArtifactLayout)
		o.Paint(c, r)
		c.EndArtifact()
		return
	}
	if o.Alt != "" {
		if o.tag == nil {
			o.tag = &Tag{Role: tag.Figure, Alt: o.Alt}
		}
		c.BeginTag(o.tag)
		o.Paint(c, r)
		if alt != nil {
			// The alternate text as text: an empty glyph under /ActualText, at the object, so that
			// extraction finds it where the object stands.
			alt.Text = o.Alt
			alt.Clusters = []Cluster{{TextStart: 0, TextEnd: len(o.Alt), GlyphStart: 0, GlyphEnd: 1}}
			c.GlyphRun(alt)
		}
		c.EndTag()
		return
	}
	o.Paint(c, r)
}

// Validate reports a size the engine cannot place.
func (o *InlineObject) validate() error {
	if !(o.Width >= 0 && o.Width < 1e6 && o.Height >= 0 && o.Height < 1e6) {
		return fmt.Errorf("%w: inline object size %g x %g", ErrInvalid, o.Width, o.Height)
	}
	return nil
}

// InlineElement lays an element out as an inline object of its natural width
// (at most maxWidth when above 0) and the height that gives, so a padded,
// bordered box with its own text can sit in a line. The element is laid out
// once and never splits: content that needs a page break is an error. Page
// numbers and other page-dependent content inside it are not resolved.
func InlineElement(ctx *Context, e Element, maxWidth float64, align InlineAlign, alt string) (*InlineObject, error) {
	_, mx := ctx.minMax("Inline", -1, e)
	w := mx
	if maxWidth > 0 {
		w = min(w, maxWidth)
	}
	r := ctx.Layout("Inline", -1, e, Constraint{W: w, H: inf, AtTop: true})
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if r.Status != Complete {
		return nil, fmt.Errorf("%w: inline element needs a page break", ErrOverflow)
	}
	w = min(max(r.W, 0), 1e6)
	node := r.Node
	// The object's own baseline is that of its first line of text.
	var inner float64
	if node != nil {
		pr := &baselineProbe{}
		node.Draw(pr, &DrawState{}, 0, 0)
		if pr.found {
			inner = max(r.H-pr.y, 0)
		}
	}
	return &InlineObject{Width: w, Height: r.H, Align: align, Alt: alt, InnerBaseline: inner, Paint: func(c Canvas, rc Frame) {
		if node != nil {
			node.Draw(c, &DrawState{}, rc.X, rc.Y)
		}
	}}, nil
}

// baselineProbe records the baseline of the first run of glyphs drawn.
type baselineProbe struct {
	CanvasBase
	y     float64
	found bool
}

func (p *baselineProbe) GlyphRun(r *GlyphRun) {
	if !p.found {
		p.y, p.found = r.Y, true
	}
}
