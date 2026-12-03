package onepdf

// Names of the values ViewerPreferences takes (ISO 32000-2 Table 147).
const (
	PrintScalingNone       = "None"
	PrintScalingAppDefault = "AppDefault"
	DuplexSimplex          = "Simplex"
	DuplexFlipShortEdge    = "DuplexFlipShortEdge"
	DuplexFlipLongEdge     = "DuplexFlipLongEdge"
)

// SetViewerPreferences writes the preferences v sets into the catalog's /ViewerPreferences, creating it
// when needed. Only entries that are Valid (and PrintPageRange when not nil) are written; entries the
// dictionary already has, including ones this type does not model, stay as they are.
//
// NumCopies must be at least 1; PrintScaling and Duplex must be one of the constants above; the page
// ranges are one-based and inclusive as stored, ascending, not overlapping and within the page count.
// Anything else is ErrArgument and nothing changes. v.Dict is ignored. The document must be opened with
// WithEditing.
func (d *Document) SetViewerPreferences(v ViewerPreferences) error {
	if err := d.editCheck(d.newest); err != nil {
		return err
	}
	if v.NumCopies.Valid && v.NumCopies.Value < 1 {
		return argErr("NumCopies must be at least 1, got %d", v.NumCopies.Value)
	}
	if s := v.PrintScaling; s.Valid && s.Value != PrintScalingNone && s.Value != PrintScalingAppDefault {
		return argErr("unknown PrintScaling %q", s.Value)
	}
	if s := v.Duplex; s.Valid && s.Value != DuplexSimplex && s.Value != DuplexFlipShortEdge && s.Value != DuplexFlipLongEdge {
		return argErr("unknown Duplex %q", s.Value)
	}
	for _, b := range [...]Opt[PageBox]{v.ViewArea, v.ViewClip, v.PrintArea, v.PrintClip} {
		if b.Valid && (b.Value < CropBox || b.Value > ArtBox) {
			return argErr("unknown page box %d", int(b.Value))
		}
	}
	if v.PrintPageRange != nil {
		n := d.PageCount()
		prev := 0
		for _, r := range v.PrintPageRange {
			if r[0] < 1 || r[1] < r[0] || r[1] > n {
				return argErr("print page range %d-%d is empty or outside the %d pages", r[0], r[1], n)
			}
			if r[0] <= prev {
				return argErr("print page ranges must ascend and not overlap")
			}
			prev = r[1]
		}
	}
	cat := d.Catalog()
	vp := cat.Dict("ViewerPreferences")
	if vp == nil {
		if err := cat.Put("ViewerPreferences", NewDict()); err != nil {
			return err
		}
		vp = cat.Dict("ViewerPreferences")
	}
	for _, e := range [...]struct {
		key string
		v   Opt[bool]
	}{{"HideToolbar", v.HideToolbar}, {"HideMenubar", v.HideMenubar}, {"HideWindowUI", v.HideWindowUI},
		{"FitWindow", v.FitWindow}, {"CenterWindow", v.CenterWindow}, {"DisplayDocTitle", v.DisplayDocTitle},
		{"PickTrayByPDFSize", v.PickTrayByPDFSize}} {
		if e.v.Valid {
			if err := vp.Put(e.key, Bool(e.v.Value)); err != nil {
				return err
			}
		}
	}
	if v.PrintScaling.Valid {
		if err := vp.Put("PrintScaling", Name(v.PrintScaling.Value)); err != nil {
			return err
		}
	}
	if v.Duplex.Valid {
		if err := vp.Put("Duplex", Name(v.Duplex.Value)); err != nil {
			return err
		}
	}
	if v.NumCopies.Valid {
		if err := vp.Put("NumCopies", Int(v.NumCopies.Value)); err != nil {
			return err
		}
	}
	if v.PrintPageRange != nil {
		a := NewArray()
		for _, r := range v.PrintPageRange {
			a.Append(Int(r[0]))
			a.Append(Int(r[1]))
		}
		if err := vp.Put("PrintPageRange", a); err != nil {
			return err
		}
	}
	for _, e := range [...]struct {
		key string
		v   Opt[PageBox]
	}{{"ViewArea", v.ViewArea}, {"ViewClip", v.ViewClip}, {"PrintArea", v.PrintArea}, {"PrintClip", v.PrintClip}} {
		if e.v.Valid {
			if err := vp.Put(e.key, Name(e.v.Value.String())); err != nil {
				return err
			}
		}
	}
	return nil
}

// SetPrintPreferences sets the print scaling, duplex mode and number of copies in one call, leaving
// out what is empty or zero. It is SetViewerPreferences with those three entries.
func (d *Document) SetPrintPreferences(scaling, duplex string, copies int) error {
	var v ViewerPreferences
	if scaling != "" {
		v.PrintScaling = Opt[string]{scaling, true}
	}
	if duplex != "" {
		v.Duplex = Opt[string]{duplex, true}
	}
	if copies != 0 {
		v.NumCopies = Opt[int]{copies, true}
	}
	return d.SetViewerPreferences(v)
}
