package onepdf

// ViewerPreferences are the catalog's /ViewerPreferences (ISO 32000-2 12.2,
// Table 147) as data. A preference the file does not set, or sets with the
// wrong type or an unknown name, is not Valid.
type ViewerPreferences struct {
	HideToolbar, HideMenubar, HideWindowUI, FitWindow, CenterWindow, DisplayDocTitle Opt[bool]
	// PickTrayByPDFSize is /PickTrayByPDFSize.
	PickTrayByPDFSize Opt[bool]
	// PrintScaling is "AppDefault" or "None".
	PrintScaling Opt[string]
	// Duplex is "Simplex", "DuplexFlipShortEdge" or "DuplexFlipLongEdge".
	Duplex Opt[string]
	// NumCopies is /NumCopies.
	NumCopies Opt[int]
	// PrintPageRange is /PrintPageRange as first and last page pairs, one-based as stored;
	// nil when absent or when the array has an odd length.
	PrintPageRange [][2]int
	// ViewArea, ViewClip, PrintArea and PrintClip name a page box.
	ViewArea, ViewClip, PrintArea, PrintClip Opt[PageBox]
	// Dict is the whole dictionary, unknown entries included.
	Dict *Dict
}

// ViewerPreferences returns the catalog's viewer preferences, or nil when it has none.
func (d *Document) ViewerPreferences() *ViewerPreferences {
	vp := d.Catalog().Dict("ViewerPreferences")
	if vp == nil {
		return nil
	}
	b := func(k string) Opt[bool] {
		if v, ok := vp.Get(k).(Bool); ok {
			return Opt[bool]{bool(v), true}
		}
		return Opt[bool]{}
	}
	enum := func(k string, allowed ...string) Opt[string] {
		if n, ok := vp.Name(k); ok {
			for _, a := range allowed {
				if string(n) == a {
					return Opt[string]{a, true}
				}
			}
		}
		return Opt[string]{}
	}
	box := func(k string) Opt[PageBox] {
		if n, ok := vp.Name(k); ok {
			for _, pb := range [...]PageBox{MediaBox, CropBox, BleedBox, TrimBox, ArtBox} {
				if string(n) == pb.String() {
					return Opt[PageBox]{pb, true}
				}
			}
		}
		return Opt[PageBox]{}
	}
	v := &ViewerPreferences{
		HideToolbar: b("HideToolbar"), HideMenubar: b("HideMenubar"), HideWindowUI: b("HideWindowUI"),
		FitWindow: b("FitWindow"), CenterWindow: b("CenterWindow"), DisplayDocTitle: b("DisplayDocTitle"),
		PickTrayByPDFSize: b("PickTrayByPDFSize"),
		PrintScaling:      enum("PrintScaling", "AppDefault", "None"),
		Duplex:            enum("Duplex", "Simplex", "DuplexFlipShortEdge", "DuplexFlipLongEdge"),
		ViewArea:          box("ViewArea"), ViewClip: box("ViewClip"), PrintArea: box("PrintArea"), PrintClip: box("PrintClip"),
		Dict: vp,
	}
	if n, ok := vp.Get("NumCopies").(Int); ok && n >= 1 && n <= 1<<31-1 {
		v.NumCopies = Opt[int]{int(n), true}
	}
	if a := vp.Array("PrintPageRange"); a != nil && a.Len()%2 == 0 && a.Len() > 0 && a.Len() <= 1<<16 {
		for i := 0; i < a.Len(); i += 2 {
			v.PrintPageRange = append(v.PrintPageRange, [2]int{int(a.Int(i, 0)), int(a.Int(i+1, 0))})
		}
	}
	return v
}
