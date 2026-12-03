package onepdf

import (
	"bytes"
	"fmt"
	"sort"

	"recursiveai.org/go/onepdf/internal/fontdata"
)

// makeToUnicode gives a simple font without a /ToUnicode map one built from its encoding (level U, 6.2.11.7):
// each code's glyph name comes from /Differences or the base encoding, and the Adobe Glyph List names the
// character. A glyph whose name names no character is mapped to a private-use code point, which the clause
// allows, and a warning says so. A font with no usable encoding is left for the check to refuse.
func (cv *converter) makeToUnicode(f *Dict) int {
	st, _ := f.Name("Subtype")
	if st == "Type0" {
		return cv.makeToUnicodeCID(f)
	}
	enc := [256]string{}
	base := "StandardEncoding"
	var diffs *Array
	switch e := f.Get("Encoding").(type) {
	case Name:
		base = string(e)
	case *Dict:
		if be, ok := e.Name("BaseEncoding"); ok {
			base = string(be)
		}
		diffs = e.Array("Differences")
	}
	if t := fontdata.Encoding(base); t != nil {
		enc = *t
	}
	if diffs != nil {
		code := 0
		for i := 0; i < diffs.Len(); i++ {
			switch x := diffs.Get(i).(type) {
			case Int:
				code = int(x)
			case Name:
				if code >= 0 && code < 256 {
					enc[code] = string(x)
				}
				code++
			}
		}
	}
	first, last := 0, 255
	if w := f.Array("Widths"); w != nil {
		first = int(f.IntOr("FirstChar", 0))
		last = first + w.Len() - 1
	}
	pua := map[string]rune{}
	var entries bytes.Buffer
	count := 0
	private := 0
	for code := max(first, 0); code <= last && code < 256; code++ {
		name := enc[code]
		if name == "" || name == ".notdef" {
			continue
		}
		var text []rune
		if u := fontdata.GlyphToUnicode(name); u != "" {
			text = []rune(u)
		} else if r, ok := pdfaUniName(name); ok {
			text = []rune{r}
		} else {
			r, seen := pua[name]
			if !seen {
				r = rune(0xE000 + len(pua))
				pua[name] = r
				private++
			}
			text = []rune{r}
		}
		fmt.Fprintf(&entries, "<%02X> <", code)
		for _, r := range text {
			if r > 0xFFFF {
				r -= 0x10000
				fmt.Fprintf(&entries, "%04X%04X", 0xD800+(r>>10), 0xDC00+(r&0x3FF))
			} else {
				fmt.Fprintf(&entries, "%04X", r)
			}
		}
		entries.WriteString(">\n")
		count++
	}
	if count == 0 {
		return 0
	}
	var cm bytes.Buffer
	cm.WriteString("/CIDInit /ProcSet findresource begin\n12 dict begin\nbegincmap\n/CIDSystemInfo << /Registry (Adobe) /Ordering (UCS) /Supplement 0 >> def\n/CMapName /Adobe-Identity-UCS def\n/CMapType 2 def\n1 begincodespacerange\n<00> <FF>\nendcodespacerange\n")
	all := entries.Bytes()
	for len(all) > 0 {
		// At most 100 entries to a block.
		n, cut := 0, 0
		for cut < len(all) && n < 100 {
			i := bytes.IndexByte(all[cut:], '\n')
			cut += i + 1
			n++
		}
		fmt.Fprintf(&cm, "%d beginbfchar\n", n)
		cm.Write(all[:cut])
		cm.WriteString("endbfchar\n")
		all = all[cut:]
	}
	cm.WriteString("endcmap\nCMapName currentdict /CMap defineresource pop\nend\nend\n")
	s := NewStream(NewDict(), nil)
	if err := s.SetData(cm.Bytes(), true); err != nil {
		return 0
	}
	if err := f.Set("ToUnicode", s); err != nil {
		return 0
	}
	if private > 0 {
		bn, _ := f.Name("BaseFont")
		cv.warn("the font %s has %d glyph(s) whose names name no character: they map to private-use code points in /ToUnicode", bn, private)
	}
	return 1
}

// pdfaUniName reads the names uniXXXX and uXXXX[XX] of the Adobe Glyph List specification.
func pdfaUniName(n string) (rune, bool) {
	var hex string
	switch {
	case len(n) == 7 && n[:3] == "uni":
		hex = n[3:]
	case len(n) >= 5 && len(n) <= 7 && n[0] == 'u':
		hex = n[1:]
	default:
		return 0, false
	}
	var v rune
	for i := 0; i < len(hex); i++ {
		c := hex[i]
		switch {
		case c >= '0' && c <= '9':
			v = v<<4 | rune(c-'0')
		case c >= 'A' && c <= 'F':
			v = v<<4 | rune(c-'A'+10)
		default:
			return 0, false
		}
	}
	return v, v > 0 && v <= 0x10FFFF
}

// makeToUnicodeCID builds a /ToUnicode map for an Identity-encoded Type 0 font with a TrueType program whose
// character ids are glyph ids, from the program's character map.
func (cv *converter) makeToUnicodeCID(f *Dict) int {
	if e, _ := f.Name("Encoding"); e != "Identity-H" && e != "Identity-V" {
		return 0
	}
	da := f.Array("DescendantFonts")
	if da == nil || da.Len() != 1 {
		return 0
	}
	cid, _ := da.Get(0).(*Dict)
	if cid == nil || cid.Has("CIDToGIDMap") && cid.Get("CIDToGIDMap") != Object(Name("Identity")) {
		return 0
	}
	desc := cid.Dict("FontDescriptor")
	if desc == nil || !desc.Has("FontFile2") {
		return 0
	}
	data, err := desc.Stream("FontFile2").Decode()
	if err != nil {
		return 0
	}
	tt, err := truetypeParse(data)
	if err != nil {
		return 0
	}
	rev := reverseUnicodeMap(tt)
	var gids []int
	for g, u := range rev {
		if g > 0 && g < 65536 && u != 0 && u != 0xFEFF && u != 0xFFFE {
			gids = append(gids, g)
		}
	}
	if len(gids) == 0 {
		return 0
	}
	sort.Ints(gids)
	text := map[int]string{}
	for _, g := range gids {
		text[g] = string(rune(rev[g]))
	}
	s := NewStream(NewDict(), nil)
	if err := s.SetData(fontToUnicodeCMap(gids, text), true); err != nil {
		return 0
	}
	if f.Set("ToUnicode", s) != nil {
		return 0
	}
	return 1
}
