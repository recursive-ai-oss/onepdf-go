package text

import (
	"iter"
	"strconv"
	"strings"
	"sync"

	"recursiveai.org/go/onepdf"
	"recursiveai.org/go/onepdf/device"
	"recursiveai.org/go/onepdf/internal/textlayout"
)

// Mode selects one of the plain-text forms of a page.
type Mode int

// The plain-text forms.
const (
	// ReadingOrder is the default: blocks in reading order, separated by
	// a blank line, lines by a line feed and table cells by a tab.
	ReadingOrder Mode = iota
	// ContentOrder is the text in the order the producer drew it.
	ContentOrder
	// Layout is a monospace spatial form like `pdftotext -layout`: words
	// sit on a grid whose cell is half the median glyph size.
	Layout
)

// Role says what a [Block] is on its page.
type Role int

// Block roles. Only whole-document extraction (or [FlagHeadersAndFooters])
// flags headers and footers, because it takes the same text on several pages.
const (
	Body Role = iota
	Header
	Footer
)

// Glyph is one shown character with its geometry.
//
// Matrix maps the glyph's em space (one unit is the font size, y up) to upright
// page space: points, origin at the bottom left of the page as a viewer shows
// it, with the page's /Rotate and box applied. The glyph box runs from 0 to
// Advance along x and from Descent to Ascent along y; a vertical glyph's box
// hangs from its origin, one em wide and Advance tall.
type Glyph struct {
	// Text is the Unicode text after ligature decomposition, compatibility
	// folding and /ActualText substitution. It may be empty: in a replaced
	// /ActualText span the first glyph carries the string and a box covering the
	// whole span (Advance, Ascent and Descent are widened to match); the later
	// glyphs have empty text, zero Advance and the first glyph's origin.
	Text string
	// Font is the font's base name, "" if unknown, and FontID numbers fonts
	// in order of first use on the page; -1 when unknown.
	Font   string
	FontID int
	Matrix device.Matrix
	// Advance is the advance in em along the writing direction.
	Advance float64
	// Ascent and Descent bound the glyph box in em. Both zero means the
	// defaults 0.9 and -0.2: font descriptor values are too often wrong to
	// steer line formation.
	Ascent, Descent float64
	Vertical        bool
	// RenderMode is the text rendering mode, 0 to 7.
	RenderMode int
	// Invisible is true for invisible text: render modes 3 and 7, or an
	// opacity of zero (OCR layers).
	Invisible bool
	// Clipped is true when the glyph box lies outside the clip path.
	Clipped bool
	// Color is the fill colour as 0xRRGGBB, or -1 when unknown (patterns, Lab).
	Color int32
	// MCID is the innermost marked-content id, -1 for none.
	MCID int
	// Span numbers the /ActualText span the glyph belongs to, 0 for none. The
	// first glyph of a span carries the replacement text.
	Span          int
	ActualText    string
	HasActualText bool
	// SourceIndex numbers the glyph among the glyph slots its page shows, in content order
	// (one slot per glyph of every text-showing operator, including glyphs that make no
	// character). Tagging uses it to find the glyph again in the content stream.
	SourceIndex int
}

// Size is the em size in points.
func (g Glyph) Size() float64 { return g.toLayout().Size() }

// Origin is the glyph origin in page space.
func (g Glyph) Origin() (x, y float64) { return g.Matrix.E, g.Matrix.F }

// Quad returns the glyph box corners in page space: bottom left, bottom right,
// top right, top left of the glyph's own frame.
func (g Glyph) Quad() [4]device.Point {
	q := g.toLayout().Quad()
	return [4]device.Point{{X: q[0], Y: q[1]}, {X: q[2], Y: q[3]}, {X: q[4], Y: q[5]}, {X: q[6], Y: q[7]}}
}

// Bounds is the axis-aligned box around the glyph in page space.
func (g Glyph) Bounds() device.Rect {
	b := g.toLayout().Bounds()
	return device.Rect{X0: b[0], Y0: b[1], X1: b[2], Y1: b[3]}
}

// WithText returns a copy of g with other text and the same geometry.
func (g Glyph) WithText(text string) Glyph {
	g.Text = text
	return g
}

func (g Glyph) toLayout() *textlayout.Glyph { return g.toLayoutIn(nil, nil) }

// toLayoutIn converts g, putting its font name and /ActualText string into
// side (names dedupes the names). With a nil side they are left out.
func (g Glyph) toLayoutIn(side *textlayout.Side, names map[string]int32) *textlayout.Glyph {
	lg := &textlayout.Glyph{
		Text: g.Text,
		M:    [6]float64{g.Matrix.A, g.Matrix.B, g.Matrix.C, g.Matrix.D, g.Matrix.E, g.Matrix.F},
		// Advance and extents as given.
		Advance: g.Advance, Ascent: g.Ascent, Descent: g.Descent,
		Vertical: g.Vertical, RenderMode: int8(g.RenderMode), Invisible: g.Invisible, Clipped: g.Clipped,
		Color: g.Color, MCID: int32(g.MCID), FontID: int32(g.FontID),
		Span: int32(g.Span), Source: int32(g.SourceIndex),
	}
	if side != nil {
		if g.Font != "" {
			id, ok := names[g.Font]
			if !ok {
				side.Names = append(side.Names, g.Font)
				id = int32(len(side.Names))
				names[g.Font] = id
			}
			lg.Name = id
		}
		if g.HasActualText {
			side.Actuals = append(side.Actuals, g.ActualText)
			lg.Actual = int32(len(side.Actuals))
		}
	}
	return lg
}

func glyphFrom(g *textlayout.Glyph, side *textlayout.Side) Glyph {
	asc, desc := g.Ascent, g.Descent
	if asc == 0 && desc == 0 {
		asc, desc = textlayout.DefaultAscent, textlayout.DefaultDescent
	}
	out := Glyph{
		Text: g.Text, Font: side.FontName(g), FontID: int(g.FontID),
		Matrix:  device.Matrix{A: g.M[0], B: g.M[1], C: g.M[2], D: g.M[3], E: g.M[4], F: g.M[5]},
		Advance: g.Advance, Ascent: asc, Descent: desc,
		Vertical: g.Vertical, RenderMode: int(g.RenderMode), Invisible: g.Invisible, Clipped: g.Clipped,
		Color: g.Color, MCID: int(g.MCID), Span: int(g.Span), SourceIndex: int(g.Source),
	}
	out.ActualText, out.HasActualText = side.ActualText(g)
	return out
}

// Word is a run of glyphs set without a space.
type Word struct {
	// Text is in logical order.
	Text   string
	Bounds device.Rect
	// Visible is false when every glyph of the word is invisible.
	Visible bool
	// Glyphs are indices into [PageText.Glyphs], in visual order along the
	// reading direction.
	Glyphs []int
}

// Line is one line of a block; in a table block it is a row.
type Line struct {
	// RTL is the base direction used to put the line in logical order.
	RTL bool
	// Vertical is true for vertical writing.
	Vertical bool
	Bounds   device.Rect
	// CellStarts holds the indices into Words where a cell (a run set apart by
	// a wide gap) starts; the first is 0.
	CellStarts []int
	// Words are in logical order: right to left on the page for right-to-left text.
	Words []Word
	text  string
}

// Text joins the words with a space and the cells with a tab.
func (l Line) Text() string { return l.text }

// Block is a run of lines that belong together: a paragraph, a column, a
// heading, a table.
type Block struct {
	Role Role
	// Table is true for a grid of short cells whose lines are rows.
	Table  bool
	Bounds device.Rect
	Lines  []Line
}

func textRectFrom(b [4]float64) device.Rect {
	return device.Rect{X0: b[0], Y0: b[1], X1: b[2], Y1: b[3]}
}

func blockFrom(b *textlayout.Block) Block {
	out := Block{Role: Role(b.Role), Table: b.Table, Bounds: textRectFrom(b.Bounds)}
	out.Lines = make([]Line, len(b.Lines))
	// One array holds every word of the block; each line takes its own span.
	n := 0
	for i := range b.Lines {
		n += len(b.Lines[i].Words)
	}
	words := make([]Word, n)
	for i := range b.Lines {
		l := &b.Lines[i]
		tl := Line{RTL: l.RTL, Vertical: l.Vertical, Bounds: textRectFrom(l.Bounds), CellStarts: l.Cells, text: l.Text()}
		tl.Words, words = words[:len(l.Words):len(l.Words)], words[len(l.Words):]
		for j := range l.Words {
			w := &l.Words[j]
			tl.Words[j] = Word{Text: w.Text, Bounds: textRectFrom(w.Bounds), Visible: w.Visible, Glyphs: w.Glyphs}
		}
		out.Lines[i] = tl
	}
	return out
}

// Page is the text of one page: glyphs, words, lines and blocks in reading
// order, and the plain text in each [Mode]. A Page is immutable except
// for the roles [FlagHeadersAndFooters] sets, and is safe for concurrent reads.
type PageText struct {
	// Index is the zero-based page index; Width and Height are the page size
	// in points as a viewer shows it.
	Index         int
	Width, Height float64
	// UsedStructureTree is true when the document's structure tree decided
	// the reading order of this page.
	UsedStructureTree bool
	// Diagnostics are notes about this page, for example a structure tree
	// that covered too little of it. Each is a DiagInfo with Object and
	// Offset -1: the note is about the page, not one object.
	Diagnostics []onepdf.Diagnostic
	// Blocks are in reading order.
	Blocks []Block

	glyphs   []Glyph
	retained bool
	opts     textlayout.Options
	// The other two plain-text forms are made on first use, from the page's
	// glyphs when it kept them and from a second reading of the page when not.
	contentOnce, layoutOnce sync.Once
	content, layout         string
	reread                  func() ([]Glyph, error)
	rereadLayout            func() []textlayout.Glyph
	owner                   *onepdf.Document // the document the page came from; nil for AnalyzeGlyphs
	slots                   int              // glyph slots the page showed (see Glyph.SourceIndex)
}

// Glyphs returns the glyphs that took part in extraction: clipped and
// off-page glyphs and duplicates are gone unless the options kept them. It is
// nil when the extraction did not keep glyphs (whole-document extraction
// drops them by default to bound memory); [PageText.ReadGlyphs] reads them
// on request.
func (p *PageText) Glyphs() []Glyph { return p.glyphs }

// ReadGlyphs returns the page's glyphs, re-reading the page when they were
// not kept.
func (p *PageText) ReadGlyphs() ([]Glyph, error) {
	if p.retained || p.reread == nil {
		return p.glyphs, nil
	}
	return p.reread()
}

// Text returns the plain text in the mode the page was extracted with
// ([WithMode]); reading order by default.
func (p *PageText) Text() string { return p.TextIn(Mode(p.opts.Mode)) }

// TextIn returns the plain text in the given mode.
func (p *PageText) TextIn(m Mode) string {
	switch m {
	case ContentOrder:
		p.contentOnce.Do(func() { p.content = textlayout.ContentText(p.layoutGlyphs(), &p.opts) })
		return p.content
	case Layout:
		p.layoutOnce.Do(func() { p.layout = textlayout.LayoutText(p.layoutGlyphs(), &p.opts) })
		return p.layout
	}
	return p.readingText()
}

// layoutGlyphs returns the glyphs the layout analysed, in the engine's form.
func (p *PageText) layoutGlyphs() []textlayout.Glyph {
	if p.retained {
		gs := make([]textlayout.Glyph, len(p.glyphs))
		for i := range p.glyphs {
			gs[i] = *p.glyphs[i].toLayout()
		}
		return gs
	}
	if p.rereadLayout == nil {
		return nil
	}
	return p.rereadLayout()
}

func (p *PageText) readingText() string {
	return textlayout.ReadingTextOf(len(p.Blocks),
		func(b int) textlayout.Role { return textlayout.Role(p.Blocks[b].Role) },
		func(b int) int { return len(p.Blocks[b].Lines) },
		func(b, l int) string { return p.Blocks[b].Lines[l].text }, &p.opts)
}

// Words yields every word of the page in reading order.
func (p *PageText) Words() iter.Seq[Word] {
	return func(yield func(Word) bool) {
		for bi := range p.Blocks {
			for li := range p.Blocks[bi].Lines {
				for _, w := range p.Blocks[bi].Lines[li].Words {
					if !yield(w) {
						return
					}
				}
			}
		}
	}
}

// FlagHeadersAndFooters marks blocks as headers or footers across pages that
// were extracted one by one: a block that lies entirely in the top (bottom)
// 12% of its page and whose text (digits replaced, lower-cased, white space
// collapsed) appears in that band on at least half of the pages, and at least
// two, gets the role [Header] ([Footer]). It keeps its place in the
// reading order. Whole-document extraction does this itself.
func FlagHeadersAndFooters(pages []*PageText) {
	fp := make([]textlayout.FlagPage, len(pages))
	for i, p := range pages {
		fp[i] = textlayout.FlagPage{
			Height: p.Height, N: len(p.Blocks),
			Bounds: func(b int) [4]float64 {
				r := p.Blocks[b].Bounds
				return [4]float64{r.X0, r.Y0, r.X1, r.Y1}
			},
			Text: func(b int) string {
				bl := &p.Blocks[b]
				if len(bl.Lines) == 1 {
					return bl.Lines[0].text
				}
				var sb strings.Builder
				for i := range bl.Lines {
					if i > 0 {
						sb.WriteByte(' ')
					}
					sb.WriteString(bl.Lines[i].text)
				}
				return sb.String()
			},
			Set: func(b int, r textlayout.Role) { p.Blocks[b].Role = Role(r) },
		}
	}
	textlayout.FlagPages(fp)
}

// GlyphPage is a page of glyphs supplied by the caller, for [AnalyzeGlyphs].
// Glyphs are in content order in upright page space.
type GlyphPage struct {
	Index         int
	Width, Height float64
	Glyphs        []Glyph
}

// analyze runs the layout analysis on glyphs the caller supplies: the same
// cleaning, words, lines, blocks and reading order as extraction from a page,
// without a document. The page's glyphs are kept in the result.
func analyze(page GlyphPage, cfg config) *PageText {
	return analyzeGlyphPage(page, cfg, nil)
}

func analyzeGlyphPage(page GlyphPage, cfg config, tree *textlayout.TreeInfo) *PageText {
	in := textlayout.Input{Index: page.Index, Width: page.Width, Height: page.Height, Tree: tree, Consume: true}
	in.Glyphs = make([]textlayout.Glyph, len(page.Glyphs))
	in.Side = new(textlayout.Side)
	names := map[string]int32{}
	for i := range page.Glyphs {
		in.Glyphs[i] = *page.Glyphs[i].toLayoutIn(in.Side, names)
	}
	return newPage(textlayout.AnalyzeBlocks(in, cfg.Opts), cfg, true)
}

func newPage(r *textlayout.Page, cfg config, keep bool) *PageText {
	p := &PageText{
		Index: r.Index, Width: r.Width, Height: r.Height, UsedStructureTree: r.UsedTree,
		opts: cfg.Opts, retained: keep,
	}
	for _, m := range r.Diagnostics {
		p.Diagnostics = append(p.Diagnostics, note(m))
	}
	p.Blocks = make([]Block, len(r.Blocks))
	for i := range r.Blocks {
		p.Blocks[i] = blockFrom(&r.Blocks[i])
	}
	if keep {
		p.glyphs = make([]Glyph, len(r.Glyphs))
		for i := range r.Glyphs {
			p.glyphs[i] = glyphFrom(&r.Glyphs[i], r.Side)
		}
	} else {
		// Word glyph indices point into the glyphs, which are not kept.
		for i := range p.Blocks {
			for j := range p.Blocks[i].Lines {
				ws := p.Blocks[i].Lines[j].Words
				for k := range ws {
					ws[k].Glyphs = nil
				}
			}
		}
	}
	return p
}

var modeNames = []string{"ReadingOrder", "ContentOrder", "Layout"}

// String returns the mode's name.
func (m Mode) String() string { return enumName(modeNames, int(m), "Mode") }

var roleLabels = []string{"Body", "Header", "Footer"}

// String returns "Body", "Header" or "Footer".
func (r Role) String() string { return enumName(roleLabels, int(r), "Role") }

func enumName(names []string, v int, typ string) string {
	if v >= 0 && v < len(names) {
		return names[v]
	}
	return typ + "(" + strconv.Itoa(v) + ")"
}

// Document is the document the page was extracted from, or nil for a page made by
// [AnalyzeGlyphs].
func (p *PageText) Document() *onepdf.Document { return p.owner }

// GlyphsKept reports whether [PageText.Glyphs] holds the page's glyphs: true for single
// pages and for [AnalyzeGlyphs] unless [WithRetainGlyphs] says otherwise, false for
// whole-document extraction by default.
func (p *PageText) GlyphsKept() bool { return p.retained }

// GlyphSlots is the number of glyph slots the page showed: one for each glyph of every
// text-showing operator, including glyphs that make no character. [Glyph].SourceIndex
// counts against it. It is zero for a page made by [AnalyzeGlyphs].
func (p *PageText) GlyphSlots() int { return p.slots }

// note makes the diagnostic for a page note: about the page, not one object.
func note(m string) onepdf.Diagnostic {
	return onepdf.Diagnostic{Severity: onepdf.DiagInfo, Object: -1, Offset: -1, Message: m}
}
