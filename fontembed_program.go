package onepdf

import (
	"context"
	"fmt"
	"math"
	"sort"

	"recursiveai.org/go/onepdf/internal/cmap"
	"recursiveai.org/go/onepdf/internal/fontdata"
	"recursiveai.org/go/onepdf/internal/subset"
)

// FontWidthChange is a code whose width in the PDF differs from the advance
// of the glyph the program has for it.
type FontWidthChange struct {
	Code int
	// PDFWidth and ProgramWidth are in thousandths of an em.
	PDFWidth, ProgramWidth float64
}

// FontEmbedResult says what EmbedFontProgram did.
type FontEmbedResult struct {
	// BaseFont is the font's new base name, with its subset tag when the
	// program is a subset.
	BaseFont string
	// Symbolic is true when the font was embedded as a symbolic font: no
	// /Encoding, codes mapped through the program's (3,0) cmap.
	Symbolic bool
	// ToUnicodeWritten is true when a /ToUnicode map was written or extended.
	ToUnicodeWritten bool
	// FontFile is the stream holding the program.
	FontFile Ref
	// EmbeddedCodes are the codes that got a glyph of their own; MissingCodes
	// the codes the program has no glyph for, which draw .notdef.
	EmbeddedCodes, MissingCodes []int
	// WidthConflicts are codes that share a glyph with an earlier code of a
	// different width; the glyph keeps the earlier width.
	WidthConflicts []int
	// CodesWithoutUnicode are embedded codes no text is known for.
	CodesWithoutUnicode []int
	// WidthChanges lists codes whose PDF width and program advance differ by
	// more than half a thousandth of an em.
	WidthChanges []FontWidthChange
}

// embedTarget is a font dictionary seen as the embedding code needs it.
type embedTarget struct {
	font, cidFont, desc *Dict
	composite           bool
	base                string // BaseFont without subset tag
	enc                 [256]string
	hasEnc              bool
	hasDiffs            bool
	symbolic            bool
	first               int
	widths              []float64
	hasWidths           bool
	missingW            float64
	cidW                []widthRange
	dw                  float64
	toUni               *cmap.CMap
}

func fontTarget(d *Document, font *Dict) (*embedTarget, error) {
	if font == nil {
		return nil, argErr("nil font dictionary")
	}
	t := &embedTarget{font: font}
	st, _ := font.Name("Subtype")
	bn, _ := font.Name("BaseFont")
	t.base = stripSubsetTag(string(bn))
	switch st {
	case "Type3":
		return nil, embedErr(EmbedType3Font, nil, "a Type 3 font has no font program")
	case "Type0":
		t.composite = true
		desc := font.Array("DescendantFonts")
		if desc == nil || desc.Len() != 1 {
			return nil, embedErr(EmbedUnsupportedFont, nil, "a Type 0 font needs one descendant")
		}
		cf, _ := desc.Get(0).(*Dict)
		if cf == nil {
			return nil, embedErr(EmbedUnsupportedFont, nil, "descendant font is not a dictionary")
		}
		if sub, _ := cf.Name("Subtype"); sub != "CIDFontType2" {
			return nil, embedErr(EmbedUnsupportedFont, nil, "the descendant is %s: only CIDFontType2 takes a TrueType program", sub)
		}
		if e, _ := font.Name("Encoding"); e != "Identity-H" && e != "Identity-V" {
			return nil, embedErr(EmbedUnsupportedFont, nil, "only Identity-H and Identity-V Type 0 fonts can be completed: codes must be character ids")
		}
		t.cidFont, t.desc = cf, cf.Dict("FontDescriptor")
		t.dw = cf.RealOr("DW", 1000)
		t.cidW = parseW(cf.Array("W"))
		if t.base == "" {
			cb, _ := cf.Name("BaseFont")
			t.base = stripSubsetTag(string(cb))
		}
	case "Type1", "MMType1", "TrueType":
		t.desc = font.Dict("FontDescriptor")
		flags := int64(0)
		if t.desc != nil {
			flags = t.desc.IntOr("Flags", 0)
			t.missingW = t.desc.RealOr("MissingWidth", 0)
		}
		t.symbolic = !font.Has("Encoding") && flags&4 != 0
		sf := &simpleFont{doc: d, base: string(bn), symbolic: flags&4 != 0 && flags&32 == 0}
		sf.stdName = standard14Name(sf.base)
		sf.buildEncoding(font)
		t.enc, t.hasEnc = sf.enc, sf.hasEnc
		if e := font.Dict("Encoding"); e != nil && e.Array("Differences") != nil {
			t.hasDiffs = true
		}
		if w := font.Array("Widths"); w != nil {
			t.hasWidths = true
			t.first = int(font.IntOr("FirstChar", 0))
			t.widths = make([]float64, min(w.Len(), 512))
			for i := range t.widths {
				t.widths[i] = w.Real(i, 0)
			}
		}
	default:
		return nil, embedErr(EmbedUnsupportedFont, nil, "font subtype %q", string(st))
	}
	t.toUni = toUnicodeMap(font)
	return t, nil
}

// fontHasProgram reports whether a descriptor already names a font file.
func fontHasProgram(desc *Dict) bool {
	return desc != nil && (desc.Has("FontFile") || desc.Has("FontFile2") || desc.Has("FontFile3"))
}

// pdfWidth is the width the PDF gives a code, in thousandths of an em.
func (t *embedTarget) pdfWidth(code int) (float64, bool) {
	if t.composite {
		if w, ok := findWidth(t.cidW, uint32(code)); ok {
			return w, true
		}
		return t.dw, true
	}
	if t.hasWidths {
		if i := code - t.first; i >= 0 && i < len(t.widths) {
			return t.widths[i], true
		}
		return t.missingW, true
	}
	return 0, false
}

// defaultCodes are the codes to embed when the caller named none and no
// page shows the font.
func (t *embedTarget) defaultCodes() []int {
	var out []int
	if t.composite {
		seen := map[int]bool{}
		for _, r := range t.cidW {
			for c := r.lo; c <= r.hi && c <= 0xFFFF && len(out) < 1<<16; c++ {
				if !seen[int(c)] {
					seen[int(c)] = true
					out = append(out, int(c))
				}
			}
		}
		sort.Ints(out)
		return out
	}
	if t.hasWidths {
		for i := range t.widths {
			if c := t.first + i; c >= 0 && c < 256 {
				out = append(out, c)
			}
		}
	}
	return out
}

// EmbedFontProgram puts a TrueType program into a font dictionary that has
// none, so the file satisfies ISO 14289-1 7.21.4.1 and ISO 19005-2
// 6.2.11.4.1 without any text moving. The document must be editable.
//
// A simple font (Type1, MMType1 or TrueType) becomes /TrueType, each code
// is mapped to a glyph through the font's encoding (a glyph name, then its
// Unicode through the Adobe Glyph List, then the program's cmap) or, for a
// symbolic font, through the program's (3,0) cmap, and the subset gets
// cmaps that make a reader choose the same glyphs (ISO 32000-2 9.6.5.4).
// A Type 0 font with an Identity encoding and a CIDFontType2 descendant gets
// a /CIDToGIDMap; its character ids are glyph indexes with
// [WithCIDsAreGlyphIDs], else they are mapped through Unicode.
//
// The font's /Widths or /W are never changed: the subset's advances are made
// to agree with them ([WidthsAdjustProgram], the default), so no glyph
// moves. A new font descriptor is written (a descriptor shared between
// fonts is never edited) and the base name keeps the document's own name
// behind a subset tag.
//
// Refusals are [FontEmbedError]s: the program is CFF ([EmbedUnsupportedProgram]),
// forbids embedding ([EmbedProgramForbidsEmbedding], unless
// [WithIgnoreEmbeddingRestrictions]), the font is Type 3 or a Type 0 font
// that is not CIDFontType2 with Identity ([EmbedType3Font],
// [EmbedUnsupportedFont]), already has a program ([EmbedAlreadyEmbedded],
// unless [WithReplaceProgram]), has a code without a glyph with
// [MissingRefuse] ([EmbedNoGlyphForCode]) or widths that differ with
// [WidthsRefuse] ([EmbedWidthMismatch]). Nothing is changed when a call
// is refused.
func (d *Document) EmbedFontProgram(font *Dict, file *FontFile, opts ...EmbedOption) (*FontEmbedResult, error) {
	return d.embedFontProgram(context.Background(), font, file, newEmbedConfig(opts))
}

func (d *Document) embedFontProgram(ctx context.Context, font *Dict, file *FontFile, cfg embedConfig) (*FontEmbedResult, error) {
	if !d.Editable() {
		return nil, ErrNotEditable
	}
	if file == nil {
		return nil, argErr("nil font file")
	}
	t, err := fontTarget(d, font)
	if err != nil {
		return nil, err
	}
	if fontHasProgram(t.desc) && !cfg.replace {
		return nil, embedErr(EmbedAlreadyEmbedded, nil, "the font already has a font program")
	}
	if file.kind != FontTrueType {
		return nil, embedErr(EmbedUnsupportedProgram, nil, "only TrueType programs can be embedded in a PDF font dictionary; this one is %s", file.kind)
	}
	if !cfg.ignore && !file.AllowsEmbedding() {
		return nil, embedErr(EmbedProgramForbidsEmbedding, nil, "fsType is %#04x (%s)", file.FsType(), file.EmbeddingRights())
	}

	// the codes to embed
	var codes []int
	if cfg.codes != nil {
		codes = append(codes, cfg.codes...)
	} else {
		shown := d.fontCodesShown(ctx, []*Dict{font})[0]
		codes = fontSortedCodes(shown)
		if len(codes) == 0 {
			codes = t.defaultCodes()
		}
	}
	codes = fontUniqueCodes(codes, t.composite)

	// glyphs
	res := &FontEmbedResult{Symbolic: t.symbolic}
	glyphOf := map[int]int{}
	text := map[int]string{} // text known for a code, from the caller or from the font
	callerText := map[int]bool{}
	var missing []int
	for _, c := range codes {
		g, tx, fromCaller := t.pickGlyph(file, c, &cfg)
		if tx != "" {
			text[c] = tx
			callerText[c] = fromCaller
		}
		if g <= 0 {
			missing = append(missing, c)
			continue
		}
		glyphOf[c] = g
	}
	if len(missing) > 0 && cfg.missing == MissingRefuse {
		return nil, embedErr(EmbedNoGlyphForCode, missing, "no glyph for %d code(s)", len(missing))
	}
	res.MissingCodes = missing
	for _, c := range codes {
		if _, ok := glyphOf[c]; ok {
			res.EmbeddedCodes = append(res.EmbeddedCodes, c)
		}
	}

	// widths
	adv := map[int]int{}
	firstWidth := map[int]float64{}
	for _, c := range res.EmbeddedCodes {
		g := glyphOf[c]
		pw, ok := t.pdfWidth(c)
		if !ok {
			continue
		}
		prog, _ := file.TryAdvanceWidth(g)
		if math.Abs(pw-prog) > 0.5 {
			res.WidthChanges = append(res.WidthChanges, FontWidthChange{Code: c, PDFWidth: pw, ProgramWidth: prog})
		}
		if w0, seen := firstWidth[g]; seen {
			if math.Abs(w0-pw) > 0.5 {
				res.WidthConflicts = append(res.WidthConflicts, c)
			}
			continue
		}
		firstWidth[g] = pw
		adv[g] = int(math.Round(pw * float64(file.upem) / 1000))
	}
	if cfg.widths == WidthsRefuse {
		var bad []int
		for _, ch := range res.WidthChanges {
			if math.Abs(ch.PDFWidth-ch.ProgramWidth) > cfg.maxWidthDiff {
				bad = append(bad, ch.Code)
			}
		}
		if len(bad) > 0 {
			return nil, embedErr(EmbedWidthMismatch, bad, "%d code(s) differ by more than %g/1000 em", len(bad), cfg.maxWidthDiff)
		}
	}
	if cfg.widths != WidthsAdjustProgram {
		adv = nil
	}

	// program
	subsetting := cfg.subset && file.AllowsSubsetting()
	var data []byte
	cidMap := map[int]int{} // code to glyph in the program written
	if subsetting {
		gl := make([]int, 0, len(glyphOf))
		for _, g := range glyphOf {
			gl = append(gl, g)
		}
		opt := subset.Options{Advances: adv}
		if !t.composite {
			for _, c := range res.EmbeddedCodes {
				g := glyphOf[c]
				opt.Symbol = append(opt.Symbol, subset.CmapEntry{Code: uint32(0xF000 + c), GID: g})
				if !t.symbolic {
					if u := fontCodeUnicode(t, c); u != 0 {
						opt.Unicode = append(opt.Unicode, subset.CmapEntry{Code: uint32(u), GID: g})
					}
				}
			}
		}
		if !t.composite && !t.symbolic {
			// Text the caller gave for a code also reaches its glyph, for readers that
			// find a glyph through the text; the encoding's own entries come first and win.
			for _, c := range res.EmbeddedCodes {
				if rs := []rune(text[c]); len(rs) == 1 && callerText[c] && int(rs[0]) <= 0xFFFF {
					opt.Unicode = append(opt.Unicode, subset.CmapEntry{Code: uint32(rs[0]), GID: glyphOf[c]})
				}
			}
		}
		r, err := subset.Subset(file.tt, gl, opt)
		if err != nil {
			return nil, embedErr(EmbedUnsupportedProgram, nil, "%v", err)
		}
		data = r.Data
		for c, g := range glyphOf {
			cidMap[c] = r.GID[g]
		}
	} else {
		data = file.data
		if len(adv) > 0 || file.face != 0 || string(file.data[:4]) == "ttcf" {
			if data, err = subset.SetAdvances(file.tt, adv); err != nil {
				return nil, embedErr(EmbedUnsupportedProgram, nil, "%v", err)
			}
		}
		for c, g := range glyphOf {
			cidMap[c] = g
		}
	}

	// ToUnicode
	var tuBytes []byte
	need := t.composite || t.hasDiffs || t.symbolic || !t.hasEnc
	for _, fc := range callerText {
		if fc {
			need = true
		}
	}
	if need && !cfg.noToUnicode {
		tuBytes, res.ToUnicodeWritten = fontMergeToUnicode(t, res.EmbeddedCodes, text, callerText, cfg.overrideToUni)
	}
	if need {
		for _, c := range res.EmbeddedCodes {
			if text[c] == "" && toUnicodeText(t.toUni, uint32(c)) == "" {
				res.CodesWithoutUnicode = append(res.CodesWithoutUnicode, c)
			}
		}
	}

	// objects
	name := t.base
	if name == "" {
		name = fontCleanName(file.PostScriptName())
	}
	if name == "" {
		name = "Font"
	}
	if subsetting {
		g := make([]int, 0, len(glyphOf)+1)
		for _, v := range glyphOf {
			g = append(g, v)
		}
		sort.Ints(g)
		name = fontSubsetTag(name, g) + "+" + name
	}
	res.BaseFont = name
	st := NewStream(NewDict(), nil)
	if err := st.SetData(data, true); err != nil {
		return nil, err
	}
	st.Dict().set("Length1", Int(len(data)))
	fileRef, err := d.AddObject(st)
	if err != nil {
		return nil, err
	}
	res.FontFile = fileRef

	desc := NewDict()
	if t.desc != nil {
		for _, k := range t.desc.Keys() {
			if k == "FontFile" || k == "FontFile2" || k == "FontFile3" {
				continue
			}
			desc.set(k, t.desc.Raw(k))
		}
	}
	std := fontEmbedDescriptor(file, name)
	for _, k := range std.Keys() {
		if !desc.Has(k) {
			desc.set(k, std.Raw(k))
		}
	}
	desc.set("FontName", Name(name))
	if t.desc == nil || !t.desc.Has("Flags") {
		if t.symbolic {
			desc.set("Flags", Int(4))
		} else {
			desc.set("Flags", Int(32))
		}
	}
	desc.set("FontFile2", fileRef)
	descRef, err := d.AddObject(desc)
	if err != nil {
		return nil, err
	}

	var perr error
	put := func(dict *Dict, k string, v Object) {
		if perr == nil {
			perr = dict.Set(k, v)
		}
	}
	if t.composite {
		maxCID := 0
		for c := range cidMap {
			maxCID = max(maxCID, c)
		}
		m := make([]byte, 2*(maxCID+1))
		for c, g := range cidMap {
			m[c*2], m[c*2+1] = byte(g>>8), byte(g)
		}
		ms := NewStream(NewDict(), nil)
		if err := ms.SetData(m, true); err != nil {
			return nil, err
		}
		mref, err := d.AddObject(ms)
		if err != nil {
			return nil, err
		}
		put(t.cidFont, "FontDescriptor", descRef)
		put(t.cidFont, "CIDToGIDMap", mref)
		put(t.cidFont, "BaseFont", Name(name))
		put(font, "BaseFont", Name(name))
	} else {
		if t.hasDiffs && !t.symbolic {
			put(font, "Encoding", fontNameCallerGlyphs(font, t, glyphOf, callerText, text))
		}
		put(font, "Subtype", Name("TrueType"))
		put(font, "BaseFont", Name(name))
		put(font, "FontDescriptor", descRef)
	}
	if tuBytes != nil {
		ts := NewStream(NewDict(), nil)
		if err := ts.SetData(tuBytes, true); err != nil {
			return nil, err
		}
		tref, err := d.AddObject(ts)
		if err != nil {
			return nil, err
		}
		put(font, "ToUnicode", tref)
	}
	if perr != nil {
		return nil, perr
	}
	return res, nil
}

func fontUniqueCodes(in []int, composite bool) []int {
	limit := 255
	if composite {
		limit = 0xFFFF
	}
	seen := map[int]bool{}
	out := make([]int, 0, len(in))
	for _, c := range in {
		if c >= 0 && c <= limit && !seen[c] {
			seen[c] = true
			out = append(out, c)
		}
	}
	sort.Ints(out)
	return out
}

// fontCodeUnicode is the Unicode value of the glyph name the encoding gives
// a code (ISO 32000-2 9.6.5.4: name, then Unicode), 0 if none.
func fontCodeUnicode(t *embedTarget, code int) int {
	if code < 0 || code > 255 {
		return 0
	}
	if n := t.enc[code]; n != "" {
		for _, r := range fontdata.GlyphToUnicode(n) {
			return int(r)
		}
	}
	return 0
}

// pickGlyph chooses the program glyph of a code, and says the text the code
// stands for ("" if unknown) and whether the caller gave that text.
func (t *embedTarget) pickGlyph(file *FontFile, code int, cfg *embedConfig) (gid int, text string, fromCaller bool) {
	if s, ok := cfg.codeToUnicode[code]; ok && s != "" {
		text, fromCaller = s, true
	}
	if cfg.glyphForCode != nil {
		if g := cfg.glyphForCode(code); g > 0 && g < file.GlyphCount() {
			gid = g
		}
	}
	single := func(s string) int {
		rs := []rune(s)
		if len(rs) != 1 {
			return 0
		}
		return file.GlyphForUnicode(int(rs[0]))
	}
	if t.composite {
		if text == "" {
			text = toUnicodeText(t.toUni, uint32(code))
		}
		if gid > 0 {
			return gid, text, fromCaller
		}
		if cfg.cidsAreGlyphIDs {
			if code < file.GlyphCount() {
				return code, text, fromCaller
			}
			return 0, text, fromCaller
		}
		return single(text), text, fromCaller
	}
	// simple font
	if text == "" && !t.symbolic {
		if n := t.enc[code]; n != "" {
			text = fontdata.GlyphToUnicode(n)
		}
	}
	if text == "" {
		text = toUnicodeText(t.toUni, uint32(code))
	}
	if gid > 0 {
		return gid, text, fromCaller
	}
	if fromCaller {
		if g := single(text); g > 0 {
			return g, text, fromCaller
		}
	}
	if t.symbolic {
		if g := file.GlyphForSymbolicCode(code); g > 0 {
			return g, text, fromCaller
		}
		return file.GlyphForUnicode(code), text, fromCaller
	}
	name := t.enc[code]
	if name == "" {
		return 0, text, fromCaller
	}
	if u := fontdata.GlyphToUnicode(name); u != "" {
		if g := single(u); g > 0 {
			return g, text, fromCaller
		}
	}
	return file.GlyphForName(name), text, fromCaller
}

// fontNameCallerGlyphs returns the font's encoding with a /Differences name
// the program cannot find replaced for codes the caller gave text for. A
// reader maps a TrueType font's code to a glyph through the name's Unicode
// value and the program's (3,1) cmap (ISO 32000-2 9.6.5.4), so a name such as
// /foo would draw .notdef although the subset holds the glyph.
func fontNameCallerGlyphs(font *Dict, t *embedTarget, glyphOf map[int]int, callerText map[int]bool, text map[int]string) Object {
	enc := font.Get("Encoding")
	ed, ok := enc.(*Dict)
	if !ok {
		return font.Raw("Encoding")
	}
	diffs := ed.Array("Differences")
	if diffs == nil {
		return font.Raw("Encoding")
	}
	changed := false
	names := map[int]Name{}
	var order []int
	code := 0
	for i := 0; i < diffs.Len(); i++ {
		switch v := diffs.Get(i).(type) {
		case Int:
			code = int(v)
		case Name:
			if code >= 0 && code < 256 {
				if _, dup := names[code]; !dup {
					order = append(order, code)
				}
				names[code] = v
			}
			code++
		}
	}
	for _, c := range order {
		if _, ok := glyphOf[c]; !ok || !callerText[c] || fontCodeUnicode(t, c) != 0 {
			continue
		}
		rs := []rune(text[c])
		if len(rs) != 1 || rs[0] > 0xFFFF {
			continue
		}
		r := rs[0]
		if r < 128 && (r >= 'A' && r <= 'Z' || r >= 'a' && r <= 'z') {
			names[c] = Name(string(r))
		} else {
			names[c] = Name(fmt.Sprintf("uni%04X", r))
		}
		changed = true
	}
	if !changed {
		return font.Raw("Encoding")
	}
	sort.Ints(order)
	out := NewArray()
	next := -1
	for _, c := range order {
		if c != next {
			out.push(Int(c))
		}
		out.push(names[c])
		next = c + 1
	}
	nd := NewDict()
	for _, k := range ed.Keys() {
		if k != "Differences" {
			nd.set(k, ed.Raw(k))
		}
	}
	nd.set("Differences", out)
	return nd
}
