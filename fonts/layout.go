package fonts

import "recursiveai.org/go/onepdf/layout"

// LayoutFonts returns a font registry for the layout package with the twelve
// Liberation faces registered, the aliases Sans, Serif, Mono and Monospace,
// and Sans as the default family. The twelve Latin standard PDF fonts
// (Helvetica, Times-Roman, Courier and their bold and oblique faces; the
// families Helvetica, Times and Courier with the aliases Arial, Times New
// Roman and Courier New) are selectable by name too: text in them is
// unshaped (no kerning, no ligatures, no fallback), measured with the
// metric-compatible Liberation face, and shown with the PDF standard font
// instead of an embedded subset. Symbol and ZapfDingbats are not included. Text set in them is shaped and embedded as
// a subset of the glyphs used, so a document needs no other setup. Add faces
// of your own to the result for other scripts and name them in Fallback.
func LayoutFonts() *layout.Fonts {
	r := layout.NewFonts()
	for _, f := range faceList {
		if len(f.Family) < 10 || f.Family[:10] != "Liberation" {
			continue
		}
		w := 400
		if f.Bold {
			w = 700
		}
		// The faces are the package's own, so a parse failure cannot happen.
		_, _ = r.Add(f.Data(), layout.FontSpec{Family: f.Family, Weight: w, Italic: f.Italic})
	}
	addStandardFaces(r)
	r.AddAlias("Sans", "Liberation Sans")
	r.AddAlias("Serif", "Liberation Serif")
	r.AddAlias("Mono", "Liberation Mono")
	r.AddAlias("Monospace", "Liberation Mono")
	r.Default = "Sans"
	return r
}

// addStandardFaces registers the standard fonts, measured by the Liberation
// face of the same shape.
func addStandardFaces(r *layout.Fonts) {
	groups := []struct {
		family, liberation string
		names              [4]string // regular, bold, italic, bold italic
	}{
		{"Helvetica", "Liberation Sans", [4]string{"Helvetica", "Helvetica-Bold", "Helvetica-Oblique", "Helvetica-BoldOblique"}},
		{"Times", "Liberation Serif", [4]string{"Times-Roman", "Times-Bold", "Times-Italic", "Times-BoldItalic"}},
		{"Courier", "Liberation Mono", [4]string{"Courier", "Courier-Bold", "Courier-Oblique", "Courier-BoldOblique"}},
	}
	for _, g := range groups {
		for i, name := range g.names {
			weight, italic := 400+300*(i&1), i >= 2
			var measure *layout.FontFace
			for _, f := range r.Faces() {
				if f.Standard == "" && f.Family == g.liberation && f.Weight == weight && f.Italic == italic {
					measure = f
					break
				}
			}
			if measure == nil {
				continue
			}
			r.AddStandard(g.family, name, measure)
			r.AddStandard(name, name, measure)
		}
	}
	r.AddAlias("Arial", "Helvetica")
	r.AddAlias("Times New Roman", "Times")
	r.AddAlias("Courier New", "Courier")
}
