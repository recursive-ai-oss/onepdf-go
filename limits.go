package onepdf

// Limits bound what a document may make the library do. They are checked
// before memory is allocated and apply to every document opened with them.
//
// A zero field takes the default shown; a negative field removes that bound.
// Hostile input is the reason the defaults are on: raise them only for files
// you trust.
type Limits struct {
	// MaxDecodedStream is the most bytes one stream may decode to. Default 256 MiB.
	MaxDecodedStream int64
	// MaxExpansionRatio is the largest decoded-to-stored size ratio allowed for
	// Flate and LZW once the output passes 16 MiB. Default 1100.
	MaxExpansionRatio int64
	// MaxNesting is the deepest nesting of arrays and dictionaries inside one object. Default 256.
	MaxNesting int
	// MaxRecursion is the deepest chain of form XObjects, patterns, Type 3
	// glyphs and annotations that one page may follow. Default 32.
	MaxRecursion int
	// MaxObjects is the most indirect objects a file may hold: the highest
	// object number plus one, and the number of cross-reference entries. Default 2^23.
	MaxObjects int
	// MaxFilterChain is the most filters one stream's /Filter array may list.
	// A longer chain fails with an error matching ErrLimit before any filter
	// runs. Real files use at most six. Default 32.
	MaxFilterChain int
	// MaxOperators is the most content-stream operators one page may run. Default 2^24.
	MaxOperators int
	// MaxDeviceCalls is the most calls one page may make to its device (paths,
	// clips, glyph runs, images, shadings and groups). Nested forms can draw one
	// shape a billion times inside the nesting bound, so the operator count
	// alone does not keep a recording device small. Past it the page stops with
	// an error matching ErrLimit after the device has received what came before.
	// Default 2^21.
	MaxDeviceCalls int
	// MaxGlyphs is the most glyphs one page may show, counted before each is
	// built so one string of millions of characters stops at the bound. Text
	// extraction applies it too. Default 2^19.
	MaxGlyphs int
	// MaxFunctionOps is the most operations one evaluation of a PostScript
	// calculator function may run. A calculator function has no loops, so its
	// longest path is known when it is read, and a function whose longest path
	// is past the bound is flagged. A shading that needs one is not delivered to
	// the device, and a soft-mask transfer function is ignored; a tint
	// transform is still used, because the paint it colours is real. Each
	// records a warning that its colours are not reliable, an error matching
	// ErrLimit in a strict document. Default 100,000.
	MaxFunctionOps int
	// MaxImagePixels is the most pixels one image may have. Default 2^28.
	MaxImagePixels int64
	// MaxMetadata is the most bytes of XMP metadata read. Default 64 MiB.
	MaxMetadata int64
	// ExpansionThreshold is the output size below which MaxExpansionRatio is not applied. Default 16 MiB.
	ExpansionThreshold int64
	// MaxAppearanceItems is the most items (such as quadrilaterals) one generated
	// annotation appearance may draw. Default 65,536.
	MaxAppearanceItems int
	// MaxAppearanceText is the most characters of text one generated annotation
	// appearance may show. Default 65,536.
	MaxAppearanceText int
}

// DefaultLimits returns the limits a document gets when none are given.
func DefaultLimits() Limits {
	return Limits{
		MaxDecodedStream:  256 << 20,
		MaxExpansionRatio: 1100,
		MaxNesting:        256,
		MaxRecursion:      32,
		MaxObjects:        1 << 23,
		MaxFilterChain:    32,
		MaxOperators:      1 << 24,
		MaxDeviceCalls:    interpMaxDeviceCalls,
		MaxGlyphs:         interpMaxGlyphs,
		MaxFunctionOps:    100_000,
		MaxImagePixels:    1 << 28,
		MaxMetadata:       64 << 20,

		ExpansionThreshold: expansionFloor,
		MaxAppearanceItems: 1 << 16,
		MaxAppearanceText:  1 << 16,
	}
}

// UnboundedLimits returns limits with every bound removed (every field negative). Use it only for
// files you trust: a hostile file can then make the library allocate without end.
func UnboundedLimits() Limits {
	return Limits{
		MaxDecodedStream: -1, MaxExpansionRatio: -1, MaxNesting: -1, MaxRecursion: -1, MaxObjects: -1, MaxFilterChain: -1,
		MaxOperators: -1, MaxDeviceCalls: -1, MaxGlyphs: -1, MaxFunctionOps: -1, MaxImagePixels: -1,
		MaxMetadata: -1, ExpansionThreshold: -1, MaxAppearanceItems: -1, MaxAppearanceText: -1,
	}
}

// expansionFloor is the output size below which the expansion ratio is not applied.
const expansionFloor = 16 << 20

// withDefaults fills zero fields with the defaults. Negative fields stay negative: no bound.
func (l Limits) withDefaults() Limits {
	d := DefaultLimits()
	if l.MaxDecodedStream == 0 {
		l.MaxDecodedStream = d.MaxDecodedStream
	}
	if l.MaxExpansionRatio == 0 {
		l.MaxExpansionRatio = d.MaxExpansionRatio
	}
	if l.MaxNesting == 0 {
		l.MaxNesting = d.MaxNesting
	}
	if l.MaxRecursion == 0 {
		l.MaxRecursion = d.MaxRecursion
	}
	if l.MaxObjects == 0 {
		l.MaxObjects = d.MaxObjects
	}
	if l.MaxFilterChain == 0 {
		l.MaxFilterChain = d.MaxFilterChain
	}
	if l.MaxOperators == 0 {
		l.MaxOperators = d.MaxOperators
	}
	if l.MaxDeviceCalls == 0 {
		l.MaxDeviceCalls = d.MaxDeviceCalls
	}
	if l.MaxGlyphs == 0 {
		l.MaxGlyphs = d.MaxGlyphs
	}
	if l.MaxFunctionOps == 0 {
		l.MaxFunctionOps = d.MaxFunctionOps
	}
	if l.MaxImagePixels == 0 {
		l.MaxImagePixels = d.MaxImagePixels
	}
	if l.MaxMetadata == 0 {
		l.MaxMetadata = d.MaxMetadata
	}
	if l.ExpansionThreshold == 0 {
		l.ExpansionThreshold = d.ExpansionThreshold
	}
	if l.MaxAppearanceItems == 0 {
		l.MaxAppearanceItems = d.MaxAppearanceItems
	}
	if l.MaxAppearanceText == 0 {
		l.MaxAppearanceText = d.MaxAppearanceText
	}
	return l
}

// Limits returns the limits the document was opened with: the defaults for
// every field the caller left zero.
func (d *Document) Limits() Limits { return d.limits }

// bound returns the effective bound for a field: 0 (none) for a negative value.
func bound(v int64) int64 {
	if v < 0 {
		return 0
	}
	return v
}
