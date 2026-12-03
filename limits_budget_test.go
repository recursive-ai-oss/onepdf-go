package onepdf

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"recursiveai.org/go/onepdf/device"
)

// countDev counts what a page paints.
type countDev struct {
	device.Base
	fills, shadings int
}

func (c *countDev) FillPath(*device.Path, device.FillRule, *device.State) { c.fills++ }
func (c *countDev) PaintShading(*device.Shading, *device.State)           { c.shadings++ }

func interpretCount(t *testing.T, f interpFile, strict bool, lim Limits) (*countDev, *Document, error) {
	t.Helper()
	opts := []Option{WithLimits(lim)}
	if strict {
		opts = append(opts, WithStrict())
	}
	d, err := OpenBytes(f.bytes(), opts...)
	if err != nil {
		t.Fatal(err)
	}
	p, err := d.Page(0)
	if err != nil {
		t.Fatal(err)
	}
	dev := &countDev{}
	return dev, d, p.Interpret(dev)
}

const longTint = "stream:/FunctionType 4/Domain[0 1]/Range[0 1 0 1 0 1]\n{ 1 mul 1 mul 1 mul 1 mul 1 mul 1 mul 1 mul 1 mul 1 mul 1 mul 1 mul 1 mul 1 mul 1 mul 1 mul 1 mul 1 mul 1 mul 1 mul 1 mul 1 mul 1 mul 1 mul 1 mul 1 mul 1 mul 1 mul 1 mul 1 mul 1 mul 1 mul 1 mul 1 mul }"

// A tint transform that can run past the operation budget is not evaluated:
// the fill that uses it is left out with a warning, and a strict document
// stops the page with a limit error instead.
func TestType4OverBudgetTintIsSkipped(t *testing.T) {
	f := interpFile{
		content:   "/CS1 cs 0.5 scn 0 0 10 10 re f 0 g 20 20 5 5 re f",
		resources: "/ColorSpace<</CS1[/Separation/Spot/DeviceRGB 5 0 R]>>",
		objs:      []string{longTint},
	}
	dev, d, err := interpretCount(t, f, false, Limits{MaxFunctionOps: 20})
	if err != nil || dev.fills != 1 || !hasDiag(d, "operation limit") {
		t.Fatalf("lenient: fills %d, err %v, diagnostics %v", dev.fills, err, d.Diagnostics())
	}
	// Within the budget the same file paints both.
	dev, _, err = interpretCount(t, f, false, Limits{})
	if err != nil || dev.fills != 2 {
		t.Fatalf("default budget: fills %d, err %v", dev.fills, err)
	}
	_, _, err = interpretCount(t, f, true, Limits{MaxFunctionOps: 20})
	if !errors.Is(err, ErrLimit) {
		t.Fatalf("strict: %v, want a limit error", err)
	}
}

// A shading whose function can run out of operations is not delivered.
func TestType4OverBudgetShadingIsSkipped(t *testing.T) {
	f := interpFile{
		content:   "/Sh1 sh",
		resources: "/Shading<</Sh1<</ShadingType 2/ColorSpace/DeviceRGB/Coords[0 0 10 0]/Function 5 0 R>>>>",
		objs:      []string{longTint},
	}
	dev, d, err := interpretCount(t, f, false, Limits{MaxFunctionOps: 20})
	if err != nil || dev.shadings != 0 || !hasDiag(d, "operation limit") {
		t.Fatalf("shadings %d, err %v, diagnostics %v", dev.shadings, err, d.Diagnostics())
	}
	dev, _, _ = interpretCount(t, f, false, Limits{})
	if dev.shadings != 1 {
		t.Fatalf("default budget: shadings %d", dev.shadings)
	}
}

// Only the longest path counts: a long branch that no input takes is still
// over the budget, and a long program under it is not.
func TestLongestPath(t *testing.T) {
	f := &psFunc{}
	if !f.compile([]byte("{ dup 0.5 gt { 1 add 1 add 1 add 1 add } { 1 add } ifelse }")) {
		t.Fatal("compile")
	}
	if got := f.longestPath(); got != 4+8+1 {
		t.Fatalf("longest path %d", got)
	}
}

func TestDeviceCallAndGlyphBoundsAreConfigurable(t *testing.T) {
	d, err := OpenBytes(interpFile{content: strings.Repeat("0 0 1 1 re f\n", 50)}.bytes(), WithLimits(Limits{MaxDeviceCalls: 10}))
	if err != nil {
		t.Fatal(err)
	}
	if got := d.Limits().MaxDeviceCalls; got != 10 {
		t.Fatalf("MaxDeviceCalls %d", got)
	}
	p, _ := d.Page(0)
	dev := &countDev{}
	if err := p.Interpret(dev); !errors.Is(err, ErrLimit) || dev.fills != 10 {
		t.Fatalf("err %v after %d fills", err, dev.fills)
	}
	def := DefaultLimits()
	if def.MaxDeviceCalls != 1<<21 || def.MaxGlyphs != 1<<19 {
		t.Fatalf("defaults %d, %d", def.MaxDeviceCalls, def.MaxGlyphs)
	}
	// No bound with a negative value.
	d, _ = OpenBytes(interpFile{content: strings.Repeat("0 0 1 1 re f\n", 50)}.bytes(), WithLimits(Limits{MaxDeviceCalls: -1}))
	p, _ = d.Page(0)
	dev = &countDev{}
	if err := p.Interpret(dev); err != nil || dev.fills != 50 {
		t.Fatalf("unbounded: %v, %d", err, dev.fills)
	}

	text := interpFile{content: "BT /F1 12 Tf (" + strings.Repeat("a", 300) + ") Tj ET", resources: "/Font<</F1<</Type/Font/Subtype/Type1/BaseFont/Helvetica>>>>"}
	d, _ = OpenBytes(text.bytes(), WithLimits(Limits{MaxGlyphs: 100}))
	p, _ = d.Page(0)
	if err := p.Interpret(&countDev{}); !errors.Is(err, ErrLimit) {
		t.Fatalf("glyph bound: %v", err)
	}
	if _, err := p.Text(); !errors.Is(err, ErrLimit) {
		t.Fatalf("glyph bound in extraction: %v", err)
	}
}

// XMP past MaxMetadata is ignored with a warning; the decoder stops at the
// bound, so a small compressed packet cannot grow past it first.
func TestXMPBound(t *testing.T) {
	big := bytes.Repeat([]byte("<!-- -->"), 400)
	b := newPDF("1.7")
	offs := map[int]int{0: 0}
	offs[1] = b.obj(1, 0, "<</Type/Catalog/Pages 2 0 R/Metadata 4 0 R>>")
	offs[2] = b.obj(2, 0, "<</Type/Pages/Kids[3 0 R]/Count 1>>")
	offs[3] = b.obj(3, 0, "<</Type/Page/Parent 2 0 R/MediaBox[0 0 9 9]>>")
	offs[4] = b.stream(4, "/Type/Metadata/Subtype/XML", big)
	b.table(offs, "/Size 5/Root 1 0 R")
	d, err := OpenBytes(b.bytes(), WithLimits(Limits{MaxMetadata: int64(len(big))}))
	if err != nil {
		t.Fatal(err)
	}
	if d.XMP() == nil {
		t.Fatal("XMP at the bound is read")
	}
	d, _ = OpenBytes(b.bytes(), WithLimits(Limits{MaxMetadata: int64(len(big)) - 1}))
	if d.XMP() != nil || !hasDiag(d, "MaxMetadata") {
		t.Fatalf("XMP past the bound: diagnostics %v", d.Diagnostics())
	}
	for _, x := range d.Diagnostics() {
		if strings.Contains(x.Message, "MaxMetadata") && x.Severity != DiagWarning {
			t.Fatalf("severity %v, want a warning", x.Severity)
		}
	}
}

// Generated appearances stop at MaxAppearanceItems quadrilaterals and
// MaxAppearanceText characters, each with a warning.
func TestAppearanceBounds(t *testing.T) {
	quads := strings.Repeat("0 10 10 10 0 0 10 0 ", 30)
	hl := interpFile{pageExtra: "/Annots[5 0 R]", objs: []string{"<</Type/Annot/Subtype/Highlight/Rect[0 0 100 100]/F 4/C[1 1 0]/QuadPoints[" + quads + "]>>"}}
	d, err := OpenBytes(hl.bytes(), WithLimits(Limits{MaxAppearanceItems: 7}))
	if err != nil {
		t.Fatal(err)
	}
	p, _ := d.Page(0)
	dev := &countDev{}
	if err := p.Interpret(dev); err != nil || dev.fills != 7 || !hasDiag(d, "MaxAppearanceItems") {
		t.Fatalf("fills %d, err %v, diagnostics %v", dev.fills, err, d.Diagnostics())
	}

	ft := interpFile{pageExtra: "/Annots[5 0 R]", objs: []string{"<</Type/Annot/Subtype/FreeText/Rect[0 0 100 100]/F 4/DA(/Helv 8 Tf 0 g)/Contents(" + strings.Repeat("i", 500) + ")>>"}}
	d, _ = OpenBytes(ft.bytes(), WithLimits(Limits{MaxAppearanceText: 40}))
	p, _ = d.Page(0)
	if _, err := p.InterpretToList(); err != nil || !hasDiag(d, "MaxAppearanceText") {
		t.Fatalf("err %v, diagnostics %v", err, d.Diagnostics())
	}
}
