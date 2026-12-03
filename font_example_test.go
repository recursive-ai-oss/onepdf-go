package onepdf_test

import (
	"fmt"
	"os"

	"recursiveai.org/go/onepdf"
)

// A provider that lends one TrueType program to every font a document does
// not embed. The library finds glyphs by name or Unicode and scales them to
// the widths the file states.
type lendFont struct{ program []byte }

func (p lendFont) FindFont(req onepdf.FontRequest) (*onepdf.Substitute, bool) {
	if req.Standard14 == "" {
		return nil, false
	}
	return &onepdf.Substitute{Name: "lent", Data: p.program}, true
}

func ExampleRegisterFontProvider() {
	program, err := os.ReadFile("testdata/fonts/kit-tt.ttf")
	if err != nil {
		fmt.Println(err)
		return
	}
	onepdf.RegisterFontProvider(lendFont{program})
	fmt.Println("registered", len(program) > 0)
	// Output: registered true
}
