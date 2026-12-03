package onepdf

import (
	"recursiveai.org/go/onepdf/internal/deflate"
)

type cvNode struct {
	o      Object // *Dict or *Stream
	key    string
	parent string
	owner  int
}

// each calls fn for every dictionary (and stream) reachable from the catalog: indirect objects with the
// context they were first met in, and every direct dictionary inside them. Only dictionaries are visited; an
// array's dictionaries are given the array's key.
func (cv *converter) each(fn func(n cvNode)) error {
	for _, num := range cv.nums {
		if err := cv.ctx.Err(); err != nil {
			return err
		}
		o, err := cv.d.Object(num)
		if err != nil || o == nil {
			continue
		}
		cx := cv.ctxOf[num]
		stack := []cvNode{{o, cx[1], cx[0], num}}
		for len(stack) > 0 {
			n := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			var dd *Dict
			switch x := n.o.(type) {
			case *Stream:
				dd = x.dict
				fn(n)
			case *Dict:
				dd = x
				fn(n)
			case *Array:
				for i := 0; i < x.Len(); i++ {
					switch e := x.Raw(i).(type) {
					case *Dict, *Array:
						stack = append(stack, cvNode{e, n.key, n.parent, num})
					}
				}
				continue
			}
			for k, v := range dd.All() {
				switch e := v.(type) {
				case *Dict, *Array:
					stack = append(stack, cvNode{e, k, n.key, num})
				}
			}
		}
	}
	return nil
}

var pdfaForbiddenActions = map[string]bool{"Launch": true, "Sound": true, "Movie": true, "ResetForm": true, "ImportData": true,
	"JavaScript": true, "Hide": true, "SetOCGState": true, "Rendition": true, "Trans": true, "GoTo3DView": true}

func pdfaActionForbidden(a *Dict) bool {
	s, ok := a.Name("S")
	if !ok {
		return false
	}
	switch s {
	case "GoTo", "GoToR", "GoToE", "Thread", "URI", "SubmitForm":
		return false
	case "Named":
		n, _ := a.Name("N")
		return n != "NextPage" && n != "PrevPage" && n != "FirstPage" && n != "LastPage"
	}
	return true
}

// forbidden removes what PDF/A forbids and the pages do not need: actions, forbidden annotations, embedded
// files (part 2), external stream references, transfer functions and the like.
func (cv *converter) forbidden(o PDFAOptions) error {
	d := cv.d
	cat := d.Catalog()
	root := cv.rootNum()
	var actions, entries, files, ext, recomp, meta, sigs int
	var lzw []*Stream
	var specs []*Dict
	err := cv.each(func(n cvNode) {
		var dd *Dict
		var s *Stream
		switch x := n.o.(type) {
		case *Stream:
			s, dd = x, x.dict
		case *Dict:
			dd = x
		}
		if s != nil {
			own := s.externalOwnData()
			for _, k := range []string{"F", "FFilter", "FDecodeParms"} {
				if dd.Has(k) {
					dd.Remove(k)
					ext++
					if k == "F" && len(own) > 0 {
						s.SetStoredBytes(own)
					}
				}
			}
			for _, f := range s.Filters() {
				if f.Name == "LZWDecode" {
					lzw = append(lzw, s)
					break
				}
			}
		}
		t, _ := dd.Name("Type")
		st, _ := dd.Name("Subtype")
		if dd.Has("Metadata") && n.owner != root && dd != cat {
			dd.Remove("Metadata")
			meta++
		}
		if n.parent == "ExtGState" || t == "ExtGState" {
			entries += cv.fixGState(dd)
		}
		switch {
		case st == "Image" && s != nil:
			for _, k := range []string{"Alternates", "OPI"} {
				if dd.Has(k) {
					dd.Remove(k)
					entries++
				}
			}
			if v, ok := dd.Get("Interpolate").(Bool); ok && bool(v) {
				dd.Remove("Interpolate")
				entries++
			}
			if ri, ok := dd.Get("Intent").(Name); ok && !pdfaIntents[string(ri)] {
				dd.Remove("Intent")
				entries++
			}
		case st == "Form" && s != nil:
			for _, k := range []string{"OPI", "PS", "Ref"} {
				if dd.Has(k) {
					dd.Remove(k)
					entries++
				}
			}
		}
		if dd.Has("AA") {
			dd.Remove("AA")
			actions++
		}
		for _, k := range []string{"A", "OpenAction", "Next"} {
			if a, ok := dd.Get(k).(*Dict); ok {
				if st == "Widget" && k == "A" {
					dd.Remove(k)
					actions++
				} else if pdfaActionForbidden(a) {
					dd.Remove(k)
					actions++
				} else if s, _ := a.Name("S"); s == "GoToR" {
					if fs, ok := a.Get("F").(*Dict); ok {
						if f, ok := fs.String("F"); ok {
							a.Put("F", f)
							files++
						} else if f, ok := fs.String("UF"); ok {
							a.Put("F", f)
							files++
						}
					}
				}
			} else if arr, ok := dd.Get(k).(*Array); ok && k == "Next" {
				for i := arr.Len() - 1; i >= 0; i-- {
					if a, ok := arr.Get(i).(*Dict); ok && pdfaActionForbidden(a) {
						arr.RemoveAt(i)
						actions++
					}
				}
			}
		}
		if dd.Has("EF") && (t == "Filespec" || dd.Has("F") || dd.Has("UF")) {
			specs = append(specs, dd)
		}
		if t == "Sig" || (dd.Has("ByteRange") && dd.Has("Contents")) {
			// handled through the field below
		}
		if ft, _ := dd.Name("FT"); ft == "Sig" && dd.Has("V") {
			dd.Remove("V")
			dd.Remove("Lock")
			dd.Remove("SV")
			sigs++
		}
	})
	if err != nil {
		return err
	}
	// Catalog-level entries.
	for _, k := range []string{"AA", "NeedsRendering"} {
		if cat.Has(k) {
			cat.Remove(k)
			entries++
		}
	}
	if p := cat.Dict("Perms"); p != nil {
		for _, k := range p.Keys() {
			if k != "UR3" && k != "DocMDP" {
				p.Remove(k)
				entries++
			}
		}
		if sigs > 0 {
			for _, k := range []string{"UR3", "DocMDP"} {
				if p.Has(k) {
					p.Remove(k)
					entries++
				}
			}
		}
		if p.Len() == 0 {
			cat.Remove("Perms")
		}
	}
	if af := cat.Dict("AcroForm"); af != nil {
		for _, k := range []string{"NeedAppearances", "XFA"} {
			if af.Has(k) {
				af.Remove(k)
				entries++
			}
		}
		if sigs > 0 && af.Has("SigFlags") {
			af.Remove("SigFlags")
		}
	}
	if sigs > 0 {
		cv.change(ChangeForbiddenEntriesRemoved, sigs, "signature values were removed; the rewritten file cannot carry them")
		cv.warn("%d signature value(s) were removed: a rewritten file cannot carry a signature; the signature field stays, empty", sigs)
	}
	if names := cat.Dict("Names"); names != nil && names.Has("JavaScript") {
		names.Remove("JavaScript")
		actions++
	}
	annots, err := cv.annotations()
	if err != nil {
		return err
	}
	cv.change(ChangeAnnotationsRemoved, annots, "annotations PDF/A forbids (sound, movie, 3D, hidden) were removed")
	cv.change(ChangeActionsRemoved, actions, "actions and additional actions PDF/A forbids were removed")
	cv.change(ChangeExternalReferencesRemoved, ext, "external stream references were dropped")
	cv.change(ChangeMetadataRemoved, meta, "metadata streams on objects other than the catalog were removed")
	nfiles, err := cv.embeddedFiles(o, specs)
	if err != nil {
		return err
	}
	cv.change(ChangeForbiddenEntriesRemoved, entries, "entries PDF/A forbids were removed")
	_ = nfiles
	_ = files
	_ = recomp
	for _, s := range lzw {
		if err := cv.recompress(s); err != nil {
			return err
		}
	}
	return nil
}

func (cv *converter) rootNum() int {
	if r, ok := cv.d.trailer.Raw("Root").(Ref); ok {
		return r.Number
	}
	return -1
}

// fixGState removes the extended graphics state entries ISO 19005-2 6.2.5, 6.2.6 and 6.2.10 forbid.
func (cv *converter) fixGState(g *Dict) int {
	n := 0
	if tr := g.Get("TR"); tr != nil {
		if nm, ok := tr.(Name); !ok || nm != "Identity" {
			g.Remove("TR")
			n++
		}
	}
	if tr := g.Get("TR2"); tr != nil {
		if nm, ok := tr.(Name); !ok || nm != "Default" {
			g.Remove("TR2")
			n++
		}
	}
	if g.Has("HTP") {
		g.Remove("HTP")
		n++
	}
	switch ht := g.Get("HT").(type) {
	case Name:
		if ht != "Default" {
			g.Remove("HT")
			n++
		}
	case *Dict:
		n += pdfaFixHalftone(g, ht)
	case *Stream:
		n += pdfaFixHalftone(g, ht.dict)
	}
	if bm := g.Get("BM"); bm != nil {
		ok := true
		switch x := bm.(type) {
		case Name:
			ok = pdfaBlendModes[string(x)]
		case *Array:
			ok = false
			for i := 0; i < x.Len(); i++ {
				if nm, isN := x.Get(i).(Name); isN && pdfaBlendModes[string(nm)] {
					g.Put("BM", nm)
					ok = true
					break
				}
			}
		}
		if !ok {
			g.Remove("BM")
			n++
		}
	}
	if ri, ok := g.Get("RI").(Name); ok && !pdfaIntents[string(ri)] {
		g.Remove("RI")
		n++
	}
	if sm, ok := g.Get("SMask").(*Dict); ok && sm.Has("TR") {
		if nm, isN := sm.Get("TR").(Name); !isN || nm != "Identity" {
			sm.Remove("TR")
			n++
		}
	}
	return n
}

func pdfaFixHalftone(g, ht *Dict) int {
	n := 0
	if t := ht.Int("HalftoneType", 0); t != 1 && t != 5 {
		g.Remove("HT")
		return 1
	}
	if ht.Has("HalftoneName") {
		ht.Remove("HalftoneName")
		n++
	}
	return n
}

// recompress stores a stream with an LZW filter again with Flate, keeping any image codec after it.
func (cv *converter) recompress(s *Stream) error {
	data, rest, err := s.DecodePartial()
	if err != nil {
		return nil // left as it is; the check reports a stream that cannot be read
	}
	filters := []Object{Name("FlateDecode")}
	var parms []Object
	hasParms := false
	parms = append(parms, nil)
	for _, f := range rest {
		filters = append(filters, f.Name)
		if f.Params != nil {
			parms = append(parms, f.Params)
			hasParms = true
		} else {
			parms = append(parms, nil)
		}
	}
	s.dict.Remove("Filter")
	s.dict.Remove("DecodeParms")
	if len(filters) == 1 {
		s.dict.Put("Filter", Name("FlateDecode"))
	} else {
		fa := NewArray(filters...)
		s.dict.Put("Filter", fa)
		if hasParms {
			pa := NewArray()
			for _, p := range parms {
				pa.Append(p)
			}
			s.dict.Put("DecodeParms", pa)
		}
	}
	if err := s.SetStoredBytes(deflate.Zlib(data)); err != nil {
		return err
	}
	cv.change(ChangeStreamsRecompressed, 1, "LZW streams were stored again with Flate")
	return nil
}
