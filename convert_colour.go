package onepdf

// appearances generates the annotation appearances the conversion needs, before the colour step so the
// resource dictionaries it creates are covered too.
func (cv *converter) appearances(o pdfaConfig) error {
	d := cv.d
	generated, err := d.pdfaAnnotations(cv.ctx)
	if err != nil {
		return err
	}
	if len(generated) > 0 {
		if err := d.pdfaStdWidths(generated); err != nil {
			return err
		}
		if cv.cfg.substitute {
			if _, err := d.EmbedSubstituteFontsContext(cv.ctx, append(cv.substituteOptions(), substituteOpt(func(c *substituteConfig) { c.only = generated }))...); err != nil {
				return pdfaFontErr(err)
			}
		}
	}
	if cv.cfg.removeForb {
		return cv.dropUndrawable()
	}
	return nil
}

// colour chooses the output intent by the device colours the file uses, adds it when the file has none, and
// writes DefaultRGB or DefaultCMYK into every resource dictionary where the intent does not cover a space the
// file uses (6.2.4.3).
func (cv *converter) colour(o pdfaConfig) error {
	d := cv.d
	ck := &pdfaCheck{d: d, ctx: cv.ctx, o: o, kinds: map[string]int{}, page: -1, uses: map[string]pdfaUse{}, defaults: map[string]*pdfaDefaults{},
		seenRes: map[*Dict]bool{}, seenObj: map[int]bool{}, seenFonts: map[*Dict]bool{}, seenForm: map[int]bool{}, seenCS: map[int]bool{},
		seenICC: map[int]bool{}, fontStrings: map[*Dict][][]byte{}, fontObj: map[*Dict]int{}, seenAct: map[*Dict]bool{}, refCtx: map[int][2]string{}, full: false, collectOnly: true}
	func() {
		defer func() { recover() }()
		ck.run()
	}()
	_, hasRGB := ck.uses["RGB"]
	_, hasCMYK := ck.uses["CMYK"]
	intent := ck.intent
	if !ck.hasIntent {
		if hasCMYK && !hasRGB {
			if err := d.pdfaAddIntent(iccCMYKProfile(), 4, "CMYK (generated)"); err != nil {
				return err
			}
			intent = "CMYK"
		} else {
			if err := d.pdfaAddIntent(iccSRGBProfile(), 3, "sRGB IEC61966-2.1"); err != nil {
				return err
			}
			intent = "RGB"
		}
		cv.change(changeOutputIntentAdded, 1, "an output intent with a generated "+intent+" profile was added")
	}
	needRGB := hasRGB && intent != "RGB"
	needCMYK := hasCMYK && intent != "CMYK"
	if !needRGB && !needCMYK {
		return nil
	}
	// Resource dictionaries: those found, and a new one for each page that has none.
	var dicts []*Dict
	seen := map[*Dict]bool{}
	for r := range ck.seenRes {
		dicts = append(dicts, r)
		seen[r] = true
	}
	for p := range d.Pages() {
		if p.Resources() == nil {
			nr := NewDict()
			if err := p.Dict().Set("Resources", nr); err != nil {
				return err
			}
			if r := p.Dict().Dict("Resources"); r != nil {
				dicts = append(dicts, r)
			}
		}
	}
	// Generated appearance streams made after the scan carry resources the scan never saw: add them from the objects.
	for n := 1; n < d.ObjectCount(); n++ {
		o, err := d.Object(n)
		if err != nil {
			continue
		}
		if s, ok := o.(*Stream); ok {
			if st, _ := s.dict.Name("Subtype"); st == "Form" {
				if r := s.dict.Dict("Resources"); r != nil && !seen[r] {
					seen[r] = true
					dicts = append(dicts, r)
				}
			}
		}
	}
	var rgbRef, cmykRef Ref
	if needRGB {
		var err error
		if rgbRef, err = cv.profileRef(iccSRGBProfile(), 3); err != nil {
			return err
		}
	}
	if needCMYK {
		var err error
		if cmykRef, err = cv.profileRef(iccCMYKProfile(), 4); err != nil {
			return err
		}
	}
	n := 0
	for _, r := range dicts {
		cs := r.Dict("ColorSpace")
		if cs == nil {
			if err := r.Set("ColorSpace", NewDict()); err != nil {
				return err
			}
			cs = r.Dict("ColorSpace")
		}
		changed := false
		if needRGB && !cs.Has("DefaultRGB") {
			cs.Set("DefaultRGB", NewArray(Name("ICCBased"), rgbRef))
			changed = true
		}
		if needCMYK && !cs.Has("DefaultCMYK") {
			cs.Set("DefaultCMYK", NewArray(Name("ICCBased"), cmykRef))
			changed = true
		}
		if changed {
			n++
		}
	}
	cv.change(changeColourSpacesAdded, n, "DefaultRGB and DefaultCMYK colour spaces were added to the resource dictionaries")
	return nil
}

func (cv *converter) profileRef(profile []byte, n int) (Ref, error) {
	ps := iccProfileStream(profile, n)
	ref, err := cv.d.AddObject(ps)
	if err == nil {
		ps.primeDecoded(append([]byte(nil), profile...))
	}
	return ref, err
}

// metadata copies what only the old XMP packet said into the Info dictionary, then writes a new packet from
// it: an existing claim is never trusted (6.6.2.3, 6.6.4).
func (cv *converter) metadata(o pdfaConfig) error {
	d := cv.d
	if x := d.XMP(); x != nil && x.WellFormed {
		set := func(key, v string) error {
			if v == "" || d.Info().Has(key) {
				return nil
			}
			return d.SetInfo(key, v)
		}
		creator := ""
		if len(x.Creators) > 0 {
			creator = x.Creators[0]
		}
		for _, kv := range [][2]string{{"Title", x.Title}, {"Author", creator}, {"Subject", x.Description}, {"Keywords", x.Keywords},
			{"Creator", x.CreatorTool}, {"Producer", x.Producer}} {
			if err := set(kv[0], kv[1]); err != nil {
				return err
			}
		}
	}
	if cat := d.Catalog(); o.Language != "" && cat != nil && !cat.Has("Lang") {
		if err := cat.Set("Lang", TextString(o.Language)); err != nil {
			return err
		}
	}
	if err := d.SetXMP(d.pdfaXMP(o)); err != nil {
		return err
	}
	cv.change(changeMetadataWritten, 1, "the XMP metadata was written from the information dictionary")
	return nil
}
