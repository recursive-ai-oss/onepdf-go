package onepdf

import (
	"testing"

	"recursiveai.org/go/onepdf/device"
)

// structRecorder keeps the structured data a device is given.
type structRecorder struct {
	device.Base
	mcs    []device.MarkedContent
	annots []device.Annotation
	fonts  []*device.Font
}

func (r *structRecorder) BeginMarkedContent(mc *device.MarkedContent) { r.mcs = append(r.mcs, *mc) }
func (r *structRecorder) BeginAnnotation(a *device.Annotation)        { r.annots = append(r.annots, *a) }
func (r *structRecorder) ShowText(run *device.GlyphRun, _ *device.State) {
	r.fonts = append(r.fonts, run.Font)
}

func TestDeviceMarkedContentData(t *testing.T) {
	f := interpFile{
		content:   "/P <</MCID 3/Lang(en-GB)/ActualText(fi)>> BDC 0 0 5 5 re f EMC /Span /Pr BDC EMC /Artifact BMC EMC /OC /L BDC EMC",
		resources: "/Properties<</Pr<</MCID 0/Alt(a figure)/E(Mister)>>/L 5 0 R>>",
		objs:      []string{"<</Type/OCG/Name(Layer one)>>"},
	}
	d, err := OpenBytes(f.bytes())
	if err != nil {
		t.Fatal(err)
	}
	p, _ := d.Page(0)
	rec := &structRecorder{}
	if err := p.Interpret(rec); err != nil {
		t.Fatal(err)
	}
	if len(rec.mcs) != 4 {
		t.Fatalf("%d sequences", len(rec.mcs))
	}
	a, b, c, o := rec.mcs[0], rec.mcs[1], rec.mcs[2], rec.mcs[3]
	if a.Tag != "P" || !a.HasMCID || a.MCID != 3 || a.Lang != "en-GB" || a.ActualText != "fi" || a.Props == "" {
		t.Errorf("inline props: %+v", a)
	}
	if !b.HasMCID || b.MCID != 0 || b.Alt != "a figure" || b.Expansion != "Mister" {
		t.Errorf("resource props (MCID 0 is present): %+v", b)
	}
	if c.HasMCID || c.Props != "" || c.Lang != "" {
		t.Errorf("BMC: %+v", c)
	}
	if o.Tag != "OC" || o.Group != "Layer one" || o.HasMCID {
		t.Errorf("OC: %+v", o)
	}
}

func TestDeviceAnnotationIdentity(t *testing.T) {
	f := interpFile{pageExtra: "/Annots[5 0 R]",
		objs: []string{"<</Type/Annot/Subtype/Square/Rect[20 20 60 60]/C[1 0 0]/F 4/NM(note-1)/Contents<FEFF00480069>/T(Ann)/AS/On>>"}}
	d, err := OpenBytes(f.bytes())
	if err != nil {
		t.Fatal(err)
	}
	p, _ := d.Page(0)
	rec := &structRecorder{}
	if err := p.Interpret(rec); err != nil {
		t.Fatal(err)
	}
	if len(rec.annots) != 1 {
		t.Fatalf("%d annotations", len(rec.annots))
	}
	a := rec.annots[0]
	if a.Subtype != "Square" || a.Name != "note-1" || a.Contents != "Hi" || a.Title != "Ann" || a.State != "On" || a.Object != 5 {
		t.Errorf("annotation: %+v", a)
	}
}

func TestDeviceFontDescriptor(t *testing.T) {
	f := interpFile{
		content:   "BT /F1 12 Tf (A) Tj ET BT /F2 12 Tf (A) Tj ET",
		resources: "/Font<</F1 5 0 R/F2 7 0 R>>",
		objs: []string{
			"<</Type/Font/Subtype/Type1/BaseFont/Helvetica-Bold/FontDescriptor 6 0 R>>",
			"<</Type/FontDescriptor/FontName/Helvetica-Bold/Flags 262178/FontFamily(Helvetica)/FontWeight 700/FontStretch/Condensed/ItalicAngle -12/Ascent 718/Descent -207/CapHeight 718/StemV 140>>",
			"<</Type/Font/Subtype/Type1/BaseFont/Courier>>",
		},
	}
	d, err := OpenBytes(f.bytes())
	if err != nil {
		t.Fatal(err)
	}
	p, _ := d.Page(0)
	rec := &structRecorder{}
	if err := p.Interpret(rec); err != nil {
		t.Fatal(err)
	}
	if len(rec.fonts) != 2 {
		t.Fatalf("%d runs", len(rec.fonts))
	}
	f1, f2 := rec.fonts[0], rec.fonts[1]
	ds := f1.Descriptor
	if f1.Subtype != "Type1" || ds == nil {
		t.Fatalf("font 1: %+v", f1)
	}
	if ds.FontName != "Helvetica-Bold" || ds.Family != "Helvetica" || ds.Weight != 700 || ds.Stretch != "Condensed" ||
		ds.ItalicAngle != -12 || ds.Ascent != 718 || ds.Descent != -207 || ds.CapHeight != 718 || ds.StemV != 140 || ds.Embedded {
		t.Errorf("descriptor: %+v", ds)
	}
	// 262178 = serif (2) + nonsymbolic (32) + force bold (1<<18).
	if !ds.Serif() || !ds.Nonsymbolic() || !ds.ForceBold() || ds.FixedPitch() || ds.Italic() || ds.Symbolic() {
		t.Errorf("flags %d", ds.Flags)
	}
	if f2.Descriptor != nil || f2.Subtype != "Type1" {
		t.Errorf("font without a descriptor: %+v", f2)
	}
}

func TestFontDescriptorOf(t *testing.T) {
	desc := NewDict()
	desc.Set("Flags", Int(1))
	desc.Set("FontFile3", Int(1)) // presence is what counts
	desc.Set("FontFamily", String("Fam"))
	desc2 := NewDict()
	desc2.Set("FontDescriptor", desc)
	desc2.Set("Subtype", Name("CIDFontType0"))
	type0 := NewDict()
	type0.Set("Subtype", Name("Type0"))
	type0.Set("DescendantFonts", NewArray(desc2))
	got := fontDescriptorOf(nil, type0)
	if got == nil || !got.Embedded || got.Program != "FontFile3" || !got.FixedPitch() || got.Family != "Fam" {
		t.Fatalf("type 0 descriptor: %+v", got)
	}
	if fontDescriptorOf(nil, NewDict()) != nil {
		t.Error("descriptor from nothing")
	}
}

// Old-style implementations compile against the extended types: a device that
// only embeds Base, and a decoder with no context method.
type oldDevice struct{ device.Base }

var (
	_ device.Device = oldDevice{}
	_ ImageDecoder  = plainDecoder{}
	_ ImageDecoder  = (*ctxDecoder)(nil)

	_ ContextImageDecoder = (*ctxDecoder)(nil)
)

func TestOldDeviceStillWorks(t *testing.T) {
	f := interpFile{content: "/P <</MCID 1>> BDC 0 0 5 5 re f EMC", pageExtra: "/Annots[5 0 R]",
		objs: []string{"<</Type/Annot/Subtype/Square/Rect[20 20 60 60]/C[1 0 0]/F 4>>"}}
	d, err := OpenBytes(f.bytes())
	if err != nil {
		t.Fatal(err)
	}
	p, _ := d.Page(0)
	if err := p.Interpret(oldDevice{}); err != nil {
		t.Fatal(err)
	}
	// The display list text, a comparison format, is unchanged by the new data.
	l, err := p.InterpretToList()
	if err != nil {
		t.Fatal(err)
	}
	if l.Text() == "" {
		t.Fatal("empty list text")
	}
}
