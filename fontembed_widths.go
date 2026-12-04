package onepdf

import (
	"context"
	"errors"
	"math"

	"recursiveai.org/go/onepdf/internal/cff"
	"recursiveai.org/go/onepdf/internal/subset"
)

// Widths of fonts that are already embedded. A subset cut from a variable font
// often carries the instance's fractional advances in its program while the
// PDF lists other widths, which ISO 14289-1 7.21.5 forbids. For an embedded
// CFF program the width of a glyph is the first operand of its charstring
// (Adobe Technical Note 5177, section 3.1), so the program can be brought to
// the PDF without touching an outline.

// WidthMatchOutcome says what MatchEmbeddedFontWidths did with one font.
type WidthMatchOutcome int

// The outcomes for a font.
const (
	// WidthMatched: the program was rewritten and now agrees with the PDF.
	WidthMatched WidthMatchOutcome = iota + 1
	// WidthAlreadyMatching: every shown glyph already has the PDF's width.
	WidthAlreadyMatching
	// WidthUnsupportedProgram: TrueType, OpenType and Type 1 programs are
	// examined but not rewritten.
	WidthUnsupportedProgram
	// WidthRefused: the program cannot be rewritten safely (a glyph reaches
	// its width through a subroutine call, or the result did not read back
	// the same); the font is as it was.
	WidthRefused
)

// String returns "Matched", "AlreadyMatching", "UnsupportedProgram" or "Refused".
func (o WidthMatchOutcome) String() string {
	switch o {
	case WidthMatched:
		return "Matched"
	case WidthAlreadyMatching:
		return "AlreadyMatching"
	case WidthUnsupportedProgram:
		return "UnsupportedProgram"
	case WidthRefused:
		return "Refused"
	}
	return "unknown"
}

// A WidthMatchEntry is the result for one font dictionary with an embedded program.
type WidthMatchEntry struct {
	// Object is the font dictionary's object number, 0 for a direct dictionary.
	Object   int
	Font     *Dict
	BaseFont string
	Outcome  WidthMatchOutcome
	// WidthChanges lists the shown codes whose width differed by more than
	// the tolerance, with the program's advance before the rewrite.
	WidthChanges []FontWidthChange
	// Note says why a font was refused.
	Note string
}

// WidthMatchReport says what MatchEmbeddedFontWidths did.
type WidthMatchReport struct {
	Entries []WidthMatchEntry
	// FontsRewritten counts the entries that are WidthMatched.
	FontsRewritten int
}

type widthMatchConfig struct{ tolerance float64 }

// WidthMatchOption configures [Document.MatchEmbeddedFontWidths].
type WidthMatchOption interface {
	applyWidthMatch(*widthMatchConfig)
}

type widthMatchOpt func(*widthMatchConfig)

func (f widthMatchOpt) applyWidthMatch(c *widthMatchConfig) { f(c) }

// WithWidthTolerance sets how large a difference between the PDF's width and
// the program's, in thousandths of an em, is ignored. The default is 0.01.
func WithWidthTolerance(t float64) WidthMatchOption {
	return widthMatchOpt(func(c *widthMatchConfig) { c.tolerance = t })
}

// MatchEmbeddedFontWidths gives the glyphs that pages show, in every embedded
// CFF font (FontFile3 of subtype Type1C or CIDFontType0C, simple or Type 0),
// the widths the PDF states. Only the width operand of those glyphs'
// charstrings changes, and defaultWidthX and nominalWidthX become whole
// numbers (readers differ in how they take fractions), with every other glyph
// written again so it keeps its width. The new program is read back and
// compared glyph by glyph with the old one before it replaces it, and the
// descriptor is replaced by a copy so fonts that shared the old one are not
// affected. Text positions come from the PDF's widths and do not change.
//
// A glyph that reaches its width through a subroutine call is not handled and
// leaves the font as it was ([WidthRefused]). The document must be editable.
func (d *Document) MatchEmbeddedFontWidths(opts ...WidthMatchOption) (*WidthMatchReport, error) {
	return d.MatchEmbeddedFontWidthsContext(context.Background(), opts...)
}

// MatchEmbeddedFontWidthsContext is [Document.MatchEmbeddedFontWidths] with
// cancellation, checked between pages and between fonts.
func (d *Document) MatchEmbeddedFontWidthsContext(ctx context.Context, opts ...WidthMatchOption) (*WidthMatchReport, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if !d.Editable() {
		return nil, ErrNotEditable
	}
	cfg := widthMatchConfig{tolerance: 0.01}
	for _, o := range opts {
		if o != nil {
			o.applyWidthMatch(&cfg)
		}
	}
	type cand struct {
		num  int
		dict *Dict
		desc *Dict // the descriptor and the dictionary that holds the reference to it
		host *Dict
		file *Stream
	}
	var cands []cand
	for n := 1; n < d.ObjectCount(); n++ {
		o, err := d.Object(n)
		if err != nil {
			continue
		}
		fd, _ := o.(*Dict)
		if fd == nil {
			continue
		}
		if ty, _ := fd.Name("Type"); ty != "Font" {
			continue
		}
		host := fd
		switch st, _ := fd.Name("Subtype"); st {
		case "Type1", "MMType1", "TrueType":
		case "Type0":
			arr := fd.Array("DescendantFonts")
			if arr == nil || arr.Len() != 1 {
				continue
			}
			if host, _ = arr.Get(0).(*Dict); host == nil {
				continue
			}
		default:
			continue
		}
		desc := host.Dict("FontDescriptor")
		if desc == nil {
			continue
		}
		var file *Stream
		for _, k := range [...]string{"FontFile", "FontFile2", "FontFile3"} {
			if s := desc.Stream(k); s != nil {
				file = s
				break
			}
		}
		if file != nil {
			cands = append(cands, cand{n, fd, desc, host, file})
		}
	}
	rep := &WidthMatchReport{}
	if len(cands) == 0 {
		return rep, nil
	}
	// Only a CFF program is compared, and the pages are interpreted to learn which codes its font shows, so
	// the fonts with another kind of program do not ask for the pass.
	supported := func(c cand) bool {
		s3 := c.desc.Stream("FontFile3")
		if s3 == nil {
			return false
		}
		sub, _ := s3.Dict().Name("Subtype")
		return sub == "Type1C" || sub == "CIDFontType0C"
	}
	var dicts []*Dict
	for _, c := range cands {
		if supported(c) {
			dicts = append(dicts, c.dict)
		}
	}
	var shownAll []map[uint32]bool
	if len(dicts) > 0 {
		shownAll = d.fontCodesShown(ctx, dicts)
	}
	shown := make([]map[uint32]bool, len(cands))
	for i, k := 0, 0; i < len(cands); i++ {
		if supported(cands[i]) {
			shown[i] = shownAll[k]
			k++
		}
	}
	for i, c := range cands {
		if err := ctx.Err(); err != nil {
			return rep, err
		}
		bn, _ := c.dict.Name("BaseFont")
		e := WidthMatchEntry{Object: c.num, Font: c.dict, BaseFont: string(bn)}
		var sub Name
		if s3 := c.desc.Stream("FontFile3"); s3 != nil {
			sub, _ = s3.Dict().Name("Subtype")
		}
		if c.desc.Stream("FontFile3") == nil || (sub != "Type1C" && sub != "CIDFontType0C") {
			e.Outcome = WidthUnsupportedProgram
			rep.Entries = append(rep.Entries, e)
			continue
		}
		e.Outcome, e.Note = d.fontMatchWidths(&e, c.host, c.desc, c.desc.Stream("FontFile3"), shown[i], cfg.tolerance)
		if e.Outcome == WidthMatched {
			rep.FontsRewritten++
		}
		rep.Entries = append(rep.Entries, e)
	}
	return rep, nil
}

// fontMatchWidths does the work for one CFF font.
func (d *Document) fontMatchWidths(e *WidthMatchEntry, host, desc *Dict, file *Stream, shown map[uint32]bool, tol float64) (WidthMatchOutcome, string) {
	data, err := file.Decode()
	if err != nil && len(data) == 0 {
		return WidthRefused, "the font program cannot be decoded"
	}
	if len(data) > maxFontProgram {
		return WidthRefused, "the font program is too large"
	}
	f, err := cff.Parse(data)
	if err != nil {
		return WidthRefused, "the font program cannot be read: " + err.Error()
	}
	tf, err := loadTextFont(d, e.Font)
	if err != nil || tf == nil {
		return WidthRefused, "the font cannot be loaded"
	}
	// Font units per thousandth of an em.
	m0 := f.Matrix[0]
	if !f.HasTopMatrix() {
		if m, ok := f.FDMatrix(0); ok && m[0] > 0 {
			m0 = m[0]
		}
	}
	if !(m0 > 0) {
		return WidthRefused, "the font matrix is not a plain scaling"
	}
	unit := 1000 * m0
	want := map[int]float64{}
	for _, code := range fontSortedCodes(shown) {
		g := tf.glyph(uint32(code))
		if !g.HasGID || int(g.GID) >= f.NumGlyphs {
			continue
		}
		w0, _ := tf.advance(uint32(code))
		pdfW := float64(w0 * 1000)
		cur, err := subset.GlyphWidth(f, int(g.GID))
		if err != nil {
			if errors.Is(err, subset.ErrWidthViaSubr) {
				return WidthRefused, "a glyph reaches its width through a subroutine call"
			}
			return WidthRefused, "a charstring cannot be read"
		}
		progW := float64(cur * unit)
		diff := math.Abs(pdfW - progW)
		if diff > tol {
			e.WidthChanges = append(e.WidthChanges, FontWidthChange{Code: code, PDFWidth: pdfW, ProgramWidth: progW})
		}
		// The tolerance decides whether to rewrite; a rewrite then brings every
		// shown glyph to the PDF's width, not only those past the tolerance.
		if _, dup := want[int(g.GID)]; !dup && diff > 1e-9 {
			want[int(g.GID)] = pdfW / unit
		}
	}
	if len(e.WidthChanges) == 0 {
		return WidthAlreadyMatching, ""
	}
	out, err := subset.RewidthCFF(data, f, want)
	if err != nil {
		if errors.Is(err, subset.ErrWidthViaSubr) {
			return WidthRefused, "a glyph reaches its width through a subroutine call"
		}
		return WidthRefused, "the rewritten program did not read back the same"
	}
	ns := NewStream(NewDict(), nil)
	for _, k := range file.Dict().Keys() {
		switch k {
		case "Length", "Filter", "DecodeParms", "DL":
		default:
			ns.Dict().set(k, file.Dict().Raw(k))
		}
	}
	if err := ns.SetData(out, true); err != nil {
		return WidthRefused, err.Error()
	}
	nref, err := d.AddObject(ns)
	if err != nil {
		return WidthRefused, err.Error()
	}
	nd := NewDict()
	for _, k := range desc.Keys() {
		nd.set(k, desc.Raw(k))
	}
	nd.set("FontFile3", nref)
	dref, err := d.AddObject(nd)
	if err != nil {
		return WidthRefused, err.Error()
	}
	if err := host.Set("FontDescriptor", dref); err != nil {
		return WidthRefused, err.Error()
	}
	return WidthMatched, ""
}
