package onepdf

import (
	"bytes"
	"errors"
	"fmt"
	"strings"
	"testing"

	"recursiveai.org/go/onepdf/device"
)

// The fonts of the fixtures: Courier is 600 units wide, so at 10 points a glyph is 6 points wide
// and every box in these tests is exact by construction.
const redTestFonts = "/Font<</F1 5 0 R/F2 6 0 R>>"

var redTestFontObjs = []string{
	"<</Type/Font/Subtype/Type1/BaseFont/Courier/Encoding/WinAnsiEncoding>>",
	"<</Type/Font/Subtype/Type1/BaseFont/Helvetica/Encoding/WinAnsiEncoding>>",
}

func redTestFile(content string, objs ...string) interpFile {
	return interpFile{content: content, resources: redTestFonts, objs: append(append([]string{}, redTestFontObjs...), objs...)}
}

// redOpen opens bytes for editing.
func redOpen(t *testing.T, data []byte) *Document {
	t.Helper()
	d, err := OpenBytes(data, WithEditing())
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// redSave saves with a fixed identifier and returns the file and the reopened document.
func redSave(t *testing.T, d *Document) ([]byte, *Document) {
	t.Helper()
	var buf bytes.Buffer
	if err := d.Save(&buf, WithDocumentID([]byte("0123456789abcdef"))); err != nil {
		t.Fatalf("save: %v", err)
	}
	out, err := OpenBytes(buf.Bytes())
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	return buf.Bytes(), out
}

type redGlyph struct {
	text string
	x, y float64
}

// redGlyphDev collects the glyphs a page shows, with their origins in the output space.
type redGlyphDev struct {
	device.Base
	glyphs []redGlyph
}

func (g *redGlyphDev) ShowText(run *device.GlyphRun, st *device.State) {
	for i := range run.Glyphs {
		m := run.GlyphMatrix(i, st.CTM)
		g.glyphs = append(g.glyphs, redGlyph{run.Glyphs[i].Unicode, m.E, m.F})
	}
}

// redGlyphs lists the glyphs of page i with their origins.
func redGlyphs(t *testing.T, d *Document, i int) []redGlyph {
	t.Helper()
	p, err := d.Page(i)
	if err != nil {
		t.Fatal(err)
	}
	dev := &redGlyphDev{}
	if err := p.Interpret(dev, WithAnnotations(AnnotationsNone)); err != nil {
		t.Fatal(err)
	}
	return dev.glyphs
}

func redPageText(t *testing.T, d *Document, i int) string {
	t.Helper()
	var sb strings.Builder
	for _, g := range redGlyphs(t, d, i) {
		sb.WriteString(g.text)
	}
	return sb.String()
}

func redRegion(x0, y0, x1, y1 float64) RedactRegion {
	return RedactRegion{Page: 0, Rect: NewRect(x0, y0, x1, y1)}
}

const redTextContent = "BT /F1 10 Tf 10 80 Td (alpha SECRET1 zeta1) Tj ET\n" +
	"BT /F1 10 Tf 10 65 Td [(beta ) -500 (SECRET2) -500 ( zeta2)] TJ ET\n" +
	"BT /F1 10 Tf 14 TL 10 50 Td (SECRET3 zeta3) ' 0 0 (SECRET4 zeta4) \" ET\n"

// Glyphs that the region reaches go, the rest stay where they were, for every text-showing operator.
func TestRedactTextOperators(t *testing.T) {
	data := redTestFile(redTextContent).bytes()
	before := redGlyphs(t, redOpen(t, data), 0)
	d := redOpen(t, data)
	// Courier at 10 points: 6 points per glyph. The lines are at y 80, 65, 36 and 22.
	res, err := d.Redact([]RedactRegion{
		redRegion(47, 79, 87, 91), // "SECRET1" on the Tj line: x 46..88; the spaces either side stay (a glyph is hit by any overlap)
		redRegion(44, 64, 88, 76), // "SECRET2" on the TJ line, 5 points right of where the string alone would put it
		redRegion(9, 35, 51, 47),  // "SECRET3" on the ' line, one leading below the Td
		redRegion(9, 21, 51, 33),  // "SECRET4" on the " line, two leadings below
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.GlyphsRemoved != 28 || res.PagesProcessed != 1 {
		t.Fatalf("result %+v", res)
	}
	raw, out := redSave(t, d)
	text := redPageText(t, out, 0)
	for _, s := range []string{"SECRET1", "SECRET2", "SECRET3", "SECRET4"} {
		if strings.Contains(text, s) || bytes.Contains(redEverything(t, raw), []byte(s)) {
			t.Errorf("%s survived", s)
		}
	}
	for _, s := range []string{"alpha", "zeta1", "beta", "zeta2", "zeta3", "zeta4"} {
		if !strings.Contains(text, s) {
			t.Errorf("%s was lost: %q", s, text)
		}
	}
	// Every glyph that is left is where it was.
	was := map[redGlyph]bool{}
	for _, g := range before {
		was[g] = true
	}
	after := redGlyphs(t, out, 0)
	if len(after) != len(before)-28 {
		t.Errorf("%d glyphs left of %d", len(after), len(before))
	}
	for _, g := range after {
		moved := true
		for b := range was {
			if b.text == g.text && abs(b.x-g.x) < 0.01 && abs(b.y-g.y) < 0.01 {
				moved = false
				break
			}
		}
		if moved {
			t.Errorf("glyph %q is now at %.2f,%.2f, which it was not before", g.text, g.x, g.y)
		}
	}
	// The content is read as written: no operator is glued to its neighbour.
	if diags := out.Diagnostics(); len(diags) > 0 {
		for _, dg := range diags {
			if strings.Contains(dg.Message, "unknown content operator") {
				t.Errorf("diagnostic: %s", dg.Message)
			}
		}
	}
	p, _ := out.Page(0)
	if _, err := p.InterpretToList(); err != nil {
		t.Fatal(err)
	}
	for _, dg := range out.Diagnostics() {
		if strings.Contains(dg.Message, "unknown content operator") {
			t.Errorf("diagnostic: %s", dg.Message)
		}
	}
}

func abs(v float64) float64 {
	if v < 0 {
		return -v
	}
	return v
}

func TestRedactFullyContainedOnly(t *testing.T) {
	data := redTestFile("BT /F1 10 Tf 10 80 Td (ABCDEFGH) Tj ET").bytes()
	// Glyphs A..H sit at x 10..58. The area 17..40 reaches B (16..22) and F is out of it.
	d := redOpen(t, data)
	res, err := d.Redact([]RedactRegion{redRegion(17, 77, 40, 91)}, WithRedactFullyContainedOnly())
	if err != nil {
		t.Fatal(err)
	}
	// Whole glyphs inside 17..40: C (22..28), D (28..34) and E (34..40), which ends on the edge.
	if res.GlyphsRemoved != 3 {
		t.Fatalf("removed %d, want 3 (C, D and E)", res.GlyphsRemoved)
	}
	_, out := redSave(t, d)
	if got := redPageText(t, out, 0); !strings.Contains(got, "AB") || !strings.Contains(got, "FGH") || strings.Contains(got, "C") {
		t.Errorf("text %q", got)
	}
	d = redOpen(t, data)
	res, _ = d.Redact([]RedactRegion{redRegion(17, 77, 40, 91)})
	if res.GlyphsRemoved != 4 {
		t.Errorf("by default removed %d, want 4 (B..E)", res.GlyphsRemoved)
	}
}

// An overlap of a hundredth of a point or less does not count.
func TestRedactOverlapTolerance(t *testing.T) {
	d := redOpen(t, redTestFile("BT /F1 10 Tf 10 80 Td (ABCD) Tj ET").bytes())
	res, err := d.Redact([]RedactRegion{redRegion(15.995, 79, 22, 91)})
	if err != nil {
		t.Fatal(err)
	}
	// A is 10..16: 0.005 of overlap. B is 16..22.
	if res.GlyphsRemoved != 1 {
		t.Fatalf("removed %d, want 1", res.GlyphsRemoved)
	}
}

func TestRedactVectorPaths(t *testing.T) {
	content := "1 0 0 rg 10 10 30 30 re f\n0 0.6 0 rg 60 10 30 30 re f\n0 0 1 RG 5 w 50 90 m 95 90 l S\nBT /F1 10 Tf 10 80 Td (keep) Tj ET"
	data := redTestFile(content).bytes()
	d := redOpen(t, data)
	res, err := d.Redact([]RedactRegion{redRegion(0, 0, 45, 45), redRegion(70, 86, 80, 100)})
	if err != nil {
		t.Fatal(err)
	}
	if res.PathsRemoved != 2 {
		t.Fatalf("removed %d paths, want 2 (the red square and the wide line)", res.PathsRemoved)
	}
	raw, out := redSave(t, d)
	if bytes.Contains(redEverything(t, raw), []byte("10 10 30 30")) {
		t.Error("the removed rectangle's coordinates are still in the file")
	}
	p, _ := out.Page(0)
	l, _ := p.InterpretToList()
	if n := len(linesOf(l.Text(), "fill")); n != 1 {
		t.Errorf("%d fills left, want the green square", n)
	}
	if got := redPageText(t, out, 0); got != "keep" {
		t.Errorf("text %q", got)
	}
}

// ClipOut keeps the path but draws it outside the area, and never glues the clip to the colour before it.
func TestRedactClipOutDoesNotGlueTokens(t *testing.T) {
	content := "1 0 0 rg 10 10 80 30 re f"
	d := redOpen(t, redTestFile(content).bytes())
	res, err := d.Redact([]RedactRegion{redRegion(40, 0, 60, 100)}, WithRedactClipOut())
	if err != nil {
		t.Fatal(err)
	}
	if res.PathsRemoved != 1 {
		t.Fatalf("%+v", res)
	}
	_, out := redSave(t, d)
	p, _ := out.Page(0)
	l, err := p.InterpretToList()
	if err != nil {
		t.Fatal(err)
	}
	text := l.Text()
	if !strings.Contains(text, "fill") || !strings.Contains(text, "1 0 0") {
		t.Errorf("the fill lost its colour or went:\n%s", text)
	}
	for _, dg := range out.Diagnostics() {
		if strings.Contains(dg.Message, "unknown content operator") {
			t.Errorf("diagnostic: %s", dg.Message)
		}
	}
}

func TestRedactShadingIsDropped(t *testing.T) {
	f := redTestFile("q 10 10 60 40 re W n /Sh0 sh Q BT /F1 10 Tf 10 80 Td (page) Tj ET")
	f.resources = redTestFonts + "/Shading<</Sh0 7 0 R>>"
	f.objs = append(f.objs, "<</ShadingType 2/ColorSpace/DeviceRGB/Coords[10 0 70 0]/Function<</FunctionType 2/Domain[0 1]/C0[1 0 0]/C1[0 0 1]/N 1>>/Extend[true true]>>")
	d := redOpen(t, f.bytes())
	res, err := d.Redact([]RedactRegion{redRegion(20, 20, 30, 30)})
	if err != nil {
		t.Fatal(err)
	}
	if res.PathsRemoved != 1 {
		t.Fatalf("%+v", res)
	}
	raw, _ := redSave(t, d)
	if bytes.Contains(redEverything(t, raw), []byte("ShadingType")) {
		t.Error("the shading is still in the file")
	}
}

// A path painted with a tiling pattern goes whole even in clip-out mode: the cell cannot be cut.
func TestRedactTilingPatternPathGoesWhole(t *testing.T) {
	f := redTestFile("/Pattern cs /P1 scn 10 10 80 30 re f")
	f.resources = redTestFonts + "/Pattern<</P1 7 0 R>>"
	f.objs = append(f.objs, "stream:/PatternType 1/PaintType 1/TilingType 1/BBox[0 0 10 10]/XStep 10/YStep 10/Resources<<"+redTestFonts+">>\nBT /F1 8 Tf 0 0 Td (PATTERNSECRET) Tj ET")
	d := redOpen(t, f.bytes())
	if _, err := d.Redact([]RedactRegion{redRegion(40, 0, 60, 100)}, WithRedactClipOut()); err != nil {
		t.Fatal(err)
	}
	raw, _ := redSave(t, d)
	if bytes.Contains(redEverything(t, raw), []byte("PATTERNSECRET")) {
		t.Error("the pattern cell of a removed path is still in the file")
	}
}

func redImageObj(w, h int, samples []byte) string {
	return fmt.Sprintf("stream:/Type/XObject/Subtype/Image/Width %d/Height %d/ColorSpace/DeviceGray/BitsPerComponent 8\n%s", w, h, samples)
}

func TestRedactImageSamples(t *testing.T) {
	samples := make([]byte, 64)
	for i := range samples {
		samples[i] = byte(100 + i)
	}
	f := redTestFile("q 80 0 0 80 10 10 cm /Im0 Do Q BT /F1 10 Tf 10 95 Td (img) Tj ET", redImageObj(8, 8, samples))
	f.resources = redTestFonts + "/XObject<</Im0 7 0 R>>"
	d := redOpen(t, f.bytes())
	// The image spans 10..90 with 10-point cells; the area covers columns 0..2 of rows 0..2 (from the top).
	res, err := d.Redact([]RedactRegion{redRegion(10, 60, 40, 90)})
	if err != nil {
		t.Fatal(err)
	}
	if res.ImagesBlanked != 1 {
		t.Fatalf("%+v", res)
	}
	_, out := redSave(t, d)
	p, _ := out.Page(0)
	im := redOnlyImage(t, p)
	got, err := im.Decode()
	if err != nil {
		t.Fatal(err)
	}
	if fs := im.Filters(); len(fs) != 1 || fs[0].Name != "FlateDecode" {
		t.Errorf("filters %v", fs)
	}
	for y := 0; y < 8; y++ {
		for x := 0; x < 8; x++ {
			want := samples[y*8+x]
			if x < 3 && y < 3 {
				want = 0
			}
			if got[y*8+x] != want {
				t.Fatalf("sample %d,%d = %d, want %d", x, y, got[y*8+x], want)
			}
		}
	}
}

// An image that two places draw is copied before it is changed.
func TestRedactSharedImageIsCopied(t *testing.T) {
	samples := bytes.Repeat([]byte{200}, 64)
	f := redTestFile("q 40 0 0 40 0 0 cm /Im0 Do Q q 40 0 0 40 50 50 cm /Im0 Do Q", redImageObj(8, 8, samples))
	f.resources = redTestFonts + "/XObject<</Im0 7 0 R>>"
	d := redOpen(t, f.bytes())
	if _, err := d.Redact([]RedactRegion{redRegion(0, 0, 20, 20)}); err != nil {
		t.Fatal(err)
	}
	_, out := redSave(t, d)
	p, _ := out.Page(0)
	xd := p.Resources().Dict("XObject")
	if xd.Len() != 2 {
		t.Fatalf("%d image resources, want the blanked copy and the original", xd.Len())
	}
	blank, whole := 0, 0
	for _, k := range xd.Keys() {
		b, _ := xd.Get(k).(*Stream).Decode()
		if b[7*8] == 0 {
			blank++
		}
		if b[7*8] == 200 && b[63] == 200 {
			whole++
		}
	}
	if blank != 1 || whole != 1 {
		t.Errorf("blank %d, original %d", blank, whole)
	}
}

func TestRedactInlineImageAndUnreadableImageGoWhole(t *testing.T) {
	d := redOpen(t, redTestFile("q 40 0 0 40 0 0 cm BI /W 2 /H 2 /CS /G /BPC 8 ID SECRETDATA EI Q BT /F1 10 Tf 60 80 Td (text) Tj ET").bytes())
	res, err := d.Redact([]RedactRegion{redRegion(0, 0, 20, 20)})
	if err != nil {
		t.Fatal(err)
	}
	if res.ImagesRemoved != 1 {
		t.Fatalf("%+v", res)
	}
	raw, out := redSave(t, d)
	if bytes.Contains(redEverything(t, raw), []byte("SECRETDATA")) || bytes.Contains(redEverything(t, raw), []byte("BI")) {
		t.Error("the inline image survived")
	}
	if redPageText(t, out, 0) != "text" {
		t.Error("the text went with it")
	}
	// A DCT image with no decoder registered cannot be blanked.
	f := redTestFile("q 40 0 0 40 0 0 cm /Im0 Do Q", "stream:/Type/XObject/Subtype/Image/Width 2/Height 2/ColorSpace/DeviceGray/BitsPerComponent 8/Filter/DCTDecode\nSECRETJPEG")
	f.resources = redTestFonts + "/XObject<</Im0 7 0 R>>"
	d = redOpen(t, f.bytes())
	res, err = d.Redact([]RedactRegion{redRegion(0, 0, 20, 20)}, WithRedactDecoders(NewImageDecoders()))
	if err != nil {
		t.Fatal(err)
	}
	if res.ImagesRemoved != 1 || res.ImagesBlanked != 0 {
		t.Fatalf("%+v", res)
	}
	raw, _ = redSave(t, d)
	if bytes.Contains(redEverything(t, raw), []byte("SECRETJPEG")) {
		t.Error("the undecodable image survived")
	}
}

func TestRedactStencilMaskAndSoftMask(t *testing.T) {
	// A 8x8 stencil: all bits 0 (painted). Blanking sets them to 1.
	st := "stream:/Type/XObject/Subtype/Image/Width 8/Height 8/ImageMask true/BitsPerComponent 1\n" + string(make([]byte, 8))
	f := redTestFile("q 80 0 0 80 10 10 cm /Im0 Do Q", st)
	f.resources = redTestFonts + "/XObject<</Im0 7 0 R>>"
	d := redOpen(t, f.bytes())
	if _, err := d.Redact([]RedactRegion{redRegion(10, 60, 40, 90)}); err != nil {
		t.Fatal(err)
	}
	_, out := redSave(t, d)
	p, _ := out.Page(0)
	im := redOnlyImage(t, p)
	got, _ := im.Decode()
	want := []byte{0xe0, 0xe0, 0xe0, 0, 0, 0, 0, 0}
	if !bytes.Equal(got, want) {
		t.Errorf("stencil rows %x, want %x", got, want)
	}

	// A soft mask: the same cells become transparent.
	img := redImageObj(8, 8, bytes.Repeat([]byte{90}, 64))
	img = strings.Replace(img, "/BitsPerComponent 8", "/BitsPerComponent 8/SMask 8 0 R", 1)
	sm := redImageObj(8, 8, bytes.Repeat([]byte{255}, 64))
	f = redTestFile("q 80 0 0 80 10 10 cm /Im0 Do Q", img, sm)
	f.resources = redTestFonts + "/XObject<</Im0 7 0 R>>"
	d = redOpen(t, f.bytes())
	if _, err := d.Redact([]RedactRegion{redRegion(10, 60, 40, 90)}); err != nil {
		t.Fatal(err)
	}
	_, out = redSave(t, d)
	p, _ = out.Page(0)
	im = redOnlyImage(t, p)
	mask := im.Dict().Stream("SMask")
	if mask == nil {
		t.Fatal("the soft mask is gone")
	}
	a, _ := mask.Decode()
	if a[0] != 0 || a[2*8+2] != 0 || a[3*8+3] != 255 || a[63] != 255 {
		t.Errorf("mask samples %v", a[:30])
	}
}

// A form is copied before it is changed; a use the areas do not reach keeps the original.
func TestRedactFormIsCopied(t *testing.T) {
	form := "stream:/Type/XObject/Subtype/Form/BBox[0 0 100 100]/Resources<<" + redTestFonts + ">>\nBT /F1 10 Tf 0 0 Td (FORMSECRET) Tj ET"
	f := redTestFile("q 1 0 0 1 10 70 cm /Fm0 Do Q q 1 0 0 1 10 20 cm /Fm0 Do Q", form)
	f.resources = redTestFonts + "/XObject<</Fm0 7 0 R>>"
	d := redOpen(t, f.bytes())
	res, err := d.Redact([]RedactRegion{redRegion(9, 69, 90, 82)})
	if err != nil {
		t.Fatal(err)
	}
	if res.GlyphsRemoved != 10 {
		t.Fatalf("%+v", res)
	}
	_, out := redSave(t, d)
	text := redPageText(t, out, 0)
	if strings.Count(text, "FORMSECRET") != 1 {
		t.Errorf("text %q: the second use must be unchanged and the first gone", text)
	}
}

func TestRedactFailsClosed(t *testing.T) {
	// A form that uses itself.
	form := "stream:/Type/XObject/Subtype/Form/BBox[0 0 100 100]/Resources<<" + redTestFonts + "/XObject<</Fm0 7 0 R>>>>\n/Fm0 Do BT /F1 10 Tf 0 0 Td (LOOP) Tj ET"
	f := redTestFile("/Fm0 Do BT /F1 10 Tf 10 80 Td (SECRET) Tj ET", form)
	f.resources = redTestFonts + "/XObject<</Fm0 7 0 R>>"
	d := redOpen(t, f.bytes())
	_, err := d.Redact([]RedactRegion{redRegion(0, 0, 100, 100)})
	var re *RedactError
	if !errors.As(err, &re) || !errors.Is(err, ErrRedaction) || re.Page != 0 {
		t.Fatalf("err = %v", err)
	}
	if d.IsRedacted() {
		t.Error("a failed redaction marks the document")
	}
	_, out := redSave(t, d)
	if !strings.Contains(redPageText(t, out, 0), "SECRET") {
		t.Error("the failed call changed the page")
	}
	// A page whose content cannot be decoded.
	bad := redTestFile("not flate").bytes()
	bad = bytes.Replace(bad, []byte("/Length 9>>"), []byte("/Filter/FlateDecode/Length 9>>"), 1)
	d = redOpen(t, bad)
	if _, err := d.Redact([]RedactRegion{redRegion(0, 0, 100, 100)}); !errors.Is(err, ErrRedaction) {
		t.Errorf("undecodable content: %v", err)
	}
}

func TestRedactArguments(t *testing.T) {
	data := redTestFile(redTextContent).bytes()
	ro, _ := OpenBytes(data)
	if _, err := ro.Redact([]RedactRegion{redRegion(0, 0, 10, 10)}); !errors.Is(err, ErrNotEditable) {
		t.Errorf("read-only: %v", err)
	}
	d := redOpen(t, data)
	for name, r := range map[string]RedactRegion{
		"empty":   redRegion(10, 10, 10, 50),
		"page":    {Page: 3, Rect: NewRect(0, 0, 10, 10)},
		"negpage": {Page: -1, Rect: NewRect(0, 0, 10, 10)},
		"colour":  {Rect: NewRect(0, 0, 10, 10), FillColor: []float64{1, 2}},
	} {
		if _, err := d.Redact([]RedactRegion{r}); !errors.Is(err, ErrArgument) {
			t.Errorf("%s: %v", name, err)
		}
	}
	res, err := d.Redact(nil)
	if err != nil || res.PagesProcessed != 0 || d.IsRedacted() {
		t.Errorf("no regions: %+v %v redacted=%v", res, err, d.IsRedacted())
	}
}

func TestRedactIncrementalSaveRefused(t *testing.T) {
	d := redOpen(t, redTestFile(redTextContent).bytes())
	if _, err := d.Redact([]RedactRegion{redRegion(0, 0, 100, 100)}); err != nil {
		t.Fatal(err)
	}
	if !d.IsRedacted() {
		t.Fatal("not marked")
	}
	var buf bytes.Buffer
	if err := d.SaveIncremental(&buf); !errors.Is(err, ErrNotEditable) {
		t.Errorf("incremental save: %v", err)
	}
}

func TestRedactIsDeterministic(t *testing.T) {
	data := redTestFile(redTextContent).bytes()
	var first []byte
	for i := 0; i < 3; i++ {
		d := redOpen(t, data)
		if _, err := d.Redact([]RedactRegion{redRegion(40, 79, 76, 91), redRegion(9, 49, 45, 61)}, WithRedactOverlay(RedactOverlay{})); err != nil {
			t.Fatal(err)
		}
		raw, _ := redSave(t, d)
		if first == nil {
			first = raw
		} else if !bytes.Equal(first, raw) {
			t.Fatal("two runs gave different bytes")
		}
	}
}

func TestRedactOverlay(t *testing.T) {
	d := redOpen(t, redTestFile("BT /F1 10 Tf 10 80 Td (ALPHASECRET) Tj ET").bytes())
	r := redRegion(10, 78, 77, 92)
	r.OverlayText = "REDACTED"
	if _, err := d.Redact([]RedactRegion{r}, WithRedactOverlay(RedactOverlay{TextSize: 9})); err != nil {
		t.Fatal(err)
	}
	raw, out := redSave(t, d)
	if bytes.Contains(redEverything(t, raw), []byte("ALPHASECRET")) {
		t.Error("the text survived")
	}
	if got := redPageText(t, out, 0); got != "REDACTED" {
		t.Errorf("text %q", got)
	}
	p, _ := out.Page(0)
	l, _ := p.InterpretToList()
	if fills := linesOf(l.Text(), "fill"); len(fills) != 1 {
		t.Errorf("fills %v", fills)
	}
	if !strings.Contains(l.Text(), "9 ") {
		t.Errorf("text size 9 not drawn:\n%s", l.Text())
	}
}

func TestRedactMarkedContentText(t *testing.T) {
	content := "/P <</MCID 0/ActualText (ALTSECRET)>> BDC BT /F1 10 Tf 10 80 Td (hidden) Tj ET EMC\n" +
		"/P <</MCID 1/ActualText (OTHERALT)>> BDC BT /F1 10 Tf 10 40 Td (kept) Tj ET EMC"
	f := redTestFile(content)
	f.catalog = "/StructTreeRoot 7 0 R"
	f.pageExtra = "/StructParents 0"
	f.objs = append(f.objs,
		"<</Type/StructTreeRoot/K[8 0 R 9 0 R]>>",
		"<</Type/StructElem/S/P/P 7 0 R/Pg 3 0 R/K 0/ActualText (STRUCTSECRET)/Alt (STRUCTALT)>>",
		"<</Type/StructElem/S/P/P 7 0 R/Pg 3 0 R/K 1/ActualText (STRUCTKEPT)>>")
	d := redOpen(t, f.bytes())
	res, err := d.Redact([]RedactRegion{redRegion(0, 78, 100, 92)})
	if err != nil {
		t.Fatal(err)
	}
	if res.AlternateTextsRemoved != 2 {
		t.Errorf("%+v", res)
	}
	raw, _ := redSave(t, d)
	for _, s := range []string{"ALTSECRET", "STRUCTSECRET", "STRUCTALT"} {
		if bytes.Contains(redEverything(t, raw), []byte(s)) {
			t.Errorf("%s survived", s)
		}
	}
	for _, s := range []string{"OTHERALT", "STRUCTKEPT"} {
		if !bytes.Contains(redEverything(t, raw), []byte(s)) {
			t.Errorf("%s was removed though its content stayed", s)
		}
	}
}

func TestRedactAnnotationsAndFields(t *testing.T) {
	f := redTestFile("BT /F1 10 Tf 10 90 Td (page) Tj ET")
	f.catalog = "/AcroForm 11 0 R"
	f.pageExtra = "/Annots[7 0 R 8 0 R 9 0 R 10 0 R]"
	f.objs = append(f.objs,
		// 7: a note and its pop-up (8) under the area
		"<</Type/Annot/Subtype/Text/Rect[10 10 30 30]/Contents (NOTESECRET)/Popup 8 0 R/P 3 0 R>>",
		"<</Type/Annot/Subtype/Popup/Rect[60 60 90 90]/Parent 7 0 R/Open false>>",
		// 9: a note elsewhere
		"<</Type/Annot/Subtype/Text/Rect[70 10 90 30]/Contents (KEEPNOTE)/P 3 0 R>>",
		// 10: a text field under the area
		"<</Type/Annot/Subtype/Widget/FT/Tx/T(secret)/V(FIELDSECRET)/DV(FIELDSECRET)/Rect[10 40 40 60]/P 3 0 R/AP<</N 12 0 R>>>>",
		"<</Fields[10 0 R]>>",
		"stream:/Type/XObject/Subtype/Form/BBox[0 0 30 20]/Resources<<"+redTestFonts+">>\nBT /F1 8 Tf 1 6 Td (FIELDSECRET) Tj ET")
	data := f.bytes()
	d := redOpen(t, data)
	res, err := d.Redact([]RedactRegion{redRegion(5, 5, 45, 65)})
	if err != nil {
		t.Fatal(err)
	}
	if res.AnnotationsRemoved != 3 || res.FieldsCleared != 1 {
		t.Fatalf("%+v", res)
	}
	raw, out := redSave(t, d)
	for _, s := range []string{"NOTESECRET", "FIELDSECRET"} {
		if bytes.Contains(redEverything(t, raw), []byte(s)) {
			t.Errorf("%s survived", s)
		}
	}
	p, _ := out.Page(0)
	if as := p.Annotations(); len(as) != 1 || as[0].Contents != "KEEPNOTE" {
		t.Errorf("annotations %+v", as)
	}

	// Keeping the annotations clears them and redacts their appearance.
	d = redOpen(t, data)
	res, err = d.Redact([]RedactRegion{redRegion(5, 5, 45, 65)}, WithRedactKeepAnnotations())
	if err != nil {
		t.Fatal(err)
	}
	if res.AnnotationsRemoved != 0 {
		t.Errorf("%+v", res)
	}
	raw, out = redSave(t, d)
	if bytes.Contains(redEverything(t, raw), []byte("NOTESECRET")) || bytes.Contains(redEverything(t, raw), []byte("FIELDSECRET")) {
		t.Error("kept annotation still holds its text")
	}
	p, _ = out.Page(0)
	if len(p.Annotations()) != 4 {
		t.Errorf("%d annotations, want all 4", len(p.Annotations()))
	}
}

func TestApplyRedactAnnotations(t *testing.T) {
	f := redTestFile("BT /F1 10 Tf 10 80 Td (ALPHASECRET) Tj ET BT /F1 10 Tf 10 20 Td (public) Tj ET")
	f.pageExtra = "/Annots[7 0 R]"
	f.objs = append(f.objs, "<</Type/Annot/Subtype/Redact/Rect[5 70 100 95]/QuadPoints[10 91 77 91 10 79 77 79]/IC[0 0 1]/OverlayText(GONE)/P 3 0 R>>")
	data := f.bytes()
	d := redOpen(t, data)
	res, err := d.ApplyRedactAnnotations()
	if err != nil {
		t.Fatal(err)
	}
	if res.RedactAnnotationsApplied != 1 || res.GlyphsRemoved != 11 {
		t.Fatalf("%+v", res)
	}
	raw, out := redSave(t, d)
	if bytes.Contains(redEverything(t, raw), []byte("ALPHASECRET")) || bytes.Contains(redEverything(t, raw), []byte("Redact")) {
		t.Error("text or the annotation survived")
	}
	if got := redPageText(t, out, 0); !strings.Contains(got, "GONE") || !strings.Contains(got, "public") {
		t.Errorf("text %q", got)
	}
	// Nothing to apply: nothing changes and the document is not marked.
	d = redOpen(t, redTestFile(redTextContent).bytes())
	res, err = d.ApplyRedactAnnotations()
	if err != nil || res.RedactAnnotationsApplied != 0 || d.IsRedacted() {
		t.Errorf("%+v %v %v", res, err, d.IsRedacted())
	}
}

func TestRedactMetadata(t *testing.T) {
	xmp := "<?xpacket begin='' id='W5M0MpCehiHzreSzNTczkc9d'?><x:xmpmeta xmlns:x='adobe:ns:meta/'><rdf:RDF xmlns:rdf='http://www.w3.org/1999/02/22-rdf-syntax-ns#'>" +
		"<rdf:Description rdf:about='' xmlns:dc='http://purl.org/dc/elements/1.1/' xmlns:pdf='http://ns.adobe.com/pdf/1.3/' pdf:Producer='Jane Doe Tools'>" +
		"<dc:creator><rdf:Seq><rdf:li>Jane Doe</rdf:li></rdf:Seq></dc:creator><dc:subject><rdf:Bag><rdf:li>Quarterly</rdf:li></rdf:Bag></dc:subject>" +
		"</rdf:Description></rdf:RDF></x:xmpmeta><?xpacket end='w'?>"
	f := redTestFile("BT /F1 10 Tf 10 80 Td (Header) Tj ET")
	f.catalog = "/Metadata 8 0 R/Outlines 9 0 R"
	f.objs = append(f.objs,
		"<</Author (Jane Doe)/Title (Report by jane doe)/Subject (Quarterly)>>",
		"stream:/Type/Metadata/Subtype/XML\n"+xmp,
		"<</Type/Outlines/First 10 0 R/Last 11 0 R/Count 2>>",
		"<</Title (Jane Doe's notes)/Parent 9 0 R/Next 11 0 R/Dest[3 0 R/Fit]>>",
		"<</Title (Appendix)/Parent 9 0 R/Prev 10 0 R/Dest[3 0 R/Fit]>>")
	data := bytes.Replace(f.bytes(), []byte("/Size 64/Root 1 0 R"), []byte("/Size 64/Root 1 0 R/Info 7 0 R"), 1)
	d := redOpen(t, data)
	res, err := d.Redact([]RedactRegion{redRegion(5, 75, 50, 95)}, WithRedactMetadataTerms("JANE DOE"))
	if err != nil {
		t.Fatal(err)
	}
	if res.MetadataCleared != 5 {
		t.Errorf("cleared %d, want 5 (two Info entries, the XMP attribute and element, one outline title)", res.MetadataCleared)
	}
	raw, out := redSave(t, d)
	for _, s := range []string{"Jane", "jane doe", "Doe's"} {
		if bytes.Contains(redEverything(t, raw), []byte(s)) {
			t.Errorf("%q survived", s)
		}
	}
	for _, s := range []string{"Quarterly", "Appendix"} {
		if !bytes.Contains(redEverything(t, raw), []byte(s)) {
			t.Errorf("%q was lost", s)
		}
	}
	if _, ok := out.Info().Get("Author"); ok {
		t.Error("the author is still there")
	}
}

func TestRedactScriptsFilesAndThumbnails(t *testing.T) {
	f := redTestFile("BT /F1 10 Tf 10 80 Td (page) Tj ET")
	f.catalog = "/OpenAction 7 0 R/Names<</JavaScript<</Names[(a) 7 0 R]>>/EmbeddedFiles<</Names[(f.txt) 8 0 R]>>>>"
	f.pageExtra = "/Thumb 10 0 R/Annots[11 0 R 12 0 R]/AA<</O 7 0 R>>"
	f.objs = append(f.objs,
		"<</S/JavaScript/JS (var a='JSSECRET1')>>",
		"<</Type/Filespec/F (f.txt)/EF<</F 9 0 R>>>>",
		"stream:/Type/EmbeddedFile\nEMBEDDEDSECRET",
		"stream:/Subtype/Image/Width 2/Height 1/ColorSpace/DeviceGray/BitsPerComponent 8\nTHUMBSECRET",
		"<</Type/Annot/Subtype/FileAttachment/Rect[10 10 20 20]/FS 8 0 R>>",
		"<</Type/Annot/Subtype/Link/Rect[30 10 40 20]/A<</S/JavaScript/JS (var b='JSSECRET2')>>>>")
	data := f.bytes()
	// Without the options nothing but the redacted page changes.
	d := redOpen(t, data)
	if _, err := d.Redact([]RedactRegion{redRegion(0, 0, 5, 5)}); err != nil {
		t.Fatal(err)
	}
	raw, _ := redSave(t, d)
	for _, s := range []string{"JSSECRET1", "JSSECRET2", "EMBEDDEDSECRET"} {
		if !bytes.Contains(redEverything(t, raw), []byte(s)) {
			t.Errorf("%s was removed without being asked", s)
		}
	}
	if bytes.Contains(redEverything(t, raw), []byte("THUMBSECRET")) {
		t.Error("the thumbnail of a redacted page stayed")
	}
	d = redOpen(t, data)
	if _, err := d.Redact([]RedactRegion{redRegion(0, 0, 5, 5)}, WithRedactRemoveJavaScript(), WithRedactRemoveEmbeddedFiles(), WithRedactRemoveThumbnails()); err != nil {
		t.Fatal(err)
	}
	raw, out := redSave(t, d)
	for _, s := range []string{"JSSECRET", "EMBEDDEDSECRET", "THUMBSECRET", "FileAttachment"} {
		if bytes.Contains(redEverything(t, raw), []byte(s)) {
			t.Errorf("%s survived", s)
		}
	}
	if out.Catalog().Has("OpenAction") || out.Catalog().Dict("Names").Has("JavaScript") {
		t.Error("catalog scripts survived")
	}
}

// Text clipped to an unrelated area stays hidden objects: optional content that is off is still redacted.
func TestRedactHiddenOptionalContent(t *testing.T) {
	f := redTestFile("/OC /Oc0 BDC BT /F1 10 Tf 10 80 Td (HIDDENSECRET) Tj ET EMC")
	f.resources = redTestFonts + "/Properties<</Oc0 7 0 R>>"
	f.catalog = "/OCProperties<</OCGs[7 0 R]/D<</OFF[7 0 R]>>>>"
	f.objs = append(f.objs, "<</Type/OCG/Name(layer)>>")
	d := redOpen(t, f.bytes())
	res, err := d.Redact([]RedactRegion{redRegion(0, 70, 100, 95)})
	if err != nil {
		t.Fatal(err)
	}
	if res.GlyphsRemoved != 12 {
		t.Errorf("%+v", res)
	}
	raw, _ := redSave(t, d)
	if bytes.Contains(redEverything(t, raw), []byte("HIDDENSECRET")) {
		t.Error("hidden text survived")
	}
}

// Resources that nothing selects any more are dropped from a page something was removed from.
func TestRedactPrunesUnusedResources(t *testing.T) {
	d := redOpen(t, redTestFile("BT /F1 10 Tf 10 80 Td (ALPHA) Tj ET BT /F2 10 Tf 10 20 Td (beta) Tj ET").bytes())
	if _, err := d.Redact([]RedactRegion{redRegion(0, 78, 100, 92)}); err != nil {
		t.Fatal(err)
	}
	_, out := redSave(t, d)
	p, _ := out.Page(0)
	fd := p.Resources().Dict("Font")
	if fd.Has("F1") {
		// F1 is no longer shown by anything: at most a bare stand-in remains, never the Courier font.
		if bf, _ := fd.Dict("F1").Name("BaseFont"); bf == "Courier" {
			t.Error("the font of the removed text is still there")
		}
	}
	if !fd.Has("F2") {
		t.Error("the font still in use was dropped")
	}
}

// redOnlyImage returns the one image of a page's resources, whatever it is now called.
func redOnlyImage(t *testing.T, p *Page) *Stream {
	t.Helper()
	xd := p.Resources().Dict("XObject")
	if xd == nil || xd.Len() != 1 {
		t.Fatalf("want one XObject, have %v", xd)
	}
	im, _ := xd.Get(xd.Keys()[0]).(*Stream)
	if im == nil {
		t.Fatal("the XObject is not a stream")
	}
	return im
}

// redEverything returns the file and every stream of it decoded, so that a search sees text a compressed stream hides.
func redEverything(t *testing.T, raw []byte) []byte {
	t.Helper()
	out := append([]byte(nil), raw...)
	d, err := OpenBytes(raw)
	if err != nil {
		t.Fatal(err)
	}
	for n := 1; n < d.ObjectCount(); n++ {
		o, _ := d.Object(n)
		if st, ok := o.(*Stream); ok {
			b, _ := st.Decode()
			out = append(out, b...)
		}
	}
	return out
}
