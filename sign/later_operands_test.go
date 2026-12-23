package sign_test

import (
	"testing"

	"recursiveai.org/go/onepdf/sign"
)

// TestFormOperands: an appearance that draws a form paints nothing only if the
// operator that draws it has that form's name and no other operand.
func TestFormOperands(t *testing.T) {
	p := newLaterPKI(t)
	for _, c := range []struct{ name, content, want string }{
		{"one-name", "q 1 0 0 1 0 0 cm /Blank Do Q", vAllowed},
		{"two-names", "/Text /Blank Do", vUnchecked},
		{"number-after", "/Blank 1 Do", vUnchecked},
		{"constant-after", "/Blank true Do", vUnchecked},
		{"no-operand", "/Blank q Do Q", vUnchecked},
		{"string", "(Blank) Do", vUnchecked},
		{"name-in-array", "[/Blank] Do", vUnchecked},
		{"name-in-dictionary", "<</N /Blank>> Do", vUnchecked},
		{"operator-in-array", "[ /Blank Do ]", vUnchecked},
		{"array-left-open", "/Blank Do [", vUnchecked},
		{"containers-crossed", "/Tx <<] BDC EMC", vUnchecked},
		{"damaged-number", "0 0 100 14 re 0f", vUnchecked},
	} {
		t.Run(c.name, func(t *testing.T) {
			objs := formBase()
			objs[fEmpty] = widget(10, "/FT/Tx/T(Name)/AP<</N 28 0 R>>")
			objs[28] = stream("/Type/XObject/Subtype/Form/BBox[0 0 100 14]/Resources<</XObject<</Blank 30 0 R/Text 31 0 R>>>>", c.content)
			objs[30] = drawnAP("/Tx BMC EMC")
			objs[31] = drawnAP("BT /F1 10 Tf 2 3 Td (Pay 100) Tj ET")
			signed := p.sign(t, buildBase(objs, nil), 0)
			final := update(t, signed, revision{objs: map[int]string{fEmpty: widget(10, "/FT/Tx/T(Name)/V(Pay 999)/AP<</N 101 0 R>>"), 101: textAP("Pay 999")}})
			p.want(t, "operands-"+c.name, 0, final, c.want)
		})
	}
}

// TestSelectedEntries: the selected entries of a list are part of its value.
func TestSelectedEntries(t *testing.T) {
	p := newLaterPKI(t)
	list := func(entries string) string {
		return widget(110, "/FT/Ch/T(Town)/Opt[(Pay 100)(Pay 999999)]"+entries)
	}
	readOnly := func(entries string) string { return list("/Ff 1" + entries) }
	for _, c := range []struct {
		name   string
		signed string
		ups    []string
		want   string
	}{
		{"filled-moved", list("/V(Pay 100)/I[0]"), []string{list("/V(Pay 100)/I[1]")}, vUnchecked},
		{"filled-added", list("/V(Pay 100)"), []string{list("/V(Pay 100)/I[1]")}, vUnchecked},
		{"filled-removed", list("/V(Pay 100)/I[0]"), []string{list("/V(Pay 100)")}, vUnchecked},
		{"filled-same", list("/V(Pay 100)/I[0]"), []string{list("/V (Pay 100) /I [0]")}, vAllowed},
		{"read-only-moved", readOnly("/V(Pay 100)/I[0]"), []string{readOnly("/V(Pay 100)/I[1]")}, vDisallowed},
		{"read-only-empty", readOnly(""), []string{readOnly("/I[1]")}, vDisallowed},
		{"selected-without-value", list("/I[0]"), []string{list("/V(Pay 999999)/I[1]")}, vUnchecked},
		{"none-selected", list("/I[]"), []string{list("/V(Pay 999999)/I[1]")}, vAllowed},
		{"empty-filled", list(""), []string{list("/V(Pay 999999)/I[1]")}, vAllowed},
		{"empty-selected-only", list(""), []string{list("/I[1]")}, vUnchecked},
		{"filled-later-corrected", list(""), []string{list("/V(Pay 999999)/I[1]"), list("/V(Pay 100)/I[0]")}, vAllowed},
		{"filled-later-moved", list(""), []string{list("/V(Pay 999999)/I[1]"), list("/V(Pay 999999)/I[0]")}, vUnchecked},
		{"first-shown-changed", list("/TI 0"), []string{list("/TI 1/V(Pay 999999)/I[1]")}, vDisallowed},
		{"first-shown-kept", list("/TI 0"), []string{list("/TI 0/V(Pay 999999)/I[1]")}, vAllowed},
	} {
		t.Run(c.name, func(t *testing.T) {
			objs := formBase()
			objs[fChoice] = c.signed
			file := p.sign(t, buildBase(objs, nil), 0)
			for _, up := range c.ups {
				file = update(t, file, revision{objs: map[int]string{fChoice: up}})
			}
			p.want(t, "selected-"+c.name, 0, file, c.want)
		})
	}
}

// TestLaterSignatureCoversItsUpdate: a trusted signature accounts for a box
// added with it or before it, not for one a later update puts on the page.
func TestLaterSignatureCoversItsUpdate(t *testing.T) {
	p := newLaterPKI(t)
	signed := p.sign(t, buildBase(baseObjects(), nil), 0)
	root, build := sign.SignerForTest(t)
	box := signatureBox("Second", 102, 101)
	field := "<</Type/Annot/Subtype/Widget/FT/Sig/T(Third)/F 4/Rect[0 0 200 200]/V 102 0 R/AP<</N 101 0 R>>>>"
	second := handSigned(t, signed, appended(t, signed, true, box), build, 102)
	rev := appended(t, second, true, map[int]string{110: field})
	for _, c := range []struct {
		name string
		file []byte
		want sign.Coverage
	}{
		{"signed twice", second, sign.CoverageAllowedChanges},
		{"box added afterwards", update(t, second, rev), sign.CoverageUncheckedContent},
	} {
		rep, err := sign.Verify(mustOpen(t, c.file), sign.WithTrustAnchors(p.root, root), sign.WithValidationTime(laterEpoch.AddDate(0, 0, 1)))
		if err != nil {
			t.Fatal(err)
		}
		if v := rep.Signatures[0]; v.Coverage != c.want || v.IsValid != (c.want == sign.CoverageAllowedChanges) {
			t.Errorf("%s: coverage %v, changes %+v, warnings %q", c.name, v.Coverage, v.Changes, v.Warnings)
		}
	}
}
