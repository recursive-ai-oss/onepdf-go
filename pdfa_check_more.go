package onepdf

import (
	"encoding/binary"
	"fmt"
	"math"

	"recursiveai.org/go/onepdf/internal/cmap"
	"recursiveai.org/go/onepdf/internal/lex"
	"recursiveai.org/go/onepdf/internal/truetype"
)

// pdfaJPXProblems reads the JP2 boxes of a JPEG 2000 image and lists what ISO 19005-2 6.2.8.3 forbids: a
// missing signature or header box, a colour specification box with an unknown method or the CIEJab space,
// anything but exactly one box with APPROX 1, a channel count other than 1, 3 or 4, and varying bit depths
// without a bpcc box.
func pdfaJPXProblems(b []byte) []string {
	var out []string
	if len(b) < 12 || binary.BigEndian.Uint32(b[4:8]) != 0x6A502020 {
		return []string{"the JPEG 2000 data has no JP2 signature box"}
	}
	type box struct {
		typ  string
		data []byte
	}
	read := func(b []byte, depth int) []box {
		var boxes []box
		for len(b) >= 8 {
			n := int(binary.BigEndian.Uint32(b[0:4]))
			hdr := 8
			if n == 1 && len(b) >= 16 {
				n = int(binary.BigEndian.Uint64(b[8:16]))
				hdr = 16
			} else if n == 0 {
				n = len(b)
			}
			if n < hdr || n > len(b) {
				break
			}
			boxes = append(boxes, box{string(b[4:8]), b[hdr:n]})
			b = b[n:]
		}
		return boxes
	}
	var header []box
	hasHeader := false
	for _, bx := range read(b, 0) {
		if bx.typ == "jp2h" {
			hasHeader = true
			header = read(bx.data, 1)
			break
		}
	}
	if !hasHeader {
		return []string{"the JPEG 2000 data has no JP2 header box"}
	}
	approx1, colrs, nc, bpc, bpcc := 0, 0, 0, -1, false
	for _, bx := range header {
		switch bx.typ {
		case "ihdr":
			if len(bx.data) >= 14 {
				nc = int(binary.BigEndian.Uint16(bx.data[8:10]))
				bpc = int(bx.data[10])
			}
		case "bpcc":
			bpcc = true
			for _, v := range bx.data {
				if len(bx.data) > 0 && v != bx.data[0] {
					out = append(out, "the JPEG 2000 header has different bit depths in its bpcc box")
					break
				}
			}
		case "colr":
			if len(bx.data) < 3 {
				continue
			}
			colrs++
			meth, ap := bx.data[0], bx.data[2]
			if meth < 1 || meth > 3 {
				out = append(out, fmt.Sprintf("a JPEG 2000 colour specification box has METH %d (only 1, 2 and 3 are allowed)", meth))
			}
			if ap == 1 {
				approx1++
			}
			if meth == 1 && len(bx.data) >= 7 && binary.BigEndian.Uint32(bx.data[3:7]) == 19 {
				out = append(out, "the JPEG 2000 image uses the CIEJab colour space, which PDF/A does not allow")
			}
		}
	}
	if colrs > 1 && approx1 != 1 {
		out = append(out, fmt.Sprintf("the JPEG 2000 header has %d colour specification boxes, %d of them with APPROX 1 (with several boxes exactly one must)", colrs, approx1))
	}
	if nc != 0 && nc != 1 && nc != 3 && nc != 4 {
		out = append(out, fmt.Sprintf("the JPEG 2000 image has %d colour channels (1, 3 or 4 are allowed)", nc))
	}
	if bpc >= 0 && bpc != 255 && (bpc&0x7f)+1 > 38 {
		out = append(out, fmt.Sprintf("the JPEG 2000 image has a bit depth of %d, above the 38 the standard allows", (bpc&0x7f)+1))
	}
	if bpc == 255 && !bpcc {
		out = append(out, "the JPEG 2000 header declares varying bit depths but has no bpcc box")
	}
	return out
}

// cmapChecks applies 6.2.11.3.3 and 6.1.13 to an embedded CMap stream: its program's WMode must equal the
// dictionary's, and no CID may pass 65535.
func (c *pdfaCheck) cmapChecks(s *Stream, num int) {
	data, err := s.Decode()
	if err != nil || len(data) == 0 || len(data) > 8<<20 {
		return
	}
	cm := cmap.Parse(data, nil)
	if cm == nil {
		return
	}
	if want := int(s.dict.IntOr("WMode", 0)); cm.WMode != want {
		c.add("6.2.11.3.3", "wmode", num, "the embedded CMap program has WMode %d but its dictionary has %d", cm.WMode, want)
	}
	for n := 1; n <= 4; n++ {
		bad := false
		cm.EachRange(n, func(lo, hi, cid uint32) bool {
			if uint64(cid)+uint64(hi-lo) > 65535 {
				bad = true
				return false
			}
			return true
		})
		if bad {
			c.add("6.1.13", "cid", num, "the embedded CMap maps a code to a CID above 65535")
			return
		}
	}
}

// spot checks the colourant rules of 6.2.4.4 for a DeviceN or Separation space.
func (c *pdfaCheck) spot(x *Array, fam Name, owner int) {
	switch fam {
	case "Separation":
		name, _ := x.Name(1)
		sig := fmt.Sprintf("%v|%d", pdfaSpaceSig(x.Get(2)), c.refNum(x.Raw(3)))
		if c.sepSig == nil {
			c.sepSig = map[string]string{}
		}
		if old, ok := c.sepSig[string(name)]; ok && old != sig {
			c.add("6.2.4.4", "separation", owner, "the Separation colour %q is defined more than once with different alternates or tint transforms", name)
		} else if !ok {
			c.sepSig[string(name)] = sig
		}
	case "DeviceN":
		names, _ := x.Get(1).(*Array)
		if names == nil {
			return
		}
		if names.Len() > 32 {
			c.add("6.1.13", "devicen", owner, "a DeviceN space with %d colorants (the limit is 32)", names.Len())
		}
		var colorants *Dict
		if at, _ := x.Get(4).(*Dict); at != nil {
			colorants = at.Dict("Colorants")
		}
		for i := 0; i < names.Len(); i++ {
			n, _ := names.Get(i).(Name)
			switch n {
			case "None", "All", "Cyan", "Magenta", "Yellow", "Black":
				continue
			}
			if colorants == nil || !colorants.Has(string(n)) {
				c.add("6.2.4.4", "colorants", owner, "the DeviceN colorant %q is not defined in a /Colorants dictionary", n)
				return
			}
		}
	}
}

func pdfaSpaceSig(o Object) string {
	switch x := o.(type) {
	case Name:
		return string(x)
	case *Array:
		n, _ := x.Name(0)
		return string(n)
	}
	return ""
}

// trueTypeCMaps applies the cmap rules of 6.2.11.6 to an embedded TrueType program: a non-symbolic font needs a
// (3,1) or (1,0) subtable, a symbolic one a single subtable or a (3,0) one.
func (c *pdfaCheck) trueTypeCMaps(f, desc *Dict, num int) {
	s := desc.Stream("FontFile2")
	if s == nil {
		return
	}
	data, err := s.Decode()
	if err != nil || len(data) == 0 {
		return
	}
	tt, err := truetype.Parse(data)
	if err != nil || len(tt.CMaps()) == 0 {
		return
	}
	flags := desc.IntOr("Flags", 0)
	has := func(p, e int) bool { return tt.FindCMap(p, e) != nil }
	switch {
	case flags&4 != 0 && flags&32 == 0:
		if len(tt.CMaps()) > 1 && !has(3, 0) {
			c.add("6.2.11.6", "symbolic", num, "a symbolic TrueType program has %d cmap subtables and no (3,0) subtable", len(tt.CMaps()))
		}
	case flags&32 != 0 && flags&4 == 0:
		if !has(3, 1) && !has(1, 0) {
			c.add("6.2.11.6", "nonsymbolic", num, "a non-symbolic TrueType program has no (3,1) or (1,0) cmap subtable")
		}
	}
}

// widthFix compares the widths a font dictionary states with the font program's and returns the largest
// difference in thousandths of an em and a function that writes the program's widths into the dictionary.
// ok is false when the font is not one it can compare (no TrueType program, Type 3 without procedures).
type widthFix struct {
	max   float64
	apply func(limit float64) error // writes the program's widths where they differ by at most limit units
}

func (d *Document) fontWidthFix(f *Dict, shown func(int) bool) (wf widthFix, ok bool) {
	st, _ := f.Name("Subtype")
	switch st {
	case "TrueType":
		return d.ttSimpleWidths(f, shown)
	case "Type3":
		return d.type3Widths(f, shown)
	case "Type0":
		return d.cidWidths(f, shown)
	}
	return wf, false
}

func (d *Document) ttSimpleWidths(f *Dict, shown func(int) bool) (widthFix, bool) {
	desc := f.Dict("FontDescriptor")
	w := f.Array("Widths")
	if desc == nil || !desc.Has("FontFile2") || w == nil {
		return widthFix{}, false
	}
	tf, err := loadSimpleFont(d, f, "TrueType")
	sf, _ := tf.(*simpleFont)
	if err != nil || sf == nil || sf.prog == nil || sf.prog.tt == nil || sf.subst || !sf.hasEnc || sf.symbolic || pdfaSymbolFont(f) {
		return widthFix{}, false
	}
	tt := sf.prog.tt
	first := int(f.IntOr("FirstChar", 0))
	n := w.Len()
	if n > 256 {
		n = 256
	}
	fixes := map[int][2]float64{}
	maxd := 0.0
	for i := 0; i < n; i++ {
		code := first + i
		if code < 0 || code > 255 {
			continue
		}
		gid := sf.ttGID(uint32(code), sf.enc[code])
		if gid <= 0 {
			continue
		}
		adv, ok := tt.AdvanceUnits(gid)
		if !ok || tt.UnitsPerEm == 0 {
			continue
		}
		pw := float64(adv) * 1000 / float64(tt.UnitsPerEm)
		if diff := math.Abs(w.Real(i, 0) - pw); diff > 1 {
			fixes[i] = [2]float64{math.Round(pw), diff}
			if shown == nil || shown(code) {
				maxd = math.Max(maxd, diff)
			}
		}
	}
	return widthFix{max: maxd, apply: func(limit float64) error {
		for i, v := range fixes {
			if v[1] <= limit {
				if err := w.SetAt(i, numObject(v[0])); err != nil {
					return err
				}
			}
		}
		return nil
	}}, true
}

func (d *Document) cidWidths(f *Dict, shown func(int) bool) (widthFix, bool) {
	da := f.Array("DescendantFonts")
	if da == nil || da.Len() != 1 {
		return widthFix{}, false
	}
	cid, _ := da.Get(0).(*Dict)
	if cid == nil {
		return widthFix{}, false
	}
	desc := cid.Dict("FontDescriptor")
	if desc == nil || !desc.Has("FontFile2") {
		return widthFix{}, false
	}
	if m, isName := cid.Get("CIDToGIDMap").(Name); cid.Has("CIDToGIDMap") && (!isName || m != "Identity") {
		return widthFix{}, false
	}
	data, err := desc.Stream("FontFile2").Decode()
	if err != nil || len(data) == 0 {
		return widthFix{}, false
	}
	tt, err := truetype.Parse(data)
	if err != nil || tt.UnitsPerEm == 0 {
		return widthFix{}, false
	}
	ranges := parseW(cid.Array("W"))
	fixes := map[uint32][2]float64{}
	maxd := 0.0
	for _, r := range ranges {
		for c := r.lo; c <= r.hi && c < uint32(tt.NumGlyphs) && c-r.lo < 1<<16; c++ {
			adv, ok := tt.AdvanceUnits(int(c))
			if !ok {
				continue
			}
			pw := float64(adv) * 1000 / float64(tt.UnitsPerEm)
			if diff := math.Abs(r.w - pw); diff > 1 {
				fixes[c] = [2]float64{math.Round(pw), diff}
				if shown == nil || shown(int(c)) {
					maxd = math.Max(maxd, diff)
				}
			}
		}
	}
	return widthFix{max: maxd, apply: func(limit float64) error {
		// The /W array is written again, entry by entry, with the program's widths where they differ.
		out := NewArray()
		for _, r := range ranges {
			for c := r.lo; c <= r.hi && c-r.lo < 1<<16; c++ {
				w := r.w
				if v, ok := fixes[c]; ok && v[1] <= limit {
					w = v[0]
				}
				out.Append(Int(c))
				out.Append(NewArray(numObject(w)))
			}
		}
		return cid.Set("W", out)
	}}, true
}

func (d *Document) type3Widths(f *Dict, shown func(int) bool) (widthFix, bool) {
	w := f.Array("Widths")
	cp := f.Dict("CharProcs")
	enc := f.Dict("Encoding")
	if w == nil || cp == nil || enc == nil || enc.Array("Differences") == nil {
		return widthFix{}, false
	}
	scale := 0.001
	if fm := f.Array("FontMatrix"); fm != nil && fm.Len() == 6 {
		scale = fm.Real(0, 0.001)
	}
	names := map[int]string{}
	code := 0
	diff := enc.Array("Differences")
	for i := 0; i < diff.Len(); i++ {
		switch x := diff.Get(i).(type) {
		case Int:
			code = int(x)
		case Name:
			names[code] = string(x)
			code++
		}
	}
	first := int(f.IntOr("FirstChar", 0))
	fixes := map[int][2]float64{}
	maxd := 0.0
	for i := 0; i < w.Len(); i++ {
		name := names[first+i]
		s, _ := cp.Get(name).(*Stream)
		if s == nil {
			continue
		}
		data, _ := s.Decode()
		wx, ok := type3Wx(data)
		if !ok {
			continue
		}
		pw := float64(float64(wx*scale) * 1000)
		if dd := math.Abs(float64(float64(w.Real(i, 0)*scale)*1000) - pw); dd > 1 {
			fixes[i] = [2]float64{wx, dd}
			if shown == nil || shown(first+i) {
				maxd = math.Max(maxd, dd)
			}
		}
	}
	return widthFix{max: maxd, apply: func(limit float64) error {
		for i, v := range fixes {
			if v[1] <= limit {
				if err := w.SetAt(i, numObject(v[0])); err != nil {
					return err
				}
			}
		}
		return nil
	}}, true
}

// type3Wx reads the advance width a glyph procedure declares with d0 or d1.
func type3Wx(data []byte) (float64, bool) {
	lx := lex.New(data)
	var nums []float64
	for i := 0; i < 16; i++ {
		t := lx.Next()
		switch t.Kind {
		case lex.Int:
			nums = append(nums, float64(t.Int))
		case lex.Real:
			nums = append(nums, t.Real)
		case lex.Keyword:
			k := string(t.Bytes)
			if (k == "d0" && len(nums) >= 2) || (k == "d1" && len(nums) >= 6) {
				return nums[0], true
			}
			return 0, false
		default:
			return 0, false
		}
	}
	return 0, false
}

// pdfaSymbolFont reports the standard Symbol and ZapfDingbats fonts, whose built-in encodings the width
// comparison cannot follow.
func pdfaSymbolFont(f *Dict) bool {
	bn, _ := f.Name("BaseFont")
	n := standard14Name(stripSubsetTag(string(bn)))
	return n == "Symbol" || n == "ZapfDingbats"
}
