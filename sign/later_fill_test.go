package sign_test

import (
	"strings"
	"testing"
)

// TestFillContent: a fill may draw what form tools write, and nothing that a
// viewer could draw outside the field.
func TestFillContent(t *testing.T) {
	p := newLaterPKI(t)
	objs := formBase()
	objs[1] = strings.Replace(objs[1], "/DR<</Font<</F1 6 0 R>>>>", "/DR<</Font<</F1 6 0 R/Dr 6 0 R>>>>", 1)
	signed := p.sign(t, buildBase(objs, nil), 0)
	const box = "/BBox[0 0 100 14]"
	own := "/Resources<</Font<</F1 6 0 R/T3 40 0 R>>/XObject<</Fm 41 0 R>>/ExtGState<</G<<>>>>>>"
	text := "BT /F1 10 Tf 2 3 Td (Pay 999) Tj ET"
	deep := func(n int) string { return strings.Repeat("q ", n) + strings.Repeat("Q ", n) }
	for _, c := range []struct{ name, dict, content, want string }{
		{"text", box, "/Tx BMC q 1 1 98 12 re W n " + text + " Q EMC", vAllowed},
		{"escapes", box, `BT /F1 10 Tf (a\(b\)\\\n\101\7) Tj (x) ' 1 2 (y) " ET`, vAllowed},
		{"hex-and-arrays", box, "BT /F1 10 Tf <00 41> Tj [<0041>-20(a) 3]TJ ET", vAllowed},
		{"paths", box, "1 g 0 G 0 0 9 9 re f F f* B B* b b* 0 0 m 5 5 l S s 0.5 sc 1 0 0 SCN", vAllowed},
		{"saves-at-the-limit", box, deep(8), vAllowed},
		{"one-transform", box, "q 1 0 0 1 2 2 cm " + text + " Q", vAllowed},
		{"two-transforms", box, "q 1 0 0 1 2 2 cm 1 0 0 1 1 1 cm " + text + " Q", vUnchecked},
		{"two-transforms-restored-between", box, "q 1 0 0 1 2 2 cm Q q 1 0 0 1 1 1 cm Q", vUnchecked},
		{"font-of-the-form", box, "BT /Dr 10 Tf (a) Tj ET", vAllowed},
		{"font-nowhere", box, "BT /Zz 10 Tf (a) Tj ET", vUnchecked},
		{"font-type3", box, "BT /T3 10 Tf (a) Tj ET", vUnchecked},
		{"font-two-names", box, "BT /Zz /F1 10 Tf (a) Tj ET", vUnchecked},
		{"restore-below-start", box, "Q " + text + " q", vUnchecked},
		{"save-left", box, "q " + text, vUnchecked},
		{"saves-beyond-the-limit", box, deep(9), vUnchecked},
		{"save-in-text", box, "BT q Q ET", vUnchecked},
		{"form", box, "/Fm Do", vUnchecked},
		{"graphics-state", box, "/G gs " + text, vUnchecked},
		{"shading", box, "/S sh", vUnchecked},
		{"inline-image", box, "BI /W 1 /H 1 /CS /G /BPC 8 ID x EI", vUnchecked},
		{"colour-space-by-name", box, "/DeviceRGB cs 1 0 0 sc", vUnchecked},
		{"pattern", box, "/P scn 0 0 9 9 re f", vUnchecked},
		{"parenthesis-inside", box, "BT /F1 10 Tf (a(b)c) Tj ET", vUnchecked},
		{"other-escape", box, `BT /F1 10 Tf (\q) Tj ET`, vUnchecked},
		{"string-left-open", box, "BT /F1 10 Tf (a Tj ET", vUnchecked},
		{"hex-with-other-bytes", box, "BT /F1 10 Tf <0z> Tj ET", vUnchecked},
		{"dictionary", box, "/OC <</MCID 0>> BDC EMC", vUnchecked},
		{"array-elsewhere", box, "[3] 0 d", vUnchecked},
		{"name-in-array", box, "BT /F1 10 Tf [/a] TJ ET", vUnchecked},
		{"array-in-array", box, "BT /F1 10 Tf [[(a)]] TJ ET", vUnchecked},
		{"array-left-open", box, "BT /F1 10 Tf [(a) ET", vUnchecked},
		{"large-number", box, "1 0 0 1 40000 0 cm " + text, vUnchecked},
		{"large-box", "/BBox[0 0 100000 14]", text, vUnchecked},
		{"thin-box", "/BBox[0 0 0.05 14]", text, vUnchecked},
		{"box-under-one", "/BBox[0 0 100 0.9]", text, vUnchecked},
		{"box-of-one", "/BBox[0 0 100 1]", text, vAllowed},
		{"large-matrix", box + "/Matrix[40000 0 0 1 0 0]", text, vUnchecked},
	} {
		t.Run(c.name, func(t *testing.T) {
			final := update(t, signed, revision{objs: map[int]string{
				fEmpty: widget(10, "/FT/Tx/T(Name)/V(Pay 999)/AP<</N 101 0 R>>"),
				101:    stream("/Type/XObject/Subtype/Form"+c.dict+own, c.content),
				40:     "<</Type/Font/Subtype/Type3/FontBBox[0 0 9 9]/FontMatrix[1 0 0 1 0 0]/CharProcs<<>>/Encoding<</Differences[]>>>>",
				41:     sizedForm("", ""),
			}})
			p.want(t, "content-"+c.name, 0, final, c.want)
		})
	}
}
