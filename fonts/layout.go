package fonts

import "recursiveai.org/go/onepdf/layout"

// LayoutFonts returns a font registry for the layout package with the twelve
// Liberation faces registered, the aliases Sans, Serif, Mono and Monospace,
// and Sans as the default family. Text set in them is shaped and embedded as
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
	r.AddAlias("Sans", "Liberation Sans")
	r.AddAlias("Serif", "Liberation Serif")
	r.AddAlias("Mono", "Liberation Mono")
	r.AddAlias("Monospace", "Liberation Mono")
	r.Default = "Sans"
	return r
}
