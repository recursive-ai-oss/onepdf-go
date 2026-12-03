package onepdf

// PrintScaling is the print dialog's page scaling preference (ISO 32000-2 Table 147, /PrintScaling).
// The zero value means "not set".
type PrintScaling uint8

// The print scaling values.
const (
	// PrintScalingAppDefault is /AppDefault: the viewer's own scaling.
	PrintScalingAppDefault PrintScaling = iota + 1
	// PrintScalingNone is /None: print at the page's size.
	PrintScalingNone
)

// String returns the value's PDF name without the slash ("AppDefault" or "None"), or "" for the zero value.
func (s PrintScaling) String() string {
	switch s {
	case PrintScalingAppDefault:
		return "AppDefault"
	case PrintScalingNone:
		return "None"
	}
	return ""
}

// ParsePrintScaling reads "AppDefault" or "None"; anything else is ErrArgument.
func ParsePrintScaling(name string) (PrintScaling, error) {
	for _, s := range [...]PrintScaling{PrintScalingAppDefault, PrintScalingNone} {
		if s.String() == name {
			return s, nil
		}
	}
	return 0, argErr("unknown PrintScaling %q", name)
}

// Duplex is the print dialog's duplex preference (ISO 32000-2 Table 147, /Duplex). The zero value means "not set".
type Duplex uint8

// The duplex values.
const (
	// DuplexSimplex is /Simplex: single-sided.
	DuplexSimplex Duplex = iota + 1
	// DuplexFlipShortEdge is /DuplexFlipShortEdge: double-sided, flipped on the short edge.
	DuplexFlipShortEdge
	// DuplexFlipLongEdge is /DuplexFlipLongEdge: double-sided, flipped on the long edge.
	DuplexFlipLongEdge
)

// String returns the value's PDF name without the slash, or "" for the zero value.
func (x Duplex) String() string {
	switch x {
	case DuplexSimplex:
		return "Simplex"
	case DuplexFlipShortEdge:
		return "DuplexFlipShortEdge"
	case DuplexFlipLongEdge:
		return "DuplexFlipLongEdge"
	}
	return ""
}

// ParseDuplex reads "Simplex", "DuplexFlipShortEdge" or "DuplexFlipLongEdge"; anything else is ErrArgument.
func ParseDuplex(name string) (Duplex, error) {
	for _, x := range [...]Duplex{DuplexSimplex, DuplexFlipShortEdge, DuplexFlipLongEdge} {
		if x.String() == name {
			return x, nil
		}
	}
	return 0, argErr("unknown Duplex %q", name)
}

// SetViewerPreferences writes the preferences v sets into the catalog's /ViewerPreferences, creating it
// when needed. Only entries that are Valid (and PrintPageRange when not nil) are written; entries the
// dictionary already has, including ones this type does not model, stay as they are.
//
// NumCopies must be at least 1; PrintScaling and Duplex must be one of their constants; the page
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
	if s := v.PrintScaling; s.Valid && s.Value.String() == "" {
		return argErr("unknown PrintScaling %d", s.Value)
	}
	if s := v.Duplex; s.Valid && s.Value.String() == "" {
		return argErr("unknown Duplex %d", s.Value)
	}
	for _, b := range [...]Opt[PageBox]{v.ViewArea, v.ViewClip, v.PrintArea, v.PrintClip} {
		if b.Valid && !knownBox(b.Value) {
			return argErr("unknown page box %q", string(b.Value))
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
		if err := cat.Set("ViewerPreferences", NewDict()); err != nil {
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
			if err := vp.Set(e.key, Bool(e.v.Value)); err != nil {
				return err
			}
		}
	}
	if v.PrintScaling.Valid {
		if err := vp.Set("PrintScaling", Name(v.PrintScaling.Value.String())); err != nil {
			return err
		}
	}
	if v.Duplex.Valid {
		if err := vp.Set("Duplex", Name(v.Duplex.Value.String())); err != nil {
			return err
		}
	}
	if v.NumCopies.Valid {
		if err := vp.Set("NumCopies", Int(v.NumCopies.Value)); err != nil {
			return err
		}
	}
	if v.PrintPageRange != nil {
		a := NewArray()
		for _, r := range v.PrintPageRange {
			a.push(Int(r[0]))
			a.push(Int(r[1]))
		}
		if err := vp.Set("PrintPageRange", a); err != nil {
			return err
		}
	}
	for _, e := range [...]struct {
		key string
		v   Opt[PageBox]
	}{{"ViewArea", v.ViewArea}, {"ViewClip", v.ViewClip}, {"PrintArea", v.PrintArea}, {"PrintClip", v.PrintClip}} {
		if e.v.Valid {
			if err := vp.Set(e.key, Name(e.v.Value.String())); err != nil {
				return err
			}
		}
	}
	return nil
}

// SetPrintPreferences sets the print scaling, duplex mode and number of copies in one call, leaving
// out what is the zero value. It is SetViewerPreferences with those three entries.
func (d *Document) SetPrintPreferences(scaling PrintScaling, duplex Duplex, copies int) error {
	var v ViewerPreferences
	if scaling != 0 {
		v.PrintScaling = Opt[PrintScaling]{scaling, true}
	}
	if duplex != 0 {
		v.Duplex = Opt[Duplex]{duplex, true}
	}
	if copies != 0 {
		v.NumCopies = Opt[int]{copies, true}
	}
	return d.SetViewerPreferences(v)
}
