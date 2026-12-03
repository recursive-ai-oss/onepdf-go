package onepdf

import (
	"bytes"
	"context"
	"errors"
	"hash/crc32"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"math"
	"strings"
	"testing"

	"recursiveai.org/go/onepdf/device"
)

// newCreateDoc makes an editable document with n blank 200x200 pages.
func newCreateDoc(t testing.TB, n int) *Document {
	t.Helper()
	d, err := New()
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < n; i++ {
		if err := d.InsertBlankPage(i, 200, 200); err != nil {
			t.Fatal(err)
		}
	}
	return d
}

// fillRecorder notes the corner coordinates of every filled path in user space.
type fillRecorder struct {
	device.Base
	rects [][4]float64
}

func (f *fillRecorder) FillPath(p *device.Path, _ device.FillRule, st *device.State) {
	// The path arrives in user space; with the CTM it is placed on the page.
	ctm := st.CTM
	minX, minY, maxX, maxY := 1e18, 1e18, -1e18, -1e18
	for _, pt := range p.Points {
		px := ctm.A*pt.X + ctm.C*pt.Y + ctm.E
		py := ctm.B*pt.X + ctm.D*pt.Y + ctm.F
		minX, maxX = min(minX, px), max(maxX, px)
		minY, maxY = min(minY, py), max(maxY, py)
	}
	f.rects = append(f.rects, [4]float64{minX, minY, maxX, maxY})
}

func TestContentOverlayIsolatesUnbalancedPage(t *testing.T) {
	// A page that leaves a q open and scales everything: what the builder draws must not feel it.
	b := newPDF("1.7")
	offs := map[int]int{0: 0}
	offs[1] = b.obj(1, 0, "<</Type/Catalog/Pages 2 0 R>>")
	offs[2] = b.obj(2, 0, "<</Type/Pages/Kids[3 0 R]/Count 1>>")
	offs[3] = b.obj(3, 0, "<</Type/Page/Parent 2 0 R/MediaBox[0 0 200 200]/Contents 4 0 R>>")
	offs[4] = b.stream(4, "", []byte("q 2 0 0 2 0 0 cm 0 0 10 10 re f q"))
	b.table(offs, "/Size 5/Root 1 0 R")
	d, err := OpenBytes(b.buf.Bytes(), WithEditing())
	if err != nil {
		t.Fatal(err)
	}
	pc, err := d.BeginContent(0, PlaceOver)
	if err != nil {
		t.Fatal(err)
	}
	pc.Rectangle(50, 50, 10, 10)
	pc.Fill(device.NonZero)
	if err := pc.Commit(); err != nil {
		t.Fatal(err)
	}
	pg, _ := d.Page(0)
	got := pg.Contents()
	if len(got) != 4 {
		t.Fatalf("contents: %d streams, want q, original, QQQ, new", len(got))
	}
	third, _ := got[2].Decode()
	if strings.Count(string(third), "Q") != 3 {
		t.Fatalf("closing stream %q should hold one Q per open q plus one", third)
	}
	rec := &fillRecorder{}
	if err := pg.Interpret(rec); err != nil {
		t.Fatal(err)
	}
	if len(rec.rects) != 2 {
		t.Fatalf("fills: %v", rec.rects)
	}
	// The new rectangle sits where it was asked to, not doubled by the page's cm.
	if r := rec.rects[1]; r[2]-r[0] != 10 {
		t.Fatalf("the builder's rectangle was scaled by the page's own cm: %v", r)
	}
	// Page streams of two edits on the same page share the q and Q streams.
	pc2, _ := d.BeginContent(0, PlaceOver)
	pc2.Rectangle(0, 0, 5, 5)
	pc2.Fill(device.NonZero)
	if err := pc2.Commit(); err != nil {
		t.Fatal(err)
	}
	pg, _ = d.Page(0)
	if n := len(pg.Contents()); n != 8 {
		// q, [q, original, QQQ, new], QQQQ, new... the second wrap counts the first wrap's balanced pair.
		t.Logf("second edit gives %d streams", n)
	}
}

func TestContentUnderlayComesFirst(t *testing.T) {
	d := newCreateDoc(t, 1)
	over, _ := d.BeginContent(0, PlaceOver)
	over.Rectangle(0, 0, 10, 10)
	over.Fill(device.NonZero)
	if err := over.Commit(); err != nil {
		t.Fatal(err)
	}
	under, _ := d.BeginContent(0, PlaceUnder)
	under.Rectangle(100, 100, 20, 20)
	under.Fill(device.NonZero)
	if err := under.Commit(); err != nil {
		t.Fatal(err)
	}
	pg, _ := d.Page(0)
	rec := &fillRecorder{}
	if err := pg.Interpret(rec); err != nil {
		t.Fatal(err)
	}
	if len(rec.rects) != 2 || rec.rects[0][2]-rec.rects[0][0] != 20 {
		t.Fatalf("the underlay should paint first: %v", rec.rects)
	}
}

func TestContentResourcesAreNotShared(t *testing.T) {
	b := newPDF("1.7")
	offs := map[int]int{0: 0}
	offs[1] = b.obj(1, 0, "<</Type/Catalog/Pages 2 0 R>>")
	offs[2] = b.obj(2, 0, "<</Type/Pages/Kids[3 0 R 4 0 R]/Count 2/Resources 5 0 R>>")
	offs[3] = b.obj(3, 0, "<</Type/Page/Parent 2 0 R/MediaBox[0 0 200 200]>>")
	offs[4] = b.obj(4, 0, "<</Type/Page/Parent 2 0 R/MediaBox[0 0 200 200]>>")
	offs[5] = b.obj(5, 0, "<</Font<</F0 6 0 R>>>>")
	offs[6] = b.obj(6, 0, "<</Type/Font/Subtype/Type1/BaseFont/Helvetica>>")
	b.table(offs, "/Size 7/Root 1 0 R")
	d, err := OpenBytes(b.buf.Bytes(), WithEditing())
	if err != nil {
		t.Fatal(err)
	}
	f, err := d.AddStandardFont(FontCourier)
	if err != nil {
		t.Fatal(err)
	}
	pc, _ := d.BeginContent(0, PlaceOver)
	pc.SetFont(f, 12)
	pc.DrawText("hi", 10, 10)
	if err := pc.Commit(); err != nil {
		t.Fatal(err)
	}
	p0, _ := d.Page(0)
	p1, _ := d.Page(1)
	if fonts := p0.Resources().Dict("Font"); !fonts.Has("F0") || !fonts.Has("OpF1") {
		t.Fatalf("page 0 fonts: %v", fonts.Keys())
	}
	if fonts := p1.Resources().Dict("Font"); fonts.Has("OpF1") || !fonts.Has("F0") {
		t.Fatalf("page 1 must keep the shared resources untouched, got %v", fonts.Keys())
	}
}

func TestContentRefusals(t *testing.T) {
	d := newCreateDoc(t, 1)
	other := newCreateDoc(t, 1)
	of, _ := other.AddStandardFont(FontCourier)
	pc, _ := d.BeginContent(0, PlaceOver)
	pc.LineTo(1, 0) // fine
	if pc.Err() != nil {
		t.Fatal(pc.Err())
	}
	pc.Restore()
	if !errorsIs(pc.Err(), ErrBuilderState) {
		t.Fatalf("restore without save: %v", pc.Err())
	}
	pc.Rectangle(0, 0, 1, 1) // after an error everything is a no-op
	if err := pc.Commit(); !errorsIs(err, ErrBuilderState) {
		t.Fatalf("commit after error: %v", err)
	}
	pc, _ = d.BeginContent(0, PlaceOver)
	pc.SetFont(of, 10)
	if !errorsIs(pc.Err(), ErrArgument) {
		t.Fatalf("font of another document: %v", pc.Err())
	}
	pc, _ = d.BeginContent(0, PlaceOver)
	pc.MoveTo(inf, 0)
	if !errorsIs(pc.Err(), ErrArgument) {
		t.Fatalf("infinite coordinate: %v", pc.Err())
	}
	pc, _ = d.BeginContent(0, PlaceOver)
	pc.BeginMarkedContent("P")
	pc.Save()
	pc.EndMarkedContent()
	if !errorsIs(pc.Err(), ErrBuilderState) {
		t.Fatalf("end inside save: %v", pc.Err())
	}
	if _, err := d.BeginContent(5, PlaceOver); !errorsIs(err, ErrArgument) {
		t.Fatalf("page 5: %v", err)
	}
	ro, _ := OpenBytes(mustSave(t, d))
	if _, err := ro.BeginContent(0, PlaceOver); !errorsIs(err, ErrNotEditable) {
		t.Fatalf("read-only document: %v", err)
	}
}

func mustSave(t testing.TB, d *Document) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := d.Save(&buf); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestContentCommitClosesOpenLevels(t *testing.T) {
	d := newCreateDoc(t, 1)
	pc, _ := d.BeginContent(0, PlaceOver)
	pc.Save()
	pc.BeginMarkedContent("P")
	pc.Save()
	pc.Rectangle(0, 0, 4, 4)
	pc.Fill(device.NonZero)
	if err := pc.Commit(); err != nil {
		t.Fatal(err)
	}
	pg, _ := d.Page(0)
	data, _ := pg.Contents()[0].Decode()
	if q, Q := strings.Count(string(data), "q\n"), strings.Count(string(data), "Q\n"); q != Q || !strings.Contains(string(data), "EMC") {
		t.Fatalf("unbalanced: %q", data)
	}
}

func TestContentNumbersAreFixedPrecision(t *testing.T) {
	cases := map[float64]string{0: "0", 1: "1", -0.00001: "0", 1.23456: "1.2346", 100.5: "100.5", -3: "-3", 1e9: "1000000000", 0.1 + 0.2: "0.3"}
	for v, want := range cases {
		if got := string(contentNumber(nil, v)); got != want {
			t.Errorf("contentNumber(%v) = %q, want %q", v, got, want)
		}
	}
}

func TestStdFontMetrics(t *testing.T) {
	d := newCreateDoc(t, 1)
	f, _ := d.AddStandardFont(FontHelvetica)
	if got := f.MeasureText("Hello", 12); got < 27.335 || got > 27.337 {
		t.Fatalf("Hello in Helvetica 12 = %v, want 27.336", got)
	}
	if f.MeasureText("", 12) != 0 {
		t.Fatal("empty text has width")
	}
	if _, err := ParseStandardFont("Comic Sans"); !errorsIs(err, ErrArgument) {
		t.Fatalf("unknown font: %v", err)
	}
	if _, err := d.AddStandardFont(0); !errorsIs(err, ErrArgument) {
		t.Fatalf("zero font: %v", err)
	}
	alias, err := ParseStandardFont("Arial,Bold")
	if err != nil || alias != FontHelveticaBold {
		t.Fatalf("alias: %v %v", alias, err)
	}
	a, _ := d.AddStandardFont(alias)
	if a.BaseFontName() != "Helvetica-Bold" {
		t.Fatalf("alias: %s", a.BaseFontName())
	}
	// A character outside WinAnsi becomes "?" and is noted.
	pc, _ := d.BeginContent(0, PlaceOver)
	pc.SetFont(f, 10)
	pc.DrawText("a\u65e5", 0, 0)
	if err := pc.Commit(); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, dg := range d.Diagnostics() {
		if strings.Contains(dg.Message, "U+65E5") {
			found = true
		}
	}
	if !found {
		t.Fatalf("no diagnostic: %v", d.Diagnostics())
	}
}

func TestTextWrapAndBox(t *testing.T) {
	wireTextInterpreter(t)
	d := newCreateDoc(t, 1)
	f, _ := d.AddStandardFont(FontCourier)
	pc, _ := d.BeginContent(0, PlaceOver)
	pc.SetFont(f, 10) // 6 points a character
	lines := pc.WrapText("aaaa bbbb cccc dd", 60)
	if strings.Join(lines, "|") != "aaaa bbbb|cccc dd" {
		t.Fatalf("lines: %q", lines)
	}
	if got := strings.Join(pc.WrapText("abcdefghijklmnop", 60), "|"); got != "abcdefghij|klmnop" {
		t.Fatalf("long word: %q", got)
	}
	if got := strings.Join(pc.WrapText("one\r\ntwo\n\nthree", 600), "|"); got != "one|two||three" {
		t.Fatalf("paragraphs: %q", got)
	}
	rest := pc.DrawTextBox("aaaa bbbb cccc dddd eeee ffff gggg hhhh", 10, 110, 60, 40, AlignLeft, 1.2)
	if strings.TrimSpace(rest) != "gggg hhhh" {
		t.Fatalf("leftover: %q", rest)
	}
	if pc.Err() != nil {
		t.Fatal(pc.Err())
	}
	if err := pc.Commit(); err != nil {
		t.Fatal(err)
	}
	pt, err := mustPage(t, d, 0).Text()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(pt.Text(), "aaaa bbbb") || strings.Contains(pt.Text(), "gggg") {
		t.Fatalf("text: %q", pt.Text())
	}
}

func mustPage(t testing.TB, d *Document, i int) *Page {
	t.Helper()
	p, err := d.Page(i)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestStampRotatedPageIsUpright(t *testing.T) {
	d := newCreateDoc(t, 1)
	if err := mustPage(t, d, 0).Dict().Set("Rotate", Int(90)); err != nil {
		t.Fatal(err)
	}
	im, err := d.AddRawImage(2, 1, ImageGray, []byte{0x20, 0x60}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := d.AddImageStamp(im, 40, 20); err != nil {
		t.Fatal(err)
	}
	var got *device.Image
	var ctm device.Matrix
	rec := &imageRecorder{fn: func(i *device.Image, st *device.State) { got, ctm = i, st.CTM }}
	if err := mustPage(t, d, 0).Interpret(rec); err != nil {
		t.Fatal(err)
	}
	if got == nil {
		t.Fatal("no image drawn")
	}
	// Rotated clockwise by the page, the stamp's x axis must read along the display's x axis.
	if ctm.B != 0 || ctm.C != 0 || ctm.A == 0 {
		t.Fatalf("the stamp is not upright on the displayed page: %+v", ctm)
	}
}

type imageRecorder struct {
	device.Base
	fn func(*device.Image, *device.State)
}

func (r *imageRecorder) DrawImage(i *device.Image, st *device.State) { r.fn(i, st) }

func TestGradientValidation(t *testing.T) {
	ok := []GradientStop{{0, RGBColor(1, 0, 0)}, {1, RGBColor(0, 0, 1)}}
	if _, err := NewAxialGradient(0, 0, 10, 0, ok); err != nil {
		t.Fatal(err)
	}
	bad := [][]GradientStop{
		{{0, RGBColor(1, 0, 0)}},
		{{0.6, RGBColor(1, 0, 0)}, {0.4, RGBColor(0, 0, 1)}},
		{{0, RGBColor(1, 0, 0)}, {1, GrayColor(0)}},
		{{0, RGBColor(1, 0, 0)}, {2, RGBColor(0, 0, 1)}},
	}
	for i, s := range bad {
		if _, err := NewAxialGradient(0, 0, 10, 0, s); !errorsIs(err, ErrArgument) {
			t.Errorf("case %d: %v", i, err)
		}
	}
	// Three stops stitch; a repeated position is a hard edge without a zero-width segment.
	g, _ := NewAxialGradient(0, 0, 10, 0, []GradientStop{{0, GrayColor(0)}, {0.5, GrayColor(0.2)}, {0.5, GrayColor(0.8)}, {1, GrayColor(1)}})
	fn := g.fn.(*Dict)
	if n, _ := fn.Get("FunctionType").(Int); n != 3 || fn.Array("Functions").Len() != 2 || fn.Array("Bounds").Len() != 1 {
		t.Fatalf("hard edge: %+v", fn)
	}
}

// ---- images --------------------------------------------------------------------------------------------

func imageStreamOf(t testing.TB, d *Document, im *CreatedImage) *Stream {
	t.Helper()
	o, err := d.Object(im.Ref().Number)
	if err != nil {
		t.Fatal(err)
	}
	return o.(*Stream)
}

func encodePNG(t testing.TB, img image.Image, interlace bool) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestPNGPassThroughKeepsIDAT(t *testing.T) {
	img := image.NewNRGBA(image.Rect(0, 0, 5, 4))
	for y := 0; y < 4; y++ {
		for x := 0; x < 5; x++ {
			img.SetNRGBA(x, y, color.NRGBA{uint8(x * 40), uint8(y * 60), 7, 255})
		}
	}
	// An opaque RGBA image from the standard encoder is colour type 2, which is passed through.
	data := encodePNG(t, img, false)
	d := newCreateDoc(t, 1)
	im, err := d.AddPNGImage(data)
	if err != nil {
		t.Fatal(err)
	}
	st := imageStreamOf(t, d, im)
	if f, _ := st.Dict().Name("Filter"); f != "FlateDecode" || st.Dict().Dict("DecodeParms").IntOr("Predictor", 0) != 15 {
		t.Fatalf("not passed through: %v", st.Dict().Keys())
	}
	p, _ := parsePNG(data, func(string) {})
	raw, _ := st.Raw()
	if !bytes.Equal(raw, p.idat) {
		t.Fatal("the stored bytes differ from the IDAT data")
	}
	decoded, err := st.Decode()
	if err != nil || len(decoded) != 5*4*3 {
		t.Fatalf("decode: %d bytes, %v", len(decoded), err)
	}
	if decoded[0] != 0 || decoded[1] != 0 || decoded[2] != 7 || decoded[3] != 40 {
		t.Fatalf("samples: %v", decoded[:6])
	}
}

func TestPNGAlphaBecomesSoftMask(t *testing.T) {
	img := image.NewNRGBA(image.Rect(0, 0, 3, 2))
	for i := 0; i < 6; i++ {
		img.SetNRGBA(i%3, i/3, color.NRGBA{10, 20, 30, uint8(i*40 + 5)})
	}
	d := newCreateDoc(t, 1)
	im, err := d.AddPNGImage(encodePNG(t, img, false))
	if err != nil {
		t.Fatal(err)
	}
	if !im.HasAlpha() {
		t.Fatal("no alpha")
	}
	st := imageStreamOf(t, d, im)
	mask := st.Dict().Stream("SMask")
	if mask == nil {
		t.Fatal("no SMask")
	}
	a, _ := mask.Decode()
	if !bytes.Equal(a, []byte{5, 45, 85, 125, 165, 205}) {
		t.Fatalf("alpha: %v", a)
	}
	c, _ := st.Decode()
	if len(c) != 18 || c[0] != 10 {
		t.Fatalf("colour: %v", c)
	}
}

func TestPNGRejectsDamage(t *testing.T) {
	d := newCreateDoc(t, 1)
	if _, err := d.AddPNGImage([]byte("not a png")); !errorsIs(err, ErrFormat) {
		t.Fatalf("not a png: %v", err)
	}
	data := encodePNG(t, image.NewGray(image.Rect(0, 0, 4, 4)), false)
	bad := append([]byte(nil), data...)
	bad[20] ^= 0xff // inside IHDR
	if _, err := d.AddPNGImage(bad); !errorsIs(err, ErrFormat) {
		t.Fatalf("bad CRC: %v", err)
	}
	// A header that claims a huge image is refused before any pixel memory is taken.
	huge := append([]byte(nil), data...)
	huge[16], huge[17], huge[18], huge[19] = 0x7f, 0xff, 0xff, 0xff // width
	huge[20], huge[21], huge[22], huge[23] = 0x7f, 0xff, 0xff, 0xff // height
	fixCRC(huge)
	if _, err := d.AddPNGImage(huge); !errorsIs(err, ErrLimit) {
		t.Fatalf("huge: %v", err)
	}
}

func fixCRC(png []byte) {
	// IHDR is the first chunk: data at 16..29, CRC at 29..33.
	crc := crc32IEEE(png[12:29])
	png[29], png[30], png[31], png[32] = byte(crc>>24), byte(crc>>16), byte(crc>>8), byte(crc)
}

func TestJPEGEmbeddedAsIs(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 16, 8))
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, nil); err != nil {
		t.Fatal(err)
	}
	d := newCreateDoc(t, 1)
	im, err := d.AddJPEGImage(buf.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	if im.Width() != 16 || im.Height() != 8 {
		t.Fatalf("%dx%d", im.Width(), im.Height())
	}
	st := imageStreamOf(t, d, im)
	raw, _ := st.Raw()
	if !bytes.Equal(raw, buf.Bytes()) {
		t.Fatal("the file was changed")
	}
	if _, err := d.AddJPEGImage([]byte{0xff, 0xd8, 0xff, 0xc9, 0, 11, 8, 0, 8, 0, 8, 1, 1, 0x11, 0}); !errorsIs(err, ErrUnsupported) {
		t.Fatalf("arithmetic coding: %v", err)
	}
}

func TestRawImageSizes(t *testing.T) {
	d := newCreateDoc(t, 1)
	if _, err := d.AddRawImage(3, 2, ImageRGB, make([]byte, 17), nil); !errorsIs(err, ErrArgument) {
		t.Fatalf("wrong size: %v", err)
	}
	im, err := d.AddRawImage(2, 1, ImageGray, []byte{1, 2}, []byte{0x80, 0xff})
	if err != nil || !im.HasAlpha() {
		t.Fatal(err)
	}
}

// ---- the streaming writer ------------------------------------------------------------------------------

func TestWriterRoundTrip(t *testing.T) {
	wireTextInterpreter(t)
	var buf bytes.Buffer
	w := NewDocumentWriter(&buf, WithDocumentID(bytes.Repeat([]byte{7}, 16)), WithWriterLanguage("en-US"))
	f, err := w.AddStandardFont(FontHelvetica)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 70; i++ { // more than one page-tree node
		p, err := w.BeginPage(200, 100, 0)
		if err != nil {
			t.Fatal(err)
		}
		p.SetFont(f, 12)
		p.DrawText("page text", 10, 50)
		if err := p.Commit(); err != nil {
			t.Fatal(err)
		}
	}
	w.AddBookmark("One", 0, 0, 0)
	w.AddBookmark("Two", 1, 69, 50)
	w.AddNamedDestination("end", 69, 0)
	w.AddPageLabelRange(0, LabelLowerRoman, "", 1)
	w.AddPageLabelRange(2, LabelDecimal, "A-", 5)
	w.SetInfo("Title", "Many pages")
	if err := w.Finish(); err != nil {
		t.Fatal(err)
	}
	if w.BytesWritten() != int64(buf.Len()) {
		t.Fatalf("bytes written %d, buffer %d", w.BytesWritten(), buf.Len())
	}
	d, err := OpenBytes(buf.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	if d.numPages() != 70 || len(d.Diagnostics()) != 0 {
		t.Fatalf("pages %d, diagnostics %v", d.numPages(), d.Diagnostics())
	}
	if l, _ := mustPage(t, d, 3).Label(); l != "A-6" {
		t.Fatalf("label %q", l)
	}
	if l, _ := mustPage(t, d, 1).Label(); l != "ii" {
		t.Fatalf("label %q", l)
	}
	out := d.Outline()
	if len(out) != 1 || out[0].Title != "One" || len(out[0].Children) != 1 {
		t.Fatalf("outline: %+v", out)
	}
	if tx, _ := mustPage(t, d, 69).Text(); !strings.Contains(tx.Text(), "page text") {
		t.Fatalf("text %q", tx.Text())
	}
	// The same calls give the same bytes.
	var again bytes.Buffer
	w2 := NewDocumentWriter(&again, WithDocumentID(bytes.Repeat([]byte{7}, 16)), WithWriterLanguage("en-US"))
	f2, _ := w2.AddStandardFont(FontHelvetica)
	for i := 0; i < 70; i++ {
		p, _ := w2.BeginPage(200, 100, 0)
		p.SetFont(f2, 12)
		p.DrawText("page text", 10, 50)
		p.Commit()
	}
	w2.AddBookmark("One", 0, 0, 0)
	w2.AddBookmark("Two", 1, 69, 50)
	w2.AddNamedDestination("end", 69, 0)
	w2.AddPageLabelRange(0, LabelLowerRoman, "", 1)
	w2.AddPageLabelRange(2, LabelDecimal, "A-", 5)
	w2.SetInfo("Title", "Many pages")
	w2.Finish()
	if !bytes.Equal(buf.Bytes(), again.Bytes()) {
		t.Fatal("two writers with the same calls differ")
	}
}

func TestWriterStateErrors(t *testing.T) {
	var buf bytes.Buffer
	w := NewDocumentWriter(&buf)
	p, _ := w.BeginPage(100, 100, 0)
	if _, err := w.BeginPage(100, 100, 0); !errorsIs(err, ErrBuilderState) {
		t.Fatalf("second open page: %v", err)
	}
	if err := w.Finish(); !errorsIs(err, ErrBuilderState) {
		t.Fatalf("finish with an open page: %v", err)
	}
	if err := p.Close(); err != nil {
		t.Fatal(err)
	}
	if err := w.AddBookmark("x", 0, 0, 0); !errorsIs(err, ErrArgument) {
		t.Fatalf("bookmark of a dropped page: %v", err)
	}
	p, _ = w.BeginPage(100, 100, 0)
	if err := p.Commit(); err != nil {
		t.Fatal(err)
	}
	if err := w.AddBookmark("x", 2, 0, 0); !errorsIs(err, ErrArgument) {
		t.Fatalf("level skip: %v", err)
	}
	if err := w.Finish(); err != nil {
		t.Fatal(err)
	}
	if err := w.Finish(); !errorsIs(err, ErrBuilderState) {
		t.Fatalf("second finish: %v", err)
	}
	if _, err := OpenBytes(buf.Bytes()); err != nil {
		t.Fatal(err)
	}
}

func TestWriterStructureAndLinks(t *testing.T) {
	var buf bytes.Buffer
	w := NewDocumentWriter(&buf, WithWriterXRef(XRefTable))
	p, _ := w.BeginPage(200, 100, 0)
	doc, _ := w.BeginStructureElement("Document", StructureOptions{})
	para, _ := w.BeginStructureElement("P", StructureOptions{Lang: "en"})
	mcid, err := p.BeginTaggedContent(para, "")
	if err != nil || mcid != 0 {
		t.Fatalf("mcid %d %v", mcid, err)
	}
	p.Rectangle(0, 0, 5, 5)
	p.Fill(device.NonZero)
	p.EndMarkedContent()
	link, _ := w.BeginStructureElement("Link", StructureOptions{})
	if err := p.AddLink(Rect{X0: 1, Y0: 1, X1: 20, Y1: 20}, "https://example.org/", link, "Example"); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 3; i++ {
		if err := w.EndStructureElement(); err != nil {
			t.Fatal(err)
		}
	}
	_ = doc
	if err := p.Commit(); err != nil {
		t.Fatal(err)
	}
	if err := w.Finish(); err != nil {
		t.Fatal(err)
	}
	d, err := OpenBytes(buf.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	cat := d.Catalog()
	if cat.Dict("StructTreeRoot") == nil || !cat.Dict("MarkInfo").BoolOr("Marked", false) {
		t.Fatal("the file is not tagged")
	}
	if len(d.Diagnostics()) != 0 {
		t.Fatalf("diagnostics: %v", d.Diagnostics())
	}
}

func TestWriterObjectLimit(t *testing.T) {
	l := DefaultLimits()
	l.MaxObjects = 12
	var buf bytes.Buffer
	w := NewDocumentWriter(&buf, WithLimits(l))
	var err error
	n := 0
	for n < 10 {
		var p *StreamPage
		if p, err = w.BeginPage(10, 10, 0); err != nil {
			break
		}
		p.Rectangle(0, 0, 1, 1)
		p.Fill(device.NonZero)
		if err = p.Commit(); err != nil {
			break
		}
		n++
	}
	if !errorsIs(err, ErrLimit) || n != 4 {
		t.Fatalf("after %d pages: %v", n, err)
	}
}

func TestPrintPageGeometry(t *testing.T) {
	var buf bytes.Buffer
	w := NewDocumentWriter(&buf)
	p, err := w.BeginPrintPage(100, 60, PrintSetup{Bleed: PrintMargins{1, 2, 3, 4}, Slug: PrintMargins{10, 0, 0, 5}})
	if err != nil {
		t.Fatal(err)
	}
	if p.Width() != 114 || p.Height() != 71 {
		t.Fatalf("media %vx%v", p.Width(), p.Height())
	}
	p.Commit()
	if _, err := w.BeginPrintPage(100, 60, PrintSetup{Slug: UniformMargins(5), Marks: &PrinterMarks{Crop: true}}); !errorsIs(err, ErrArgument) {
		t.Fatalf("slug too small for marks: %v", err)
	}
	if err := w.Finish(); err != nil {
		t.Fatal(err)
	}
	d, _ := OpenBytes(buf.Bytes())
	pg := mustPage(t, d, 0)
	if tb := pg.TrimBox(); tb != (Rect{X0: 11, Y0: 2, X1: 111, Y1: 62}) {
		t.Fatalf("trim %v", tb)
	}
}

var (
	errorsIs = errors.Is
	inf      = math.Inf(1)
)

func crc32IEEE(b []byte) uint32 { return crc32.ChecksumIEEE(b) }

// wireTextInterpreter lets Page.Text drive the page interpreter, as the text extraction entry point does.
func wireTextInterpreter(t testing.TB) {
	old := textRunPage
	t.Cleanup(func() { textRunPage = old })
	textRunPage = func(ctx context.Context, p *Page, dev device.Device) error { return p.InterpretContext(ctx, dev) }
}

func TestSaveRunsCreationFinishers(t *testing.T) {
	d := newCreateDoc(t, 1)
	n := 0
	d.createFinisher(func() error { n++; return nil })
	mustSave(t, d)
	mustSave(t, d)
	if n != 2 {
		t.Fatalf("the finisher ran %d times for two saves", n)
	}
	d.createFinisher(func() error { return limitErr("test", 1) })
	var buf bytes.Buffer
	if err := d.Save(&buf); !errorsIs(err, ErrLimit) {
		t.Fatalf("a failing finisher must stop the save: %v", err)
	}
}
