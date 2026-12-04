package onepdf

import (
	"context"
	"strings"

	"recursiveai.org/go/onepdf/internal/truetype"
)

func truetypeParse(b []byte) (*truetype.Font, error) { return truetype.Parse(b) }

// substituteOptions are the options a conversion gives EmbedSubstituteFonts: its provider, and stand-in faces
// chosen by descriptor flags for non-symbolic fonts no provider face matches.
func (cv *converter) substituteOptions() []SubstituteOption {
	prov := cv.cfg.provider
	if prov == nil {
		prov = cv.d.FontProvider()
	}
	if prov == nil {
		prov = cv.d.defaultFontProvider()
	}
	var opts []SubstituteOption
	if cv.cfg.provider != nil {
		opts = append(opts, WithSubstituteProvider(cv.cfg.provider))
	}
	if cv.cfg.unknown && prov != nil {
		opts = append(opts, WithFaceForFont(func(r SubstituteRequest) *FontFile {
			if r.Symbolic || r.Composite {
				return nil
			}
			sub, ok := prov.FindFont(FontRequest{Name: r.FontName, Family: r.FontName, Bold: r.Bold, Italic: r.Italic, Serif: r.Serif,
				FixedPitch: r.FixedPitch, AnyFace: true})
			if !ok || sub == nil || len(sub.Data) == 0 {
				return nil
			}
			ff, err := OpenFontFile(sub.Data, sub.FaceIndex)
			if err != nil {
				return nil
			}
			cv.warn("the font %s has no substitute face: %s stands in for it, so its letter shapes change", r.FontName, sub.Name)
			return ff
		}))
	}
	return opts
}

// fonts repairs what the font dictionaries get wrong and embeds what is missing (6.2.11).
func (cv *converter) fonts(o pdfaConfig) error {
	d := cv.d
	repaired := 0
	if err := cv.each(func(n cvNode) {
		dd, _ := n.o.(*Dict)
		if dd == nil {
			return
		}
		if t, _ := dd.Name("Type"); t == "Font" || n.parent == "Font" {
			if st, _ := dd.Name("Subtype"); st != "" {
				repaired += cv.fixFont(dd)
			}
		}
		if _, ok := dd.Name("FontName"); ok || dd.Has("FontFile") || dd.Has("FontFile2") || dd.Has("FontFile3") {
			repaired += cv.fixDescriptor(dd)
		}
	}); err != nil {
		return err
	}
	if cv.cfg.substitute {
		if err := d.pdfaStdWidths(nil); err != nil {
			return err
		}
		rep, err := d.EmbedSubstituteFontsContext(cv.ctx, cv.substituteOptions()...)
		if err != nil {
			return pdfaFontErr(err)
		}
		cv.change(changeFontsEmbedded, rep.EmbeddedCount, "fonts without a program got a subset of a substitute face")
	}
	repaired += cv.fixWidthsAndEncodings(o)
	if rep, err := d.MatchEmbeddedFontWidthsContext(cv.ctx); err == nil && rep != nil {
		n := 0
		for _, e := range rep.Entries {
			if e.Outcome == WidthMatched {
				n++
			}
		}
		repaired += n
	}
	cv.change(changeFontsRepaired, repaired, "font dictionaries, descriptors and widths were repaired")
	return nil
}

// pdfaAsciiName replaces every byte outside printable ASCII in a font name by an underscore (6.1.8, 6.2.11.2).
func pdfaAsciiName(s string) string {
	clean := true
	for i := 0; i < len(s); i++ {
		if s[i] < 0x21 || s[i] > 0x7e {
			clean = false
			break
		}
	}
	if clean {
		return s
	}
	var b strings.Builder
	for _, r := range s {
		if r < 0x21 || r > 0x7e {
			b.WriteByte('_')
		} else {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// fixFont repairs a font dictionary and reports how many repairs it made.
func (cv *converter) fixFont(f *Dict) int {
	n := 0
	for _, k := range []string{"BaseFont"} {
		if nm, ok := f.Name(k); ok {
			if c := pdfaAsciiName(string(nm)); c != string(nm) {
				f.Set(k, Name(c))
				n++
			}
		}
	}
	st, _ := f.Name("Subtype")
	switch st {
	case "Type0":
		if da := f.Array("DescendantFonts"); da != nil && da.Len() == 1 {
			if cid, _ := da.Get(0).(*Dict); cid != nil {
				if nm, ok := cid.Name("BaseFont"); ok {
					if c := pdfaAsciiName(string(nm)); c != string(nm) {
						cid.Set("BaseFont", Name(c))
						n++
					}
				}
				desc := cid.Dict("FontDescriptor")
				if cs, _ := cid.Name("Subtype"); cs == "CIDFontType2" && desc != nil && desc.Has("FontFile2") {
					if m, ok := cid.Get("CIDToGIDMap").(*Stream); !ok || m == nil {
						if nm, ok := cid.Get("CIDToGIDMap").(Name); !ok || nm != "Identity" {
							cid.Set("CIDToGIDMap", Name("Identity"))
							n++
						}
					}
				}
				if desc != nil && desc.Has("CIDSet") {
					desc.Delete("CIDSet")
					n++
				}
			}
		}
	case "TrueType":
		desc := f.Dict("FontDescriptor")
		if desc == nil || !pdfaHasProgram(desc) {
			return n
		}
		flags := desc.IntOr("Flags", 0)
		sym, non := flags&4 != 0, flags&32 != 0
		hasEnc := f.Get("Encoding") != nil
		switch {
		case sym && non:
			if hasEnc {
				desc.Set("Flags", Int(flags&^4))
			} else {
				desc.Set("Flags", Int(flags&^32))
			}
			n++
		case sym && hasEnc:
			ok := false
			switch e := f.Get("Encoding").(type) {
			case Name:
				ok = e == "WinAnsiEncoding" || e == "MacRomanEncoding"
			case *Dict:
				be, _ := e.Name("BaseEncoding")
				ok = be == "WinAnsiEncoding" || be == "MacRomanEncoding"
			}
			if ok {
				desc.Set("Flags", Int(flags&^4|32))
			} else {
				f.Delete("Encoding")
			}
			n++
		}
	}
	if desc := f.Dict("FontDescriptor"); desc != nil && desc.Has("CharSet") && pdfaHasProgram(desc) {
		desc.Delete("CharSet")
		n++
	}
	return n
}

// fixDescriptor repairs a font descriptor: the font name and the FontFile3 subtype.
func (cv *converter) fixDescriptor(desc *Dict) int {
	n := 0
	if nm, ok := desc.Name("FontName"); ok {
		if c := pdfaAsciiName(string(nm)); c != string(nm) {
			desc.Set("FontName", Name(c))
			n++
		}
	}
	if s := desc.Stream("FontFile3"); s != nil {
		data, _ := s.Decode()
		want := Name("")
		switch {
		case len(data) >= 4 && string(data[:4]) == "OTTO":
			want = "OpenType"
		case len(data) > 0 && data[0] == 1:
			want = "Type1C"
			if cv.cidKeyed(desc) {
				want = "CIDFontType0C"
			}
		}
		if cur, _ := s.dict.Name("Subtype"); want != "" && cur != want {
			s.dict.Set("Subtype", want)
			n++
		}
	}
	return n
}

// cidKeyed reports whether desc is the descriptor of a CIDFont (a Type 0 font's descendant): the font that
// refers to it says so. It is searched for among the document's fonts once.
func (cv *converter) cidKeyed(desc *Dict) bool {
	for _, num := range cv.nums {
		o, err := cv.d.Object(num)
		if err != nil {
			continue
		}
		if fd, _ := o.(*Dict); fd != nil {
			if st, _ := fd.Name("Subtype"); st == "CIDFontType0" || st == "CIDFontType2" {
				if fd.Dict("FontDescriptor") == desc {
					return true
				}
			}
		}
	}
	return false
}

var _ = context.Background

// fixWidthsAndEncodings runs over every font once the programs are in: widths that differ from the program by
// up to 12 units are corrected (more is refused by the check, because correcting it would move text), a
// TrueType font whose flags and encoding disagree with its cmap gets the encoding or the flag it needs, and at
// level U the codes get a /ToUnicode map.
func (cv *converter) fixWidthsAndEncodings(o pdfaConfig) int {
	d := cv.d
	n := 0
	for num := 1; num < d.ObjectCount(); num++ {
		ob, err := d.Object(num)
		if err != nil {
			continue
		}
		f, _ := ob.(*Dict)
		if f == nil {
			continue
		}
		if t, _ := f.Name("Type"); t != "Font" {
			continue
		}
		st, _ := f.Name("Subtype")
		if wf, ok := d.fontWidthFix(f, nil); ok && wf.max > 1 {
			// Differences of up to 12 units are the program's to win; larger ones would move text (6.2.11.5).
			if wf.apply(12) == nil {
				n++
			}
		}
		if st == "TrueType" {
			n += cv.fixTrueTypeEncoding(f)
		}
		if o.Conformance == pdfaConformanceU && !f.Has("ToUnicode") && !pdfaToUnicodeExemptFont(f) {
			n += cv.makeToUnicode(f)
		}
	}
	return n
}

func pdfaToUnicodeExemptFont(f *Dict) bool {
	st, _ := f.Name("Subtype")
	var cid *Dict
	if st == "Type0" {
		if da := f.Array("DescendantFonts"); da != nil && da.Len() == 1 {
			cid, _ = da.Get(0).(*Dict)
		}
	}
	return pdfaToUnicodeExempt(f, st, cid)
}

// fixTrueTypeEncoding makes the encoding of an embedded non-symbolic TrueType font one 6.2.11.6 allows: it adds
// WinAnsiEncoding when the program has the (3,1) or (1,0) subtable that encoding needs, and otherwise marks
// the font symbolic, which is how a program with only a (3,0) subtable is selected.
func (cv *converter) fixTrueTypeEncoding(f *Dict) int {
	desc := f.Dict("FontDescriptor")
	if desc == nil || !desc.Has("FontFile2") {
		return 0
	}
	flags := desc.IntOr("Flags", 0)
	if flags&32 == 0 || flags&4 != 0 {
		return 0
	}
	switch e := f.Get("Encoding").(type) {
	case Name:
		if e == "WinAnsiEncoding" || e == "MacRomanEncoding" {
			return 0
		}
	case *Dict:
		if be, _ := e.Name("BaseEncoding"); be == "WinAnsiEncoding" || be == "MacRomanEncoding" {
			return 0
		}
	}
	if pdfaSymbolFont(f) {
		// Symbol and ZapfDingbats keep their built-in encoding: the font is symbolic, with no /Encoding.
		if desc.Set("Flags", Int(flags&^32|4)) == nil {
			return 1
		}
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
	if tt.FindCMap(3, 1) != nil || tt.FindCMap(1, 0) != nil {
		if f.Set("Encoding", Name("WinAnsiEncoding")) == nil {
			return 1
		}
		return 0
	}
	f.Delete("Encoding")
	if desc.Set("Flags", Int(flags&^32|4)) == nil {
		return 1
	}
	return 0
}
