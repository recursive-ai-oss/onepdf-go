package sign_test

import "testing"

// What counts as empty when a signed field is filled: nothing, an empty string
// or a lone byte order mark, and for a choice field an empty list.
func TestEmptySignedValue(t *testing.T) {
	p := newLaterPKI(t)
	field := func(extra string) string {
		return "<</Type/Annot/Subtype/Widget/Rect[10 10 190 40]/T(f)/F 4/P 3 0 R/DA(/F1 12 Tf 0 g)" + extra + ">>"
	}
	form := "/Type/XObject/Subtype/Form/BBox[0 0 180 30]/Resources<</Font<</F1 6 0 R>>>>"
	fill := stream(form, "BT /F1 12 Tf 0 g 2 10 Td (Pay 999) Tj ET")
	const choice = "/FT/Ch/Opt[(a)(Pay 999)]"
	for _, c := range []struct{ name, signed, filled, want string }{
		{"text without a value", "/FT/Tx", "/FT/Tx", vAllowed},
		{"text with an empty string", "/FT/Tx/V()", "/FT/Tx", vAllowed},
		{"choice with an empty list", choice + "/V[]", choice, vAllowed},
		{"choice with an empty list and a drawing", choice + "/V[]/AP<</N 62 0 R>>", choice, vUnchecked},
		{"text with an empty list", "/FT/Tx/V[]", "/FT/Tx", vUnchecked},
		{"text with an empty name", "/FT/Tx/V/", "/FT/Tx", vUnchecked},
		{"choice with an empty name", choice + "/V/", choice, vUnchecked},
	} {
		t.Run(c.name, func(t *testing.T) {
			o := baseObjects()
			o[1] = "<</Type/Catalog/Pages 2 0 R/AcroForm<</Fields[40 0 R]>>>>"
			o[3] = pageWith("[10 0 R 40 0 R]")
			o[40] = field(c.signed)
			o[62] = stream(form, "0 0 180 30 re f")
			signed := p.sign(t, buildBase(o, nil), 0)
			final := update(t, signed, revision{objs: map[int]string{40: field(c.filled + "/V(Pay 999)/AP<</N 61 0 R>>"), 61: fill}})
			p.want(t, c.name, 0, final, c.want)
		})
	}
}

// Only text and list fields are filled in: a push button takes no value.
func TestPushButtonValue(t *testing.T) {
	p := newLaterPKI(t)
	field := func(extra string) string {
		return "<</Type/Annot/Subtype/Widget/Rect[10 10 190 40]/T(f)/F 4/P 3 0 R/FT/Btn/Ff 65536" + extra + ">>"
	}
	o := baseObjects()
	o[1] = "<</Type/Catalog/Pages 2 0 R/AcroForm<</Fields[40 0 R]>>>>"
	o[3] = pageWith("[10 0 R 40 0 R]")
	o[40] = field("")
	for _, level := range []int{0, 2, 3} {
		signed := p.sign(t, buildBase(o, nil), level)
		for _, value := range []string{"/V/Pay999", "/V(Pay 999)"} {
			p.notAllowed(t, update(t, signed, revision{objs: map[int]string{40: field(value)}}), value)
		}
	}
}
