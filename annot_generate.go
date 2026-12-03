package onepdf

import (
	"fmt"
)

// GeneratedAppearance is a normal appearance built from an annotation's
// dictionary, for annotations that have no stored one.
type GeneratedAppearance struct {
	// Stream is the Form XObject: its dictionary (/BBox, /Matrix, /Resources)
	// and content. It belongs to no document; add it with the writer to store it.
	Stream *Stream
	// Dict is Stream's dictionary.
	Dict *Dict
	// Rect is the annotation rectangle the appearance fits, in default user
	// space. It can differ from the annotation's /Rect, for instance when a
	// line's ends or the border's width grow it.
	Rect Rect
	// Content is the content stream's bytes.
	Content []byte
}

// GenerateAppearance builds the annotation's normal appearance from its
// dictionary, the way the interpreter draws one that is missing: widgets,
// Square, Circle, Line, Polygon, PolyLine, Ink, Caret, the text-markup
// subtypes, FreeText and Text. It changes nothing; the result is data for the
// caller to store. The annotation need not lack an appearance: a stored one is
// ignored.
//
// It returns an error matching ErrUnsupported for a subtype with no generated
// appearance (Link, Stamp and the rest) and ErrArgument for an annotation with
// no usable /Rect, or one with nothing to draw.
func (a *Annotation) GenerateAppearance() (*GeneratedAppearance, error) {
	if a == nil || a.Dict == nil {
		return nil, argErr("no annotation")
	}
	doc := a.Dict.doc
	if doc == nil && a.Page != nil {
		doc = a.Page.doc
	}
	if doc == nil {
		doc = &Document{}
	}
	r, ok := rectOfArray(a.Dict.Array("Rect"))
	if !ok {
		return nil, argErr("the annotation has no usable /Rect")
	}
	in := newInterp(doc, nil, nil, newInterpConfig(nil))
	s, rect, ok := in.generateAppearance(a.Page, a.Dict, a.Subtype, r)
	if !ok || s == nil {
		if a.Subtype == "Widget" || isGeneratedSubtype(a.Subtype) {
			return nil, argErr("the %s annotation has nothing to draw", a.Subtype)
		}
		return nil, fmt.Errorf("%w: annotation subtype %q has no generated appearance", ErrUnsupported, a.Subtype)
	}
	raw, _ := s.Raw()
	return &GeneratedAppearance{Stream: s, Dict: s.Dict(), Rect: Rect{Left: rect.X0, Bottom: rect.Y0, Right: rect.X1, Top: rect.Y1}, Content: raw}, nil
}

func isGeneratedSubtype(sub string) bool {
	switch sub {
	case "Square", "Circle", "Line", "Polygon", "PolyLine", "Ink", "Caret", "Highlight", "Underline", "StrikeOut", "Squiggly", "FreeText", "Text":
		return true
	}
	return false
}
