package sign_test

import (
	"maps"
	"testing"
)

// TestResourceForSignatureOnlyForm: a form that holds only signature fields
// may gain the font its default appearance names, as some signing programs
// add it. Where anything takes text settings from the form, or a signed
// drawing names the font, the new font can change what shows.
func TestResourceForSignatureOnlyForm(t *testing.T) {
	p := newLaterPKI(t)
	form := "<</Type/Catalog/Pages 2 0 R/AcroForm<</Fields[30 0 R]/DA(/Helv 0 Tf 0 g)>>>>"
	field := "<</Type/Annot/Subtype/Widget/F 4/Rect[0 0 0 0]/FT/Sig/T(Later)>>"
	text := "<</Type/Annot/Subtype/Widget/F 4/Rect[0 0 0 0]/FT/Tx/T(X)>>"
	for _, c := range []struct {
		name  string
		objs  map[int]string
		annot string
		want  string
	}{
		{"signatures-only", nil, "", vAllowed},
		{"signature-kid", map[int]string{30: "<</FT/Sig/T(Later)/Kids[31 0 R]>>", 31: "<</Type/Annot/Subtype/Widget/F 4/Rect[0 0 0 0]/Parent 30 0 R>>"}, "31 0 R", vAllowed},
		{"free-text-with-its-own", map[int]string{32: markup("FreeText", "/Rect[0 0 9 9]/DA(/F1 9 Tf)")}, "32 0 R", vAllowed},
		{"text-field", map[int]string{30: text}, "", vUnchecked},
		{"text-widget-not-listed", map[int]string{31: text}, "31 0 R", vUnchecked},
		{"other-type-below", map[int]string{30: "<</FT/Sig/T(Later)/Kids[31 0 R]>>", 31: "<</Type/Annot/Subtype/Widget/F 4/Rect[0 0 0 0]/FT/Tx/Parent 30 0 R>>"}, "31 0 R", vUnchecked},
		{"other-type-above", map[int]string{30: "<</FT/Tx/T(a)/Kids[31 0 R]>>", 31: "<</FT/Sig/T(b)/Parent 30 0 R>>"}, "", vUnchecked},
		{"no-type", map[int]string{30: "<</T(Later)>>"}, "", vUnchecked},
		{"free-text-without", map[int]string{32: markup("FreeText", "/Rect[0 0 9 9]")}, "32 0 R", vUnchecked},
		{"free-text-names-it", map[int]string{32: markup("FreeText", "/Rect[0 0 9 9]/DA(/Helv 9 Tf)")}, "32 0 R", vUnchecked},
		{"drawing-names-it", map[int]string{30: "<</Type/Annot/Subtype/Widget/F 4/Rect[0 0 0 0]/FT/Sig/T(Later)/AP<</N 33 0 R>>>>", 33: stream("/Type/XObject/Subtype/Form/BBox[0 0 9 9]", "BT /Helv 9 Tf (x) Tj ET")}, "", vUnchecked},
	} {
		t.Run(c.name, func(t *testing.T) {
			objs := baseObjects()
			objs[1], objs[30] = form, field
			maps.Copy(objs, c.objs)
			annot := "30 0 R"
			if c.annot != "" {
				annot = c.annot
			}
			objs[3] = pageWith("[10 0 R " + annot + "]")
			signed := p.sign(t, buildBase(objs, nil), 0)
			got := entriesOf(mustOpen(t, signed).Catalog().Dict("AcroForm"))
			got["DR"] = "<</Font<</Helv 6 0 R>>>>"
			final := update(t, signed, revision{objs: map[int]string{1: catalogWith(t, signed, map[string]string{"AcroForm": dictString(got)})}})
			p.want(t, "sigform-"+c.name, 0, final, c.want)
		})
	}
}
