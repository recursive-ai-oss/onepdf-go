package onepdf

import (
	"context"
	"errors"
	"fmt"
	"strconv"

	"recursiveai.org/go/onepdf/internal/fontdata"
)

// SubstituteOutcome says what EmbedSubstituteFonts did with one font.
type SubstituteOutcome int

// The outcomes for a font.
const (
	// SubstituteEmbedded: a substitute subset was written into the font.
	SubstituteEmbedded SubstituteOutcome = iota + 1
	// SubstituteAlreadyEmbedded: the font has a program; nothing was done.
	SubstituteAlreadyEmbedded
	// SubstituteNone: no provider face and no caller face fits the font.
	SubstituteNone
	// SubstituteNoProvider: no font provider is set at all.
	SubstituteNoProvider
	// SubstituteRefused: a face was found but could not be embedded; see Failure.
	SubstituteRefused
)

// String returns "Embedded", "AlreadyEmbedded", "NoSubstitute",
// "NoFontProvider" or "Refused".
func (o SubstituteOutcome) String() string {
	switch o {
	case SubstituteEmbedded:
		return "Embedded"
	case SubstituteAlreadyEmbedded:
		return "AlreadyEmbedded"
	case SubstituteNone:
		return "NoSubstitute"
	case SubstituteNoProvider:
		return "NoFontProvider"
	case SubstituteRefused:
		return "Refused"
	}
	return "unknown"
}

// SubstituteEntry reports one font.
type SubstituteEntry struct {
	// Object is the font's object number and BaseFont its /BaseFont as the
	// document had it.
	Object   int
	BaseFont string
	Outcome  SubstituteOutcome
	// Substitute is the face embedded, "" when none.
	Substitute string
	// Failure is the reason of a refusal, 0 otherwise; Message explains the
	// outcome in words.
	Failure FontEmbedReason
	Message string
	// FromCaller is true when the face came from [WithFaceForFont].
	FromCaller bool
	// MissingCodes are shown codes the face has no glyph for (they draw
	// .notdef); WidthConflicts and WidthChanges are as in [FontEmbedResult].
	MissingCodes, WidthConflicts []int
	WidthChanges                 []FontWidthChange
}

// SubstituteReport is what EmbedSubstituteFonts did.
type SubstituteReport struct {
	// ProviderMissing is true when no provider was set, per call, on the
	// document or registered.
	ProviderMissing bool
	// ProviderMessage says how to supply one; it is "" when there is one.
	ProviderMessage string
	EmbeddedCount   int
	Entries         []SubstituteEntry
}

// SubstituteRequest describes a font to [WithFaceForFont].
type SubstituteRequest struct {
	// FontName is the base font without subset tag; BaseFont as the document has it.
	FontName, BaseFont                                   string
	Bold, Italic, Serif, FixedPitch, Symbolic, Composite bool
}

// SubstituteOption configures [Document.EmbedSubstituteFonts].
type SubstituteOption interface {
	applySubstitute(*substituteConfig)
}

type substituteOpt func(*substituteConfig)

func (f substituteOpt) applySubstitute(c *substituteConfig) { f(c) }

type substituteConfig struct {
	provider FontProvider
	widths   WidthPolicy
	subset   bool
	face     func(SubstituteRequest) *FontFile
	only     map[int]bool // when set, only the fonts with these object numbers
}

// WithSubstituteProvider takes the faces from p for this call, instead of
// the document's provider and the registered ones.
func WithSubstituteProvider(p FontProvider) SubstituteOption {
	return substituteOpt(func(c *substituteConfig) { c.provider = p })
}

// WithSubstituteWidths sets the width policy (default [WidthsAdjustProgram]).
func WithSubstituteWidths(p WidthPolicy) SubstituteOption {
	return substituteOpt(func(c *substituteConfig) { c.widths = p })
}

// WithSubstituteSubsetting chooses between a subset of each face (the
// default) and the whole face.
func WithSubstituteSubsetting(on bool) SubstituteOption {
	return substituteOpt(func(c *substituteConfig) { c.subset = on })
}

// WithFaceForFont supplies a face of the caller's for fonts the provider has
// none for (Verdana, Calibri and most other faces have no metric-compatible
// substitute). It is asked only for those fonts. The face must have
// TrueType outlines; licensing is the caller's, but fsType is checked. A nil
// result means no face.
func WithFaceForFont(fn func(SubstituteRequest) *FontFile) SubstituteOption {
	return substituteOpt(func(c *substituteConfig) { c.face = fn })
}

const providerMissingMessage = "no font provider: the substitute faces are in the OnePdf.Fonts package " +
	"(recursiveai.org/go/onepdf/fonts); call fonts.Register(), Document.SetFontProvider(fonts.Provider()) or pass WithSubstituteProvider"

// EmbedSubstituteFonts gives every font that has no program one from a
// provider, as a subset (see [Document.EmbedFontProgram] for what is
// written), so the file satisfies ISO 14289-1 7.21.4.1 and ISO 19005-2
// 6.2.11.4.1 without moving a glyph: the PDF's widths are kept, the face's
// advances in the subset are made to agree with them, and each glyph keeps
// its own shape.
//
// The provider is, in order, [WithSubstituteProvider], the document's
// ([Document.SetFontProvider]), then the registered ones. With none, no font
// is changed, every one that needs a program gets [SubstituteNoProvider] and
// the report says so. Each font is asked of the provider with a
// [FontRequest]; for a font that names a standard face the request's Name is
// the standard name ("Helvetica-Bold" for Arial-BoldMT). When a provider
// answers with a chain (Symbol, ZapfDingbats), the first face with a glyph
// for every shown code is used, else the face with the most; codes it lacks
// are listed as missing. A Type 0 font is only done when it has a
// /ToUnicode map, to map its codes to glyphs.
//
// The report is about metrics and coverage, not appearance: a face with every
// glyph and every width can still draw different shapes than the font it
// stands for.
func (d *Document) EmbedSubstituteFonts(opts ...SubstituteOption) (*SubstituteReport, error) {
	return d.EmbedSubstituteFontsContext(context.Background(), opts...)
}

// EmbedSubstituteFontsContext is [Document.EmbedSubstituteFonts] with
// cancellation: the context is checked between pages when finding which codes
// each font shows and between fonts.
func (d *Document) EmbedSubstituteFontsContext(ctx context.Context, opts ...SubstituteOption) (*SubstituteReport, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if !d.Editable() {
		return nil, ErrNotEditable
	}
	cfg := substituteConfig{subset: true}
	for _, o := range opts {
		if o != nil {
			o.applySubstitute(&cfg)
		}
	}
	prov := cfg.provider
	if prov == nil {
		prov = d.FontProvider()
	}
	if prov == nil {
		prov = d.defaultFontProvider()
	}
	rep := &SubstituteReport{}
	if prov == nil {
		rep.ProviderMissing, rep.ProviderMessage = true, providerMissingMessage
	}

	type cand struct {
		num  int
		dict *Dict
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
		if cfg.only != nil && !cfg.only[n] {
			continue
		}
		switch st, _ := fd.Name("Subtype"); st {
		case "Type1", "MMType1", "TrueType", "Type0":
			cands = append(cands, cand{n, fd})
		}
	}
	var open []*Dict
	for _, c := range cands {
		if t, err := fontTarget(d, c.dict); err == nil && !fontHasProgram(t.desc) {
			open = append(open, c.dict)
		}
	}
	shown := map[*Dict]map[uint32]bool{}
	if len(open) > 0 {
		for i, m := range d.fontCodesShown(ctx, open) {
			shown[open[i]] = m
		}
	}
	parsed := map[string]*FontFile{}
	for _, c := range cands {
		if err := ctx.Err(); err != nil {
			return rep, err
		}
		bn, _ := c.dict.Name("BaseFont")
		e := SubstituteEntry{Object: c.num, BaseFont: string(bn)}
		t, err := fontTarget(d, c.dict)
		if err != nil {
			e.Outcome, e.Failure, e.Message = SubstituteRefused, fontEmbedReasonOf(err), err.Error()
			rep.Entries = append(rep.Entries, e)
			continue
		}
		if fontHasProgram(t.desc) {
			e.Outcome = SubstituteAlreadyEmbedded
			rep.Entries = append(rep.Entries, e)
			continue
		}
		req := fontSubstituteRequest(t)
		var chain []*FontFile
		var sub *Substitute
		if prov != nil {
			if s, ok := prov.FindFont(req); ok && s.usable() {
				sub = s
			}
		}
		if sub != nil {
			for _, s := range append([]*Substitute{sub}, sub.Fallbacks...) {
				if !s.usable() {
					continue
				}
				// Equal cache keys mean equal programs, so a face is read and parsed once.
				key := s.CacheKey
				if key == "" {
					key = s.Name
				}
				if key == "" {
					key = fmt.Sprintf("%p", s)
				}
				key += "#" + strconv.Itoa(s.FaceIndex)
				ff := parsed[key]
				if ff == nil {
					data := s.Bytes()
					if len(data) == 0 {
						continue
					}
					ff, err = OpenFontFile(data, s.FaceIndex)
					if err != nil {
						continue
					}
					parsed[key] = ff
				}
				chain = append(chain, ff)
			}
			e.Substitute = sub.Name
		}
		if len(chain) == 0 && cfg.face != nil {
			if ff := cfg.face(SubstituteRequest{FontName: t.base, BaseFont: string(bn), Bold: req.Bold, Italic: req.Italic,
				Serif: req.Serif, FixedPitch: req.FixedPitch, Symbolic: req.Symbolic, Composite: t.composite}); ff != nil {
				chain, e.FromCaller, sub = []*FontFile{ff}, true, nil
				e.Substitute = ff.PostScriptName()
			}
		}
		if len(chain) == 0 {
			if prov == nil {
				e.Outcome, e.Message = SubstituteNoProvider, providerMissingMessage
			} else {
				e.Outcome, e.Message, e.Substitute = SubstituteNone, "the provider has no face for "+t.base, ""
			}
			rep.Entries = append(rep.Entries, e)
			continue
		}
		if t.composite && t.toUni == nil {
			e.Outcome, e.Failure, e.Message = SubstituteRefused, EmbedUnsupportedFont, "a Type 0 font is only done when it has a /ToUnicode map to find glyphs by"
			rep.Entries = append(rep.Entries, e)
			continue
		}
		var mapCP func(int) int
		if sub != nil {
			mapCP = sub.MapCodePoint
		}
		codes := fontSortedCodes(shown[c.dict])
		if len(codes) == 0 {
			codes = t.defaultCodes()
		}
		codes = fontUniqueCodes(codes, t.composite)
		face, glyphFor, uni := fontChooseFace(t, chain, codes, mapCP)
		if !(t.composite || t.hasDiffs || t.symbolic || !t.hasEnc) {
			uni = nil // the encoding already says what the codes mean
		}
		ecfg := newEmbedConfig(nil)
		ecfg.subset, ecfg.widths = cfg.subset, cfg.widths
		ecfg.codes = codes
		ecfg.glyphForCode = func(code int) int { return glyphFor[code] }
		ecfg.codeToUnicode = uni
		res, err := d.embedFontProgram(ctx, c.dict, face, ecfg)
		if err != nil {
			var fe *FontEmbedError
			e.Outcome, e.Message = SubstituteRefused, err.Error()
			if errors.As(err, &fe) {
				e.Failure = fe.Reason
			}
			rep.Entries = append(rep.Entries, e)
			continue
		}
		e.Outcome = SubstituteEmbedded
		e.Substitute = nameOfFace(sub, face, chain)
		e.MissingCodes, e.WidthConflicts, e.WidthChanges = res.MissingCodes, res.WidthConflicts, res.WidthChanges
		rep.EmbeddedCount++
		rep.Entries = append(rep.Entries, e)
	}
	return rep, nil
}

func nameOfFace(sub *Substitute, face *FontFile, chain []*FontFile) string {
	if sub != nil {
		if face == chain[0] {
			return sub.Name
		}
		for i, f := range chain {
			if f == face && i-1 < len(sub.Fallbacks) && i >= 1 && sub.Fallbacks[i-1] != nil {
				return sub.Fallbacks[i-1].Name
			}
		}
	}
	return face.PostScriptName()
}

// fontEmbedReasonOf returns the reason inside err, EmbedUnsupportedFont when
// it has none.
func fontEmbedReasonOf(err error) FontEmbedReason {
	var fe *FontEmbedError
	if errors.As(err, &fe) {
		return fe.Reason
	}
	return EmbedUnsupportedFont
}

// fontSubstituteRequest describes a font for a provider.
func fontSubstituteRequest(t *embedTarget) FontRequest {
	std := standard14Name(t.base)
	name := t.base
	if std != "" {
		name = std
	}
	r := FontRequest{Name: name, Family: name, Standard14: std,
		Bold:   containsFold(t.base, "bold"),
		Italic: containsFold(t.base, "italic") || containsFold(t.base, "oblique")}
	if t.desc != nil {
		fl := t.desc.IntOr("Flags", 0)
		r.Serif, r.FixedPitch, r.Symbolic = fl&2 != 0, fl&1 != 0, fl&4 != 0
		r.Italic = r.Italic || fl&64 != 0
		r.Bold = r.Bold || fl&0x40000 != 0
	}
	return r
}

// fontCanonical are characters that have a canonical equivalent a face is
// more likely to carry (Unicode canonical decomposition singletons that the
// Adobe Glyph List uses for Symbol).
var fontCanonical = map[int]int{0x2329: 0x3008, 0x232A: 0x3009, 0x2126: 0x03A9, 0x212B: 0x00C5, 0x00B5: 0x03BC, 0x2206: 0x0394, 0x2215: 0x2044, 0x00A0: 0x0020, 0x2219: 0x00B7}

// fontChooseFace picks, among the faces of a chain, the one with a glyph for
// the most shown codes (the first on ties, so the first with all of them),
// and returns the glyph of each code in it and the text of each code.
func fontChooseFace(t *embedTarget, chain []*FontFile, codes []int, mapCP func(int) int) (*FontFile, map[int]int, map[int]string) {
	uni := map[int]string{}
	cp := map[int]int{}
	for _, c := range codes {
		var s string
		switch {
		case t.composite:
			s = toUnicodeText(t.toUni, uint32(c))
		case c < 256 && t.enc[c] != "":
			s = fontdata.GlyphToUnicode(t.enc[c])
		}
		if s == "" {
			s = toUnicodeText(t.toUni, uint32(c))
		}
		if rs := []rune(s); len(rs) == 1 {
			u := int(rs[0])
			if mapCP != nil {
				u = mapCP(u)
			}
			cp[c] = u
			s = string(rune(u))
		}
		if s != "" {
			uni[c] = s
		}
	}
	// A face is chosen by the characters it has as they are; the canonical
	// equivalents only fill what the chosen face lacks, so Symbol's mu stays
	// the Latin-1 micro sign when the face has it.
	best, bestN, bestAll := chain[0], -1, -1
	var bestMap map[int]int
	for _, f := range chain {
		g := map[int]int{}
		n := 0
		for _, c := range codes {
			if u, ok := cp[c]; ok {
				if gid := f.GlyphForUnicode(u); gid > 0 {
					g[c] = gid
					n++
				}
			}
		}
		all := n
		for _, c := range codes {
			if u, ok := cp[c]; ok && g[c] == 0 {
				if alt, has := fontCanonical[u]; has {
					if gid := f.GlyphForUnicode(alt); gid > 0 {
						g[c] = gid
						all++
					}
				}
			}
		}
		if n > bestN || n == bestN && all > bestAll {
			best, bestN, bestAll, bestMap = f, n, all, g
		}
		if n == len(cp) {
			break
		}
	}
	return best, bestMap, uni
}
