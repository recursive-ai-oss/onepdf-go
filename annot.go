package onepdf

import "time"

// Annotation flag bits (ISO 32000-2 12.5.3, Table 167), for Annotation.Flags.
const (
	AnnotInvisible     = 1 << 0
	AnnotHidden        = 1 << 1
	AnnotPrint         = 1 << 2
	AnnotNoZoom        = 1 << 3
	AnnotNoRotate      = 1 << 4
	AnnotNoView        = 1 << 5
	AnnotReadOnly      = 1 << 6
	AnnotLocked        = 1 << 7
	AnnotToggleNoView  = 1 << 8
	AnnotLockedContent = 1 << 9
)

// AppearanceKind selects one of an annotation's three appearances (ISO 32000-2 12.5.5).
type AppearanceKind int

// The appearance kinds: the normal appearance, shown at rest; the rollover, shown under the pointer; and the down appearance, shown while pressed.
const (
	AppearanceNormal AppearanceKind = iota
	AppearanceRollover
	AppearanceDown
)

// Annotation is one annotation of a page (ISO 32000-2 12.5) read as data. Absent text
// fields are "" (the underlying Dict tells absent from empty).
type Annotation struct {
	// Dict is the annotation dictionary.
	Dict *Dict
	// Page is the page whose /Annots array lists the annotation.
	Page *Page
	// Subtype is /Subtype: "Link", "Text", "Widget" and so on; "" when missing.
	Subtype string
	// Rect is /Rect, normalised; the zero Rect when missing or malformed.
	Rect Rect
	// Contents, Title and Name are /Contents, /T and /NM as text.
	Contents, Title, Name string
	// Color is /C: nil when absent, empty for transparent, else 1, 3 or 4 numbers.
	Color []float64
	// Flags is /F; test it against the Annot constants.
	Flags int
	// Modified is /M in UTC; the zero time when absent or not a date.
	Modified time.Time
	// QuadPoints is /QuadPoints truncated to whole quadrilaterals of 8 numbers.
	QuadPoints []float64
	// Popup is the /Popup annotation dictionary, or nil.
	Popup *Dict
	// URI is the address of the annotation's URI action, or "".
	URI string
	// Destination is the link's /Dest, resolved; nil when it has none. A link led by an action keeps it in Action.
	Destination *Destination
	// Action is the annotation's /A action chain, or nil.
	Action *Action
	// AttachedFile is the file of a FileAttachment annotation, or nil.
	AttachedFile *EmbeddedFile
}

// HasAppearance reports whether the annotation has an /AP dictionary, even an empty one.
func (a *Annotation) HasAppearance() bool { return a.Dict.Dict("AP") != nil }

// AppearanceStream returns the annotation's appearance stream of the kind, or
// nil. An entry that is a dictionary of states is read at the state /AS
// names (ISO 32000-2 12.5.5); without an /AS there is none.
func (a *Annotation) AppearanceStream(kind AppearanceKind) *Stream {
	ap := a.Dict.Dict("AP")
	key := "N"
	switch kind {
	case AppearanceRollover:
		key = "R"
	case AppearanceDown:
		key = "D"
	}
	switch v := ap.Get(key).(type) {
	case *Stream:
		return v
	case *Dict:
		if st, ok := a.Dict.Name("AS"); ok {
			return v.Stream(string(st))
		}
	}
	return nil
}

// Annotations returns the page's annotations in /Annots order. Entries that
// are not dictionaries are skipped. The slice is shared; do not modify it.
func (p *Page) Annotations() []*Annotation {
	p.annotOnce.Do(func() { p.annots = p.readAnnots() })
	return p.annots
}

// Links returns the page's annotations whose subtype is Link.
func (p *Page) Links() []*Annotation {
	var out []*Annotation
	for _, a := range p.Annotations() {
		if a.Subtype == "Link" {
			out = append(out, a)
		}
	}
	return out
}

func (p *Page) readAnnots() []*Annotation {
	arr := p.dict.Array("Annots")
	if arr == nil {
		return nil
	}
	d := p.doc
	var out []*Annotation
	for i := 0; i < arr.Len(); i++ {
		e, ok := arr.Get(i).(*Dict)
		if !ok {
			continue
		}
		a := &Annotation{Dict: e, Page: p}
		if n, ok := e.Name("Subtype"); ok {
			a.Subtype = string(n)
		}
		if r, ok := rectFrom(e.Array("Rect")); ok {
			a.Rect = r
		}
		a.Contents, _ = textOf(e.Get("Contents"))
		a.Title, _ = textOf(e.Get("T"))
		a.Name, _ = textOf(e.Get("NM"))
		if c := e.Array("C"); c != nil {
			a.Color = make([]float64, 0, c.Len())
			for k := 0; k < c.Len() && k < 4; k++ {
				a.Color = append(a.Color, c.Real(k, 0))
			}
		}
		a.Flags = int(e.Int("F", 0))
		if s, ok := e.String("M"); ok {
			a.Modified, _ = ParseDate(s.Text())
		}
		if q := e.Array("QuadPoints"); q != nil {
			n := q.Len() / 8 * 8
			a.QuadPoints = make([]float64, 0, n)
			for k := 0; k < n; k++ {
				a.QuadPoints = append(a.QuadPoints, q.Real(k, 0))
			}
		}
		a.Popup = e.Dict("Popup")
		if e.Has("Dest") {
			a.Destination = d.destFrom(e.Raw("Dest"), false)
		}
		if act := e.Dict("A"); act != nil {
			a.Action = d.ReadAction(act)
			if a.Action.Type == "URI" {
				a.URI = a.Action.URI
			}
		}
		if a.Subtype == "FileAttachment" {
			if fs, ok := e.Get("FS").(*Dict); ok {
				a.AttachedFile = d.newEmbeddedFile(fs, p.index)
			}
		}
		out = append(out, a)
	}
	return out
}
