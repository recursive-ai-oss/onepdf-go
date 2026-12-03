package onepdf

import (
	"fmt"
	"testing"
)

// touchModel calls every document-model reader; none may panic or loop.
func touchModel(d *Document) {
	d.Info().Title()
	d.XMP()
	d.PageLabels().Label(3)
	d.Outline()
	for range d.NamedDestinations() {
	}
	d.NamedDestination("a")
	d.Scripts()
	d.OptionalContentGroups()
	d.ViewerPreferences()
	d.Structure()
	for range d.AllEmbeddedFiles() {
	}
	if f := d.Form(); f != nil {
		f.XFA()
		for fl := range f.All() {
			fl.Values()
			fl.Options()
		}
	}
	n := 0
	for p := range d.Pages() {
		p.MediaBox()
		p.CropBox()
		p.Rotate()
		p.Resources()
		p.Contents()
		p.BoxColor(TrimBox)
		p.Label()
		for _, a := range p.Annotations() {
			_ = a.AppearanceStream(AppearanceNormal)
		}
		if n++; n > 200 {
			break
		}
	}
}

func FuzzModel(f *testing.F) {
	f.Add(minimalPDF())
	f.Add([]byte(modelSeed))
	f.Fuzz(func(t *testing.T, data []byte) {
		d, err := OpenBytes(data)
		if err != nil {
			return
		}
		touchModel(d)
		// Deterministic: a second read of a fresh document agrees on the page count.
		d2, err := OpenBytes(data)
		if err != nil || d2.NumPages() != d.NumPages() {
			t.Fatalf("not deterministic")
		}
	})
}

func FuzzParseDate(f *testing.F) {
	f.Add("D:20200317093045+05'30'")
	f.Add("D:2020")
	f.Fuzz(func(t *testing.T, s string) { ParseDate(s) })
}

func FuzzXMP(f *testing.F) {
	f.Add([]byte(xmpHead + `<rdf:Description xmlns:dc="http://purl.org/dc/elements/1.1/"><dc:title>T</dc:title></rdf:Description>` + xmpTail))
	f.Add([]byte("\xff\xfe<\x00a\x00/\x00>\x00"))
	f.Fuzz(func(t *testing.T, b []byte) { parseXMP(b) })
}

const modelSeed = "%PDF-1.7\n1 0 obj\n<</Type /Catalog/Pages 2 0 R/Outlines 3 0 R/AcroForm <</Fields [4 0 R]>>/StructTreeRoot 5 0 R/Names <</Dests <</Names [(a) [6 0 R /Fit]]>>>>>>\nendobj\n" +
	"2 0 obj\n<</Type /Pages/Kids [6 0 R]/Count 1>>\nendobj\n3 0 obj\n<</First 7 0 R>>\nendobj\n4 0 obj\n<</T (f)/FT /Tx/V (v)>>\nendobj\n5 0 obj\n<</K [<</S /P/K 0>>]>>\nendobj\n" +
	"6 0 obj\n<</Type /Page/Annots [<</Subtype /Link/A <</S /URI/URI (u)>>>>]>>\nendobj\n7 0 obj\n<</Title (t)/Next 7 0 R>>\nendobj\ntrailer\n<</Root 1 0 R>>\n"

func BenchmarkModelOpenPages(b *testing.B) {
	objs := map[int]string{1: "<</Type /Catalog/Pages 2 0 R>>"}
	const n = 2000
	kids := ""
	for i := 0; i < n; i++ {
		objs[10+i] = "<</Type /Page/Parent 2 0 R/MediaBox [0 0 612 792]/Rotate 90>>"
		kids += fmt.Sprintf("%d 0 R ", 10+i)
	}
	objs[2] = "<</Type /Pages/Kids [" + kids + "]/Count 2000>>"
	d := modelDoc(b, objs)
	data := append([]byte(nil), d.src.(*memSource).data...)
	b.ReportAllocs()
	for b.Loop() {
		doc, _ := OpenBytes(data)
		sum := 0
		for p := range doc.Pages() {
			sum += p.Rotate() + int(p.CropBox().Width())
		}
		if sum == 0 {
			b.Fatal("no pages")
		}
	}
}
