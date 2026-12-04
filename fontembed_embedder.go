package onepdf

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"math"
	"sort"
	"strings"
	"unicode/utf16"

	"recursiveai.org/go/onepdf/internal/subset"
)

// FontEmbedReason says why a font program was refused.
type FontEmbedReason int

// The reasons a font program is refused.
const (
	// EmbedNoGlyphForCode: the program has no glyph for a code the caller asked for.
	EmbedNoGlyphForCode FontEmbedReason = iota + 1
	// EmbedProgramForbidsEmbedding: the program's fsType forbids embedding.
	EmbedProgramForbidsEmbedding
	// EmbedAlreadyEmbedded: the font already has a program and replacing was not asked for.
	EmbedAlreadyEmbedded
	// EmbedType3Font: Type 3 fonts have no font program.
	EmbedType3Font
	// EmbedUnsupportedFont: the font dictionary is not one a program can be put into.
	EmbedUnsupportedFont
	// EmbedUnsupportedProgram: the program is not one this operation can write (for example CFF into a simple font).
	EmbedUnsupportedProgram
	// EmbedWidthMismatch: the program's advances differ from the PDF's by more than allowed.
	EmbedWidthMismatch
	// EmbedTooLarge: the program or the glyph set exceeds the format's maxima.
	EmbedTooLarge
)

// String returns the reason's name, such as "NoGlyphForCode".
func (r FontEmbedReason) String() string {
	names := [...]string{"", "NoGlyphForCode", "ProgramForbidsEmbedding", "AlreadyEmbedded", "Type3Font",
		"UnsupportedFont", "UnsupportedProgram", "WidthMismatch", "TooLarge"}
	if r > 0 && int(r) < len(names) {
		return names[r]
	}
	return "unknown"
}

// ErrFontEmbed is matched, through [errors.Is], by every [FontEmbedError].
var ErrFontEmbed = errors.New("onepdf: font cannot be embedded")

// FontEmbedError is returned when a font program or font dictionary is
// refused. Use [errors.As] for the reason and the codes involved.
type FontEmbedError struct {
	Reason FontEmbedReason
	// Codes are the character codes or glyphs the refusal is about, ascending.
	Codes   []int
	Message string
}

// Error returns the reason the font program could not be embedded.
func (e *FontEmbedError) Error() string {
	s := "onepdf: font embedding refused (" + e.Reason.String() + ")"
	if e.Message != "" {
		s += ": " + e.Message
	}
	return s
}

// Is reports a match with [ErrFontEmbed].
func (e *FontEmbedError) Is(target error) bool { return target == ErrFontEmbed }

func embedErr(r FontEmbedReason, codes []int, format string, args ...any) error {
	return &FontEmbedError{Reason: r, Codes: codes, Message: fmt.Sprintf(format, args...)}
}

// WidthPolicy says what to do when a program's advance differs from the
// PDF's /Widths or /W.
type WidthPolicy int

const (
	// WidthsAdjustProgram sets the program's advances to the PDF's widths, so
	// ISO 14289-1 7.21.5 holds and no glyph moves. Where one glyph serves
	// codes of different widths, the first code's width wins.
	WidthsAdjustProgram WidthPolicy = iota
	// WidthsKeepProgram leaves the program's own advances and reports the
	// differences.
	WidthsKeepProgram
	// WidthsRefuse refuses the program with [EmbedWidthMismatch] when an
	// advance differs by more than the tolerance.
	WidthsRefuse
)

// MissingGlyphPolicy says what to do with a code the program has no glyph for.
type MissingGlyphPolicy int

const (
	// MissingUseNotdef draws .notdef for the code and lists it in the result.
	MissingUseNotdef MissingGlyphPolicy = iota
	// MissingRefuse refuses the program with [EmbedNoGlyphForCode].
	MissingRefuse
)

// EmbedOption configures [FontEmbedder] and [Document.EmbedFontProgram].
// An option that means nothing to one of them is ignored by it.
type EmbedOption interface {
	applyEmbed(*embedConfig)
}

type embedOpt func(*embedConfig)

func (f embedOpt) applyEmbed(c *embedConfig) { f(c) }

type embedConfig struct {
	subset          bool
	baseName        string
	ignore          bool
	replace         bool
	codes           []int
	widths          WidthPolicy
	maxWidthDiff    float64
	missing         MissingGlyphPolicy
	codeToUnicode   map[int]string
	glyphForCode    func(code int) int
	cidsAreGlyphIDs bool
	overrideToUni   bool
	noToUnicode     bool
}

func newEmbedConfig(opts []EmbedOption) embedConfig {
	c := embedConfig{subset: true, maxWidthDiff: 1}
	for _, o := range opts {
		if o != nil {
			o.applyEmbed(&c)
		}
	}
	return c
}

// WithReplaceProgram lets EmbedFontProgram swap the program of a font that
// already has one; without it such a font is refused with
// [EmbedAlreadyEmbedded].
func WithReplaceProgram() EmbedOption {
	return embedOpt(func(c *embedConfig) { c.replace = true })
}

// WithCodes limits EmbedFontProgram to the given character codes (character
// ids for a Type 0 font). The default is the codes the document's pages
// show with the font, or every code of the font's /FirstChar to /LastChar
// (the /W entries of a Type 0 font) when no page shows it.
func WithCodes(codes ...int) EmbedOption {
	return embedOpt(func(c *embedConfig) { c.codes = append([]int{}, codes...) })
}

// WithWidthPolicy sets what EmbedFontProgram does when advances differ.
// tolerance is in thousandths of an em and is used by [WidthsRefuse]; zero
// or less means 1.
func WithWidthPolicy(p WidthPolicy, tolerance float64) EmbedOption {
	return embedOpt(func(c *embedConfig) {
		c.widths = p
		if tolerance > 0 {
			c.maxWidthDiff = tolerance
		}
	})
}

// WithMissingGlyphs sets what EmbedFontProgram does with a code the program
// has no glyph for. The default is [MissingUseNotdef].
func WithMissingGlyphs(p MissingGlyphPolicy) EmbedOption {
	return embedOpt(func(c *embedConfig) { c.missing = p })
}

// WithCodeToUnicode gives EmbedFontProgram the text of codes the font cannot
// map itself. A text of one character also picks that character's glyph
// from the program; longer text only goes to /ToUnicode.
func WithCodeToUnicode(m map[int]string) EmbedOption {
	return embedOpt(func(c *embedConfig) { c.codeToUnicode = m })
}

// WithGlyphForCode picks the program glyph of a code. A result of 0 or less
// leaves the choice to the usual rules.
func WithGlyphForCode(fn func(code int) int) EmbedOption {
	return embedOpt(func(c *embedConfig) { c.glyphForCode = fn })
}

// WithCIDsAreGlyphIDs makes EmbedFontProgram read the character ids of a Type
// 0 font as glyph indexes of the program instead of mapping them through
// Unicode.
func WithCIDsAreGlyphIDs() EmbedOption {
	return embedOpt(func(c *embedConfig) { c.cidsAreGlyphIDs = true })
}

// WithOverrideToUnicode lets text from [WithCodeToUnicode] replace entries a
// /ToUnicode map already has; by default existing entries stay.
func WithOverrideToUnicode() EmbedOption {
	return embedOpt(func(c *embedConfig) { c.overrideToUni = true })
}

// WithWriteToUnicode chooses whether EmbedFontProgram writes /ToUnicode
// where the font's encoding does not already say what its codes mean. The
// default is true.
func WithWriteToUnicode(on bool) EmbedOption {
	return embedOpt(func(c *embedConfig) { c.noToUnicode = !on })
}

// WithSubsetting chooses whether only the glyphs in use are written. The
// default is true. A font whose fsType forbids subsetting is always written
// whole, whatever this says.
func WithSubsetting(on bool) EmbedOption { return embedOpt(func(c *embedConfig) { c.subset = on }) }

// WithBaseFontName sets the font's base name, without subset tag. The
// default is the program's PostScript name, or "Font" when it has none.
func WithBaseFontName(name string) EmbedOption {
	return embedOpt(func(c *embedConfig) { c.baseName = name })
}

// WithIgnoreEmbeddingRestrictions embeds a font whose fsType forbids it. The
// licence is then the caller's responsibility.
func WithIgnoreEmbeddingRestrictions() EmbedOption {
	return embedOpt(func(c *embedConfig) { c.ignore = true })
}

// A FontEmbedder writes one font program into a document as a Type 0 font
// with the Identity-H encoding, for callers that lay out text themselves and
// select glyphs by glyph index.
//
// The caller shows text with two-byte codes that are glyph indexes of the
// original font, as returned by shaping (<0042> shows glyph 66). It records
// each glyph it shows with [FontEmbedder.Use], then calls
// [FontEmbedder.Finish] once, and puts the returned reference under a page's
// /Resources /Font with a name of its own. Because the subset renumbers
// glyphs, the embedder tells the caller nothing about the new numbering:
// the written font maps the codes the caller used (original glyph indexes)
// to the subset's glyphs through its /CIDToGIDMap or its charset.
//
// A FontEmbedder is not safe for concurrent use.
type FontEmbedder struct {
	file *FontFile
	cfg  embedConfig
	text map[int]string // glyph to cluster text; the first text recorded for a glyph wins
	ref  Ref
	done bool

	slots []Ref // objects written, in order, for a rewrite
	slotN int
}

// NewFontEmbedder starts an embedder for a font. It returns a
// [FontEmbedError] with [EmbedProgramForbidsEmbedding] when fsType forbids
// embedding, unless [WithIgnoreEmbeddingRestrictions] is given.
func NewFontEmbedder(file *FontFile, opts ...EmbedOption) (*FontEmbedder, error) {
	if file == nil {
		return nil, argErr("nil font file")
	}
	e := &FontEmbedder{file: file, cfg: newEmbedConfig(opts), text: map[int]string{}}
	if !e.cfg.ignore && !file.AllowsEmbedding() {
		return nil, embedErr(EmbedProgramForbidsEmbedding, nil, "fsType is %#04x (%s)", file.FsType(), file.EmbeddingRights())
	}
	return e, nil
}

// Use records that glyph gid is shown and stands for text. text may be
// empty (the glyph then has no /ToUnicode entry) and may hold several
// characters, as a ligature does ("fi"). A glyph recorded again keeps its
// first non-empty text. A glyph outside the font is an error matching
// [ErrArgument]; Use after [FontEmbedder.Finish] is [ErrNotEditable]-free
// and also an [ErrArgument].
func (e *FontEmbedder) Use(gid int, text string) error {
	if e.done {
		return argErr("font already written")
	}
	if gid < 0 || gid >= e.file.GlyphCount() {
		return argErr("glyph %d is not in the font (it has %d)", gid, e.file.GlyphCount())
	}
	if old, seen := e.text[gid]; !seen || (old == "" && text != "") {
		e.text[gid] = text
	}
	return nil
}

// UseCluster records glyphs that together stand for text, as the glyphs of
// one cluster do after shaping (a reordered Indic syllable, a base letter
// with marks). A /ToUnicode map is a map from one code to text, so it
// cannot say that three glyphs make one syllable: the first glyph gets the
// whole text and the others get no entry, which extraction reads back as
// the text once, in order. Use [FontEmbedder.Use] for one glyph per text.
func (e *FontEmbedder) UseCluster(gids []int, text string) error {
	for i, g := range gids {
		t := ""
		if i == 0 {
			t = text
		}
		if err := e.Use(g, t); err != nil {
			return err
		}
	}
	return nil
}

// Advance returns the advance of a glyph in thousandths of an em, as a whole
// number: round(units * 1000 / unitsPerEm), exactly the value Finish writes
// to /W, so a caller that positions text with it (TJ adjustments, line
// breaking) agrees with the font. It is 0 for a glyph outside the font.
func (e *FontEmbedder) Advance(gid int) float64 {
	w, _ := e.file.advanceThousandths(gid)
	return float64(w)
}

// Finish writes the font into doc and returns the reference of its Type 0
// font dictionary. The document must be editable ([WithEditing] or [New]).
// It writes, in this order and with the next free object numbers: the font
// program, the font descriptor, the descendant CIDFont (CIDFontType2 for
// glyf outlines, CIDFontType0 for CFF), a /CIDToGIDMap or CFF charset, /W
// for the glyphs in use, and the Type 0 font with /ToUnicode.
//
// The output depends only on the font and what was recorded: glyphs are
// written in ascending order, the subset tag is derived from the font name
// and the glyph set, and nothing reads the clock. A font is written once;
// a second call returns the same reference.
func (e *FontEmbedder) Finish(doc *Document) (Ref, error) {
	if e.done {
		return e.ref, nil
	}
	if doc == nil || !doc.Editable() {
		return Ref{}, ErrNotEditable
	}
	return e.write(docEmbedHost{doc}, Ref{})
}

// embedHost is where an embedder puts its objects: an editable document, or
// a streaming writer. put stores an object under a number the host handed
// out before, so a font whose glyph set grew can be written again.
type embedHost interface {
	embedAdd(Object) (Ref, error)
	embedPut(Ref, Object) error
}

type docEmbedHost struct{ d *Document }

func (h docEmbedHost) embedAdd(o Object) (Ref, error) { return h.d.AddObject(o) }
func (h docEmbedHost) embedPut(r Ref, o Object) error { return h.d.SetObject(r.Number, o) }

// slot stores the next object of a write: on the first write under a new
// number, on a rewrite under the number the same slot had.
func (e *FontEmbedder) slot(h embedHost, o Object) (Ref, error) {
	i := e.slotN
	e.slotN++
	if i < len(e.slots) {
		return e.slots[i], h.embedPut(e.slots[i], o)
	}
	r, err := h.embedAdd(o)
	if err == nil {
		e.slots = append(e.slots, r)
	}
	return r, err
}

// write writes every object of the font. A non-zero at is the number the
// Type 0 dictionary must take, because page resources already name it.
func (e *FontEmbedder) write(h embedHost, at Ref) (Ref, error) {
	e.slotN = 0
	gids := e.fontGlyphList()
	if len(gids) > 0xFFFF {
		return Ref{}, embedErr(EmbedTooLarge, nil, "%d glyphs", len(gids))
	}
	f := e.file
	subsetting := e.cfg.subset && f.AllowsSubsetting()
	base := e.fontBaseName(gids, subsetting)

	// program and the CID each used glyph gets
	var prog []byte
	fileKey := "FontFile2"
	fileDict := NewDict()
	cidSubtype := "CIDFontType2"
	var cidToGID []byte
	switch {
	case f.kind == FontTrueType && subsetting:
		r, err := subset.Subset(f.tt, gids, subset.Options{})
		if err != nil {
			return Ref{}, embedErr(EmbedUnsupportedProgram, nil, "%v", err)
		}
		prog = r.Data
		// The subsetter keeps components of composite glyphs too, and their
		// numbers can lie above every glyph asked for.
		top := gids[len(gids)-1]
		for old := range r.GID {
			top = max(top, old)
		}
		cidToGID = make([]byte, 2*(top+1))
		for old, nw := range r.GID {
			cidToGID[old*2], cidToGID[old*2+1] = byte(nw>>8), byte(nw)
		}
	case f.kind == FontTrueType:
		prog = f.data
		if f.face != 0 || (len(f.data) >= 4 && string(f.data[:4]) == "ttcf") {
			var err error
			if prog, err = subset.SetAdvances(f.tt, nil); err != nil {
				return Ref{}, embedErr(EmbedUnsupportedProgram, nil, "%v", err)
			}
		}
	default: // CFF outlines, in an sfnt or bare
		cidSubtype, fileKey = "CIDFontType0", "FontFile3"
		if subsetting || f.cff.IsCID {
			keep := gids
			if !subsetting {
				keep = make([]int, f.GlyphCount())
				for i := range keep {
					keep[i] = i
				}
			}
			r, err := subset.CFF(f.cff, keep, base)
			if err != nil {
				return Ref{}, embedErr(EmbedUnsupportedProgram, nil, "%v", err)
			}
			prog = r.Data
			fileDict.set("Subtype", Name("CIDFontType0C"))
		} else if f.kind == FontOpenTypeCFF {
			prog = f.data
			if f.face != 0 || (len(f.data) >= 4 && string(f.data[:4]) == "ttcf") {
				var err error
				if prog, err = subset.SetAdvances(f.tt, nil); err != nil {
					return Ref{}, embedErr(EmbedUnsupportedProgram, nil, "%v", err)
				}
			}
			fileDict.set("Subtype", Name("OpenType"))
		} else {
			prog = f.data
			fileDict.set("Subtype", Name("CIDFontType0C"))
		}
	}

	stream := NewStream(fileDict, nil)
	if err := stream.SetData(prog, true); err != nil {
		return Ref{}, err
	}
	if fileKey == "FontFile2" {
		stream.Dict().set("Length1", Int(len(prog)))
	}
	progRef, err := e.slot(h, stream)
	if err != nil {
		return Ref{}, err
	}

	desc := fontEmbedDescriptor(f, base)
	desc.set(fileKey, progRef)
	descRef, err := e.slot(h, desc)
	if err != nil {
		return Ref{}, err
	}

	cid := NewDict()
	cid.set("Type", Name("Font"))
	cid.set("Subtype", Name(cidSubtype))
	cid.set("BaseFont", Name(base))
	sysInfo := NewDict()
	sysInfo.set("Registry", String("Adobe"))
	sysInfo.set("Ordering", String("Identity"))
	sysInfo.set("Supplement", Int(0))
	cid.set("CIDSystemInfo", sysInfo)
	cid.set("FontDescriptor", descRef)
	cid.set("DW", Int(1000))
	cid.set("W", fontWArray(f, gids))
	if cidSubtype == "CIDFontType2" {
		if cidToGID != nil {
			m := NewStream(NewDict(), nil)
			if err := m.SetData(cidToGID, true); err != nil {
				return Ref{}, err
			}
			mr, err := e.slot(h, m)
			if err != nil {
				return Ref{}, err
			}
			cid.set("CIDToGIDMap", mr)
		} else {
			cid.set("CIDToGIDMap", Name("Identity"))
		}
	}
	cidRef, err := e.slot(h, cid)
	if err != nil {
		return Ref{}, err
	}

	t0 := NewDict()
	t0.set("Type", Name("Font"))
	t0.set("Subtype", Name("Type0"))
	t0.set("BaseFont", Name(base))
	t0.set("Encoding", Name("Identity-H"))
	t0.set("DescendantFonts", NewArray(cidRef))
	if cm := fontToUnicodeCMap(gids, e.text); cm != nil {
		ts := NewStream(NewDict(), nil)
		if err := ts.SetData(cm, true); err != nil {
			return Ref{}, err
		}
		tr, err := e.slot(h, ts)
		if err != nil {
			return Ref{}, err
		}
		t0.set("ToUnicode", tr)
	}
	var ref Ref
	if at.IsZero() {
		ref, err = e.slot(h, t0)
	} else {
		ref, err = at, h.embedPut(at, t0)
	}
	if err != nil {
		return Ref{}, err
	}
	e.ref, e.done = ref, true
	return ref, nil
}

// fontBaseName is the name the font carries: the caller's or the program's
// PostScript name, behind a subset tag when the program is cut down (ISO
// 32000-2 9.6.4).
func (e *FontEmbedder) fontBaseName(gids []int, subsetting bool) string {
	base := e.cfg.baseName
	if base == "" {
		base = e.file.PostScriptName()
	}
	base = fontCleanName(base)
	if base == "" {
		base = "Font"
	}
	if subsetting {
		base = fontSubsetTag(base, gids) + "+" + base
	}
	return base
}

// fontGlyphList is the sorted glyphs a write includes: .notdef and every
// glyph recorded.
func (e *FontEmbedder) fontGlyphList() []int {
	gids := make([]int, 0, len(e.text)+1)
	gids = append(gids, 0)
	for g := range e.text {
		if g != 0 {
			gids = append(gids, g)
		}
	}
	sort.Ints(gids)
	return gids
}

// fontCleanName keeps the characters a PDF name can carry without escapes
// in the PostScript name set: ASCII letters, digits, '-', '_' and '.'.
func fontCleanName(s string) string {
	var b strings.Builder
	for i := 0; i < len(s) && b.Len() < 63; i++ {
		c := s[i]
		if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_' || c == '.' {
			b.WriteByte(c)
		}
	}
	return b.String()
}

// fontSubsetTag derives the six capital letters of ISO 32000-2 9.9.2 from
// the font name and the glyph set, so equal input gives equal output.
func fontSubsetTag(name string, gids []int) string {
	h := sha256.New()
	h.Write([]byte(name))
	var b [4]byte
	for _, g := range gids {
		b[0], b[1], b[2], b[3] = byte(g>>24), byte(g>>16), byte(g>>8), byte(g)
		h.Write(b[:])
	}
	sum := h.Sum(nil)
	var tag [6]byte
	for i := range tag {
		tag[i] = 'A' + sum[i]%26
	}
	return string(tag[:])
}

func fontNum(v float64) Object {
	v = math.Round(v*1000) / 1000
	if v == math.Trunc(v) {
		return Int(int64(v))
	}
	return Real(v)
}

// fontWArray writes /W for the glyphs in use: runs of consecutive CIDs
// share one array (ISO 32000-2 9.7.4.3).
func fontWArray(f *FontFile, gids []int) *Array {
	type gw struct {
		cid int
		w   int
	}
	items := make([]gw, 0, len(gids))
	for _, g := range gids {
		w, _ := f.advanceThousandths(g)
		items = append(items, gw{g, w})
	}
	sort.Slice(items, func(i, j int) bool { return items[i].cid < items[j].cid })
	out := NewArray()
	for i := 0; i < len(items); {
		j := i
		run := NewArray()
		for j < len(items) && (j == i || items[j].cid == items[j-1].cid+1) {
			run.push(Int(items[j].w))
			j++
		}
		out.push(Int(items[i].cid))
		out.push(run)
		i = j
	}
	return out
}

// fontToUnicodeCMap writes the /ToUnicode CMap (ISO 32000-2 9.10.3) for a
// two-byte Identity-H font; nil when no glyph has text.
func fontToUnicodeCMap(gids []int, text map[int]string) []byte {
	var entries []string
	for _, g := range gids {
		t := text[g]
		if t == "" {
			continue
		}
		var hex strings.Builder
		for _, u := range utf16.Encode([]rune(t)) {
			fmt.Fprintf(&hex, "%04X", u)
		}
		entries = append(entries, fmt.Sprintf("<%04X> <%s>\n", g, hex.String()))
	}
	if len(entries) == 0 {
		return nil
	}
	var b strings.Builder
	b.WriteString("/CIDInit /ProcSet findresource begin\n12 dict begin\nbegincmap\n" +
		"/CIDSystemInfo << /Registry (Adobe) /Ordering (UCS) /Supplement 0 >> def\n" +
		"/CMapName /Adobe-Identity-UCS def\n/CMapType 2 def\n" +
		"1 begincodespacerange\n<0000> <FFFF>\nendcodespacerange\n")
	for i := 0; i < len(entries); i += 100 {
		n := min(100, len(entries)-i)
		fmt.Fprintf(&b, "%d beginbfchar\n", n)
		for _, e := range entries[i : i+n] {
			b.WriteString(e)
		}
		b.WriteString("endbfchar\n")
	}
	b.WriteString("endcmap\nCMapName currentdict /CMap defineresource pop\nend\nend\n")
	return []byte(b.String())
}

// fontEmbedDescriptor builds a font descriptor from the program's own
// metrics; fields a program cannot give take neutral values.
func fontEmbedDescriptor(f *FontFile, name string) *Dict {
	d := NewDict()
	d.set("Type", Name("FontDescriptor"))
	d.set("FontName", Name(name))
	d.set("Flags", Int(4)) // symbolic: the codes are glyph indexes, not characters
	scale := 1000 / float64(f.upem)
	bbox := NewArray(Int(0), Int(-200), Int(1000), Int(900))
	ascent, descent, cap, italic := 900.0, -200.0, 700.0, 0.0
	if f.tt != nil {
		if h := f.tt.Table("head"); len(h) >= 44 {
			s16 := func(o int) float64 { return float64(int16(int(h[o])<<8 | int(h[o+1]))) }
			bbox = NewArray(fontNum(s16(36)*scale), fontNum(s16(38)*scale), fontNum(s16(40)*scale), fontNum(s16(42)*scale))
		}
		if h := f.tt.Table("hhea"); len(h) >= 8 {
			ascent = float64(int16(int(h[4])<<8|int(h[5]))) * scale
			descent = float64(int16(int(h[6])<<8|int(h[7]))) * scale
		}
		cap = ascent
		if o := f.tt.Table("OS/2"); len(o) >= 90 && int(o[0])<<8|int(o[1]) >= 2 {
			if c := float64(int16(int(o[88])<<8 | int(o[89]))); c > 0 {
				cap = c * scale
			}
		}
		if p := f.tt.Table("post"); len(p) >= 8 {
			italic = float64(int32(uint32(p[4])<<24|uint32(p[5])<<16|uint32(p[6])<<8|uint32(p[7]))) / 65536
		}
	}
	d.set("FontBBox", bbox)
	d.set("ItalicAngle", fontNum(italic))
	d.set("Ascent", fontNum(ascent))
	d.set("Descent", fontNum(descent))
	d.set("CapHeight", fontNum(cap))
	d.set("StemV", Int(80))
	return d
}
