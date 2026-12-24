package sign_test

// A default appearance names its font, and a stored appearance without its own
// resources may too. A later update that adds that name to the form's default
// resources chooses what a viewer draws with.

import (
	"testing"
)

const helvetica = "<</Type/Font/Subtype/Type1/BaseFont/Helvetica/Encoding<</Differences[80/X]>>>>"

func TestDefaultResourceNames(t *testing.T) {
	p := newLaterPKI(t)
	const (
		field  = "<</Type/Annot/Subtype/Widget/FT/Tx/T(Sum)/V(Pay 100)/Rect[10 120 150 140]/P 3 0 R/F 4"
		kid    = "<</Type/Annot/Subtype/Widget/Parent 21 0 R/Rect[10 120 150 140]/P 3 0 R/F 4>>"
		parent = "<</FT/Tx/T(Group)/V(Pay 100)/DA(/Nf 12 Tf 0 g)/Kids[20 0 R]>>"
		da     = "/DA(/Nf 12 Tf 0 g)"
	)
	shown := func(res string) string {
		return stream("/Type/XObject/Subtype/Form/BBox[0 0 140 20]"+res, "BT /Nf 12 Tf 2 4 Td (Pay 100) Tj ET")
	}
	withAP := field + "/DA(/F1 12 Tf)/AP<</N 40 0 R>>>>"
	for _, c := range []struct {
		name   string
		fields string         // /Fields of the signed form
		form   string         // more entries of the signed form
		objs   map[int]string // field objects of the signed file; 20 stands on the page
		added  string         // the name the update adds to /DR
		want   string
	}{
		{"own-da", "20 0 R", "", map[int]string{20: field + da + ">>"}, "Nf", vUnchecked},
		{"own-da-escaped", "20 0 R", "", map[int]string{20: field + "/DA(/N#66 12 Tf)>>"}, "Nf", vUnchecked},
		{"form-da", "20 0 R", da, map[int]string{20: field + ">>"}, "Nf", vUnchecked},
		{"inherited-da", "21 0 R", "", map[int]string{20: kid, 21: parent}, "Nf", vUnchecked},
		{"widget-not-in-fields", "", "", map[int]string{20: field + da + ">>"}, "Nf", vUnchecked},
		{"widget-not-in-fields-inherited", "", "", map[int]string{20: kid, 21: parent}, "Nf", vUnchecked},
		{"appearance-without-resources", "20 0 R", "", map[int]string{20: withAP, 40: shown("")}, "Nf", vUnchecked},
		{"appearance-with-other-resources", "20 0 R", "", map[int]string{20: withAP, 40: shown("/Resources<</Font<</F1 6 0 R>>>>")}, "Nf", vUnchecked},
		{"appearance-with-the-name", "20 0 R", "", map[int]string{20: withAP, 40: shown("/Resources<</Font<</Nf 6 0 R>>>>")}, "Nf", vAllowed},
		{"appearance-with-inline-image", "20 0 R", "", map[int]string{20: withAP, 40: stream("/Type/XObject/Subtype/Form/BBox[0 0 140 20]", "BI /W 1 /H 1 /CS /G /BPC 8 ID x EI")}, "Other", vUnchecked},
		{"appearance-kept-elsewhere", "20 0 R", "", map[int]string{20: withAP, 40: shown("/Resources<</Font<</Nf 6 0 R>>>>/F (x)")}, "Other", vUnchecked},
		// These fields keep an appearance, so no viewer draws them itself.
		{"another-name", "20 0 R", "", map[int]string{20: withAP, 40: shown("/Resources<</Font<</Nf 6 0 R>>>>")}, "Other", vAllowed},
		{"name-already-there", "20 0 R", "", map[int]string{20: field + "/DA(/F1 12 Tf)/AP<</N 40 0 R>>>>", 40: shown("/Resources<</Font<</Nf 6 0 R>>>>")}, "Nf", vAllowed},
	} {
		t.Run(c.name, func(t *testing.T) {
			objs := baseObjects()
			objs[1] = "<</Type/Catalog/Pages 2 0 R/AcroForm 30 0 R>>"
			objs[3] = "<</Type/Page/Parent 2 0 R/MediaBox[0 0 200 200]/Contents 4 0 R/Resources 5 0 R/Annots[10 0 R 20 0 R]>>"
			objs[30] = "<</Fields[" + c.fields + "]/DR<</Font<</F1 6 0 R>>>>" + c.form + ">>"
			for n, body := range c.objs {
				objs[n] = body
			}
			signed := p.sign(t, buildBase(objs, nil), 0)
			form := entriesOf(mustOpen(t, signed).Catalog().Dict("AcroForm"))
			form["DR"] = "<</Font<</F1 6 0 R/" + c.added + " 60 0 R>>>>"
			final := update(t, signed, revision{objs: map[int]string{30: dictString(form), 60: helvetica}})
			p.want(t, "dr-"+c.name, 0, final, c.want)
		})
	}
}
