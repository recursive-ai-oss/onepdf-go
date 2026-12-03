package onepdf

import (
	"errors"
	"strings"
	"testing"
)

// fuzzInterpFile is a page whose resources cover every kind of thing a
// content stream can name, so mutated operators reach every code path.
func fuzzInterpFile(content string) interpFile {
	return interpFile{
		content: content,
		resources: "/Font<</F1<</Type/Font/Subtype/Type1/BaseFont/Helvetica>>/F3 7 0 R>>" +
			"/XObject<</Im1 5 0 R/Fm1 6 0 R/Fm2 6 0 R>>" +
			"/Shading<</Sh1 8 0 R/Sh2 9 0 R>>/Pattern<</P1 10 0 R/P2 11 0 R>>" +
			"/ColorSpace<</CS1[/Separation/Foo/DeviceRGB 12 0 R]/CS2[/Indexed/DeviceRGB 1 <ff0000 00ff00>]/CS3[/Lab<</WhitePoint[0.95 1 1.09]>>]/CS4[/Pattern/DeviceRGB]>>" +
			"/ExtGState<</GS1<</CA .5/ca .5/BM/Multiply/LW 3/D[[2 1] 0]>>/GS2<</SMask<</S/Luminosity/G 6 0 R>>>>/GS3<</SMask/None>>>>" +
			"/Properties<</OC1 13 0 R/MC1<</MCID 0>>>>",
		pageExtra: "/Annots[14 0 R]",
		objs: []string{
			"stream:/Type/XObject/Subtype/Image/Width 2/Height 2/BitsPerComponent 8/ColorSpace/DeviceRGB\n\xff\x00\x00\x00\xff\x00\x00\x00\xff\xff\xff\x00",
			"stream:/Type/XObject/Subtype/Form/BBox[0 0 50 50]/Matrix[1 0 0 1 5 5]/Group<</S/Transparency/I true>>/Resources<</XObject<</Fm1 6 0 R>>>>\n0 0 5 5 re f /Fm1 Do",
			"<</Type/Font/Subtype/Type3/FontBBox[0 0 10 10]/FontMatrix[0.1 0 0 0.1 0 0]/CharProcs<</a 15 0 R>>/Encoding<</Type/Encoding/Differences[97/a]>>/FirstChar 97/LastChar 97/Widths[10]>>",
			"<</ShadingType 2/ColorSpace/DeviceRGB/Coords[0 0 100 0]/Function<</FunctionType 2/Domain[0 1]/C0[1 0 0]/C1[0 0 1]/N 1>>>>",
			"stream:/ShadingType 4/ColorSpace/DeviceRGB/BitsPerCoordinate 8/BitsPerComponent 8/BitsPerFlag 8/Decode[0 100 0 100 0 1 0 1 0 1]\n\x00\x00\x00\xff\x00\x00\x00\xff\x00\x00\xff\x00\x00\x00\xff\x00\x00\xff",
			"stream:/Type/Pattern/PatternType 1/PaintType 1/TilingType 1/BBox[0 0 10 10]/XStep 10/YStep 10/Resources<</Pattern<</P1 10 0 R>>>>\n/Pattern cs /P1 scn 0 0 5 5 re f",
			"<</PatternType 2/Shading 8 0 R>>",
			"stream:/FunctionType 4/Domain[0 1]/Range[0 1 0 1 0 1]\n{ dup dup }",
			"<</Type/OCG/Name(L)>>",
			"<</Type/Annot/Subtype/Square/Rect[10 10 40 40]/C[1 0 0]/F 4>>",
			"stream:\n1 0 0 1 0 0 d0 0 0 10 10 re f",
		},
	}
}

// FuzzInterpret feeds arbitrary content streams to the interpreter: no
// panic, a balanced list, the limit error as the only failure, and the same
// list on a second run.
func FuzzInterpret(f *testing.F) {
	for _, s := range []string{
		"q 1 0 0 rg 0 0 10 10 re f Q",
		"BT /F1 12 Tf 10 10 Td (Hi) Tj [(A) -100 (B)] TJ ET",
		"/Fm1 Do /Im1 Do /Sh1 sh /Sh2 sh",
		"/Pattern cs /P1 scn 0 0 50 50 re f /CS4 cs 0 1 0 /P2 scn 0 0 5 5 re f",
		"/GS2 gs 0 0 50 50 re f /GS3 gs /GS1 gs 5 5 m 50 50 l S",
		"/OC /OC1 BDC 0 0 5 5 re f EMC /Span /MC1 BDC EMC",
		"/CS1 cs 0.5 scn /CS2 cs 1 sc /CS3 cs 50 10 10 sc 0 0 9 9 re B",
		"BT /F3 10 Tf (aaa) Tj ET",
		"q BI /W 2 /H 1 /BPC 8 /CS /G ID \x10\xf0 EI Q",
		"10 10 m 20 20 30 30 40 40 c 0 0 l h W* n 0 0 100 100 re f*",
		"1 2 3 4 5 6 7 8 9 10 11 12 cm Q Q Q q q q",
	} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, content string) {
		if len(content) > 1<<14 {
			return
		}
		run := func() (string, error) {
			d, err := OpenBytes(fuzzInterpFile(content).bytes(), WithLimits(Limits{MaxOperators: 1 << 14, MaxRecursion: 8, MaxImagePixels: 1 << 20, MaxDecodedStream: 1 << 22}))
			if err != nil {
				t.Skip()
			}
			p, err := d.Page(0)
			if err != nil {
				t.Skip()
			}
			l, err := p.InterpretToList()
			return l.Text(), err
		}
		a, err := run()
		if err != nil {
			if errors.Is(err, ErrFormat) && strings.Contains(err.Error(), "interpreter fault") {
				t.Fatalf("interpreter fault: %v", err)
			}
			if !errors.Is(err, ErrLimit) {
				t.Fatalf("unexpected error %v", err)
			}
		}
		if !strings.HasSuffix(strings.TrimSpace(a), "end-page") {
			t.Fatalf("list does not end the page:\n%.300s", a)
		}
		for _, pair := range [][2]string{{"  clip ", "pop-clip"}, {"begin-group", "end-group"}, {"begin-mc", "end-mc"}, {"begin-softmask", "end-softmask"}, {"begin-annot", "end-annot"}} {
			if strings.Count(a, pair[0]) != strings.Count(a, pair[1]) {
				t.Fatalf("%s/%s unbalanced", pair[0], pair[1])
			}
		}
		if b, _ := run(); a != b {
			t.Fatal("two runs differ")
		}
	})
}
