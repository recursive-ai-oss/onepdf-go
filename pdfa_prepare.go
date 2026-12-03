package onepdf

import (
	"context"

	"recursiveai.org/go/onepdf/device"
	"recursiveai.org/go/onepdf/internal/fontdata"
)

// pdfaRun is PreparePDFA (prep set) and CheckPDFA: prepare, when asked, then check.
func (d *Document) pdfaRun(ctx context.Context, o PDFAOptions, prep, dropEnc, saving bool) ([]PDFAViolation, error) {
	if prep {
		if err := d.pdfaPrepare(ctx, o); err != nil {
			return nil, err
		}
	}
	return d.checkRun(ctx, o, dropEnc, saving), nil
}

// pdfaPrepare makes the repairs that need no judgement, in an order that lets each see the one before:
// fonts first (they decide what the check can accept), then colour, annotations, metadata and the language.
func (d *Document) pdfaPrepare(ctx context.Context, o PDFAOptions) error {
	generated, err := d.pdfaAnnotations(ctx)
	if err != nil {
		return err
	}
	if err := d.pdfaFonts(ctx, o, generated); err != nil {
		return err
	}
	if err := d.pdfaIntent(); err != nil {
		return err
	}
	if err := d.pdfaMetadata(o); err != nil {
		return err
	}
	if o.Conformance == PDFAConformanceA {
		cat := d.Catalog()
		if cat != nil && !cat.Has("Lang") && o.Language != "" {
			if err := cat.Put("Lang", TextString(o.Language)); err != nil {
				return err
			}
		}
	}
	return nil
}

// pdfaFonts embeds provider subsets: into the standard fonts the library added (unless NoLibraryFonts) and,
// when asked, into every font without a program. A font no face fits stays unembedded and the check says so.
func (d *Document) pdfaFonts(ctx context.Context, o PDFAOptions, generated map[int]bool) error {
	if o.EmbedSubstituteFonts {
		if err := d.pdfaStdWidths(nil); err != nil {
			return err
		}
		rep, err := d.EmbedSubstituteFontsContext(ctx)
		if err == nil && rep != nil && rep.ProviderMissing {
			return ErrNoFontProvider
		}
		return pdfaFontErr(err)
	}
	if o.NoLibraryFonts {
		return nil
	}
	only := map[int]bool{}
	for n := range generated {
		only[n] = true
	}
	d.mu.Lock()
	cs := d.create
	d.mu.Unlock()
	if cs != nil {
		cs.mu.Lock()
		for n := range cs.stdFonts {
			only[n] = true
		}
		cs.mu.Unlock()
	}
	if len(only) == 0 {
		return nil
	}
	if err := d.pdfaStdWidths(only); err != nil {
		return err
	}
	_, err := d.EmbedSubstituteFontsContext(ctx, func(c *substituteConfig) { c.only = only })
	return pdfaFontErr(err)
}

// pdfaStdWidths writes /FirstChar, /LastChar and /Widths from the Adobe metrics into standard fonts that have
// none (ISO 32000-1 allows that only for unembedded standard fonts; an embedded font needs them, 6.2.11.2). When
// only is set, just those objects are done.
func (d *Document) pdfaStdWidths(only map[int]bool) error {
	for n := 1; n < d.ObjectCount(); n++ {
		if only != nil && !only[n] {
			continue
		}
		o, err := d.Object(n)
		if err != nil {
			continue
		}
		f, _ := o.(*Dict)
		if f == nil || f.Has("Widths") {
			continue
		}
		if t, _ := f.Name("Type"); t != "Font" {
			continue
		}
		if st, _ := f.Name("Subtype"); st != "Type1" && st != "TrueType" {
			continue
		}
		if pdfaHasProgram(f.Dict("FontDescriptor")) {
			continue
		}
		bn, _ := f.Name("BaseFont")
		std := standard14Name(string(bn))
		face := fontdata.Core14Face(std)
		if std == "" || face == nil {
			continue
		}
		encName := "WinAnsiEncoding"
		if std == "Symbol" || std == "ZapfDingbats" {
			encName = std
		} else if e, ok := f.Get("Encoding").(Name); ok && e != "" {
			encName = string(e)
		} else if f.Get("Encoding") != nil {
			continue
		}
		enc := fontdata.Encoding(encName)
		if enc == nil {
			continue
		}
		ws := NewArray()
		for c := 32; c < 256; c++ {
			w := 0.0
			if name := enc[c]; name != "" {
				if v, ok := face.ByName[name]; ok {
					w = v
				} else if face.HasCode[c] {
					w = face.ByCode[c]
				}
			}
			ws.Add(numObject(w))
		}
		if err := f.Put("FirstChar", Int(32)); err != nil {
			return err
		}
		if err := f.Put("LastChar", Int(255)); err != nil {
			return err
		}
		if err := f.Put("Widths", ws); err != nil {
			return err
		}
	}
	return nil
}

// pdfaFontErr keeps cancellation and drops everything else: a font that could not be embedded is reported by the check.
func pdfaFontErr(err error) error {
	if err == context.Canceled || err == context.DeadlineExceeded {
		return err
	}
	return nil
}

// pdfaIntent adds the generated sRGB output intent (6.2.3) when the document has no PDF/A intent.
func (d *Document) pdfaIntent() error {
	cat := d.Catalog()
	if cat == nil {
		return nil
	}
	if arr := cat.Array("OutputIntents"); arr != nil {
		for i := 0; i < arr.Len(); i++ {
			if oi, _ := arr.Get(i).(*Dict); oi != nil {
				if s, _ := oi.Name("S"); s == "GTS_PDFA1" {
					return nil
				}
			}
		}
	}
	return d.pdfaAddIntent(iccSRGBProfile(), 3, "sRGB IEC61966-2.1")
}

// pdfaAddIntent stores a profile and the GTS_PDFA1 output intent naming it.
func (d *Document) pdfaAddIntent(profile []byte, n int, condition string) error {
	cat := d.Catalog()
	ps := NewStream(NewDict(), nil)
	ps.dict.Set("N", Int(n))
	if err := ps.SetData(profile, true); err != nil {
		return err
	}
	pref, err := d.AddObject(ps)
	if err != nil {
		return err
	}
	oi := NewDict()
	oi.Set("Type", Name("OutputIntent"))
	oi.Set("S", Name("GTS_PDFA1"))
	oi.Set("OutputConditionIdentifier", String(condition))
	oi.Set("Info", String(condition))
	oi.Set("DestOutputProfile", pref)
	oref, err := d.AddObject(oi)
	if err != nil {
		return err
	}
	if arr := cat.Array("OutputIntents"); arr != nil {
		return arr.Add(oref)
	}
	a := NewArray(oref)
	return cat.Put("OutputIntents", a)
}

// pdfaMetadata writes the XMP packet from the Info dictionary, except when the file already carries a
// well-formed packet that claims this flavour (6.6.2.3, 6.6.4).
func (d *Document) pdfaMetadata(o PDFAOptions) error {
	if cat := d.Catalog(); cat != nil && cat.Has("Metadata") && d.XMP() == nil {
		return nil // a packet that exists but cannot be read is a finding, never replaced by one built from Info
	}
	if x := d.XMP(); x != nil && x.WellFormed && x.PDFAPart == o.part() && x.PDFAConformance == o.Conformance.String() {
		if s := d.Catalog().Stream("Metadata"); s != nil && !s.dict.Has("Filter") {
			if t, _ := s.dict.Name("Type"); t == "Metadata" {
				return nil
			}
		}
	}
	return d.SetXMP(d.pdfaXMP(o))
}

// pdfaAnnotations gives annotations the Print flag (6.3.2) and the appearances they lack (6.3.3), removes
// appearance entries other than /N, and clears /NeedAppearances once every widget has an appearance (6.4.1).
// It returns the font objects the generated appearances created: they are the library's own and get embedded.
func (d *Document) pdfaAnnotations(ctx context.Context) (map[int]bool, error) {
	generated := map[int]bool{}
	if d.Catalog() == nil {
		return generated, nil
	}
	before := d.ObjectCount()
	var in *interp
	fonts := map[string]Ref{}
	host := &AcroForm{doc: d}
	for p := range d.Pages() {
		if err := ctx.Err(); err != nil {
			return generated, err
		}
		arr := p.Dict().Array("Annots")
		if arr == nil {
			continue
		}
		for i := 0; i < arr.Len(); i++ {
			ad, _ := arr.Get(i).(*Dict)
			if ad == nil {
				continue
			}
			st, _ := ad.Name("Subtype")
			if st != "Popup" && ad.Int("F", 0)&4 == 0 {
				if err := ad.Put("F", Int(ad.Int("F", 0)|4)); err != nil {
					return generated, err
				}
			}
			if ap := ad.Dict("AP"); ap != nil {
				for _, k := range ap.Keys() {
					if k != "N" {
						if err := ap.Remove(k); err != nil {
							return generated, err
						}
					}
				}
			}
			if st == "Widget" || st == "Popup" || st == "Link" || ad.Dict("AP") != nil && ad.Dict("AP").Has("N") {
				continue
			}
			r, _ := rectFrom(ad.Array("Rect"))
			if r.Width() == 0 || r.Height() == 0 {
				continue
			}
			if in == nil {
				in = newInterp(d, nil, nil, newInterpConfig(nil))
			}
			s, _, ok := in.generateAppearance(p, ad, string(st), device.Rect{X0: r.Left, Y0: r.Bottom, X1: r.Right, Y1: r.Top})
			if !ok {
				continue
			}
			ref, err := host.formfillStore(s, fonts)
			if err != nil {
				return generated, err
			}
			ap := ad.Dict("AP")
			if ap == nil {
				ap = NewDict()
				ap.Set("N", ref)
				if err := ad.Put("AP", ap); err != nil {
					return generated, err
				}
			} else if err := ap.Put("N", ref); err != nil {
				return generated, err
			}
		}
	}
	if f := d.Form(); f != nil {
		if _, err := f.GenerateMissingAppearances(); err != nil {
			return generated, err
		}
	}
	for n := before; n < d.ObjectCount(); n++ {
		if o, err := d.Object(n); err == nil {
			if fd, _ := o.(*Dict); fd != nil {
				if t, _ := fd.Name("Type"); t == "Font" {
					generated[n] = true
				}
			}
		}
	}
	return generated, nil
}
