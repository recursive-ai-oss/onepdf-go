package fonts_test

import (
	"fmt"

	"recursiveai.org/go/onepdf"
	"recursiveai.org/go/onepdf/fonts"
)

func ExampleRegister() {
	fonts.Register() // once, at startup
	fmt.Println(onepdf.DefaultFontProvider() != nil)
	// Output: true
}

func ExampleProvider() {
	sub, ok := fonts.Provider().FindFont(onepdf.FontRequest{Name: "Arial-BoldMT"})
	fmt.Println(ok, sub.Name)
	_, ok = fonts.Provider().FindFont(onepdf.FontRequest{Name: "Verdana"}) // no metric-compatible face
	fmt.Println(ok)
	// Output:
	// true LiberationSans-Bold
	// false
}

func ExampleProvider_embedSubstituteFonts() {
	// A font the file does not embed gets a subset of Liberation Sans, with the
	// widths the file states.
	doc, err := onepdf.OpenBytes(buildPDF([]string{"/Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding"}), onepdf.WithEditing())
	if err != nil {
		fmt.Println(err)
		return
	}
	rep, err := doc.EmbedSubstituteFonts(onepdf.WithSubstituteProvider(fonts.Provider()))
	fmt.Println(err, rep.EmbeddedCount, rep.Entries[0].Outcome == onepdf.SubstituteEmbedded, rep.Entries[0].Substitute)
	// Output: <nil> 1 true LiberationSans-Regular
}
