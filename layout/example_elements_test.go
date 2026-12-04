package layout_test

import (
	"bytes"
	"fmt"
	"log"
	"strings"

	"recursiveai.org/go/onepdf"
	"recursiveai.org/go/onepdf/layout"
	"recursiveai.org/go/onepdf/pdfua"
	"recursiveai.org/go/onepdf/tag"
)

// traceCanvas prints what is drawn: text, rectangles, links and structure.
type traceCanvas struct{ layout.CanvasBase }

func (traceCanvas) GlyphRun(r *layout.GlyphRun) {
	fmt.Printf("  text %q x=%.0f y=%.0f\n", r.Text, r.Glyphs[0].X, r.Y)
}
func (traceCanvas) FillRect(r layout.Frame, c layout.Color) {
	fmt.Printf("  fill x=%.0f y=%.0f w=%.0f h=%.0f\n", r.X, r.Y, r.W, r.H)
}
func (traceCanvas) Link(r layout.Frame, l layout.Link) {
	fmt.Printf("  link %q x=%.0f y=%.0f w=%.0f h=%.0f\n", l.URI, r.X, r.Y, r.W, r.H)
}
func (traceCanvas) Bookmark(title string, level int, x, y float64) {
	fmt.Printf("  bookmark %q level %d\n", title, level)
}
func (traceCanvas) BeginTag(t *layout.Tag)              { fmt.Printf("  begin %v\n", t.Role) }
func (traceCanvas) EndTag()                             { fmt.Println("  end") }
func (traceCanvas) BeginArtifact(k layout.ArtifactKind) { fmt.Printf("  begin artifact %d\n", k) }
func (traceCanvas) EndArtifact()                        { fmt.Println("  end artifact") }

// show lays out a 100 x 100 point page holding content with 10 point margins
// and traces what is drawn on it.
func show(content layout.Element) {
	doc := &layout.Document{
		Fonts:        loadFonts(),
		DefaultStyle: layout.TextStyle{Size: 10, LineHeight: 1},
		Sections:     []*layout.Section{{Size: layout.Size{W: 100, H: 100}, Margin: layout.All(10), Content: content}},
	}
	run := doc.Begin()
	for page, err := range run.Pages() {
		if err != nil {
			log.Fatal(err)
		}
		fmt.Printf("page %d\n", page.Info.Index+1)
		page.Draw(traceCanvas{}, run.Total(), 0)
	}
}

func demoDocument() *layout.Document {
	return &layout.Document{
		Fonts:        loadFonts(),
		DefaultStyle: layout.TextStyle{Size: 10, LineHeight: 1},
		Sections: []*layout.Section{{
			Size:   layout.A5,
			Margin: layout.All(20),
			Content: &layout.Column{Items: []layout.Element{
				layout.Heading{Level: 1, Child: layout.Text("Report")},
				layout.Text("Hello, layout."),
			}},
		}},
	}
}

// WritePDF is the short way to a file: it streams a tagged PDF.
func ExampleDocument_WritePDF() {
	var buf bytes.Buffer
	if _, err := demoDocument().WritePDF(&buf, layout.WithTitle("Report"), layout.WithLanguage("en")); err != nil {
		log.Fatal(err)
	}
	doc, err := onepdf.OpenBytes(buf.Bytes())
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(strings.HasPrefix(buf.String(), "%PDF-"), doc.PageCount())
	// Output: true 1
}

// PDF returns the file as an editable document. With WithSaveOptions and the
// pdfua package the save is a PDF/UA-1 conformance save; the same route takes
// pdfa.WithPDFA from the pdfa package or onepdf.WithEncryption.
func ExampleDocument_PDF() {
	doc, _, err := demoDocument().PDF(layout.WithTitle("Report"), layout.WithLanguage("en"))
	if err != nil {
		log.Fatal(err)
	}
	var out bytes.Buffer
	err = doc.Save(&out, pdfua.WithPDFUA())
	fmt.Println(doc.PageCount(), err == nil)
	// Output: 1 true
}

func ExampleDocument_AppendToDocument() {
	target, err := onepdf.New()
	if err != nil {
		log.Fatal(err)
	}
	if _, err := demoDocument().AppendToDocument(target); err != nil {
		log.Fatal(err)
	}
	fmt.Println(target.PageCount())
	// Output: 1
}

func ExampleWithSaveOptions() {
	var buf bytes.Buffer
	_, err := demoDocument().WritePDF(&buf, layout.WithTitle("Report"), layout.WithLanguage("en"),
		layout.WithSaveOptions(onepdf.WithEncryption(onepdf.CipherAES256, "user", "owner")))
	if err != nil {
		log.Fatal(err)
	}
	_, err = onepdf.OpenBytes(buf.Bytes())
	fmt.Println(err != nil) // a password is needed
	// Output: true
}

func ExampleBox() {
	bg := layout.Color{R: 240, G: 240, B: 240}
	show(&layout.Box{Padding: layout.All(4), Background: &bg, Child: layout.Text("boxed")})
	// Output:
	// page 1
	//   begin artifact 0
	//   fill x=10 y=10 w=80 h=18
	//   end artifact
	//   begin P
	//   text "boxed" x=14 y=22
	//   end
}

func ExampleHeading() {
	show(layout.Heading{Level: 2, Child: layout.Text("Title")})
	// Output:
	// page 1
	//   begin H2
	//   bookmark "Title" level 2
	//   text "Title" x=10 y=18
	//   end
}

func ExampleList() {
	show(&layout.List{Numbered: true, Items: []layout.ListItem{
		{Content: layout.Text("one")},
		{Content: layout.Text("two")},
	}})
	// Output:
	// page 1
	//   begin L
	//   begin LI
	//   begin Lbl
	//   text "1." x=10 y=18
	//   end
	//   begin LBody
	//   begin P
	//   text "one" x=28 y=18
	//   end
	//   end
	//   end
	//   begin LI
	//   begin Lbl
	//   text "2." x=10 y=28
	//   end
	//   begin LBody
	//   begin P
	//   text "two" x=28 y=28
	//   end
	//   end
	//   end
	//   end
}

func ExampleRow() {
	show(&layout.Row{Spacing: 10, Items: []layout.RowItem{
		{Element: layout.Text("left"), Kind: layout.WidthAuto},
		{Element: layout.Text("right"), Kind: layout.WidthRelative},
	}})
	// Output:
	// page 1
	//   begin P
	//   text "left" x=10 y=18
	//   end
	//   begin P
	//   text "right" x=44 y=18
	//   end
}

func ExampleLinked() {
	show(layout.Linked{Link: layout.Link{URI: "https://example.com/"}, Child: layout.Text("site")})
	// Output:
	// page 1
	//   begin Link
	//   link "https://example.com/" x=10 y=10 w=80 h=10
	//   text "site" x=10 y=18
	//   end
}

func ExampleBookmark() {
	show(&layout.Bookmark{Title: "Chapter", Level: 1, Child: layout.Text("text")})
	// Output:
	// page 1
	//   bookmark "Chapter" level 1
	//   begin P
	//   text "text" x=10 y=18
	//   end
}

func ExampleTagged() {
	show(layout.Tagged{Role: tag.Figure, Alt: "a chart", Child: layout.Spacer{W: 20, H: 10}})
	// Output:
	// page 1
}

func ExampleGroup() {
	show(layout.Group{Role: tag.Sect, Child: layout.Text("inside")})
	// Output:
	// page 1
	//   begin Sect
	//   begin P
	//   text "inside" x=10 y=18
	//   end
	//   end
}

func ExampleArtifact() {
	show(layout.Artifact{Kind: layout.ArtifactBackground, Child: layout.Text("watermark")})
	// Output:
	// page 1
	//   begin artifact 2
	//   text "watermark" x=10 y=18
	//   end artifact
}

func ExampleSpacer() {
	show(&layout.Column{Items: []layout.Element{layout.Text("a"), layout.Spacer{H: 20}, layout.Text("b")}})
	// Output:
	// page 1
	//   begin P
	//   text "a" x=10 y=18
	//   end
	//   begin P
	//   text "b" x=10 y=48
	//   end
}

func ExampleRotate() {
	show(layout.Rotate{Degrees: 90, Child: layout.Text("up")})
	// Output:
	// page 1
	//   begin P
	//   text "up" x=0 y=8
	//   end
}

func ExampleKeepTogether() {
	show(&layout.Column{Items: []layout.Element{layout.Spacer{H: 60}, layout.KeepTogether{Child: &layout.Column{Items: []layout.Element{layout.Text("a"), layout.Text("b"), layout.Text("c"), layout.Text("d")}}}}})
	// Output:
	// page 1
	// page 2
	//   begin P
	//   text "a" x=10 y=18
	//   end
	//   begin P
	//   text "b" x=10 y=28
	//   end
	//   begin P
	//   text "c" x=10 y=38
	//   end
	//   begin P
	//   text "d" x=10 y=48
	//   end
}

func ExamplePrintBleed() {
	p := layout.PrintBleed(9, 18)
	fmt.Println(p.Bleed.Left, p.Slug.Left)
	// Output:
	// 9 18
}

func ExampleLayers() {
	bg := layout.Color{R: 200, G: 200, B: 255}
	show(&layout.Layers{Primary: 1, Items: []layout.Element{
		&layout.Box{Background: &bg, Height: 8, Child: layout.Spacer{}},
		layout.Text("on top"),
	}})
	// Output:
	// page 1
	//   begin artifact 0
	//   fill x=10 y=10 w=80 h=8
	//   end artifact
	//   begin P
	//   text "on top" x=10 y=18
	//   end
}

func ExampleLanguage() {
	show(layout.Language{Tag: "fr", Child: layout.Text("bonjour")})
	// Output:
	// page 1
	//   begin P
	//   text "bonjour" x=10 y=18
	//   end
}

func ExampleShowIf() {
	doc := &layout.Document{
		Fonts:        loadFonts(),
		DefaultStyle: layout.TextStyle{Size: 10, LineHeight: 1},
		Sections: []*layout.Section{{
			Size: layout.Size{W: 100, H: 40}, Margin: layout.All(10),
			Header:  layout.ShowIf{Cond: func(p layout.PageInfo) bool { return p.Index > 0 }, Child: layout.Text("continued")},
			Content: &layout.Column{Items: []layout.Element{layout.Text("a"), layout.Text("b"), layout.Text("c")}},
		}},
	}
	run := doc.Begin()
	for page, err := range run.Pages() {
		if err != nil {
			log.Fatal(err)
		}
		fmt.Printf("page %d\n", page.Info.Index+1)
		page.Draw(traceCanvas{}, run.Total(), 0)
	}
	// Output:
	// page 1
	//   begin P
	//   text "a" x=10 y=18
	//   end
	//   begin P
	//   text "b" x=10 y=28
	//   end
	// page 2
	//   begin artifact 1
	//   text "continued" x=10 y=18
	//   end artifact
	//   begin P
	//   text "c" x=10 y=28
	//   end
}

func ExampleScale() {
	show(layout.Scale{SX: 2, SY: 2, Child: layout.Text("big")})
	// Output:
	// page 1
	//   begin P
	//   text "big" x=0 y=8
	//   end
}

func ExampleTranslate() {
	show(layout.Translate{DX: 5, DY: 5, Child: layout.Text("moved")})
	// Output:
	// page 1
	//   begin P
	//   text "moved" x=15 y=23
	//   end
}

// countCanvas counts the rectangles filled, which is what a barcode's dark
// modules and bars are drawn as.
type countCanvas struct {
	layout.CanvasBase
	n int
}

func (c *countCanvas) FillRect(layout.Frame, layout.Color) { c.n++ }

func ExampleBarcode() {
	doc := &layout.Document{
		Fonts:    loadFonts(),
		Sections: []*layout.Section{{Size: layout.Size{W: 100, H: 100}, Margin: layout.All(10), Content: &layout.Barcode{Symbology: layout.QRCode, Value: "https://example.com/", ModuleSize: 1}}},
	}
	run := doc.Begin()
	for page, err := range run.Pages() {
		if err != nil {
			log.Fatal(err)
		}
		c := &countCanvas{}
		page.Draw(c, run.Total(), 0)
		fmt.Println(c.n > 0)
	}
	// Output: true
}

func ExampleSVG() {
	img, err := layout.ParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" width="20" height="10"><rect width="20" height="10" fill="#336699"/></svg>`), nil)
	if err != nil {
		log.Fatal(err)
	}
	show(&layout.SVG{Image: img, Decorative: true})
	// Output:
	// page 1
	//   begin artifact 0
	//   end artifact
}

func ExampleDrawing() {
	show(&layout.Drawing{Width: 30, Height: 12, Decorative: true, Paint: func(c layout.Canvas, r layout.Frame) {
		c.FillRect(r, layout.Black)
	}})
	// Output:
	// page 1
	//   begin artifact 0
	//   fill x=10 y=10 w=30 h=12
	//   end artifact
}

func ExampleImage() {
	// A 2 x 2 pixel RGB picture at 72 dpi is 2 x 2 points.
	pic := layout.RasterImage{Width: 2, Height: 2, Color: onepdf.ImageRGB, Samples: make([]byte, 12)}
	im, err := layout.NewImage(pic, 72)
	if err != nil {
		log.Fatal(err)
	}
	im.Decorative = true
	fmt.Println(im.Width, im.Height)
	// Output: 2 2
}
