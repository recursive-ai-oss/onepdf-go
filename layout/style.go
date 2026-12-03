package layout

// Direction is a base text direction. The zero value is [Auto].
type Direction uint8

// Directions. Auto takes the direction of the first strong character of each
// paragraph (UAX #9 rules P2 and P3) in text, and left to right for boxes.
const (
	Auto Direction = iota
	LTR
	RTL
)

// Alignment places a line between the edges of its paragraph. The zero value
// is [AlignStart].
type Alignment uint8

// Alignments. Start and End follow the direction of the paragraph; Left and
// Right do not. Justify widens the stretchable spaces of every line but the
// last of a paragraph (and of lines before a hard line end) so that the line
// is exactly as wide as the box; a line without a space stays at the start
// edge unless [Paragraph.JustifyWithLetterSpacing] is set.
const (
	AlignStart Alignment = iota
	AlignEnd
	AlignLeft
	AlignRight
	AlignCenter
	AlignJustify
)

// ScriptPosition raises or lowers text.
type ScriptPosition uint8

// Script positions. The font's own sups/subs forms are used when it has them;
// otherwise the text is scaled to 0.65 and shifted by the font's
// superscript or subscript offset (0.35 em up and 0.14 em down when the font
// gives none).
const (
	ScriptNormal ScriptPosition = iota
	Superscript
	Subscript
)

// Feature is an OpenType feature setting: Tag is the four-letter tag, Value 0
// turns it off, 1 on and more picks an alternate.
type Feature struct {
	Tag   string
	Value uint32
}

// TextStyle is what text looks like. Fields left at their zero value are
// inherited: a span takes what it does not set from its paragraph, which
// takes from the document's default style, which takes from the engine's
// defaults (size 11 pt, weight 400, width class 5, black, the registry's
// default family). Bool fields can therefore only switch a decoration on.
type TextStyle struct {
	// Families lists font families in order of preference.
	Families []string
	// Size is the font size in points.
	Size float64
	// Weight is the OS/2 weight class (400 regular, 700 bold); Width the
	// width class (5 normal).
	Weight int
	Width  int
	Italic bool
	// Color is the fill colour; nil inherits.
	Color *Color
	// LetterSpacing is added to the advance of every character, in points.
	LetterSpacing float64
	// LineHeight is the height of a line in ems of the style's size. With it
	// set, the line box is that tall with the extra space split above and
	// below, and the tallest span decides. Zero uses the font's ascent,
	// descent and half its line gap on each side.
	LineHeight float64
	Underline  bool
	Strike     bool
	Script     ScriptPosition
	// Language is a BCP 47 tag; it selects language-specific forms and the
	// hyphenation patterns.
	Language string
	// Features switch OpenType features for this text. Features not named
	// keep the shaper's defaults. A later entry for a tag replaces an earlier.
	Features []Feature
	// Link makes the text a link; one annotation rectangle is reported per
	// line the text covers.
	Link *Link
	// Palette picks the colour palette of colour glyphs; nil inherits, and
	// the document's default is [Options.ColorPalette].
	Palette *ColorPalette
}

// merge returns base with every field the over style sets taken from it.
func (base TextStyle) merge(over *TextStyle) TextStyle {
	out := base
	if len(over.Families) > 0 {
		out.Families = over.Families
	}
	if over.Size != 0 {
		out.Size = over.Size
	}
	if over.Weight != 0 {
		out.Weight = over.Weight
	}
	if over.Width != 0 {
		out.Width = over.Width
	}
	out.Italic = base.Italic || over.Italic
	if over.Color != nil {
		out.Color = over.Color
	}
	if over.LetterSpacing != 0 {
		out.LetterSpacing = over.LetterSpacing
	}
	if over.LineHeight != 0 {
		out.LineHeight = over.LineHeight
	}
	out.Underline = base.Underline || over.Underline
	out.Strike = base.Strike || over.Strike
	if over.Script != ScriptNormal {
		out.Script = over.Script
	}
	if over.Language != "" {
		out.Language = over.Language
	}
	if over.Palette != nil {
		out.Palette = over.Palette
	}
	if len(over.Features) > 0 {
		fs := append([]Feature(nil), base.Features...)
	next:
		for _, f := range over.Features {
			for i := range fs {
				if fs[i].Tag == f.Tag {
					fs[i] = f
					continue next
				}
			}
			fs = append(fs, f)
		}
		out.Features = fs
	}
	if over.Link != nil {
		out.Link = over.Link
	}
	return out
}

// finish fills the engine's defaults into a merged style.
func (s *TextStyle) finish() {
	if s.Size <= 0 {
		s.Size = 11
	}
	if s.Weight == 0 {
		s.Weight = 400
	}
	if s.Width == 0 {
		s.Width = 5
	}
	if s.Color == nil {
		c := Black
		s.Color = &c
	}
}

// Span is a stretch of text with its own style.
type Span struct {
	Text  string
	Style TextStyle
	// Inline, when set, makes the span one object in the line instead of
	// text; Text is then ignored. Style still sets the font the line box
	// and the object's alignment are measured against, and Style.Link links
	// the object.
	Inline *InlineObject
}

// Hyphenator finds the places a word may be broken with a hyphen. Hyphenate
// receives one word (a run of letters and combining marks) and the BCP 47
// language of its style, and returns the byte offsets inside the word where a
// hyphen may go, in increasing order, each strictly between 0 and len(word).
// The engine uses a point only where UAX #14 offers no break. A nil
// Hyphenator means only soft hyphens (U+00AD) break words.
type Hyphenator interface {
	Hyphenate(word, language string) []int
}

// Paragraph is styled inline text.
type Paragraph struct {
	Spans []Span
	// Style is the base style of every span.
	Style TextStyle
	Align Alignment
	// Direction is the base direction of each line of text (separated by
	// '\n'); Auto takes it from the first strong character.
	Direction Direction
	// FirstLineIndent is on the start side of the first line of every
	// '\n'-separated line of text, and narrows that line.
	FirstLineIndent float64
	Hyphenator      Hyphenator
	// JustifyWithLetterSpacing spreads the slack of a justified line that
	// has no stretchable space between its characters.
	JustifyWithLetterSpacing bool
	// Breaking chooses greedy (the default) or Knuth-Plass line breaking;
	// KnuthPlass holds its options (nil means [DefaultKnuthPlass]). A
	// paragraph the optimal breaker cannot take on (more than 500000 items
	// in a line of text, or too many live candidates) is broken greedily and
	// a warning is added to [Shaped.Warnings].
	Breaking   LineBreaking
	KnuthPlass *KnuthPlassOptions
}

// NewParagraph builds a paragraph of one unstyled span.
func NewParagraph(s string) Paragraph { return Paragraph{Spans: []Span{{Text: s}}} }
