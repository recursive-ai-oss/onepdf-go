package onepdf

import (
	"strings"

	"recursiveai.org/go/onepdf/internal/fontdata"
)

// pdfaPredefinedCMaps are the CMaps ISO 32000-1 9.7.5.2 names (Table 118) besides Identity.
var pdfaPredefinedCMaps = map[string]bool{
	"GB-EUC-H": true, "GB-EUC-V": true, "GBpc-EUC-H": true, "GBpc-EUC-V": true, "GBK-EUC-H": true, "GBK-EUC-V": true,
	"GBKp-EUC-H": true, "GBKp-EUC-V": true, "GBK2K-H": true, "GBK2K-V": true, "UniGB-UCS2-H": true, "UniGB-UCS2-V": true,
	"UniGB-UTF16-H": true, "UniGB-UTF16-V": true, "B5pc-H": true, "B5pc-V": true, "HKscs-B5-H": true, "HKscs-B5-V": true,
	"ETen-B5-H": true, "ETen-B5-V": true, "ETenms-B5-H": true, "ETenms-B5-V": true, "CNS-EUC-H": true, "CNS-EUC-V": true,
	"UniCNS-UCS2-H": true, "UniCNS-UCS2-V": true, "UniCNS-UTF16-H": true, "UniCNS-UTF16-V": true, "83pv-RKSJ-H": true,
	"90ms-RKSJ-H": true, "90ms-RKSJ-V": true, "90msp-RKSJ-H": true, "90msp-RKSJ-V": true, "90pv-RKSJ-H": true,
	"Add-RKSJ-H": true, "Add-RKSJ-V": true, "EUC-H": true, "EUC-V": true, "Ext-RKSJ-H": true, "Ext-RKSJ-V": true,
	"H": true, "V": true, "UniJIS-UCS2-H": true, "UniJIS-UCS2-V": true, "UniJIS-UCS2-HW-H": true, "UniJIS-UCS2-HW-V": true,
	"UniJIS-UTF16-H": true, "UniJIS-UTF16-V": true, "KSC-EUC-H": true, "KSC-EUC-V": true, "KSCms-UHC-H": true,
	"KSCms-UHC-V": true, "KSCms-UHC-HW-H": true, "KSCms-UHC-HW-V": true, "KSCpc-EUC-H": true, "UniKS-UCS2-H": true,
	"UniKS-UCS2-V": true, "UniKS-UTF16-H": true, "UniKS-UTF16-V": true, "Identity-H": true, "Identity-V": true,
}

var pdfaAdobeOrderings = map[string]bool{"GB1": true, "CNS1": true, "Japan1": true, "Korea1": true}

func pdfaHasProgram(desc *Dict) bool {
	return desc != nil && (desc.Has("FontFile") || desc.Has("FontFile2") || desc.Has("FontFile3"))
}

// font applies the font rules of 6.2.11 to one font dictionary.
func (c *pdfaCheck) font(f *Dict, num int, alias string) {
	if c.seenFonts[f] {
		return
	}
	c.seenFonts[f] = true
	c.fonts = append(c.fonts, f)
	c.fontObj[f] = num
	st, _ := f.Name("Subtype")
	bn, _ := f.Name("BaseFont")
	name := string(bn)
	if st == "Type3" {
		c.type3(f, num)
		c.toUnicode(f, num, st, name, nil)
		return
	}
	if st != "Type1" && st != "MMType1" && st != "TrueType" && st != "Type0" {
		c.add("6.2.11.2", "subtype", num, "the font has /Subtype /%s", st)
		return
	}
	if bn == "" {
		c.add("6.2.11.2", "basefont", num, "the font has no /BaseFont")
	}
	if !utf8ValidASCIIName(name) {
		c.add("6.2.11.2", "basefontutf8", num, "the font name is not valid UTF-8")
	}
	var desc, cidFont *Dict
	if st == "Type0" {
		da := f.Array("DescendantFonts")
		if da == nil || da.Len() != 1 {
			c.add("6.2.11.3.1", "descendants", num, "a Type 0 font needs exactly one descendant font")
			return
		}
		cidFont, _ = da.Get(0).(*Dict)
		if cidFont == nil {
			c.add("6.2.11.3.1", "descendants", num, "the descendant font is not a dictionary")
			return
		}
		desc = cidFont.Dict("FontDescriptor")
		c.cidFont(f, cidFont, desc, num)
	} else {
		desc = f.Dict("FontDescriptor")
	}
	prog := pdfaHasProgram(desc)
	if !prog {
		c.add("6.2.11.4.1", "notembedded", num, "the font %s is not embedded (no /FontFile, /FontFile2 or /FontFile3)", name)
	} else {
		c.programKeys(f, desc, cidFont, st, num)
	}
	if st != "Type0" && prog {
		c.simpleWidths(f, num)
	}
	if st == "TrueType" && desc != nil {
		c.trueTypeEncoding(f, desc, num)
		if prog {
			c.trueTypeCMaps(f, desc, num)
		}
	}

	c.toUnicode(f, num, st, name, cidFont)
}

func utf8ValidASCIIName(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			return validUTF8(s)
		}
	}
	return true
}

func validUTF8(s string) bool {
	for _, r := range s {
		if r == 0xFFFD {
			return false
		}
	}
	return true
}

// programKeys checks the font program entries (6.2.11.4.1).
func (c *pdfaCheck) programKeys(f, desc, cidFont *Dict, st Name, num int) {
	if s, _ := desc.Get("FontFile3").(*Stream); s != nil {
		sub, _ := s.dict.Name("Subtype")
		ok := false
		switch sub {
		case "OpenType":
			ok = true
		case "Type1C":
			ok = st == "Type1" || st == "MMType1"
		case "CIDFontType0C":
			ok = st == "Type0" && cidFont != nil
			if cidFont != nil {
				if cs, _ := cidFont.Name("Subtype"); cs != "CIDFontType0" {
					ok = false
				}
			}
		}
		if !ok {
			c.add("6.2.11.4.1", "fontfile3", num, "the /FontFile3 stream has /Subtype /%s, which does not suit this font", sub)
		}
	}
}

// simpleWidths checks FirstChar, LastChar and Widths of an embedded simple font.
func (c *pdfaCheck) simpleWidths(f *Dict, num int) {
	if !f.Has("FirstChar") || !f.Has("LastChar") || f.Array("Widths") == nil {
		c.add("6.2.11.2", "widths", num, "the embedded font lacks /FirstChar, /LastChar or /Widths")
		return
	}
	fc, lc := f.IntOr("FirstChar", 0), f.IntOr("LastChar", 0)
	if w := f.Array("Widths"); lc >= fc && int64(w.Len()) != lc-fc+1 {
		c.add("6.2.11.2", "widths", num, "/Widths has %d entries but /FirstChar to /LastChar covers %d", w.Len(), lc-fc+1)
	}
}

func (c *pdfaCheck) cidFont(f, cid, desc *Dict, num int) {
	switch st, _ := cid.Name("Subtype"); st {
	case "CIDFontType0", "CIDFontType2":
	default:
		c.add("6.2.11.3.1", "cidsubtype", num, "the descendant font has /Subtype /%s", st)
	}
	if cid.Dict("CIDSystemInfo") == nil {
		c.add("6.2.11.3.1", "cidsysteminfo", num, "the descendant font has no /CIDSystemInfo")
	}
	if st, _ := cid.Name("Subtype"); st == "CIDFontType2" && pdfaHasProgram(desc) {
		switch m := cid.Get("CIDToGIDMap").(type) {
		case Name:
			if m != "Identity" {
				c.add("6.2.11.3.2", "cidtogid", num, "/CIDToGIDMap is /%s: it must be /Identity or a stream", m)
			}
		case *Stream:
		default:
			c.add("6.2.11.3.2", "cidtogid", num, "a CIDFontType2 font has no /CIDToGIDMap")
		}
	}
	switch e := f.Get("Encoding").(type) {
	case Name:
		if !pdfaPredefinedCMaps[string(e)] {
			c.add("6.2.11.3.3", "cmap", num, "the encoding /%s is not a predefined CMap", e)
		}
	case *Stream:
		if uc, ok := e.dict.Get("UseCMap").(Name); ok && !pdfaPredefinedCMaps[string(uc)] {
			c.add("6.2.11.3.3", "cmap", num, "the embedded CMap refers to /%s, which is not predefined", uc)
		}
		c.cmapChecks(e, c.refNumOr(f.Raw("Encoding"), num))
		// 6.2.11.3.1: an embedded CMap and the CIDFont name the same character collection, supplement included.
		if cs, fs := e.dict.Dict("CIDSystemInfo"), cid.Dict("CIDSystemInfo"); cs != nil && fs != nil {
			cr, _ := cs.Text("Registry")
			co, _ := cs.Text("Ordering")
			fr, _ := fs.Text("Registry")
			fo, _ := fs.Text("Ordering")
			if cr != fr || co != fo || cs.IntOr("Supplement", 0) != fs.IntOr("Supplement", 0) {
				c.add("6.2.11.3.1", "cidsysteminfo", num, "the embedded CMap's CIDSystemInfo (%s-%s-%d) differs from the CIDFont's (%s-%s-%d)", string(cr), string(co), cs.IntOr("Supplement", 0), string(fr), string(fo), fs.IntOr("Supplement", 0))
			}
		}
	case nil:
		c.add("6.2.11.3.3", "cmap", num, "the Type 0 font has no /Encoding")
	}
	if e, ok := f.Get("Encoding").(Name); ok && e != "Identity-H" && e != "Identity-V" {
		if want := pdfaCMapOrdering(string(e)); want != "" {
			if si := cid.Dict("CIDSystemInfo"); si != nil {
				if ord, _ := si.Text("Ordering"); string(ord) != want {
					c.add("6.2.11.3.1", "cidsysteminfo", num, "the CIDFont's CIDSystemInfo ordering %q does not match the CMap /%s (%s)", string(ord), e, want)
				}
			}
		}
	}
}

// pdfaCMapOrdering gives the character collection a predefined CMap belongs to, "" when unknown.
func pdfaCMapOrdering(n string) string {
	has := func(p ...string) bool {
		for _, x := range p {
			if len(n) >= len(x) && n[:len(x)] == x {
				return true
			}
		}
		return false
	}
	switch {
	case has("UniJIS", "90ms", "90msp", "90pv", "83pv", "Add-RKSJ", "Ext-RKSJ", "EUC-"):
		return "Japan1"
	case has("GB", "UniGB"):
		return "GB1"
	case has("B5", "ETen", "HKscs", "CNS", "UniCNS"):
		return "CNS1"
	case has("KSC", "UniKS"):
		return "Korea1"
	}
	return ""
}

// trueTypeEncoding checks 6.2.11.6: a non-symbolic TrueType font has WinAnsi or MacRoman encoding, a
// symbolic one none.
func (c *pdfaCheck) trueTypeEncoding(f, desc *Dict, num int) {
	flags := desc.IntOr("Flags", 0)
	symbolic := flags&4 != 0
	nonsym := flags&32 != 0
	enc := f.Get("Encoding")
	if symbolic && enc != nil {
		c.add("6.2.11.6", "symbolicenc", num, "a symbolic TrueType font has an /Encoding entry")
		return
	}
	if nonsym && !symbolic {
		ok := false
		switch e := enc.(type) {
		case Name:
			ok = e == "WinAnsiEncoding" || e == "MacRomanEncoding"
		case *Dict:
			be, _ := e.Name("BaseEncoding")
			ok = be == "WinAnsiEncoding" || be == "MacRomanEncoding"
		}
		if !ok {
			c.add("6.2.11.6", "nonsymbolicenc", num, "a non-symbolic TrueType font needs a WinAnsiEncoding or MacRomanEncoding /Encoding")
		}
	}
	if symbolic == nonsym {
		c.add("6.2.11.6", "flags", num, "the font descriptor must set exactly one of the Symbolic and Nonsymbolic flags")
	}
}

// type3 scans the glyph procedures of a Type 3 font like other content.
func (c *pdfaCheck) type3(f *Dict, num int) {
	res := f.Dict("Resources")
	if res != nil {
		c.resources(res, num, false)
	}
	cp := f.Dict("CharProcs")
	if cp == nil {
		return
	}
	for _, v := range cp.All() {
		s, _ := c.d.Resolve(v).(*Stream)
		if s == nil {
			continue
		}
		data, _ := s.Decode()
		c.scanContent(data, res, c.refNumOr(v, num), false)
	}
}

// toUnicode applies 6.2.11.7 at levels U and A: every font maps its codes to Unicode, unless the encoding already does.
func (c *pdfaCheck) toUnicode(f *Dict, num int, st Name, name string, cidFont *Dict) {
	if c.o.Conformance == PDFAConformanceB {
		return
	}
	if f.Has("ToUnicode") {
		return
	}
	if pdfaToUnicodeExempt(f, st, cidFont) {
		return
	}
	c.add("6.2.11.7", "tounicode", num, "the font %s has no /ToUnicode map and its encoding does not give Unicode values", name)
}

func pdfaToUnicodeExempt(f *Dict, st Name, cidFont *Dict) bool {
	switch st {
	case "Type0":
		if cidFont == nil {
			return false
		}
		if si := cidFont.Dict("CIDSystemInfo"); si != nil {
			reg, _ := si.Text("Registry")
			ord, _ := si.Text("Ordering")
			if string(reg) == "Adobe" && pdfaAdobeOrderings[string(ord)] {
				return true
			}
		}
		return false
	case "TrueType":
		desc := f.Dict("FontDescriptor")
		if desc != nil && desc.IntOr("Flags", 0)&4 != 0 {
			return false
		}
		return pdfaEncodingExempt(f, false)
	default: // Type1, MMType1, Type3
		desc := f.Dict("FontDescriptor")
		if desc != nil && desc.IntOr("Flags", 0)&4 != 0 && st != "Type3" {
			// A symbolic Type 1 font is exempt only through glyph names in the Adobe Glyph List.
			return pdfaEncodingExempt(f, true)
		}
		return pdfaEncodingExempt(f, true)
	}
}

// pdfaEncodingExempt reports whether /Encoding already gives Unicode values: WinAnsi, MacRoman or MacExpert,
// or (when names is set) a Differences array of Adobe Glyph List names over such a base.
func pdfaEncodingExempt(f *Dict, names bool) bool {
	switch e := f.Get("Encoding").(type) {
	case Name:
		return e == "WinAnsiEncoding" || e == "MacRomanEncoding" || e == "MacExpertEncoding"
	case *Dict:
		be, _ := e.Name("BaseEncoding")
		baseOK := be == "WinAnsiEncoding" || be == "MacRomanEncoding" || be == "MacExpertEncoding" || (be == "" && names)
		if be == "StandardEncoding" || (be == "" && !names) {
			baseOK = names
		}
		diff := e.Array("Differences")
		if diff == nil {
			return baseOK && be != ""
		}
		if !names && be == "" {
			return false
		}
		for i := 0; i < diff.Len(); i++ {
			if n, ok := diff.Get(i).(Name); ok {
				if !pdfaGlyphNameKnown(string(n)) {
					return false
				}
			}
		}
		return baseOK || names
	}
	return false
}

// pdfaGlyphNameKnown reports whether a glyph name is in the Adobe Glyph List or has the form uniXXXX or uXXXX.
func pdfaGlyphNameKnown(n string) bool {
	if n == ".notdef" {
		return true
	}
	if fontdata.GlyphToUnicode(n) != "" {
		return true
	}
	if strings.HasPrefix(n, "uni") && len(n) >= 7 && (len(n)-3)%4 == 0 {
		return pdfaHex(n[3:])
	}
	if strings.HasPrefix(n, "u") && len(n) >= 5 && len(n) <= 7 {
		return pdfaHex(n[1:])
	}
	return false
}

func pdfaHex(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !(c >= '0' && c <= '9' || c >= 'A' && c <= 'F') {
			return false
		}
	}
	return len(s) > 0
}

// notdef reports text that selects glyph 0 in an Identity-encoded Type 0 font with an embedded program (6.2.11.8).
func (c *pdfaCheck) notdef() {
	for _, f := range c.fonts {
		strs := c.fontStrings[f]
		if len(strs) == 0 {
			continue
		}
		if st, _ := f.Name("Subtype"); st != "Type0" {
			continue
		}
		if e, _ := f.Name("Encoding"); e != "Identity-H" && e != "Identity-V" {
			continue
		}
		da := f.Array("DescendantFonts")
		if da == nil || da.Len() != 1 {
			continue
		}
		cid, _ := da.Get(0).(*Dict)
		if cid == nil || !pdfaHasProgram(cid.Dict("FontDescriptor")) {
			continue
		}
		// With a CIDToGIDMap stream the glyph is looked up there; with Identity the code is the glyph id.
		var gmap []byte
		if ms, _ := cid.Get("CIDToGIDMap").(*Stream); ms != nil {
			gmap, _ = ms.Decode()
		}
		for _, s := range strs {
			hit := false
			for i := 0; i+1 < len(s); i += 2 {
				code := int(s[i])<<8 | int(s[i+1])
				gid := code
				if gmap != nil {
					gid = 0
					if 2*code+1 < len(gmap) {
						gid = int(gmap[2*code])<<8 | int(gmap[2*code+1])
					}
				}
				if gid == 0 {
					hit = true
					break
				}
			}
			if hit {
				bn, _ := f.Name("BaseFont")
				c.add("6.2.11.8", "notdef", c.fontObj[f], "text draws glyph 0 (.notdef) of the font %s", bn)
				break
			}
		}
	}
}

// toUnicodeValues applies the last part of 6.2.11.7: a /ToUnicode map must not give a shown code the value
// U+0000, U+FEFF or U+FFFE.
func (c *pdfaCheck) toUnicodeValues() {
	if c.o.Conformance == PDFAConformanceB {
		return
	}
	for _, f := range c.fonts {
		strs := c.fontStrings[f]
		if len(strs) == 0 || !f.Has("ToUnicode") {
			continue
		}
		cm := toUnicodeMap(f)
		if cm == nil {
			continue
		}
		two := false
		if st, _ := f.Name("Subtype"); st == "Type0" {
			two = true
		}
		for _, s := range strs {
			step := 1
			if two {
				step = 2
			}
			for i := 0; i+step <= len(s); i += step {
				code := uint32(s[i])
				if two {
					code = uint32(s[i])<<8 | uint32(s[i+1])
				}
				if u, ok := cm.Unicode(code); ok && (u == "\x00" || u == "\uFEFF" || u == "\uFFFE") {
					bn, _ := f.Name("BaseFont")
					c.add("6.2.11.7", "tounicodevalue", c.fontObj[f], "the /ToUnicode map of %s gives a shown code the forbidden value U+%04X", bn, []rune(u)[0])
					return
				}
			}
		}
	}
}

// widthsShown applies 6.2.11.5 to the codes the pages show: the widths a font states must agree with its
// program within one unit of 1/1000 em.
func (c *pdfaCheck) widthsShown() {
	for _, f := range c.fonts {
		strs := c.fontStrings[f]
		if len(strs) == 0 {
			continue
		}
		st, _ := f.Name("Subtype")
		codes := map[int]bool{}
		for _, s := range strs {
			if st == "Type0" {
				if e, _ := f.Name("Encoding"); e != "Identity-H" && e != "Identity-V" {
					codes = nil
					break
				}
				for i := 0; i+1 < len(s); i += 2 {
					codes[int(s[i])<<8|int(s[i+1])] = true
				}
			} else {
				for _, b := range s {
					codes[int(b)] = true
				}
			}
		}
		if codes == nil {
			continue
		}
		bn, _ := f.Name("BaseFont")
		if wf, ok := c.d.fontWidthFix(f, func(code int) bool { return codes[code] }); ok && wf.max > 1 {
			c.add("6.2.11.5", "widths", c.fontObj[f], "the widths of the font %s differ from its program by up to %.0f units for codes the pages show", bn, wf.max)
		}
		if wf, ok := c.d.fontWidthFix(f, func(code int) bool { return codes[code] }); !ok || wf.max == 0 {
			if st == "Type1" || st == "MMType1" || st == "Type0" {
				if m, ok := c.d.cffWidthDiff(f, codes); ok && m > 1 {
					c.add("6.2.11.5", "widths", c.fontObj[f], "the widths of the font %s differ from its program by up to %.0f units for codes the pages show", bn, m)
				}
			}
		}
	}
}
