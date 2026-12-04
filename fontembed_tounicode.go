package onepdf

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"unicode/utf16"

	"recursiveai.org/go/onepdf/internal/cmap"
)

const toUnicodeMaxEntries = 1 << 17

// toUnicodeEntries reads every code a font's /ToUnicode maps.
func fontReadToUnicode(c *cmap.CMap) map[uint32]string {
	m := map[uint32]string{}
	if c != nil {
		c.EachUnicode(toUnicodeMaxEntries, func(code uint32, s string) { m[code] = s })
	}
	return m
}

// fontMergeToUnicode merges the text known for codes into the font's
// /ToUnicode and returns the new map's bytes, or nil when nothing changed.
// An existing entry stays unless override is set and the text came from the
// caller.
func fontMergeToUnicode(t *embedTarget, codes []int, text map[int]string, caller map[int]bool, override bool) ([]byte, bool) {
	entries := fontReadToUnicode(t.toUni)
	changed := false
	for _, c := range codes {
		s := text[c]
		if s == "" {
			continue
		}
		old, has := entries[uint32(c)]
		if has && old != "" && !(override && caller[c] && old != s) {
			continue
		}
		if old != s {
			entries[uint32(c)] = s
			changed = true
		}
	}
	if !changed {
		return nil, false
	}
	n := 1
	if t.composite {
		n = 2
	}
	return fontWriteToUnicodeCMap(entries, n), true
}

// fontWriteToUnicodeCMap writes a /ToUnicode CMap (ISO 32000-2 9.10.3,
// Adobe Technical Note 5411). Runs of consecutive codes with consecutive
// text become bfrange entries that stay inside one block of 256 codes,
// because only the last byte of a range's destination is incremented.
func fontWriteToUnicodeCMap(entries map[uint32]string, codeLen int) []byte {
	codes := make([]uint32, 0, len(entries))
	for c, s := range entries {
		if s != "" {
			codes = append(codes, c)
		}
	}
	sort.Slice(codes, func(i, j int) bool { return codes[i] < codes[j] })
	hex := func(s string) string {
		var b strings.Builder
		for _, u := range utf16.Encode([]rune(s)) {
			fmt.Fprintf(&b, "%04X", u)
		}
		return b.String()
	}
	code := func(c uint32) string {
		if codeLen == 1 {
			return fmt.Sprintf("<%02X>", c)
		}
		return fmt.Sprintf("<%04X>", c)
	}
	type run struct {
		lo, hi uint32
		text   string
	}
	var runs []run
	for _, c := range codes {
		s := entries[c]
		if n := len(runs); n > 0 {
			r := &runs[n-1]
			rs := []rune(s)
			prev := []rune(entries[r.hi])
			if c == r.hi+1 && c>>8 == r.lo>>8 && len(rs) == 1 && len(prev) == 1 && rs[0] == prev[0]+1 {
				r.hi = c
				continue
			}
		}
		runs = append(runs, run{c, c, s})
	}
	var chars, ranges []string
	for _, r := range runs {
		if r.lo == r.hi {
			chars = append(chars, fmt.Sprintf("%s <%s>\n", code(r.lo), hex(r.text)))
		} else {
			ranges = append(ranges, fmt.Sprintf("%s %s <%s>\n", code(r.lo), code(r.hi), hex(r.text)))
		}
	}
	space := "<00> <FF>"
	if codeLen == 2 {
		space = "<0000> <FFFF>"
	}
	var b strings.Builder
	b.WriteString("/CIDInit /ProcSet findresource begin\n12 dict begin\nbegincmap\n" +
		"/CIDSystemInfo << /Registry (Adobe) /Ordering (UCS) /Supplement 0 >> def\n" +
		"/CMapName /Adobe-Identity-UCS def\n/CMapType 2 def\n" +
		"1 begincodespacerange\n" + space + "\nendcodespacerange\n")
	emit := func(kind string, lines []string) {
		for i := 0; i < len(lines); i += 100 {
			n := min(100, len(lines)-i)
			fmt.Fprintf(&b, "%d begin%s\n", n, kind)
			for _, l := range lines[i : i+n] {
				b.WriteString(l)
			}
			fmt.Fprintf(&b, "end%s\n", kind)
		}
	}
	emit("bfrange", ranges)
	emit("bfchar", chars)
	b.WriteString("endcmap\nCMapName currentdict /CMap defineresource pop\nend\nend\n")
	return []byte(b.String())
}

// SetToUnicode merges entries (code to text) into the font's /ToUnicode map
// and reports whether anything changed. An entry the map already has stays
// unless override is set. codeLength is the bytes a code takes in the map; 0
// means 1 for a simple font and 2 for a Type 0 font. A font with no map gets
// one. The document must be editable. The ranges of an existing map that
// cross a 256-code block are written again as ranges that do not
// (ISO 32000-2 9.10.3), without changing what any code maps to.
func (d *Document) SetToUnicode(font *Dict, entries map[int]string, override bool, codeLength int) (bool, error) {
	if !d.Editable() {
		return false, ErrNotEditable
	}
	if font == nil {
		return false, argErr("nil font dictionary")
	}
	if codeLength == 0 {
		codeLength = 1
		if st, _ := font.Name("Subtype"); st == "Type0" {
			codeLength = 2
		}
	}
	if codeLength < 1 || codeLength > 2 {
		return false, argErr("code length %d: only 1 and 2 byte codes are supported", codeLength)
	}
	limit := 1 << (8 * codeLength)
	cur := toUnicodeMap(font)
	m := fontReadToUnicode(cur)
	changed := false
	for c, s := range entries {
		if c < 0 || c >= limit {
			return false, argErr("code %d does not fit in %d byte(s)", c, codeLength)
		}
		if s == "" {
			continue
		}
		if old, has := m[uint32(c)]; has && old != "" && (!override || old == s) {
			continue
		}
		m[uint32(c)] = s
		changed = true
	}
	if !changed {
		return false, nil
	}
	return true, d.putToUnicode(font, fontWriteToUnicodeCMap(m, codeLength))
}

func (d *Document) putToUnicode(font *Dict, data []byte) error {
	s := NewStream(NewDict(), nil)
	if err := s.SetData(data, true); err != nil {
		return err
	}
	ref, err := d.AddObject(s)
	if err != nil {
		return err
	}
	return font.Set("ToUnicode", ref)
}

// UnmappedCode describes a shown code no text could be found for, for a
// [ToUnicodeChooser].
type UnmappedCode struct {
	BaseFont  string
	Code      int
	GlyphName string
	GlyphID   int
	Width     float64
}

// ToUnicodeChooser returns the text for a code the Unicode chain cannot read,
// or "" to leave it unmapped.
type ToUnicodeChooser func(UnmappedCode) string

// ToUnicodeOption configures [Document.AddMissingToUnicode].
type ToUnicodeOption interface {
	applyToUnicode(*toUnicodeConfig)
}

type toUnicodeOpt func(*toUnicodeConfig)

func (f toUnicodeOpt) applyToUnicode(c *toUnicodeConfig) { f(c) }

type toUnicodeConfig struct{ choose ToUnicodeChooser }

// WithToUnicodeChooser lets the caller supply text for codes the chain cannot
// read. It is asked once for each such shown code; the text is written to the
// font's /ToUnicode.
func WithToUnicodeChooser(fn ToUnicodeChooser) ToUnicodeOption {
	return toUnicodeOpt(func(c *toUnicodeConfig) { c.choose = fn })
}

// ToUnicodeEntry is what AddMissingToUnicode did for one font.
type ToUnicodeEntry struct {
	// Object is the font's object number; Font its dictionary.
	Object   int
	Font     *Dict
	BaseFont string
	// CodesAdded counts codes given an entry; CodesFromCaller those whose
	// text came from the chooser.
	CodesAdded, CodesFromCaller int
	// MapRewritten is true when an existing map's ranges were rewritten
	// because they crossed a block of 256 codes.
	MapRewritten bool
	// CodesWithoutUnicode are shown codes no text is known for.
	CodesWithoutUnicode []int
}

// ToUnicodeReport is what AddMissingToUnicode did.
type ToUnicodeReport struct {
	CodesAdded, FontsChanged, FontsWithUnknownCodes int
	Entries                                         []ToUnicodeEntry
}

// AddMissingToUnicode writes /ToUnicode entries for the codes the pages show
// with each font whose encoding does not say what its codes mean (a
// /Differences array, a symbolic font, an Identity-encoded Type 0 font),
// taking each text from the chain text extraction uses: the encoding's glyph
// names through the Adobe Glyph List, then the embedded program's character
// map. A code the chain cannot read gets no entry (nothing is guessed) and is
// listed in CodesWithoutUnicode, unless [WithToUnicodeChooser] gives it text.
// Fonts whose encoding already determines Unicode, and Type 3 fonts, are
// skipped and not listed. Existing entries stay. The document must be
// editable.
func (d *Document) AddMissingToUnicode(opts ...ToUnicodeOption) (*ToUnicodeReport, error) {
	return d.AddMissingToUnicodeContext(context.Background(), opts...)
}

// AddMissingToUnicodeContext is AddMissingToUnicode that stops with ctx.Err()
// when ctx is done: while it scans the objects, while it reads the pages for
// the codes they show, and between fonts. Fonts already given their map keep
// it; nothing is half written.
func (d *Document) AddMissingToUnicodeContext(ctx context.Context, opts ...ToUnicodeOption) (*ToUnicodeReport, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if !d.Editable() {
		return nil, ErrNotEditable
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var cfg toUnicodeConfig
	for _, o := range opts {
		if o != nil {
			o.applyToUnicode(&cfg)
		}
	}
	rep := &ToUnicodeReport{}
	var fonts []*Dict
	var nums []int
	for n := 1; n < d.ObjectCount(); n++ {
		if n&255 == 0 {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
		}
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
		switch st, _ := fd.Name("Subtype"); st {
		case "Type1", "MMType1", "TrueType", "Type0":
			if !fontEncodingExplainsUnicode(fd) {
				fonts = append(fonts, fd)
				nums = append(nums, n)
			}
		}
	}
	if len(fonts) == 0 {
		return rep, nil
	}
	shown := d.fontCodesShown(ctx, fonts)
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	for i, fd := range fonts {
		if err := ctx.Err(); err != nil {
			return rep, err
		}
		codes := fontSortedCodes(shown[i])
		tf, err := loadPDFFont(d, fd)
		if err != nil || tf == nil {
			continue
		}
		cur := toUnicodeMap(fd)
		have := fontReadToUnicode(cur)
		bn, _ := fd.Name("BaseFont")
		e := ToUnicodeEntry{Object: nums[i], Font: fd, BaseFont: string(bn)}
		added := map[uint32]string{}
		for _, c := range codes {
			if s := have[uint32(c)]; s != "" {
				continue
			}
			g := tf.glyph(uint32(c))
			s := g.Unicode
			fromCaller := false
			if s == "" && cfg.choose != nil {
				u := UnmappedCode{BaseFont: stripSubsetTag(string(bn)), Code: c, Width: g.Width * 1000}
				if g.HasGID {
					u.GlyphID = int(g.GID)
				}
				u.GlyphName = fontGlyphNameOf(fd, c)
				if s = cfg.choose(u); s != "" {
					fromCaller = true
				}
			}
			if s == "" {
				e.CodesWithoutUnicode = append(e.CodesWithoutUnicode, c)
				continue
			}
			added[uint32(c)] = s
			e.CodesAdded++
			if fromCaller {
				e.CodesFromCaller++
			}
		}
		rewritten := cur != nil && cur.HasCrossingRange()
		if len(added) > 0 || rewritten {
			codeLen := 1
			if st, _ := fd.Name("Subtype"); st == "Type0" {
				codeLen = 2
			}
			for c, s := range added {
				have[c] = s
			}
			if err := d.putToUnicode(fd, fontWriteToUnicodeCMap(have, codeLen)); err != nil {
				return rep, err
			}
			e.MapRewritten = rewritten
			rep.FontsChanged++
		}
		rep.CodesAdded += e.CodesAdded
		if len(e.CodesWithoutUnicode) > 0 {
			rep.FontsWithUnknownCodes++
		}
		rep.Entries = append(rep.Entries, e)
	}
	return rep, nil
}

// fontEncodingExplainsUnicode reports a font whose codes mean characters by
// their encoding alone: a named base encoding without /Differences, or an
// Adobe CJK collection's predefined CMap.
func fontEncodingExplainsUnicode(fd *Dict) bool {
	if st, _ := fd.Name("Subtype"); st == "Type0" {
		switch e := fd.Get("Encoding").(type) {
		case Name:
			return e != "Identity-H" && e != "Identity-V"
		}
		return false
	}
	switch e := fd.Get("Encoding").(type) {
	case Name:
		return e == "WinAnsiEncoding" || e == "MacRomanEncoding" || e == "MacExpertEncoding" || e == "StandardEncoding"
	case *Dict:
		if e.Array("Differences") != nil {
			return false
		}
		n, ok := e.Name("BaseEncoding")
		return ok && n != ""
	}
	return false
}

func fontGlyphNameOf(fd *Dict, code int) string {
	return type3GlyphName(fd, uint32(code))
}
