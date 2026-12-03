package onepdf

import (
	"context"
	"errors"
	"strings"
	"testing"

	"recursiveai.org/go/onepdf/device"
)

const fnRedBlue = "<</FunctionType 2/Domain[0 1]/C0[1 0 0]/C1[0 0 1]/N 1>>"

func TestInterpretShadings(t *testing.T) {
	mesh := "\x00\x00\x00\xff\x00\x00" + "\x00\xff\x00\x00\xff\x00" + "\x00\x00\xff\x00\x00\xff"
	for _, c := range []interpCase{
		{name: "axial: evaluator colours at the ends and middle",
			file: interpFile{content: "/Sh sh", resources: "/Shading<</Sh<</ShadingType 2/ColorSpace/DeviceRGB/Coords[0 0 100 0]/Function" + fnRedBlue + ">>>>"},
			want: []string{"shading type=2 cs=rgb fn=1", "extend=00 at-start=(1 0 0) at-mid=(0.5 0 0.5) at-end=(0 0 1)"}},
		{name: "axial: extend flags",
			file: interpFile{content: "/Sh sh", resources: "/Shading<</Sh<</ShadingType 2/ColorSpace/DeviceRGB/Coords[0 0 100 0]/Extend[true false]/Function" + fnRedBlue + ">>>>"},
			want: []string{"extend=10"}},
		{name: "radial",
			file: interpFile{content: "/Sh sh", resources: "/Shading<</Sh<</ShadingType 3/ColorSpace/DeviceRGB/Coords[50 50 0 50 50 40]/Function" + fnRedBlue + ">>>>"},
			want: []string{"shading type=3", "coords=(50 50 0 50 50 40)"}},
		{name: "function-based",
			file: interpFile{content: "/Sh sh", resources: "/Shading<</Sh<</ShadingType 1/ColorSpace/DeviceGray/Domain[0 1 0 1]/Function 5 0 R>>>>",
				objs: []string{fnStream("/FunctionType 4/Domain[0 1 0 1]/Range[0 1]", "{ add 2 div }")}},
			want: []string{"shading type=1 cs=gray", "at-centre=(0.5)"}},
		{name: "free-form triangle mesh",
			file: interpFile{content: "/Sh sh", resources: "/Shading<</Sh 5 0 R>>",
				objs: []string{fnStream("/ShadingType 4/ColorSpace/DeviceRGB/BitsPerCoordinate 8/BitsPerComponent 8/BitsPerFlag 8/Decode[0 100 0 100 0 1 0 1 0 1]", mesh)}},
			want: []string{"shading type=4 cs=rgb", "vertices=3 triangles=1"}},
		{name: "shading pattern used as a fill",
			file: interpFile{content: "/Pattern cs /P scn 0 0 50 50 re f", resources: "/Pattern<</P<</PatternType 2/Shading<</ShadingType 2/ColorSpace/DeviceRGB/Coords[0 0 100 0]/Function" + fnRedBlue + ">>>>>>"},
			want: []string{"pattern-def #1 /P shading", "fill=pattern(#1 /P)"}},
		{name: "shading with a bad type draws nothing",
			file: interpFile{content: "/Sh sh", resources: "/Shading<</Sh<</ShadingType 9/ColorSpace/DeviceRGB>>>>"},
			not:  []string{"shading type"}},
	} {
		c.check(t)
	}
}

func TestInterpretPatterns(t *testing.T) {
	tile := "stream:/Type/Pattern/PatternType 1/PaintType 1/TilingType 1/BBox[0 0 10 10]/XStep 10/YStep 10/Resources<<>>\n1 0 0 rg 0 0 5 5 re f"
	for _, c := range []interpCase{
		{name: "coloured tiling cell is recorded once and referenced",
			file: interpFile{content: "/Pattern cs /P scn 0 0 50 50 re f 50 0 50 50 re f", resources: "/Pattern<</P 5 0 R>>", objs: []string{tile}},
			want: []string{"pattern-def #1 /P tiling paint=1 tile=1 bbox=0 0 10 10 step=10 10", "fill=rgb(1 0 0)", "fill=pattern(#1 /P)"}},
		{name: "uncoloured cell takes the colour given with scn",
			file: interpFile{content: "/CSP cs 0 1 0 /P scn 0 0 50 50 re f", resources: "/ColorSpace<</CSP[/Pattern/DeviceRGB]>>/Pattern<</P 5 0 R>>",
				objs: []string{"stream:/Type/Pattern/PatternType 1/PaintType 2/TilingType 1/BBox[0 0 10 10]/XStep 10/YStep 10/Resources<<>>\n0 0 5 5 re f"}},
			want: []string{"paint=2", "fill=pattern(#1 /P"}},
		{name: "a pattern that uses itself terminates",
			file: interpFile{content: "/Pattern cs /P scn 0 0 50 50 re f", resources: "/Pattern<</P 5 0 R>>",
				objs: []string{"stream:/Type/Pattern/PatternType 1/PaintType 1/TilingType 1/BBox[0 0 10 10]/XStep 10/YStep 10/Resources<</Pattern<</P 5 0 R>>>>\n/Pattern cs /P scn 0 0 5 5 re f"}},
			want: []string{"end-pattern-def", "end-page"}},
	} {
		c.check(t)
	}
}

func TestInterpretFormsAndRecursion(t *testing.T) {
	form := "stream:/Type/XObject/Subtype/Form/BBox[0 0 50 50]/Matrix[2 0 0 2 0 0]\n0 0 5 5 re f"
	for _, c := range []interpCase{
		{name: "form content is clipped to its box under its matrix",
			file: interpFile{content: "/F Do", resources: "/XObject<</F 5 0 R>>", objs: []string{form}},
			want: []string{"clip nonzero M 0 0 L 50 0 L 50 50 L 0 50 Z", "ctm=[2 0 0 -2 0 100]", "fill nonzero M 0 0 L 5 0"}},
		{name: "a form drawn twice runs twice",
			file: interpFile{content: "/F Do /F Do", resources: "/XObject<</F 5 0 R>>", objs: []string{form}},
			want: []string{"pop-clip"}},
		{name: "a form that draws itself stops at the first repeat",
			file: interpFile{content: "/F Do", resources: "/XObject<</F 5 0 R>>",
				objs: []string{"stream:/Type/XObject/Subtype/Form/BBox[0 0 50 50]/Resources<</XObject<</F 5 0 R>>>>\n0 0 5 5 re f /F Do"}},
			want: []string{"fill nonzero M 0 0 L 5 0", "end-page"}},
	} {
		c.check(t)
	}
	// Two forms that draw each other.
	f := interpFile{content: "/A Do", resources: "/XObject<</A 5 0 R>>", objs: []string{
		"stream:/Type/XObject/Subtype/Form/BBox[0 0 50 50]/Resources<</XObject<</B 6 0 R>>>>\n0 0 5 5 re f /B Do",
		"stream:/Type/XObject/Subtype/Form/BBox[0 0 50 50]/Resources<</XObject<</A 5 0 R>>>>\n0 0 6 6 re f /A Do"}}
	text, d := f.run(t)
	if n := len(linesOf(text, "fill")); n != 2 {
		t.Errorf("mutually recursive forms painted %d times, want 2", n)
	}
	if !hasDiag(d, "uses itself") {
		t.Errorf("no diagnostic for the cycle: %v", d.Diagnostics())
	}
}

// A chain of distinct forms deeper than MaxRecursion is cut with a diagnostic
// and the page still ends in balance.
func TestInterpretRecursionDepthLimit(t *testing.T) {
	const depth = 12
	f := interpFile{content: "/F Do", resources: "/XObject<</F 5 0 R>>"}
	for i := 0; i < depth; i++ {
		body := "0 0 1 1 re f"
		if i+1 < depth {
			body += " /F Do"
		}
		next := "<<>>"
		if i+1 < depth {
			next = "<</XObject<</F " + itoa(6+i) + " 0 R>>>>"
		}
		f.objs = append(f.objs, "stream:/Type/XObject/Subtype/Form/BBox[0 0 50 50]/Resources"+next+"\n"+body)
	}
	d, err := OpenBytes(f.bytes(), WithLimits(Limits{MaxRecursion: 4}))
	if err != nil {
		t.Fatal(err)
	}
	p, _ := d.Page(0)
	l, err := p.InterpretToList()
	if err != nil {
		t.Fatalf("depth limit must be lenient, got %v", err)
	}
	if n := len(linesOf(l.Text(), "fill")); n < 1 || n >= depth {
		t.Errorf("painted %d forms with a depth limit of 4 over %d", n, depth)
	}
	if !strings.Contains(l.Text(), "end-page") || strings.Count(l.Text(), "pop-clip") != strings.Count(l.Text(), "clip nonzero") {
		t.Errorf("unbalanced list:\n%s", l.Text())
	}
}

func hasDiag(d *Document, sub string) bool {
	for _, x := range d.Diagnostics() {
		if strings.Contains(x.Message, sub) {
			return true
		}
	}
	return false
}

func TestInterpretGroupsAndSoftMasks(t *testing.T) {
	grp := "stream:/Type/XObject/Subtype/Form/BBox[0 0 50 50]/Group<</S/Transparency/I true>>\n0 0 5 5 re f"
	mask := "stream:/Type/XObject/Subtype/Form/BBox[0 0 100 100]/Group<</S/Transparency/CS/DeviceGray>>\n1 g 0 0 100 100 re f"
	for _, c := range []interpCase{
		{name: "isolated group is bracketed",
			file: interpFile{content: "/F Do", resources: "/XObject<</F 5 0 R>>", objs: []string{grp}},
			want: []string{"begin-group bbox=0 0 50 50 isolated=1 knockout=0", "end-group"}},
		{name: "a group that cannot change the result is not reported",
			file: interpFile{content: "/F Do", resources: "/XObject<</F 5 0 R>>",
				objs: []string{"stream:/Type/XObject/Subtype/Form/BBox[0 0 50 50]/Group<</S/Transparency>>\n0 0 5 5 re f"}},
			not: []string{"begin-group"}},
		{name: "knockout group with constant alpha is reported",
			file: interpFile{content: "/G gs /F Do", resources: "/ExtGState<</G<</ca .5>>>>/XObject<</F 5 0 R>>",
				objs: []string{"stream:/Type/XObject/Subtype/Form/BBox[0 0 50 50]/Group<</S/Transparency/K true>>\n0 0 5 5 re f"}},
			want: []string{"begin-group", "knockout=1"}},
		{name: "luminosity soft mask records its group and marks the state",
			file: interpFile{content: "/G gs 0 0 50 50 re f", resources: "/ExtGState<</G<</SMask<</S/Luminosity/G 5 0 R>>>>>>", objs: []string{mask}},
			want: []string{"begin-softmask id=1 type=luminosity bbox=0 0 100 100", "end-softmask", "sm=1"}},
		{name: "SMask None clears the mask",
			file: interpFile{content: "/G gs /N gs 0 0 50 50 re f", resources: "/ExtGState<</G<</SMask<</S/Alpha/G 5 0 R>>>>/N<</SMask/None>>>>", objs: []string{mask}},
			want: []string{"fill nonzero"}, not: []string{"sm=1 ais"}},
	} {
		c.check(t)
	}
}

func TestInterpretOptionalContent(t *testing.T) {
	file := func(oc string) interpFile {
		return interpFile{content: "/OC /L BDC 0 0 5 5 re f EMC 10 10 5 5 re f", resources: "/Properties<</L 5 0 R>>",
			objs: []string{"<</Type/OCG/Name(Layer)>>"}, catalog: oc}
	}
	off := "/OCProperties<</OCGs[5 0 R]/D<</OFF[5 0 R]>>>>"
	for _, c := range []interpCase{
		{name: "group on by default paints", file: file("/OCProperties<</OCGs[5 0 R]/D<<>>>>"),
			want: []string{"begin-mc /OC", "fill nonzero M 0 0 L 5 0", "fill nonzero M 10 10"}},
		{name: "group off by default hides its content and its marks", file: file(off),
			want: []string{"fill nonzero M 10 10"}, not: []string{"M 0 0 L 5 0", "begin-mc /OC"}},
	} {
		c.check(t)
	}
	// Marked content nested in hidden content stays hidden too.
	nested := file(off)
	nested.content = "/OC /L BDC /Span BMC 0 0 5 5 re f EMC EMC 10 10 5 5 re f"
	if got := nested.text(t); strings.Contains(got, "begin-mc /Span") || strings.Contains(got, "M 0 0 L 5 0") {
		t.Errorf("content nested in a hidden group leaked:\n%s", got)
	}
	// The caller's override beats the configuration in both directions.
	show := WithOptionalContent(func(g *Dict) (bool, bool) { return true, true })
	if got := file(off).text(t, show); !strings.Contains(got, "M 0 0 L 5 0") {
		t.Errorf("override show: group still hidden:\n%s", got)
	}
	hide := WithOptionalContent(func(g *Dict) (bool, bool) { return false, true })
	if got := file("/OCProperties<</OCGs[5 0 R]/D<<>>>>").text(t, hide); strings.Contains(got, "M 0 0 L 5 0") {
		t.Errorf("override hide: group still painted:\n%s", got)
	}
	// A form with /OC is hidden as a whole.
	f := interpFile{content: "/F Do", resources: "/XObject<</F 6 0 R>>", objs: []string{"<</Type/OCG/Name(X)>>",
		"stream:/Type/XObject/Subtype/Form/BBox[0 0 50 50]/OC 5 0 R\n0 0 5 5 re f"}, catalog: "/OCProperties<</OCGs[5 0 R]/D<</OFF[5 0 R]>>>>"}
	if got := f.text(t); strings.Contains(got, "fill") {
		t.Errorf("form with a hidden /OC painted:\n%s", got)
	}
}

func TestInterpretAnnotations(t *testing.T) {
	ap := "stream:/Type/XObject/Subtype/Form/BBox[0 0 10 10]\n1 0 0 rg 0 0 10 10 re f"
	annot := func(extra string, objs ...string) interpFile {
		return interpFile{content: "", pageExtra: "/Annots[6 0 R]",
			objs: append([]string{ap, "<</Type/Annot/Subtype/Square/Rect[20 20 30 30]/AP<</N 5 0 R>>" + extra + ">>"}, objs...)}
	}
	for _, c := range []interpCase{
		{name: "stored appearance is placed in the rectangle",
			file: annot(""), want: []string{"begin-annot", "fill=rgb(1 0 0)", "end-annot"}},
		{name: "hidden annotation is skipped", file: annot("/F 2"), not: []string{"begin-annot"}},
		{name: "NoView annotation is skipped on screen", file: annot("/F 32"), not: []string{"begin-annot"}},
		{name: "annotations without the Print flag are skipped when printing", file: annot("/F 0"), not: []string{"begin-annot"}},
	} {
		if c.name == "annotations without the Print flag are skipped when printing" {
			c.check(t, WithAnnotations(AnnotationsPrint))
			continue
		}
		c.check(t)
	}
	if got := annot("").text(t, WithAnnotations(AnnotationsNone)); strings.Contains(got, "begin-annot") {
		t.Errorf("AnnotationsNone drew an annotation:\n%s", got)
	}
	// With no /AP a markup annotation gets a generated appearance, unless that is switched off.
	gen := interpFile{pageExtra: "/Annots[5 0 R]", objs: []string{"<</Type/Annot/Subtype/Square/Rect[20 20 60 60]/C[1 0 0]/F 4>>"}}
	got := gen.text(t)
	if !strings.Contains(got, "begin-annot") || !strings.Contains(got, "generated=1") || !strings.Contains(got, "stroke") {
		t.Errorf("no generated square:\n%s", got)
	}
	if got := gen.text(t, WithGeneratedAppearances(false)); strings.Contains(got, "begin-annot") {
		t.Errorf("generation off still drew:\n%s", got)
	}
}

func TestInterpretPageGeometry(t *testing.T) {
	for _, c := range []struct {
		name string
		f    interpFile
		opts []InterpretOption
		want string
	}{
		{"rotate 90 swaps the size", interpFile{pageExtra: "/Rotate 90"}, nil, "rotate=90 unit=1 scale=1 size=100 100"},
		{"user unit scales the page", interpFile{pageExtra: "/UserUnit 2"}, nil, "unit=2 scale=2 size=200 200"},
		{"rotation can be switched off", interpFile{pageExtra: "/Rotate 90"}, []InterpretOption{WithRotation(false)}, "rotate=0"},
		{"dpi replaces scale", interpFile{}, []InterpretOption{WithScale(3), WithDPI(144)}, "scale=2 size=200 200"},
		{"crop box defines the page", interpFile{pageExtra: "/CropBox[10 10 60 40]"}, nil, "box=10 10 60 40 name=CropBox"},
		{"media box on request", interpFile{pageExtra: "/CropBox[10 10 60 40]"}, []InterpretOption{WithBox(device.MediaBox)}, "box=0 0 100 100 name=MediaBox"},
	} {
		if got := c.f.text(t, c.opts...); !strings.Contains(got, c.want) {
			t.Errorf("%s: missing %q in\n%s", c.name, c.want, got)
		}
	}
}

func TestInterpretImages(t *testing.T) {
	rgb2 := "\xff\x00\x00\x00\x00\xff\x00\xff\x00\xff\xff\xff"
	img := func(extra, data string) string {
		return fnStream("/Type/XObject/Subtype/Image/Width 2/Height 2/BitsPerComponent 8"+extra, data)
	}
	for _, c := range []interpCase{
		{name: "RGB samples pass through", file: interpFile{content: "/I Do", resources: "/XObject<</I 5 0 R>>", objs: []string{img("/ColorSpace/DeviceRGB", rgb2)}},
			want: []string{"image /I", "data=decoded:2x2"}},
		{name: "image mask is a stencil", file: interpFile{content: "/I Do", resources: "/XObject<</I 5 0 R>>",
			objs: []string{fnStream("/Type/XObject/Subtype/Image/Width 8/Height 1/ImageMask true/BitsPerComponent 1", "\xaa")}},
			want: []string{"data=stencil:8x1"}},
		{name: "inline image", file: interpFile{content: "q 50 0 0 50 0 0 cm BI /W 2 /H 1 /BPC 8 /CS /G ID \x10\xf0 EI Q 0 0 5 5 re f"},
			want: []string{"image inline", "fill nonzero M 0 0 L 5 0"}},
		{name: "unknown colour space draws nothing", file: interpFile{content: "/I Do", resources: "/XObject<</I 5 0 R>>", objs: []string{img("/ColorSpace/Nope", rgb2)}},
			not: []string{"data=decoded"}},
		{name: "image with no decoder is passed on encoded", file: interpFile{content: "/I Do", resources: "/XObject<</I 5 0 R>>",
			objs: []string{fnStream("/Type/XObject/Subtype/Image/Width 2/Height 2/BitsPerComponent 8/ColorSpace/DeviceRGB/Filter/DCTDecode", "notajpeg")}},
			want: []string{"data=encoded"}},
	} {
		c.check(t)
	}
}

func TestInterpretText(t *testing.T) {
	c := interpCase{name: "Courier glyph run advances by its width",
		file: interpFile{content: "BT /F1 12 Tf 10 10 Td (Hi) Tj ET", resources: "/Font<</F1<</Type/Font/Subtype/Type1/BaseFont/Courier>>>>"},
		want: []string{"text font=/F1 size=12 mode=0", "tm=[1 0 0 1 10 10]", "adv=14.4 0 codes=4869"}}
	c.check(t)
}

func TestInterpretLimitsAndCancel(t *testing.T) {
	f := interpFile{content: strings.Repeat("q 0 0 1 1 re f Q ", 50)}
	d, err := OpenBytes(f.bytes(), WithLimits(Limits{MaxOperators: 40}))
	if err != nil {
		t.Fatal(err)
	}
	p, _ := d.Page(0)
	l, err := p.InterpretToList()
	if !errors.Is(err, ErrLimit) {
		t.Fatalf("err = %v, want ErrLimit", err)
	}
	txt := l.Text()
	if !strings.Contains(txt, "end-page") || len(linesOf(txt, "fill")) == 0 || len(linesOf(txt, "fill")) >= 50 {
		t.Errorf("a stopped page keeps what came before, closed:\n%s", txt)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	d2, _ := OpenBytes(f.bytes())
	p2, _ := d2.Page(0)
	if err := p2.InterpretContext(ctx, device.Base{}); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled run returned %v", err)
	}
}

// imageDevice keeps the images a page draws.
type imageDevice struct {
	device.Base
	images []*device.Image
}

func (d *imageDevice) DrawImage(img *device.Image, _ *device.State) { d.images = append(d.images, img) }

func drawnImages(t *testing.T, f interpFile) []*device.Image {
	t.Helper()
	d, err := OpenBytes(f.bytes())
	if err != nil {
		t.Fatal(err)
	}
	p, _ := d.Page(0)
	dev := &imageDevice{}
	if err := p.Interpret(dev); err != nil {
		t.Fatal(err)
	}
	return dev.images
}

// Image samples reach the device in the final colour space, whatever space
// the image was stored in (ISO 32000-2 8.6, 8.9.5).
func TestInterpretImageColourConversion(t *testing.T) {
	img := func(extra, data string) interpFile {
		return interpFile{content: "/I Do", resources: "/XObject<</I 5 0 R>>" + "/ColorSpace<</S[/Separation/Foo/DeviceRGB 6 0 R]>>",
			objs: []string{fnStream("/Type/XObject/Subtype/Image/Width 2/Height 1/BitsPerComponent 8"+extra, data),
				"<</FunctionType 2/Domain[0 1]/C0[1 1 1]/C1[1 0 0]/N 1>>"}}
	}
	for _, c := range []struct {
		name  string
		f     interpFile
		space device.Space
		want  []byte
	}{
		{"indexed through its palette", img("/ColorSpace[/Indexed/DeviceRGB 1 <ff0000 0000ff>]", "\x01\x00"), device.RGB, []byte{0, 0, 255, 255, 0, 0}},
		{"separation through its tint transform", img("/ColorSpace/S", "\x00\xff"), device.RGB, []byte{255, 255, 255, 255, 0, 0}},
		{"gray stays gray", img("/ColorSpace/DeviceGray", "\x10\xf0"), device.Gray, []byte{0x10, 0xf0}},
		{"decode array inverts", img("/ColorSpace/DeviceGray/Decode[1 0]", "\x00\xff"), device.Gray, []byte{255, 0}},
	} {
		got := drawnImages(t, c.f)
		if len(got) != 1 || got[0].Kind != device.ImageDecoded {
			t.Errorf("%s: images %v", c.name, got)
			continue
		}
		if got[0].Space.Kind != c.space || string(got[0].Samples) != string(c.want) {
			t.Errorf("%s: space %v samples % x, want %v % x", c.name, got[0].Space.Kind, got[0].Samples, c.space, c.want)
		}
	}
}

// A registered decoder's samples go through the same conversion.
func TestInterpretImageDecoderRegistry(t *testing.T) {
	set := NewImageDecoders()
	set.Register("DCTDecode", ImageDecoderFunc(func(req *ImageRequest) (*DecodedImage, error) {
		return &DecodedImage{Width: 2, Height: 1, Components: 3, BitsPerComponent: 8, Samples: []byte{1, 2, 3, 4, 5, 6}}, nil
	}))
	f := interpFile{content: "/I Do", resources: "/XObject<</I 5 0 R>>",
		objs: []string{fnStream("/Type/XObject/Subtype/Image/Width 9/Height 9/BitsPerComponent 8/ColorSpace/DeviceRGB/Filter/DCTDecode", "jpeg")}}
	d, err := OpenBytes(f.bytes(), WithImageDecoders(set))
	if err != nil {
		t.Fatal(err)
	}
	p, _ := d.Page(0)
	dev := &imageDevice{}
	if err := p.Interpret(dev); err != nil {
		t.Fatal(err)
	}
	if len(dev.images) != 1 || dev.images[0].Kind != device.ImageDecoded || dev.images[0].Width != 2 || string(dev.images[0].Samples) != "\x01\x02\x03\x04\x05\x06" {
		t.Fatalf("decoded image: %+v", dev.images)
	}
}

type meshDevice struct {
	device.Base
	meshes []*device.Mesh
}

func (d *meshDevice) PaintShading(sh *device.Shading, _ *device.State) {
	if sh.Mesh != nil {
		d.meshes = append(d.meshes, sh.Mesh)
	}
}

// A Coons patch mesh reports each patch's control grid in row-major order,
// with the interior points derived, and its four corner parameters.
func TestInterpretPatchMeshData(t *testing.T) {
	pts := [][2]byte{{10, 10}, {10, 40}, {10, 60}, {10, 90}, {40, 90}, {60, 90}, {90, 90}, {90, 60}, {90, 40}, {90, 10}, {60, 10}, {40, 10}}
	data := []byte{0}
	for _, p := range pts {
		data = append(data, p[0], p[1])
	}
	data = append(data, 255, 0, 0, 0, 255, 0, 0, 0, 255, 255, 255, 0)
	f := interpFile{content: "/Sh sh", resources: "/Shading<</Sh 5 0 R>>",
		objs: []string{fnStream("/ShadingType 6/ColorSpace/DeviceRGB/BitsPerCoordinate 8/BitsPerComponent 8/BitsPerFlag 8/Decode[0 255 0 255 0 1 0 1 0 1]", string(data))}}
	d, err := OpenBytes(f.bytes())
	if err != nil {
		t.Fatal(err)
	}
	p, _ := d.Page(0)
	dev := &meshDevice{}
	if err := p.Interpret(dev); err != nil {
		t.Fatal(err)
	}
	if len(dev.meshes) != 1 {
		t.Fatalf("%d meshes", len(dev.meshes))
	}
	m := dev.meshes[0]
	if m.Patches != 1 || len(m.PatchPoints) != 32 || len(m.PatchParameters) != 12 {
		t.Fatalf("patches %d, points %d, parameters %d", m.Patches, len(m.PatchPoints), len(m.PatchParameters))
	}
	// Row 0 is the first four stream points, row 1 starts with the last
	// stream point and ends with the fifth, row 3 runs back along the far edge.
	row := func(r int) []float64 { return m.PatchPoints[8*r : 8*r+8] }
	for r, want := range map[int][]float64{
		0: {10, 10, 10, 40, 10, 60, 10, 90},
		3: {90, 10, 90, 40, 90, 60, 90, 90},
	} {
		if !near(row(r), want) {
			t.Errorf("row %d = %v, want %v", r, row(r), want)
		}
	}
	if r := row(1); r[0] != 40 || r[1] != 10 || r[6] != 40 || r[7] != 90 {
		t.Errorf("row 1 = %v", r)
	}
	if r := row(1); !(r[2] > 10 && r[2] < 90 && r[3] > 10 && r[3] < 90) {
		t.Errorf("derived interior point p11 = (%v %v) is outside the patch", r[2], r[3])
	}
	if !near(m.PatchParameters, []float64{1, 0, 0, 0, 1, 0, 0, 0, 1, 1, 1, 0}) {
		t.Errorf("parameters %v", m.PatchParameters)
	}
}
