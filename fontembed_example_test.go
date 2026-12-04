package onepdf_test

import (
	"bytes"
	"fmt"
	"os"

	"recursiveai.org/go/onepdf"
	"recursiveai.org/go/onepdf/text"
)

func exampleFont(name string) *onepdf.FontFile {
	data, err := os.ReadFile("testdata/embed/" + name)
	if err != nil {
		panic(err)
	}
	f, err := onepdf.OpenFontFile(data, 0)
	if err != nil {
		panic(err)
	}
	return f
}

func ExampleOpenFontFile() {
	f := exampleFont("kit-text.ttf")
	fmt.Println(f.Kind(), f.PostScriptName(), f.GlyphCount(), "glyphs")
	fmt.Println(f.EmbeddingRights(), f.AllowsSubsetting())
	gid := f.GlyphForUnicode('A')
	w, _ := f.AdvanceWidth(gid)
	fmt.Println("A is glyph", gid, "and advances", w)
	// Output:
	// TrueType KitText 70 glyphs
	// Installable true
	// A is glyph 2 and advances 600
}

func ExampleFontEmbedder() {
	doc, _ := onepdf.New()
	f := exampleFont("kit-text.ttf")
	emb, err := onepdf.NewFontEmbedder(f)
	if err != nil {
		fmt.Println(err)
		return
	}
	// Two glyphs that a shaper chose, and the text they stand for.
	a, b := f.GlyphForUnicode('A'), f.GlyphForUnicode('B')
	emb.Use(a, "A")
	emb.UseCluster([]int{b}, "B")
	fmt.Println("advance of A:", emb.Advance(a), "thousandths of an em")
	ref, err := emb.Finish(doc) // the Type 0 font; name it in a page's /Resources
	fmt.Println(err, ref.Number > 0)
	// Output:
	// advance of A: 600 thousandths of an em
	// <nil> true
}

func ExampleDocument_AddFont() {
	doc, _ := onepdf.New()
	doc.InsertBlankPage(0, 200, 100)
	font, err := doc.AddFont(exampleFont("kit-text.ttf"))
	if err != nil {
		fmt.Println(err)
		return
	}
	pc, _ := doc.BeginContent(0, onepdf.PlaceOver)
	pc.SetFont(font, 12)
	pc.DrawText("ABC", 10, 50)
	pc.Commit()

	var out bytes.Buffer
	doc.Save(&out) // the font is cut down to A, B, C and .notdef here
	back, _ := onepdf.OpenBytes(out.Bytes())
	page, _ := back.Page(0)
	pt, _ := text.Page(page)
	fmt.Println(pt.Text())
	// Output:
	// ABC
}

func ExampleDocument_FindNotdefText() {
	doc, _ := onepdf.New()
	doc.InsertBlankPage(0, 200, 100)
	font, _ := doc.AddFont(exampleFont("kit-text.ttf"))
	pc, _ := doc.BeginContent(0, onepdf.PlaceOver)
	pc.SetFont(font, 12)
	pc.DrawText("A\u65e5B", 10, 50) // the font has no glyph for U+65E5
	pc.Commit()
	var out bytes.Buffer
	doc.Save(&out)

	back, _ := onepdf.OpenBytes(out.Bytes(), onepdf.WithEditing())
	runs, _ := back.FindNotdefText()
	for _, r := range runs {
		fmt.Println(r.Source, "codes", r.Codes, "shown", r.ShownCodes, "visible", r.Visible)
	}
	// Output:
	// PageContent codes [0] shown [2 0 3] visible true
}

func ExampleDocument_RemoveNotdefText() {
	doc, _ := onepdf.New()
	doc.InsertBlankPage(0, 200, 100)
	font, _ := doc.AddFont(exampleFont("kit-text.ttf"))
	pc, _ := doc.BeginContent(0, onepdf.PlaceOver)
	pc.SetFont(font, 12)
	pc.DrawText("A\u65e5B", 10, 50)
	pc.Commit()
	var out bytes.Buffer
	doc.Save(&out)

	back, _ := onepdf.OpenBytes(out.Bytes(), onepdf.WithEditing())
	// The default scope removes only text nobody sees; this text is drawn.
	rep, _ := back.RemoveNotdefText(onepdf.WithNotdefScope(onepdf.NotdefAll))
	fmt.Println("removed", rep.GlyphsRemoved, "code in", rep.OperatorsChanged, "operator")
	runs, _ := back.FindNotdefText()
	fmt.Println("left", len(runs))
	// Output:
	// removed 1 code in 1 operator
	// left 0
}

func ExampleDocument_MatchEmbeddedFontWidths() {
	doc, _ := onepdf.New()
	doc.InsertBlankPage(0, 200, 100)
	font, _ := doc.AddFont(exampleFont("kit-text.otf")) // CFF outlines
	pc, _ := doc.BeginContent(0, onepdf.PlaceOver)
	pc.SetFont(font, 12)
	pc.DrawText("ABC", 10, 50)
	pc.Commit()
	var out bytes.Buffer
	doc.Save(&out)

	back, _ := onepdf.OpenBytes(out.Bytes(), onepdf.WithEditing())
	rep, err := back.MatchEmbeddedFontWidths()
	fmt.Println(err)
	for _, e := range rep.Entries {
		fmt.Println(e.Outcome)
	}
	// Output:
	// <nil>
	// AlreadyMatching
}

func ExampleSystemFontProvider() {
	// Installed fonts are read only when asked for: from the directories named
	// here, or with no argument from the platform's font directories and
	// those in ONEPDF_FONT_DIRS.
	p := onepdf.SystemFontProvider("testdata/embed")
	sub, ok := p.FindFont(onepdf.FontRequest{Name: exampleFont("kit-text.ttf").PostScriptName()})
	fmt.Println(ok, sub.FaceIndex)
	// Output:
	// true 0
}

func ExampleWithSystemFonts() {
	plain, _ := onepdf.OpenBytes(examplePDF())
	fmt.Println(plain.SystemFonts()) // off: output does not depend on the machine
	withSystem, _ := onepdf.OpenBytes(examplePDF(), onepdf.WithSystemFonts())
	fmt.Println(withSystem.SystemFonts())
	// Output:
	// false
	// true
}
