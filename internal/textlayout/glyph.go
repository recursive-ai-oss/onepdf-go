// Package textlayout turns the glyphs a page shows into words, lines and
// blocks in reading order, and into the three plain-text forms. It knows
// nothing about PDF files: the caller supplies glyphs in content order in
// upright page space (points, y up, page rotation already applied).
//
// All distances are measured in em of the glyphs concerned, so the analysis
// does not depend on the page scale. The result depends only on the glyphs
// and the options: the same input gives the same output on every platform and
// at every degree of parallelism.
package textlayout

import "math"

// Glyph is one shown character.
type Glyph struct {
	// Text is the Unicode text the glyph stands for; it may be empty.
	Text string
	// M maps em space (1 unit = the font size, y up) to page space.
	M [6]float64
	// Advance is the advance in em along the writing direction; in vertical
	// writing it is the vertical advance.
	Advance float64
	// Ascent and Descent bound the glyph box above and below the baseline in
	// em. Zero values are replaced by 0.9 and -0.2 when both are zero.
	Ascent, Descent float64
	Vertical        bool
	// RenderMode is the text rendering mode, 0 to 7.
	RenderMode int
	Invisible  bool // true for invisible text (render mode 3, OCR layers)
	Clipped    bool
	// Color is 0xRRGGBB, or -1 when unknown.
	Color int32
	// MCID is the innermost marked-content id, -1 for none.
	MCID int
	// FontID numbers fonts in use order, -1 when unknown.
	FontID int
	Font   string
	// Span is the number of the /ActualText span the glyph belongs to, 0 for
	// none. The span's first glyph carries ActualText.
	Span          int
	ActualText    string
	HasActualText bool
	// Source numbers the glyph among the glyph slots of its page, in the order the page
	// shows them. It is what ties a glyph back to the content stream it came from.
	Source int
}

// Default glyph box extents in em.
const (
	DefaultAscent  = 0.9
	DefaultDescent = -0.2
)

// Size returns the em size in points: the length of the glyph's y axis.
func (g *Glyph) Size() float64 { return math.Hypot(g.M[2], g.M[3]) }

// Quad returns the glyph box corners in page space: bottom-left,
// bottom-right, top-right, top-left of the glyph's own frame.
func (g *Glyph) Quad() [8]float64 {
	x0, x1, y0, y1 := g.boxEm()
	m := &g.M
	pt := func(x, y float64) (float64, float64) {
		return float64(m[0]*x) + float64(m[2]*y) + m[4], float64(m[1]*x) + float64(m[3]*y) + m[5]
	}
	var q [8]float64
	q[0], q[1] = pt(x0, y0)
	q[2], q[3] = pt(x1, y0)
	q[4], q[5] = pt(x1, y1)
	q[6], q[7] = pt(x0, y1)
	return q
}

// boxEm returns the glyph box in em space. A vertical glyph hangs from its
// origin: one em wide, centred on it, running down by the vertical advance.
func (g *Glyph) boxEm() (x0, x1, y0, y1 float64) {
	if g.Vertical {
		return -0.5, 0.5, -g.Advance, 0
	}
	asc, desc := g.Ascent, g.Descent
	if asc == 0 && desc == 0 {
		asc, desc = DefaultAscent, DefaultDescent
	}
	return 0, g.Advance, desc, asc
}

// Bounds returns the axis-aligned bounds of the glyph box in page space.
func (g *Glyph) Bounds() [4]float64 {
	q := g.Quad()
	return [4]float64{
		math.Min(math.Min(q[0], q[2]), math.Min(q[4], q[6])),
		math.Min(math.Min(q[1], q[3]), math.Min(q[5], q[7])),
		math.Max(math.Max(q[0], q[2]), math.Max(q[4], q[6])),
		math.Max(math.Max(q[1], q[3]), math.Max(q[5], q[7])),
	}
}

func finite(v float64) bool { return !math.IsNaN(v) && !math.IsInf(v, 0) }

// Mode selects a plain-text form.
type Mode int

// Plain-text forms.
const (
	ReadingOrder Mode = iota
	ContentOrder
	Layout
)

// Options are the extraction options; see [DefaultOptions] for the defaults.
type Options struct {
	Mode                     Mode
	CollapseDuplicates       bool
	DecomposeLigatures       bool
	DetectHeadersAndFooters  bool
	ExcludeHeadersAndFooters bool
	FoldCompatibilityForms   bool
	IncludeClippedAndOffPage bool
	JoinHyphenatedWords      bool
	RemoveBidiControls       bool
	UseStructureTree         bool
}

// DefaultOptions returns the defaults: reading order, duplicates collapsed,
// ligatures decomposed, compatibility forms folded, headers and footers
// detected but kept, clipped and off-page text dropped, the structure tree
// used, hyphens and bidi controls left alone.
func DefaultOptions() Options {
	return Options{
		CollapseDuplicates:      true,
		DecomposeLigatures:      true,
		DetectHeadersAndFooters: true,
		FoldCompatibilityForms:  true,
		UseStructureTree:        true,
	}
}

// Role says what a block is on the page.
type Role int

// Block roles.
const (
	Body Role = iota
	Header
	Footer
)

// Block is a run of lines that belong together.
type Block struct {
	Role   Role
	Table  bool
	Bounds [4]float64
	Lines  []Line
}

// Line is one line of text; for a table block it is a row.
type Line struct {
	RTL      bool
	Vertical bool
	Bounds   [4]float64
	// Cells holds the indices into Words where a cell starts; the first is 0.
	Cells []int
	Words []Word
}

// Text joins the words with a space and the cells with a tab.
func (l *Line) Text() string {
	n := 0
	for i := range l.Words {
		n += len(l.Words[i].Text) + 1
	}
	b := make([]byte, 0, n)
	ci := 0
	for i := range l.Words {
		if i > 0 {
			if ci < len(l.Cells) && l.Cells[ci] == i {
				b = append(b, '\t')
			} else {
				b = append(b, ' ')
			}
		}
		for ci < len(l.Cells) && l.Cells[ci] <= i {
			ci++
		}
		b = append(b, l.Words[i].Text...)
	}
	return string(b)
}

// Word is a run of glyphs set without a space.
type Word struct {
	Text    string
	Bounds  [4]float64
	Visible bool
	// Glyphs are indices into [Page.Glyphs], in visual order.
	Glyphs []int
}

// TreeInfo carries the structure tree's reading order for one page.
type TreeInfo struct {
	// Group maps a marked-content id to its group rank: groups are laid out
	// separately and emitted in ascending rank. Ids the tree does not list
	// are absent.
	Group map[int]int
}

// Input is one page of glyphs.
type Input struct {
	Index         int
	Width, Height float64
	Glyphs        []Glyph
	Tree          *TreeInfo
	// Consume lets the analysis reuse Glyphs' storage and overwrite it. The
	// caller must not use Glyphs afterwards.
	Consume bool
	// Scratch, when set, supplies the analysis' work arrays; see [Scratch].
	Scratch *Scratch
}

// Page is the analysed page.
type Page struct {
	Index         int
	Width, Height float64
	// Glyphs are the glyphs that took part: clipped, off-page and duplicate
	// glyphs are gone unless the options kept them.
	Glyphs      []Glyph
	Blocks      []Block
	UsedTree    bool
	Diagnostics []string
	// Content and Layout are the plain text in the other two modes.
	Content string
	Layout  string
}
