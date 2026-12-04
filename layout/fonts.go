package layout

import (
	"errors"
	"fmt"
	"math"
	"strconv"
	"sync"

	"recursiveai.org/go/onefont"
	"recursiveai.org/go/onepdf"
)

// Errors returned by the engine. Match them with errors.Is.
var (
	// ErrOverflow is wrapped by [OverflowError]: an element cannot fit even
	// an empty page.
	ErrOverflow = errors.New("layout: element does not fit")
	// ErrLimit means a limit of [Options] or of the paragraph engine was
	// reached: nesting depth, page count, paragraph length.
	ErrLimit = errors.New("layout: limit exceeded")
	// ErrFontNotRegistered means text asked for a family that no registered
	// font provides and the registry has no default family.
	ErrFontNotRegistered = errors.New("layout: font not registered")
	// ErrInvalid means an element or option has a value the engine cannot
	// use (a negative size, a table with no columns, a cell outside the
	// grid).
	ErrInvalid = errors.New("layout: invalid argument")
	// ErrNoProgress means an element kept asking for new pages without
	// placing anything.
	ErrNoProgress = errors.New("layout: no progress")
)

// OverflowError says which element did not fit and by how much. Path names
// the element as "Page[3] > Content > Table > Row 14 > Cell 2 > Image".
type OverflowError struct {
	Path           string
	AvailW, AvailH float64
	NeedW, NeedH   float64
	// Reason, when set, says why the element could not be placed other than
	// being too big, for example that it cannot split over pages.
	Reason error
}

// Error describes what did not fit and where.
func (e *OverflowError) Error() string {
	if e.Reason != nil {
		return fmt.Sprintf("layout: %s does not fit: %v", e.Path, e.Reason)
	}
	return fmt.Sprintf("layout: %s does not fit: offered %.2f x %.2f pt, needs %.2f x %.2f pt",
		e.Path, e.AvailW, e.AvailH, e.NeedW, e.NeedH)
}

// Unwrap lets errors.Is(err, ErrOverflow) match.
func (e *OverflowError) Unwrap() []error {
	if e.Reason != nil {
		return []error{ErrOverflow, e.Reason}
	}
	return []error{ErrOverflow}
}

// FontFace is a registered font: the parsed face plus the properties styles
// select by.
type FontFace struct {
	// Family, Weight, Width and Italic are what a style matches against.
	Family string
	Weight int
	Width  int
	Italic bool
	// Font is the parsed face. Data is the file it came from and Index the
	// face's number in a collection, for a writer that embeds the font.
	Font  *onefont.Face
	Data  []byte
	Index int

	// Standard is the PDF base font name ("Helvetica-Bold") of a face added by
	// [Fonts.AddStandard]; empty for every other face. Text in a standard face
	// is unshaped: no kerning, no ligatures, no fallback, and a PDF writer
	// shows it with the standard font instead of embedding one.
	Standard string

	id int

	colr colorState

	metricsOnce sync.Once
	metricsVal  onefont.Metrics

	minAdvOnce sync.Once
	minAdvEm   float64
}

// minASCIIAdvance is the narrowest advance of the printable ASCII characters, in ems; 0 when the
// face lacks one of them. A line of n such characters is at least n times this wide before kerning.
func (f *FontFace) minASCIIAdvance() float64 {
	f.minAdvOnce.Do(func() {
		upem := float64(f.Font.UnitsPerEm())
		lo := math.Inf(1)
		for r := rune(0x20); r < 0x7f; r++ {
			g := f.Font.GlyphIndex(r)
			if g == 0 {
				lo = 0
				break
			}
			lo = min(lo, float64(f.Font.Advance(g))/upem)
		}
		if math.IsInf(lo, 1) || upem <= 0 {
			lo = 0
		}
		f.minAdvEm = lo
	})
	return f.minAdvEm
}

// metrics returns the face's metrics, read from the font tables once.
func (f *FontFace) metrics() *onefont.Metrics {
	f.metricsOnce.Do(func() { f.metricsVal = f.Font.Metrics() })
	return &f.metricsVal
}

// ID is a small number unique within the registry, in registration order.
func (f *FontFace) ID() int { return f.id }

// FontSpec describes a font being registered. Zero fields are taken from the
// font itself: Family from its name table, Weight and Width from OS/2, and
// Italic is set when the font says it is italic or oblique.
type FontSpec struct {
	Family string
	Weight int
	Width  int
	Italic bool
	// Index selects a face of a collection.
	Index int
}

// Fonts is the registry text styles resolve families against. Fill it
// before laying anything out and do not change it while a document is being
// laid out. A zero Fonts is empty and ready to use.
//
// Resolution follows one rule: for each family a style names, in order, the
// registered face with the style's italic flag, then the nearest width class,
// then the nearest weight (an equally near heavier face wins when the
// requested weight is 500 or more). Weights are never synthesised. A
// character none of the style's families has comes from the families in
// Fallback, in order. Without families, or when none is registered, Default
// is used.
type Fonts struct {
	// Default is the family used when a style names none (or none that is
	// registered). Empty means the first registered family.
	Default string
	// Fallback lists families tried after the style's own.
	Fallback []string

	faces   []*FontFace
	aliases map[string]string

	provider onepdf.FontProvider
	// asked remembers the families and styles the provider was asked for, so
	// that it is asked once for each.
	asked map[string]*FontFace
}

// UseProvider makes the registry ask p for a family no registered face has,
// before it falls back to Default. The answer is parsed and registered under
// the requested family, weight and style, so the provider is asked once for
// each. A provider is the way to reach installed fonts (see
// [onepdf.SystemFontProvider]); the engine never reads them by itself, so output
// does not depend on the machine unless a provider is set.
func (f *Fonts) UseProvider(p onepdf.FontProvider) { f.provider = p }

// fromProvider asks the provider for a face of family, or returns nil.
func (f *Fonts) fromProvider(family string, weight, width int, italic bool) *FontFace {
	if f.provider == nil || family == "" {
		return nil
	}
	key := asciiFold(family) + "/" + strconv.Itoa(weight) + "/" + strconv.FormatBool(italic)
	if ff, ok := f.asked[key]; ok {
		return ff
	}
	if f.asked == nil {
		f.asked = map[string]*FontFace{}
	}
	f.asked[key] = nil
	sub, ok := f.provider.FindFont(onepdf.FontRequest{Name: family, Family: family, Bold: weight >= 600, Italic: italic})
	if !ok || sub == nil || len(sub.Data) == 0 {
		return nil
	}
	ff, err := f.Add(sub.Data, FontSpec{Family: family, Weight: weight, Width: width, Italic: italic, Index: sub.FaceIndex})
	if err != nil {
		return nil
	}
	f.asked[key] = ff
	return ff
}

// AddAlias makes alias another name for a family: a style that asks for
// alias gets the faces of target. Names are compared ignoring ASCII case. An
// alias never hides a registered family of the same name.
func (f *Fonts) AddAlias(alias, target string) {
	if f.aliases == nil {
		f.aliases = map[string]string{}
	}
	f.aliases[asciiFold(alias)] = asciiFold(target)
}

// NewFonts returns an empty registry.
func NewFonts() *Fonts { return &Fonts{} }

// Add parses a font file and registers it. The registry keeps data, which
// must not change afterwards. It returns an error wrapping
// [onefont.ErrInvalidFont] for a damaged font.
func (f *Fonts) Add(data []byte, spec FontSpec) (*FontFace, error) {
	face, err := onefont.Parse(data, onefont.WithFace(spec.Index))
	if err != nil {
		return nil, err
	}
	m := face.Metrics()
	ff := &FontFace{Family: spec.Family, Weight: spec.Weight, Width: spec.Width, Italic: spec.Italic || m.IsItalic,
		Font: face, Data: data, Index: spec.Index, id: len(f.faces)}
	if ff.Family == "" {
		ff.Family = face.Family()
	}
	if ff.Weight == 0 {
		ff.Weight = m.Weight
		if ff.Weight == 0 {
			ff.Weight = 400
		}
	}
	if ff.Width == 0 {
		ff.Width = m.Width
		if ff.Width == 0 {
			ff.Width = 5
		}
	}
	f.faces = append(f.faces, ff)
	return ff, nil
}

// AddStandard registers one of the PDF standard fonts under family, with the
// weight and italic flag of measure, the face whose advances it takes: use a
// metric-compatible face (Liberation Sans for Helvetica, Serif for Times,
// Mono for Courier). baseFont is the standard name, such as "Times-Roman".
// Text in the face is unshaped and a PDF writer does not embed it.
func (f *Fonts) AddStandard(family, baseFont string, measure *FontFace) *FontFace {
	ff := &FontFace{Family: family, Weight: measure.Weight, Width: measure.Width, Italic: measure.Italic,
		Font: measure.Font, Data: measure.Data, Index: measure.Index, Standard: baseFont, id: len(f.faces)}
	f.faces = append(f.faces, ff)
	return ff
}

// Faces returns the registered faces in registration order.
func (f *Fonts) Faces() []*FontFace { return f.faces }

// asciiFold lower-cases ASCII letters; family names are compared this way.
func asciiFold(s string) string {
	for i := 0; i < len(s); i++ {
		if c := s[i]; 'A' <= c && c <= 'Z' {
			b := []byte(s)
			for j := i; j < len(b); j++ {
				if 'A' <= b[j] && b[j] <= 'Z' {
					b[j] += 'a' - 'A'
				}
			}
			return string(b)
		}
	}
	return s
}

func iabs(a int) int {
	if a < 0 {
		return -a
	}
	return a
}

// pick returns the face of a family for the request, or nil.
func (f *Fonts) pick(family string, weight, width int, italic bool) *FontFace {
	fam := asciiFold(family)
	var cands []*FontFace
	for _, ff := range f.faces {
		if asciiFold(ff.Family) == fam {
			cands = append(cands, ff)
		}
	}
	if len(cands) == 0 {
		if t, ok := f.aliases[fam]; ok && t != fam {
			return f.pick(t, weight, width, italic)
		}
		return f.fromProvider(family, weight, width, italic)
	}
	// Italic first: faces with the right flag win outright if any exist.
	var same []*FontFace
	for _, c := range cands {
		if c.Italic == italic {
			same = append(same, c)
		}
	}
	if len(same) > 0 {
		cands = same
	}
	bestW := cands[0]
	for _, c := range cands[1:] {
		if iabs(c.Width-width) < iabs(bestW.Width-width) {
			bestW = c
		}
	}
	var wid []*FontFace
	for _, c := range cands {
		if c.Width == bestW.Width {
			wid = append(wid, c)
		}
	}
	best := wid[0]
	for _, c := range wid[1:] {
		d, bd := iabs(c.Weight-weight), iabs(best.Weight-weight)
		if d < bd || (d == bd && weight >= 500 && c.Weight > best.Weight) {
			best = c
		}
	}
	return best
}

// resolve builds the ordered face list for a style: its families, the
// registry's fallback families, then the default family when nothing else
// matched.
func (f *Fonts) resolve(families []string, weight, width int, italic bool) ([]*FontFace, error) {
	var out []*FontFace
	seen := map[int]bool{}
	add := func(name string) {
		if ff := f.pick(name, weight, width, italic); ff != nil && !seen[ff.id] {
			seen[ff.id] = true
			out = append(out, ff)
		}
	}
	for _, n := range families {
		add(n)
	}
	if len(out) == 0 {
		if f.Default != "" {
			add(f.Default)
		} else if len(f.faces) > 0 {
			add(f.faces[0].Family)
		}
	}
	for _, n := range f.Fallback {
		add(n)
	}
	if len(out) == 0 {
		req := "(none)"
		if len(families) > 0 {
			req = families[0]
		}
		return nil, fmt.Errorf("%w: family %q requested, default %q", ErrFontNotRegistered, req, f.Default)
	}
	return out, nil
}
