package onepdf

import (
	"errors"
	"sync"

	"recursiveai.org/go/onepdf/device"
	"recursiveai.org/go/onepdf/internal/cmap"
)

func init() { loadTextFont = loadPDFFont }

// FontRequest describes a font a document uses without embedding it, for a
// [FontProvider] to answer.
type FontRequest struct {
	// Name is the BaseFont without its subset tag.
	Name string
	// Family is the font family; it is the Name when the font gives none.
	Family string
	// Standard14 is the standard face the name stands for ("Helvetica-Bold"), "" if none.
	Standard14 string
	// Flags from the font descriptor, as booleans.
	Bold, Italic, Serif, FixedPitch, Symbolic bool
	// Ordering is the character collection of a CID font ("Japan1", "GB1",
	// "CNS1", "Korea1", "KR"), "" otherwise.
	Ordering string
	// Vertical is true for a font used in vertical writing mode.
	Vertical bool
}

// A Substitute is a font program a [FontProvider] offers for a font the
// document does not embed.
type Substitute struct {
	// Name identifies the face ("LiberationSans-Regular").
	Name string
	// CacheKey identifies the program for caches; equal keys mean equal
	// programs. It defaults to Name.
	CacheKey string
	// Data is a TrueType, OpenType or bare CFF program; FaceIndex picks the
	// font of a collection.
	Data      []byte
	FaceIndex int
	// Fallbacks are faces to try, in order, for characters Data has no glyph for.
	Fallbacks []*Substitute
	// MapCodePoint, when set, maps a Unicode value to the one the face's
	// character map is asked for (a face that holds Symbol's characters at
	// other code points).
	MapCodePoint func(cp int) int
}

// A FontProvider supplies a stand-in program for fonts a PDF does not
// embed. The library finds glyphs by name, then by Unicode, and scales them
// horizontally to the widths the PDF gives, within 0.4 to 2.5 times. A
// provider must be safe for concurrent use and must not fetch anything.
type FontProvider interface {
	// FindFont returns the face for a request, or false for none.
	FindFont(req FontRequest) (*Substitute, bool)
}

var (
	providerMu sync.RWMutex
	providers  []FontProvider
)

// RegisterFontProvider adds a provider consulted, in registration order,
// for every font without an embedded program, and by
// [Document.EmbedSubstituteFonts] when the document has no provider of its
// own. Registering a provider that is already registered changes nothing.
// With no provider such fonts keep their widths and Unicode but have no
// outlines. The library never reads installed fonts: a caller that wants
// them registers a provider that does.
func RegisterFontProvider(p FontProvider) {
	if p == nil {
		return
	}
	providerMu.Lock()
	defer providerMu.Unlock()
	for _, q := range providers {
		if fontProviderEqual(p, q) {
			return
		}
	}
	providers = append(providers, p)
}

// fontProviderEqual compares two providers, false for values that cannot be
// compared.
func fontProviderEqual(a, b FontProvider) (eq bool) {
	defer func() {
		if recover() != nil {
			eq = false
		}
	}()
	return a == b
}

// chainProvider asks its providers in order.
type chainProvider []FontProvider

func (c chainProvider) FindFont(req FontRequest) (*Substitute, bool) {
	for _, p := range c {
		if s, ok := p.FindFont(req); ok && s != nil && len(s.Data) > 0 {
			return s, true
		}
	}
	return nil, false
}

// DefaultFontProvider returns the registered providers as one, asked in
// registration order, or nil when none is registered.
func DefaultFontProvider() FontProvider {
	providerMu.RLock()
	defer providerMu.RUnlock()
	if len(providers) == 0 {
		return nil
	}
	return chainProvider(append([]FontProvider(nil), providers...))
}

// SetFontProvider sets the provider this document asks first, before the
// registered ones, for substitutes and for outlines of fonts it does not
// embed. nil removes it.
func (d *Document) SetFontProvider(p FontProvider) {
	d.mu.Lock()
	d.fontProvider = p
	d.mu.Unlock()
}

// FontProvider returns the provider set with [Document.SetFontProvider], nil if none.
func (d *Document) FontProvider() FontProvider {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.fontProvider
}

// findSubstitute asks the document's provider, then the registered ones.
func findSubstitute(d *Document, req FontRequest) *fontProgram {
	var ps []FontProvider
	if d != nil {
		if p := d.FontProvider(); p != nil {
			ps = append(ps, p)
		}
	}
	providerMu.RLock()
	ps = append(ps, providers...)
	providerMu.RUnlock()
	if req.Family == "" {
		req.Family = req.Name
	}
	for _, p := range ps {
		if sub, ok := p.FindFont(req); ok && sub != nil && len(sub.Data) > 0 {
			if prog, err := parseFontProgramFace(sub.Data, sub.FaceIndex); err == nil {
				return prog
			}
		}
	}
	return nil
}

var errNotFont = errors.New("onepdf: not a font dictionary")

// loadPDFFont builds the textFont for a font dictionary.
func loadPDFFont(d *Document, font *Dict) (textFont, error) {
	if font == nil {
		return nil, errNotFont
	}
	sub, _ := font.Name("Subtype")
	switch sub {
	case "Type0":
		return loadCIDFont(d, font)
	case "Type3":
		return loadType3Font(d, font)
	}
	return loadSimpleFont(d, font, string(sub))
}

// fontStream reads a font file stream, bounded; damaged data returns what decoded.
func fontStream(s *Stream) []byte {
	if s == nil {
		return nil
	}
	data, _ := s.Decode()
	if len(data) > maxFontProgram {
		return nil
	}
	return data
}

// descriptorProgram parses the embedded program of a font descriptor.
func descriptorProgram(d *Document, desc *Dict, name string) *fontProgram {
	if desc == nil {
		return nil
	}
	for _, key := range [...]string{"FontFile", "FontFile2", "FontFile3"} {
		s := desc.Stream(key)
		if s == nil {
			continue
		}
		data := fontStream(s)
		if len(data) == 0 {
			d.note(DiagWarning, int(s.Ref().Number), -1, "font %s: empty %s stream", name, key)
			continue
		}
		prog, err := parseFontProgram(data)
		if err != nil {
			d.note(DiagWarning, int(s.Ref().Number), -1, "font %s: unreadable %s: %v", name, key, err)
			continue
		}
		if prog.tt != nil {
			obj := int(s.Ref().Number)
			prog.tt.Warn = func(msg string) { d.note(DiagWarning, obj, -1, "font %s: %s", name, msg) }
		}
		return prog
	}
	return nil
}

// toUnicodeMap reads /ToUnicode.
func toUnicodeMap(font *Dict) *cmap.CMap {
	s := font.Stream("ToUnicode")
	if s == nil {
		return nil
	}
	data, _ := s.Decode()
	if len(data) == 0 || len(data) > 8<<20 {
		return nil
	}
	c := cmap.Parse(data, nil)
	c.Prepare()
	if !c.HasUnicode() {
		return nil
	}
	return c
}

// toUnicodeText returns the /ToUnicode text of a code; a mapping to nothing
// or only NUL counts as none.
func toUnicodeText(c *cmap.CMap, code uint32) string {
	if c == nil {
		return ""
	}
	s, ok := c.Unicode(code)
	if !ok {
		return ""
	}
	for _, r := range s {
		if r != 0 {
			return s
		}
	}
	return ""
}

// widthRange is a run of CIDs sharing a width (/W, ISO 32000-2 9.7.4.3).
type widthRange struct {
	lo, hi uint32
	w      float64
}

type vertRange struct {
	lo, hi     uint32
	w1, vx, vy float64
}

func findWidth(r []widthRange, cid uint32) (float64, bool) {
	// Later entries win, as in a dictionary written in order.
	for i := len(r) - 1; i >= 0; i-- {
		if cid >= r[i].lo && cid <= r[i].hi {
			return r[i].w, true
		}
	}
	return 0, false
}

const maxWidthEntries = 1 << 20

func parseW(a *Array) []widthRange {
	var out []widthRange
	if a == nil {
		return nil
	}
	n := a.Len()
	for i := 0; i < n && len(out) < maxWidthEntries; {
		c := a.Int(i, -1)
		if c < 0 {
			i++
			continue
		}
		next := a.Get(i + 1)
		if arr, ok := next.(*Array); ok {
			for j := 0; j < arr.Len() && len(out) < maxWidthEntries; j++ {
				out = append(out, widthRange{uint32(c) + uint32(j), uint32(c) + uint32(j), arr.Real(j, 0)})
			}
			i += 2
			continue
		}
		c2 := a.Int(i+1, -1)
		if c2 < c || i+2 >= n {
			i++
			continue
		}
		out = append(out, widthRange{uint32(c), uint32(c2), a.Real(i+2, 0)})
		i += 3
	}
	return out
}

func parseW2(a *Array) []vertRange {
	var out []vertRange
	if a == nil {
		return nil
	}
	n := a.Len()
	for i := 0; i < n && len(out) < maxWidthEntries; {
		c := a.Int(i, -1)
		if c < 0 {
			i++
			continue
		}
		if arr, ok := a.Get(i + 1).(*Array); ok {
			for j := 0; j+2 < arr.Len() && len(out) < maxWidthEntries; j += 3 {
				k := uint32(c) + uint32(j/3)
				out = append(out, vertRange{k, k, arr.Real(j, 0), arr.Real(j+1, 0), arr.Real(j+2, 0)})
			}
			i += 2
			continue
		}
		c2 := a.Int(i+1, -1)
		if c2 < c || i+4 >= n {
			i++
			continue
		}
		out = append(out, vertRange{uint32(c), uint32(c2), a.Real(i+2, 0), a.Real(i+3, 0), a.Real(i+4, 0)})
		i += 5
	}
	return out
}

// substituteScale returns the horizontal factor that makes a substitute's
// advance equal the PDF width: limited to 0.4-2.5 and ignored within 1%.
func substituteScale(pdfW, progW float64) float64 {
	if pdfW <= 0 || progW <= 0 {
		return 1
	}
	r := pdfW / progW
	if r > 0.99 && r < 1.01 {
		return 1
	}
	return min(max(r, 0.4), 2.5)
}

// scaledPath returns the outline scaled horizontally by sx; the original is not changed.
func scaledPath(p *device.Path, sx float64) *device.Path {
	if p == nil || sx == 1 {
		return p
	}
	q := p.Clone()
	for i := range q.Points {
		q.Points[i].X *= sx
	}
	return q
}
