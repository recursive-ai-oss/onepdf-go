package onepdf

import (
	"errors"
	"testing"

	"recursiveai.org/go/onepdf/device"
)

func TestResolveColorSpace(t *testing.T) {
	doc, err := OpenBytes(minimalPDF())
	if err != nil {
		t.Fatal(err)
	}
	res := NewDict()
	cs := NewDict()
	cs.set("Brand", NewArray(Name("Separation"), Name("Brand"), Name("DeviceRGB"), nil))
	res.set("ColorSpace", cs)

	// Device spaces by name.
	g, err := doc.ResolveColorSpace(Name("DeviceGray"), nil)
	if err != nil || g.Family() != "DeviceGray" || g.Components() != 1 {
		t.Fatalf("gray: %v %v", g, err)
	}
	if c, ok := g.Color(0.5); !ok || c.Comps[0] != 0.5 || c.Space.Kind != device.Gray {
		t.Errorf("gray colour: %+v %v", c, ok)
	}
	if _, ok := g.Color(0.5, 0.5); ok {
		t.Error("wrong operand count accepted")
	}
	if c, _ := g.Color(7); c.Comps[0] != 1 {
		t.Errorf("operand not clamped: %v", c.Comps[0])
	}
	k, _ := doc.ResolveColorSpace(Name("DeviceCMYK"), nil)
	if init := k.Initial(); init.Comps != [4]float64{0, 0, 0, 1} {
		t.Errorf("CMYK initial: %v", init.Comps)
	}

	// Indexed over RGB: lookups come out in the base space.
	idx, err := doc.ResolveColorSpace(NewArray(Name("Indexed"), Name("DeviceRGB"), Int(1), String("\x00\x00\x00\xff\x80\x00")), nil)
	if err != nil || idx.Family() != "Indexed" {
		t.Fatalf("indexed: %v", err)
	}
	c, ok := idx.Color(1)
	if !ok || c.Space.Kind != device.RGB || c.Comps[0] != 1 || c.Comps[2] != 0 || c.Comps[1] < 0.50 || c.Comps[1] > 0.51 {
		t.Errorf("indexed colour: %+v", c)
	}
	if hi, tab, ok := idx.IndexedTable(); !ok || hi != 1 || len(tab) != 6 {
		t.Errorf("table: %d %v %v", hi, tab, ok)
	}
	if idx.Base() == nil || idx.Base().Family() != "DeviceRGB" {
		t.Error("base")
	}
	if d := idx.DefaultDecode(4); len(d) != 2 || d[1] != 15 {
		t.Errorf("indexed decode: %v", d)
	}

	// Separation with a type 2 tint function, found through the resources.
	sep, err := doc.ResolveColorSpace(NewArray(Name("Separation"), Name("Spot"), Name("DeviceGray"), func() Object {
		f := NewDict()
		f.set("FunctionType", Int(2))
		f.set("Domain", nums(0, 1))
		f.set("C0", nums(1))
		f.set("C1", nums(0))
		f.set("N", Int(1))
		return f
	}()), res)
	if err != nil || sep.Components() != 1 || sep.Family() != "Separation" {
		t.Fatalf("separation: %v", err)
	}
	if c, _ := sep.Color(1); c.Space.Kind != device.Gray || c.Comps[0] != 0 {
		t.Errorf("full tint: %+v", c)
	}
	if c := sep.Initial(); c.Comps[0] != 0 {
		t.Errorf("initial tint: %+v", c)
	}

	// Lab: range and default decode.
	lab := NewDict()
	lab.set("WhitePoint", nums(0.95, 1, 1.09))
	lab.set("Range", nums(-50, 50, -60, 60))
	l, err := doc.ResolveColorSpace(NewArray(Name("Lab"), lab), nil)
	if err != nil || l.Components() != 3 {
		t.Fatalf("lab: %v", err)
	}
	if d := l.DefaultDecode(8); len(d) != 6 || d[1] != 100 || d[2] != -50 || d[5] != 60 {
		t.Errorf("lab decode: %v", d)
	}
	if c, _ := l.Color(50, 500, 0); c.Comps[1] != 50 {
		t.Errorf("lab clamp: %v", c.Comps)
	}

	// ICCBased: bytes kept; an unusable profile falls back to the device space.
	good := NewDict()
	good.set("N", Int(3))
	icc, err := doc.ResolveColorSpace(NewArray(Name("ICCBased"), NewStream(good, testICC("RGB "))), nil)
	if err != nil || icc.Family() != "ICCBased" || len(icc.ICCProfile()) != 160 || icc.Final().Kind != device.ICC {
		t.Fatalf("icc: %v", err)
	}
	broken, err := doc.ResolveColorSpace(NewArray(Name("ICCBased"), NewStream(good, []byte("no"))), nil)
	if err != nil || broken.Family() != "DeviceRGB" || broken.ICCProfile() != nil {
		t.Fatalf("broken icc: %v", err)
	}

	// Pattern spaces have no colours.
	pat, err := doc.ResolveColorSpace(Name("Pattern"), nil)
	if err != nil || pat.Components() != 0 || pat.DefaultDecode(8) != nil {
		t.Fatalf("pattern: %v", err)
	}
	if _, ok := pat.Color(); ok {
		t.Error("a pattern space gave a colour")
	}

	// Errors.
	for _, bad := range []Object{nil, Name("Nope"), NewArray(), Int(3), NewArray(Name("Indexed"))} {
		if _, err := doc.ResolveColorSpace(bad, nil); !errors.Is(err, ErrFormat) {
			t.Errorf("%v: %v", bad, err)
		}
	}
	// A name that loops back on itself resolves to nothing.
	self := NewDict()
	self.set("A", Name("A"))
	res2 := NewDict()
	res2.set("ColorSpace", self)
	if _, err := doc.ResolveColorSpace(Name("A"), res2); err == nil {
		t.Error("self-referencing name resolved")
	}
	if str := idx.String(); str == "" {
		t.Error("empty String")
	}
}
