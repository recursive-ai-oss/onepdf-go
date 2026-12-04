package layout

import (
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"recursiveai.org/go/onefont"
)

// MaxParagraphChars is the longest paragraph the engine accepts, in
// characters after normalisation.
const MaxParagraphChars = 1 << 24

const (
	scriptScale = 0.65
	// fitEps absorbs rounding in sums of advances when deciding whether a
	// line fits.
	fitEps = 1e-9
)

// Engine is the paragraph engine: it shapes styled text with onefont and
// breaks it into lines. An Engine keeps scratch buffers and a cache of font
// chains and is not safe for concurrent use; use one per goroutine. The
// Fonts it was made with must not change while it is in use.
type Engine struct {
	fonts  *Fonts
	shaper onefont.Shaper
	seg    onefont.Segmenter
	bidi   onefont.Bidi
	run    onefont.Run
	chains map[string]*chainEntry
	last   *lastChain
	// Defaults is the style every paragraph's own style is merged over.
	Defaults TextStyle

	breaks []onefont.LineBreak
	// The arenas hand out the backing arrays of paragraphs shaped one after another, which
	// are many and small in a table: one allocation serves a few dozen of them. A chunk
	// stays alive while any paragraph carved from it does.
	oppArena   []opp
	bruns      []brun
	itemArena  []item
	glyphArena []glyphRec
	styleArena []TextStyle
	cumArena   []float64
	trimArena  []int32
	// bound marks the offsets of the current hard line where an item must begin: every
	// break opportunity and every soft-hyphen or hyphenation point. hs is the line's start.
	bound  []bool
	bhs    int
	groups []grp
}

type grp struct{ a, b int }

// brun is a run of one bidi level in a hard line.
type brun struct {
	s, e  int
	level uint8
}

// carve returns a slice of length n and capacity c cut from the arena, starting a new chunk
// of chunk elements when it is used up. The capacity is exact, so appending past it copies
// and never reaches the next slice. A request over a quarter of a chunk is allocated alone.
func carve[T any](arena *[]T, n, c, chunk int) []T {
	if c > chunk/4 {
		return make([]T, n, c)
	}
	if len(*arena) < c {
		*arena = make([]T, chunk)
	}
	out := (*arena)[:n:c]
	*arena = (*arena)[c:]
	return out
}

type chainEntry struct {
	faces []*FontFace
	chain *onefont.FallbackChain
}

// NewEngine returns a paragraph engine over a font registry.
func NewEngine(f *Fonts) *Engine {
	if f == nil {
		f = NewFonts()
	}
	return &Engine{fonts: f, chains: map[string]*chainEntry{}}
}

// Fonts returns the registry the engine resolves families against.
func (e *Engine) Fonts() *Fonts { return e.fonts }

func (e *Engine) chainFor(st *TextStyle) (*chainEntry, error) {
	// Consecutive paragraphs mostly share one style, so the last answer is kept: it saves
	// building the map key, which allocated on every call.
	if l := e.last; l != nil && l.weight == st.Weight && l.width == st.Width && l.italic == st.Italic && slices.Equal(l.families, st.Families) {
		return l.ce, nil
	}
	ce, err := e.chainForSlow(st)
	if err == nil {
		e.last = &lastChain{families: slices.Clone(st.Families), weight: st.Weight, width: st.Width, italic: st.Italic, ce: ce}
	}
	return ce, err
}

// lastChain is the style chainFor answered last, and its answer.
type lastChain struct {
	families      []string
	weight, width int
	italic        bool
	ce            *chainEntry
}

func (e *Engine) chainForSlow(st *TextStyle) (*chainEntry, error) {
	var kb strings.Builder
	for _, f := range st.Families {
		kb.WriteString(f)
		kb.WriteByte(0)
	}
	kb.WriteString("|")
	kb.WriteString(strconv.Itoa(st.Weight))
	kb.WriteByte(',')
	kb.WriteString(strconv.Itoa(st.Width))
	if st.Italic {
		kb.WriteByte('i')
	}
	key := kb.String()
	if ce := e.chains[key]; ce != nil {
		return ce, nil
	}
	faces, err := e.fonts.resolve(st.Families, st.Weight, st.Width, st.Italic)
	if err != nil {
		return nil, err
	}
	fs := make([]onefont.Font, len(faces))
	for i, f := range faces {
		fs[i] = f.Font
	}
	if faces[0].Standard != "" {
		faces = faces[:1] // a standard font takes no fallback
		fs = fs[:1]
	}
	ce := &chainEntry{faces: faces, chain: onefont.NewFallbackChain(fs...)}
	e.chains[key] = ce
	return ce, nil
}

// glyphRec is one shaped glyph, in points.
type glyphRec struct {
	adv float64
	// clen is the byte length of the cluster this glyph starts, and 0 for a glyph that
	// continues the cluster before it. An item holds the glyphs of one or more clusters.
	clen uint32
	id   uint16
	// off is set when the shaper moved the glyph: its offsets are in Shaped.offs. Only marks
	// are moved, so the usual glyph record stays small.
	off bool
}

// glyphOff is the shaper's offset of the glyph at index g of Shaped.glyphs, in points (dy is y up).
type glyphOff struct {
	g      int32
	dx, dy float64
}

const (
	itemHang    = 1 << iota // trailing whitespace hangs
	itemStretch             // U+0020, U+00A0, U+3000
	itemInline              // an inline object stands here
)

type item struct {
	start, end int32 // byte range in the normalised text
	g0, g1     int32 // glyph range in Shaped.glyphs
	face       *FontFace
	span       int32
	level      uint8
	flags      uint8
	size       float64
	raise      float64
	adv        float64
}

type opp struct {
	item int32
	hyph bool
}

type hardLine struct {
	start, end int // text byte range, without the '\n'
	i0, i1     int // item range
	o0, o1     int // opportunity range (the last is the end of the line)
	rtl        bool
	emptyFace  *FontFace
	emptySpan  int
}

// Shaped is a paragraph that has been normalised, itemised and shaped. It
// does not depend on the width: [Shaped.Layout] breaks it into lines for any
// width. A Shaped is immutable once made, except that Layout caches hyphen
// glyphs, so use one from one goroutine at a time.
type Shaped struct {
	p        *Paragraph
	text     string
	spanEnds []int
	styles   []TextStyle
	items    []item
	glyphs   []glyphRec
	offs     []glyphOff // sorted by glyph index
	opps     []opp
	hls      []hardLine
	endBuf   [1]int
	// plain is true while every glyph is one ASCII character in a left-to-right run with no offset,
	// which lets drawing take a shorter way.
	plain bool
	hlBuf [1]hardLine // the usual single hard line, with no allocation of its own
	cum   []float64   // prefix advance sums, one per item boundary of a hard line (indexed i - hardline offset)
	trim  []int32     // for each item boundary, the index after dropping trailing hanging items
	hyph  map[hyphKey]hyphGlyph
	// Warnings lists characters no font of their style had; they are drawn
	// as the first font's missing-glyph box.
	Warnings []string
	// Notes are the diagnostics of the paragraph's inline objects.
	Notes []string

	align  Alignment
	dir    Direction
	indent float64
	jls    bool

	// totals is true when a page number of the text needs the page count.
	totals bool
	// ds and single are set while the text is drawn: the page, and whether
	// the whole paragraph is one line (page numbers are then as wide as their
	// digits).
	ds     *DrawState
	single bool

	minContent, maxContent float64
	haveContent            bool
}

type hyphKey struct {
	face *FontFace
	size float64
}
type hyphGlyph struct {
	id  uint16
	adv float64
	ok  bool
}

func isHangSpace(r rune) bool {
	if r == 0xA0 || r == 0x202F || r == 0x2007 {
		return false
	}
	return r == ' ' || unicode.Is(unicode.Zs, r)
}

func isStretchSpace(r rune) bool { return r == ' ' || r == 0xA0 || r == 0x3000 }

// normalise applies the paragraph pipeline's first step: line ends become
// '\n', tabs become spaces, other control characters, U+FFFC and soft
// hyphens are dropped (the soft hyphen positions are remembered).
func normalise(spans []Span) (text []byte, ends []int, shy []int) {
	n := 0
	for i := range spans {
		n += len(spans[i].Text)
	}
	text = make([]byte, 0, n)
	ends = make([]int, len(spans))
	for si := range spans {
		s := spans[si].Text
		if spans[si].Inline != nil {
			text = utf8.AppendRune(text, 0xFFFC)
			ends[si] = len(text)
			continue
		}
		for i := 0; i < len(s); {
			r, w := utf8.DecodeRuneInString(s[i:])
			if r == utf8.RuneError && w == 1 {
				r = 0xFFFD
			}
			i += w
			switch {
			case r == '\r':
				if i < len(s) && s[i] == '\n' {
					i++
				}
				text = append(text, '\n')
			case r == '\n' || r == 0x2028 || r == 0x2029:
				text = append(text, '\n')
			case r == '\t':
				text = append(text, ' ')
			case r == 0xAD:
				shy = append(shy, len(text))
			case r == 0xFFFC, r < 0x20, r >= 0x7F && r < 0xA0:
			default:
				text = utf8.AppendRune(text, r)
			}
		}
		ends[si] = len(text)
	}
	return text, ends, shy
}

// isPlainText reports whether normalise would return s unchanged: printable ASCII only, no tab or line end.
func isPlainText(s string) bool {
	for i := 0; i < len(s); i++ {
		if c := s[i]; c < 0x20 || c >= 0x7f {
			return false
		}
	}
	return true
}

// isPlainASCII reports whether s holds only printable ASCII and tab: no
// character that can be right-to-left or direct the bidirectional algorithm.
func isPlainASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if c := s[i]; c < 0x20 && c != '\t' || c >= 0x7f {
			return false
		}
	}
	return true
}

func dirOf(d Direction) onefont.Direction {
	switch d {
	case LTR:
		return onefont.DirectionLTR
	case RTL:
		return onefont.DirectionRTL
	}
	return onefont.DirectionAuto
}

// groupKey says which spans may be shaped together: same families, weight,
// width, italic, language, script position and features. Size, colour,
// spacing and decoration may differ.
func groupKey(s *TextStyle) string {
	var b strings.Builder
	for _, f := range s.Families {
		b.WriteString(f)
		b.WriteByte(0)
	}
	fmt.Fprintf(&b, "|%d,%d,%v,%s,%d", s.Weight, s.Width, s.Italic, s.Language, s.Script)
	for _, f := range s.Features {
		fmt.Fprintf(&b, ",%s=%d", f.Tag, f.Value)
	}
	return b.String()
}

// Text is the normalised text of the paragraph: line ends are '\n', tabs are
// spaces, other controls and soft hyphens are gone. Line offsets index it.
func (sp *Shaped) Text() string { return sp.text }

// Shape normalises, itemises and shapes a paragraph. It returns an error
// wrapping [ErrFontNotRegistered] when a style resolves to no font and
// [ErrLimit] for a paragraph over [MaxParagraphChars].
func (e *Engine) Shape(p *Paragraph) (*Shaped, error) {
	return e.shape(p, false, p.Direction)
}

// shape is Shape with two changes to the paragraph made without copying it: the default line
// height of a text block, and the direction of the surroundings.
func (e *Engine) shape(p *Paragraph, defaultLH bool, dir Direction) (*Shaped, error) {
	total := 0
	for i := range p.Spans {
		total += len(p.Spans[i].Text)
	}
	if total > 4*MaxParagraphChars {
		return nil, fmt.Errorf("%w: paragraph of %d bytes", ErrLimit, total)
	}
	var notes []string
	for i := range p.Spans {
		if o := p.Spans[i].Inline; o != nil {
			if err := o.validate(); err != nil {
				return nil, err
			}
			if o.Note != "" {
				notes = append(notes, o.Note)
			}
		}
	}
	sp := &Shaped{p: p, align: p.Align, dir: dir, indent: p.FirstLineIndent, jls: p.JustifyWithLetterSpacing}
	var shy []int
	if len(p.Spans) == 1 && p.Spans[0].Inline == nil && isPlainText(p.Spans[0].Text) {
		// The usual cell or label: nothing for normalise to change, so the text is used as it is.
		sp.text = p.Spans[0].Text
		sp.endBuf[0] = len(sp.text)
		sp.spanEnds = sp.endBuf[:1]
		if len(sp.text) > MaxParagraphChars {
			return nil, fmt.Errorf("%w: paragraph of more than %d characters", ErrLimit, MaxParagraphChars)
		}
	} else {
		var textB []byte
		textB, sp.spanEnds, shy = normalise(p.Spans)
		if utf8.RuneCount(textB) > MaxParagraphChars {
			return nil, fmt.Errorf("%w: paragraph of more than %d characters", ErrLimit, MaxParagraphChars)
		}
		sp.text = string(textB)
	}
	sp.Notes = notes
	sp.plain = true
	base := e.Defaults.merge(&p.Style)
	if defaultLH && p.Style.LineHeight == 0 && e.Defaults.LineHeight == 0 {
		base.LineHeight = DefaultLineHeight
	}
	// Items are words and the spaces between them, so about two to a space; a text with other
	// break opportunities (hyphens, ideographs) grows past the guess, which costs a copy.
	sp.items = carve(&e.itemArena, 0, min(2*strings.Count(sp.text, " ")+len(sp.text)/16+4, 1<<20), 512)
	sp.opps = carve(&e.oppArena, 0, min(len(sp.text)/4+4, 1<<20), 1024)
	sp.hls = sp.hlBuf[:0]
	sp.glyphs = carve(&e.glyphArena, 0, min(len(sp.text)+4, 1<<20), 1024)
	sp.styles = carve(&e.styleArena, len(p.Spans), len(p.Spans), 64)
	var gidBuf [4]int
	gids := gidBuf[:0]
	for range p.Spans {
		gids = append(gids, 0)
	}
	var keys map[string]int
	if len(p.Spans) > 1 {
		keys = map[string]int{}
	}
	for i := range p.Spans {
		st := base.merge(&p.Spans[i].Style)
		if st.Palette != nil {
			if err := st.Palette.validate(); err != nil {
				return nil, err
			}
		}
		st.finish()
		sp.styles[i] = st
		if keys != nil { // a lone span is its own group
			k := groupKey(&st)
			id, ok := keys[k]
			if !ok {
				id = len(keys)
				keys[k] = id
			}
			gids[i] = id
		}
	}
	if len(p.Spans) == 0 {
		st := base
		st.finish()
		sp.styles = append(sp.styles, st)
		sp.spanEnds = []int{0}
		gids = []int{0}
	}

	// Hard lines.
	text := sp.text
	hs := 0
	for hs <= len(text) {
		he := strings.IndexByte(text[hs:], '\n')
		last := he < 0
		if last {
			he = len(text)
		} else {
			he += hs
		}
		if err := e.shapeLine(sp, hs, he, gids, shy); err != nil {
			return nil, err
		}
		if last {
			break
		}
		hs = he + 1
	}
	// Prefix sums and trailing-space table, per hard line.
	sp.cum = carve(&e.cumArena, len(sp.items)+len(sp.hls)+1, len(sp.items)+len(sp.hls)+1, 4096)
	sp.trim = carve(&e.trimArena, len(sp.items)+len(sp.hls)+1, len(sp.items)+len(sp.hls)+1, 8192)
	return sp, sp.finishTables()
}

// spanAt returns the index of the span holding byte offset pos, searching
// from hint.
func (sp *Shaped) spanAt(pos int) int {
	i := sort.SearchInts(sp.spanEnds, pos+1)
	if i >= len(sp.spanEnds) {
		i = len(sp.spanEnds) - 1
	}
	return i
}

func (e *Engine) shapeLine(sp *Shaped, hs, he int, gids []int, shy []int) error {
	hl := hardLine{start: hs, end: he, i0: len(sp.items), o0: len(sp.opps)}
	text := sp.text
	// An empty line, or one that shaped to nothing, has the height of the font
	// at its position.
	si0 := sp.spanAt(hs)
	if hs > 0 && hs == he {
		si0 = sp.spanAt(hs - 1)
	}
	ce0, err := e.chainFor(&sp.styles[si0])
	if err != nil {
		return err
	}
	hl.emptyFace, hl.emptySpan = ce0.faces[0], si0
	hl.rtl = sp.dir == RTL
	if hs == he {
		hl.i1 = hl.i0
		sp.opps = append(sp.opps, opp{item: int32(len(sp.items))})
		hl.o1 = len(sp.opps)
		sp.hls = append(sp.hls, hl)
		return nil
	}
	line := text[hs:he]
	bruns := e.bruns[:0]
	if sp.dir != RTL && isPlainASCII(line) {
		// Without a right-to-left paragraph or any strong right-to-left character
		// the algorithm gives every character level 0: one run, no resolution.
		hl.rtl = false
		bruns = append(bruns, brun{0, len(line), 0})
	} else {
		e.bidi.Resolve(line, dirOf(sp.dir))
		hl.rtl = e.bidi.ParagraphLevel()&1 == 1
		for r := range e.bidi.Runs(0, len(line)) {
			bruns = append(bruns, brun{r.Start, r.End, uint8(r.Level)})
		}
		// Runs come in visual order; items are kept in logical order, which line
		// breaking, trailing-space trimming and the reordering of a drawn line
		// (rule L2) all expect.
		if len(bruns) > 1 {
			sort.SliceStable(bruns, func(i, j int) bool { return bruns[i].s < bruns[j].s })
		}
	}
	// Break opportunities: UAX #14, then soft hyphens and hyphenator points
	// where UAX #14 offers none.
	e.breaks = e.seg.AppendLineBreaks(e.breaks[:0], line)
	// The set of UAX #14 positions is needed only to place soft hyphens and
	// hyphenator points.
	var uax map[int]bool
	if len(shy) > 0 || sp.p.Hyphenator != nil {
		uax = make(map[int]bool, len(e.breaks))
		for _, b := range e.breaks {
			uax[b.Pos] = true
		}
	}
	var extra []int
	for _, p := range shy {
		if p > hs && p < he && !uax[p-hs] {
			extra = append(extra, p-hs)
		}
	}
	if sp.p.Hyphenator != nil {
		extra = append(extra, hyphenationPoints(sp, line, hs, uax)...)
	}
	sort.Ints(extra)
	if cap(e.bound) < len(line)+1 {
		e.bound = make([]bool, len(line)+1, len(line)+1+len(line)/4)
	}
	e.bound = e.bound[:len(line)+1]
	clear(e.bound)
	for _, b := range e.breaks {
		if b.Pos >= 0 && b.Pos <= len(line) {
			e.bound[b.Pos] = true
		}
	}
	for _, p := range extra {
		if p >= 0 && p <= len(line) {
			e.bound[p] = true
		}
	}
	e.bhs = hs
	e.bruns = bruns
	for _, br := range bruns {
		// Split at group changes of the spans.
		a := br.s
		for a < br.e {
			si := sp.spanAt(hs + a)
			b := min(sp.spanEnds[si]-hs, br.e)
			for b < br.e {
				nsi := sp.spanAt(hs + b)
				if gids[nsi] != gids[si] {
					break
				}
				b = min(sp.spanEnds[nsi]-hs, br.e)
			}
			if b <= a {
				b = br.e
			}
			if err := e.shapePiece(sp, hs, a, b, si, br.level); err != nil {
				return err
			}
			a = b
		}
	}
	hl.i1 = len(sp.items)

	items := sp.items[hl.i0:hl.i1]
	itemAt := func(pos int) int { // item starting at line offset pos, or -1
		g := int32(hs + pos)
		i := sort.Search(len(items), func(k int) bool { return items[k].start >= g })
		if i < len(items) && items[i].start == g {
			return hl.i0 + i
		}
		return -1
	}
	// No break next to an object that asks to stay with its neighbours.
	var keep map[int]bool
	for si, s := range sp.p.Spans {
		if s.Inline != nil && s.Inline.KeepWithNeighbours {
			if keep == nil {
				keep = map[int]bool{}
			}
			keep[sp.spanEnds[si]-3], keep[sp.spanEnds[si]] = true, true
		}
	}
	bi, ei := 0, 0
	last := -1
	for bi < len(e.breaks) || ei < len(extra) {
		var pos int
		hyph := false
		if ei >= len(extra) || (bi < len(e.breaks) && e.breaks[bi].Pos <= extra[ei]) {
			pos = e.breaks[bi].Pos
			bi++
		} else {
			pos = extra[ei]
			ei++
			hyph = true
		}
		if pos >= len(line) {
			continue
		}
		k := itemAt(pos)
		if k < 0 || k <= last || keep[hs+pos] {
			continue
		}
		last = k
		sp.opps = append(sp.opps, opp{item: int32(k), hyph: hyph})
	}
	sp.opps = append(sp.opps, opp{item: int32(hl.i1)})
	hl.o1 = len(sp.opps)
	sp.hls = append(sp.hls, hl)
	return nil
}

// hyphenationPoints asks the hyphenator about every word of a line.
func hyphenationPoints(sp *Shaped, line string, hs int, uax map[int]bool) []int {
	var out []int
	i := 0
	for i < len(line) {
		r, w := utf8.DecodeRuneInString(line[i:])
		if !(unicode.IsLetter(r) || unicode.IsMark(r)) {
			i += w
			continue
		}
		j := i
		for j < len(line) {
			r, w := utf8.DecodeRuneInString(line[j:])
			if !(unicode.IsLetter(r) || unicode.IsMark(r)) {
				break
			}
			j += w
		}
		word := line[i:j]
		lang := sp.styles[sp.spanAt(hs+i)].Language
		prev := 0
		for _, p := range sp.p.Hyphenator.Hyphenate(word, lang) {
			if p <= prev || p >= len(word) || !utf8.RuneStart(word[p]) {
				continue
			}
			prev = p
			if !uax[i+p] {
				out = append(out, i+p)
			}
		}
		i = j
	}
	return out
}

func featureList(st *TextStyle, extra string) []onefont.Feature {
	var fs []onefont.Feature
	for _, f := range st.Features {
		if t, err := onefont.ParseTag(padTag(f.Tag)); err == nil {
			fs = append(fs, onefont.Feature{Tag: t, Value: f.Value})
		}
	}
	if extra != "" {
		if f, err := onefont.ParseFeature(extra); err == nil {
			fs = append(fs, f)
		}
	}
	return fs
}

// standardOff switches off the features a standard font does not have:
// kerning and ligatures.
func standardOff() []onefont.Feature {
	var fs []onefont.Feature
	for _, t := range []string{"kern", "liga", "clig", "calt"} {
		if tag, err := onefont.ParseTag(t); err == nil {
			fs = append(fs, onefont.Feature{Tag: tag, Value: 0})
		}
	}
	return fs
}

func padTag(s string) string {
	for len(s) < 4 {
		s += " "
	}
	return s
}

// dirOptions are the shaping options of a piece with no language or features, by bidi level parity.
var dirOptions = [2][]onefont.ShapeOption{{onefont.WithDirection(onefont.DirectionLTR)}, {onefont.WithDirection(onefont.DirectionRTL)}}

func (e *Engine) shapePiece(sp *Shaped, hs, a, b, si int, level uint8) error {
	st := &sp.styles[si]
	ce, err := e.chainFor(st)
	if err != nil {
		return err
	}
	piece := sp.text[hs+a : hs+b]
	dir := onefont.DirectionLTR
	if level&1 == 1 {
		dir = onefont.DirectionRTL
	}
	var runBuf [1]onefont.FontRun
	runs := runBuf[:0]
	for fr := range ce.chain.Runs(piece) {
		runs = append(runs, fr)
	}
	for _, fr := range runs {
		face := ce.faces[fr.Font]
		sub := piece[fr.Start:fr.End]
		off := hs + a + fr.Start
		plain := st.Language == "" && st.Script != Superscript && st.Script != Subscript && face.Standard == "" && len(st.Features) == 0
		if plain {
			// The common case reuses one option slice per direction instead of building it per piece.
			if err := e.shaper.Shape(&e.run, sub, face.Font, dirOptions[level&1]...); err != nil {
				return err
			}
			e.itemsFromRun(sp, face, off, len(sub), si, level, 1, 0)
			continue
		}
		opts := []onefont.ShapeOption{onefont.WithDirection(dir)}
		if st.Language != "" {
			opts = append(opts, onefont.WithLanguage(st.Language))
		}
		scale, raise := 1.0, 0.0
		var feats []onefont.Feature
		switch st.Script {
		case Superscript, Subscript:
			tag := "sups"
			if st.Script == Subscript {
				tag = "subs"
			}
			plain := featureList(st, "")
			var base []uint16
			if err := e.shaper.Shape(&e.run, sub, face.Font, append(opts, onefont.WithFeatures(plain...))...); err != nil {
				return err
			}
			for _, g := range e.run.Glyphs {
				base = append(base, uint16(g))
			}
			feats = featureList(st, tag)
			if err := e.shaper.Shape(&e.run, sub, face.Font, append(opts, onefont.WithFeatures(feats...))...); err != nil {
				return err
			}
			same := len(base) == len(e.run.Glyphs)
			for i := 0; same && i < len(base); i++ {
				same = base[i] == uint16(e.run.Glyphs[i])
			}
			if same {
				// No font forms: scale and shift.
				scale = scriptScale
				m := face.metrics()
				upem := float64(face.Font.UnitsPerEm())
				if st.Script == Superscript {
					y := float64(m.SuperscriptYOffset)
					if y == 0 {
						y = 0.35 * upem
					}
					raise = y / upem * st.Size
				} else {
					y := float64(m.SubscriptYOffset)
					if y == 0 {
						y = 0.14 * upem
					}
					raise = -y / upem * st.Size
					if raise > 0 {
						raise = -raise
					}
				}
				if err := e.shaper.Shape(&e.run, sub, face.Font, append(opts, onefont.WithFeatures(plain...))...); err != nil {
					return err
				}
			}
		default:
			if face.Standard != "" {
				opts = append(opts, onefont.WithFeatures(append(standardOff(), featureList(st, "")...)...))
			} else if len(st.Features) > 0 {
				opts = append(opts, onefont.WithFeatures(featureList(st, "")...))
			}
			if err := e.shaper.Shape(&e.run, sub, face.Font, opts...); err != nil {
				return err
			}
		}
		e.itemsFromRun(sp, face, off, len(sub), si, level, scale, raise)
	}
	return nil
}

// itemsFromRun cuts a shaped run into one item per cluster, in logical
// order, and records the glyphs of each cluster in display order.
func (e *Engine) itemsFromRun(sp *Shaped, face *FontFace, off, n, si int, level uint8, scale, raise float64) {
	run := &e.run
	ng := run.Len()
	if ng == 0 {
		return
	}
	if !disablePlainRun && e.itemsFromPlainRun(sp, face, off, n, si, level, scale, raise) {
		return
	}
	sp.plain = false
	upem := float64(face.Font.UnitsPerEm())
	rtl := level&1 == 1
	// Group boundaries in array order.
	// Most runs have one glyph to a cluster, and then a group is just a glyph: no table.
	single := true
	for i := 1; i < ng; i++ {
		if run.Clusters[i] == run.Clusters[i-1] {
			single = false
			break
		}
	}
	groups := e.groups[:0]
	nGroups := ng
	if !single {
		for i := 0; i < ng; {
			j := i + 1
			for j < ng && run.Clusters[j] == run.Clusters[i] {
				j++
			}
			groups = append(groups, grp{i, j})
			i = j
		}
		e.groups = groups
		nGroups = len(groups)
	}
	logical := func(k int) grp {
		if rtl {
			k = nGroups - 1 - k
		}
		if single {
			return grp{k, k + 1}
		}
		return groups[k]
	}
	sIdx := si
	// Left-to-right clusters of plain text run together into one item up to the next break
	// opportunity: a line is then cut, measured and drawn by words and not by characters.
	// Right-to-left runs and letter-spaced justification count clusters, so they keep one
	// item per cluster.
	merge := !rtl && !sp.jls
	pend := -1 // index in sp.items of the item that may take the next cluster
	for k := 0; k < nGroups; k++ {
		g := logical(k)
		cs := run.Clusters[g.a]
		ce := n
		if k+1 < nGroups {
			ce = run.Clusters[logical(k+1).a]
		}
		if ce <= cs {
			continue
		}
		start := off + cs
		for sIdx < len(sp.spanEnds)-1 && sp.spanEnds[sIdx] <= start {
			sIdx++
		}
		st := &sp.styles[sIdx]
		size := st.Size * scale
		r, _ := utf8.DecodeRuneInString(sp.text[start:])
		if r == 0xFFFC && sIdx < len(sp.p.Spans) && sp.p.Spans[sIdx].Inline != nil {
			it := item{start: int32(start), end: int32(off + ce), g0: int32(len(sp.glyphs)), face: face, span: int32(sIdx), level: level, size: size, raise: raise}
			it.flags |= itemInline
			it.g1 = it.g0
			it.adv = sp.p.Spans[sIdx].Inline.Width
			if n := sp.p.Spans[sIdx].Inline.Number; n != nil {
				it.adv = float64(n.reserved()) * digitAdvance(face, size)
				if n.Kind.needsTotals() {
					sp.totals = true
				}
			}
			sp.items = append(sp.items, it)
			pend = -1
			continue
		}
		var flags uint8
		if isHangSpace(r) {
			flags |= itemHang
		}
		if isStretchSpace(r) {
			flags |= itemStretch
		}
		// A cluster joins the item before it when neither is a space and no break
		// opportunity, hyphenation point or style change lies between them.
		join := merge && pend >= 0 && flags == 0 && int(sp.items[pend].span) == sIdx && sp.items[pend].flags == 0 &&
			!(start-e.bhs >= 0 && start-e.bhs < len(e.bound) && e.bound[start-e.bhs])
		if !join {
			sp.items = append(sp.items, item{start: int32(start), g0: int32(len(sp.glyphs)), face: face, span: int32(sIdx), level: level, size: size, raise: raise, flags: flags})
			pend = len(sp.items) - 1
		}
		it := &sp.items[len(sp.items)-1]
		if join {
			it = &sp.items[pend]
		}
		var adv float64
		for i := g.a; i < g.b; i++ {
			gl := glyphRec{id: uint16(run.Glyphs[i]),
				adv: float64(run.AdvanceX[i]) * size / upem}
			if run.OffsetX[i] != 0 || run.OffsetY[i] != 0 {
				gl.off = true
				sp.offs = append(sp.offs, glyphOff{g: int32(len(sp.glyphs)), dx: float64(run.OffsetX[i]) * size / upem, dy: float64(run.OffsetY[i]) * size / upem})
			}
			if i == g.a {
				gl.clen = uint32(ce - cs)
			}
			if gl.id == 0 && !isInvisibleRune(r) {
				sp.warnMissing(sp.text[start:off+ce], r)
			}
			adv += gl.adv
			sp.glyphs = append(sp.glyphs, gl)
		}
		if st.LetterSpacing != 0 {
			adv += st.LetterSpacing
			sp.glyphs[len(sp.glyphs)-1].adv += st.LetterSpacing
		}
		it.end = int32(off + ce)
		it.g1 = int32(len(sp.glyphs))
		it.adv += adv
		if flags != 0 || !merge {
			pend = -1
		}
	}
}

// disablePlainRun turns itemsFromPlainRun off, for the test that compares it with the general code.
var disablePlainRun bool

// itemsFromPlainRun is itemsFromRun for the usual run: left-to-right ASCII text in one span with
// one glyph to a character, none of them missing or moved, and no letter spacing. It cuts the
// run into words and spaces without the cluster bookkeeping the general case needs, and gives the
// items and glyphs the general code would. It returns false, having changed nothing, for any
// other run.
func (e *Engine) itemsFromPlainRun(sp *Shaped, face *FontFace, off, n, si int, level uint8, scale, raise float64) bool {
	run := &e.run
	ng := run.Len()
	if level&1 != 0 || sp.jls || ng != n || si >= len(sp.styles) || sp.styles[si].LetterSpacing != 0 || off+n > sp.spanEnds[si] ||
		(si < len(sp.p.Spans) && sp.p.Spans[si].Inline != nil) {
		return false
	}
	text := sp.text[off : off+n]
	for i := 0; i < ng; i++ {
		if run.Glyphs[i] == 0 || run.Clusters[i] != i || run.OffsetX[i] != 0 || run.OffsetY[i] != 0 || text[i] >= utf8.RuneSelf {
			return false
		}
	}
	size := sp.styles[si].Size * scale
	upem := float64(face.Font.UnitsPerEm())
	pend := -1
	for i := 0; i < ng; i++ {
		start := off + i
		var flags uint8
		if text[i] == ' ' {
			flags = itemHang | itemStretch
		}
		join := pend >= 0 && flags == 0 && sp.items[pend].flags == 0 && int(sp.items[pend].span) == si &&
			!(start-e.bhs >= 0 && start-e.bhs < len(e.bound) && e.bound[start-e.bhs])
		if !join {
			sp.items = append(sp.items, item{start: int32(start), g0: int32(len(sp.glyphs)), face: face, span: int32(si), level: level, size: size, raise: raise, flags: flags})
			pend = len(sp.items) - 1
		}
		it := &sp.items[pend]
		adv := float64(run.AdvanceX[i]) * size / upem
		sp.glyphs = append(sp.glyphs, glyphRec{id: uint16(run.Glyphs[i]), adv: adv, clen: 1})
		it.end = int32(start + 1)
		it.g1 = int32(len(sp.glyphs))
		it.adv += adv
		if flags != 0 {
			pend = -1
		}
	}
	return true
}

func isInvisibleRune(r rune) bool {
	return r == 0x200B || r == 0x200C || r == 0x200D || r == 0x2060 || r == 0xFEFF
}

func (sp *Shaped) warnMissing(s string, r rune) {
	msg := fmt.Sprintf("no font has U+%04X", r)
	for _, w := range sp.Warnings {
		if w == msg {
			return
		}
	}
	if len(sp.Warnings) < 64 {
		sp.Warnings = append(sp.Warnings, msg)
	}
}

// finishTables fills the prefix sums and the trailing-space table.
// Index space: item boundary i of hard line h is stored at i + h (each hard
// line has i1-i0+1 boundaries).
func (sp *Shaped) finishTables() error {
	for h := range sp.hls {
		hl := &sp.hls[h]
		base := hl.i0 + h
		sp.cum[base] = 0
		sp.trim[base] = int32(hl.i0)
		for i := hl.i0; i < hl.i1; i++ {
			sp.cum[base+(i-hl.i0)+1] = sp.cum[base+(i-hl.i0)] + sp.items[i].adv
			if sp.items[i].flags&itemHang != 0 {
				sp.trim[base+(i-hl.i0)+1] = sp.trim[base+(i-hl.i0)]
			} else {
				sp.trim[base+(i-hl.i0)+1] = int32(i + 1)
			}
		}
	}
	return nil
}

func (sp *Shaped) hyphenFor(face *FontFace, size float64) hyphGlyph {
	k := hyphKey{face, size}
	if sp.hyph == nil {
		sp.hyph = map[hyphKey]hyphGlyph{}
	}
	if g, ok := sp.hyph[k]; ok {
		return g
	}
	var hg hyphGlyph
	f := face.Font
	for _, r := range []rune{0x2010, '-'} {
		if id := f.GlyphIndex(r); id != 0 {
			hg = hyphGlyph{id: uint16(id), adv: float64(f.Advance(id)) * size / float64(f.UnitsPerEm()), ok: true}
			break
		}
	}
	sp.hyph[k] = hg
	return hg
}

// hyphenWidth is the width of the hyphen drawn when a line ends before item
// idx at a hyphenation point.
func (sp *Shaped) hyphenWidth(idx int) float64 {
	it := &sp.items[idx-1]
	return sp.hyphenFor(it.face, it.size).adv
}

// warnOnce adds a warning to the paragraph unless it is there already.
func (sp *Shaped) warnOnce(msg string) {
	for _, w := range sp.Warnings {
		if w == msg {
			return
		}
	}
	sp.Warnings = append(sp.Warnings, msg)
}
