package onepdf_test

import (
	"bytes"
	"fmt"
	"image"
	"image/png"

	"recursiveai.org/go/onepdf"
	"recursiveai.org/go/onepdf/device"
)

func ExampleDocument_BeginContent() {
	doc, _ := onepdf.New()
	doc.InsertBlankPage(0, 200, 100)
	font, _ := doc.AddStandardFont(onepdf.FontCourier)

	pc, _ := doc.BeginContent(0, onepdf.PlaceOver)
	pc.SetFillRGB(0.1, 0.1, 0.5)
	pc.Rectangle(10, 10, 180, 2)
	pc.Fill(device.NonZero)
	pc.SetFillGray(0)
	pc.SetFont(font, 12)
	pc.DrawText("Hello", 10, 50)
	if err := pc.Commit(); err != nil { // nothing reaches the page before this
		fmt.Println(err)
		return
	}

	page, _ := doc.Page(0)
	content, _ := page.Contents()[0].Decode()
	fmt.Printf("%s", content)
	// Output:
	// 0.1 0.1 0.5 rg
	// 10 10 180 2 re
	// f
	// 0 g
	// /OpF1 12 Tf
	// BT
	// 1 0 0 1 10 50 Tm
	// (Hello) Tj
	// ET
}

func ExampleContentBuilder_DrawTextBox() {
	doc, _ := onepdf.New()
	doc.InsertBlankPage(0, 200, 200)
	font, _ := doc.AddStandardFont(onepdf.FontCourier)
	pc, _ := doc.BeginContent(0, onepdf.PlaceOver)
	pc.SetFont(font, 10)
	// The box is 60 points wide and 40 high: three lines of 1.2 times the font size fit.
	rest := pc.DrawTextBox("aaaa bbbb cccc dddd eeee ffff gggg hhhh", 10, 110, 60, 40, onepdf.AlignLeft, 1.2)
	pc.Commit()
	fmt.Printf("did not fit: %q\n", rest)
	// Output:
	// did not fit: "gggg hhhh"
}

func ExampleContentBuilder_WrapText() {
	doc, _ := onepdf.New()
	doc.InsertBlankPage(0, 200, 200)
	font, _ := doc.AddStandardFont(onepdf.FontCourier)
	pc, _ := doc.BeginContent(0, onepdf.PlaceOver)
	pc.SetFont(font, 10) // Courier is 6 points a character at size 10
	fmt.Printf("%q\n", pc.WrapText("aaaa bbbb cccc dd", 60))
	fmt.Printf("%q\n", pc.WrapText("abcdefghijklmnop", 60))
	pc.Close()
	// Output:
	// ["aaaa bbbb" "cccc dd"]
	// ["abcdefghij" "klmnop"]
}

func ExampleDocument_AddTextStamp() {
	doc, _ := onepdf.New()
	doc.InsertBlankPage(0, 200, 100)
	doc.InsertBlankPage(1, 200, 100)
	font, _ := doc.AddStandardFont(onepdf.FontHelveticaBold)
	// One shared form, placed on every page, centred, tilted and see-through.
	err := doc.AddTextStamp("DRAFT", font, 48, onepdf.WithStampOpacity(0.25), onepdf.WithStampRotation(45), onepdf.WithStampColor(1, 0, 0))
	fmt.Println("stamped:", err == nil)
	// Output:
	// stamped: true
}

func ExampleNewAxialGradient() {
	doc, _ := onepdf.New()
	doc.InsertBlankPage(0, 200, 100)
	red, blue := onepdf.RGBColor(1, 0, 0), onepdf.RGBColor(0, 0, 1)
	g, err := onepdf.NewAxialGradient(0, 0, 200, 0, []onepdf.GradientStop{{Position: 0, Color: red}, {Position: 1, Color: blue}})
	if err != nil {
		fmt.Println(err)
		return
	}
	pc, _ := doc.BeginContent(0, onepdf.PlaceOver)
	pc.FillRectangle(0, 0, 200, 100, g)
	fmt.Println(pc.Commit())
	// A gradient with decreasing stops is refused.
	_, err = onepdf.NewAxialGradient(0, 0, 1, 0, []onepdf.GradientStop{{Position: 0.8, Color: red}, {Position: 0.2, Color: blue}})
	fmt.Println(err)
	// Output:
	// <nil>
	// onepdf: invalid argument: stop 1: positions must not decrease
}

func ExampleDocument_AddPNGImage() {
	var pngData bytes.Buffer
	png.Encode(&pngData, image.NewNRGBA(image.Rect(0, 0, 5, 4)))

	doc, _ := onepdf.New()
	doc.InsertBlankPage(0, 200, 100)
	img, err := doc.AddPNGImage(pngData.Bytes())
	if err != nil {
		fmt.Println(err)
		return
	}
	pc, _ := doc.BeginContent(0, onepdf.PlaceOver)
	pc.DrawImage(img, 10, 10, 50, 40)
	pc.Commit()
	fmt.Println(img.Width(), img.Height(), img.HasAlpha())
	// Output:
	// 5 4 true
}

func ExampleNewDocumentWriter() {
	var out bytes.Buffer
	w := onepdf.NewDocumentWriter(&out, onepdf.WithDocumentID(bytes.Repeat([]byte{1}, 16)))
	font, _ := w.AddStandardFont(onepdf.FontTimesRoman)
	for i := 0; i < 3; i++ {
		page, _ := w.BeginPage(612, 792, 0)
		page.SetFont(font, 12)
		page.DrawText(fmt.Sprintf("Page %d", i+1), 72, 720)
		page.Commit() // the page is written now
		if i == 0 {
			w.AddBookmark("Start", 0, 0, 0)
		}
	}
	if err := w.Finish(); err != nil {
		fmt.Println(err)
		return
	}
	doc, _ := onepdf.OpenBytes(out.Bytes())
	fmt.Println(doc.PageCount(), "pages,", len(doc.Outline()), "bookmark")
	// Output:
	// 3 pages, 1 bookmark
}

func ExampleDocumentWriter_BeginPrintPage() {
	var out bytes.Buffer
	w := onepdf.NewDocumentWriter(&out)
	// A 100 x 60 trim size with a 5 point bleed and room for crop marks in the slug.
	page, err := w.BeginPrintPage(100, 60, onepdf.PrintSetup{
		Bleed: onepdf.UniformMargins(5),
		Slug:  onepdf.UniformMargins(20),
		Marks: &onepdf.PrinterMarks{Crop: true},
	})
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(page.Width(), page.Height())
	page.Commit()
	w.Finish()
	// Output:
	// 150 110
}
