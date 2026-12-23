package sign_test

// What counts as showing nothing, as an empty field and as a fill.

import (
	"strings"
	"testing"
)

// blankForm is a form XObject that paints nothing, painted one that does.
var (
	blankForm   = stream("/Type/XObject/Subtype/Form/BBox[0 0 100 14]", "/Tx BMC q 0 0 10 10 re W n EMC Q")
	paintedForm = stream("/Type/XObject/Subtype/Form/BBox[0 0 100 14]", "0 0 100 14 re f")
)

// TestFillAppearance: what a fill draws has a box it cannot leave.
func TestFillAppearance(t *testing.T) {
	p := newLaterPKI(t)
	signed := p.sign(t, buildBase(formBase(), nil), 0)
	for _, c := range []struct{ name, dict, want string }{
		{"box", "/BBox[0 0 100 14]", vAllowed},
		{"turned", "/BBox[0 0 100 14]/Matrix[0 1 -1 0 0 0]", vAllowed},
		{"no-box", "", vUnchecked},
		{"box-without-area", "/BBox[0 0 100 0]", vUnchecked},
		{"short-matrix", "/BBox[0 0 100 14]/Matrix[1 0 0 1]", vUnchecked},
		{"flat-matrix", "/BBox[0 0 100 14]/Matrix[1 1 1 1 0 0]", vUnchecked},
	} {
		t.Run(c.name, func(t *testing.T) {
			ap := stream("/Type/XObject/Subtype/Form"+c.dict+"/Resources<</Font<</F1 6 0 R>>>>", "BT /F1 10 Tf (Pay 999) Tj ET")
			final := update(t, signed, revision{objs: map[int]string{fEmpty: widget(10, "/FT/Tx/T(Name)/V(Pay 999)/AP<</N 101 0 R>>"), 101: ap}})
			p.want(t, "fill-"+c.name, 0, final, c.want)
		})
	}
}

// TestAddedShowsNothing covers what an added annotation or field may hold.
func TestAddedShowsNothing(t *testing.T) {
	p := newLaterPKI(t)
	signed := p.sign(t, buildBase(baseObjects(), nil), 0)
	certified := p.sign(t, buildBase(baseObjects(), nil), 3)
	field := func(entries string) string {
		return "<</Type/Annot/Subtype/Widget/FT/Tx/T(X)/F 4/Rect[0 0 200 200]" + entries + ">>"
	}
	nowhere := strings.Replace(field(""), "0 0 200 200", "0 0 0 0", 1)
	link := func(entries string) string { return markup("Link", "/Rect[0 0 200 200]/Border[0 0 0]"+entries) }
	form := func(content string) string {
		return stream("/Type/XObject/Subtype/Form/BBox[0 0 100 14]/Resources<</XObject<</Fm 102 0 R>>>>", content)
	}
	// Only a signature field may bring an appearance, and only without area as
	// long as it holds no signature.
	sigField := func(entries string) string {
		return strings.Replace(strings.Replace(field(entries), "/FT/Tx", "/FT/Sig", 1), "0 0 200 200", "0 0 0 0", 1)
	}
	blankAP := sigField("/AP<</N 101 0 R>>")
	for _, c := range []struct {
		name  string
		field bool
		objs  map[int]string
		want  string
	}{
		{"blank-drawing", true, map[int]string{added: blankAP, 101: form("/Tx BMC BT ET EMC")}, vAllowed},
		{"blank-form", true, map[int]string{added: blankAP, 101: form("/Fm Do"), 102: blankForm}, vAllowed},
		{"blank-drawing-on-text-field", true, map[int]string{added: field("/AP<</N 101 0 R>>"), 101: form("")}, vUnchecked},
		{"painted-form", true, map[int]string{added: blankAP, 101: form("/Fm Do"), 102: paintedForm}, vUnchecked},
		{"painted-rollover", true, map[int]string{added: sigField("/AP<</N 101 0 R/R 102 0 R>>"), 101: form(""), 102: paintedForm}, vUnchecked},
		{"blank-drawing-with-value", true, map[int]string{added: field("/V(Pay 999)/AP<</N 101 0 R>>"), 101: form("")}, vUnchecked},
		{"blank-drawing-with-options", true, map[int]string{added: sigField("/Opt[(a)]/AP<</N 101 0 R>>"), 101: form("")}, vUnchecked},
		{"stamp-on-a-point", false, map[int]string{added: markup("Stamp", "/Rect[9 9 9 9]/AP<</N 101 0 R>>"), 101: paintedForm}, vUnchecked},
		{"link", false, map[int]string{added: link("")}, vAllowed},
		{"link-to-address", false, map[int]string{added: link("/A<</S/URI/URI(https://example.com)>>")}, vAllowed},
		{"link-to-page", false, map[int]string{added: link("/A<</S/GoTo/D[3 0 R/Fit]>>")}, vAllowed},
		{"link-script", false, map[int]string{added: link("/A<</S/JavaScript/JS(x)>>")}, vUnchecked},
		{"link-then-more", false, map[int]string{added: link("/A<</S/URI/URI(a)/Next<</S/JavaScript/JS(x)>>>>")}, vUnchecked},
		{"link-on-view", false, map[int]string{added: link("/AA<</PV<</S/JavaScript/JS(x)>>>>")}, vUnchecked},
		{"link-preview", false, map[int]string{added: link("/PA<</S/URI/URI(a)>>")}, vUnchecked},
		{"reply", false, map[int]string{added: link("/IRT 10 0 R")}, vUnchecked},
		{"field", true, map[int]string{added: nowhere}, vAllowed},
		{"field-on-view", true, map[int]string{added: strings.Replace(nowhere, "/F 4", "/F 4/AA<</PV<</S/JavaScript/JS(x)>>>>", 1)}, vUnchecked},
	} {
		t.Run(c.name, func(t *testing.T) {
			p.want(t, "nothing-"+c.name, 0, update(t, signed, appended(t, signed, c.field, c.objs)), vAllowedOr(c.want, c.field))
			if !c.field {
				p.want(t, "nothing-certified-"+c.name, 3, update(t, certified, appended(t, certified, false, c.objs)), c.want)
			}
		})
	}
}

// vAllowedOr is the verdict at approval level, where an annotation that is not
// a field's widget may not be added at all.
func vAllowedOr(want string, field bool) string {
	if field {
		return want
	}
	return vDisallowed
}

// TestChangedAnnotation: at level 3 only the dates and the name of an existing
// annotation may change.
func TestChangedAnnotation(t *testing.T) {
	p := newLaterPKI(t)
	link := func(entries string) string { return markup("Link", "/Rect[0 0 9 9]/Border[0 0 0]"+entries) }
	objs := baseObjects()
	objs[10] = link("/M(D:2024)")
	signed := p.sign(t, buildBase(objs, nil), 3)
	for _, c := range []struct{ name, annot, want string }{
		{"dates", link("/M(D:2025)/NM(one)/CreationDate(D:2025)"), vAllowed},
		{"same-value-elsewhere", strings.Replace(link("/M(D:2024)"), "/Rect[0 0 9 9]", "/Rect 101 0 R", 1), vUnchecked},
		{"contents", link("/M(D:2024)/Contents(Pay 999)"), vUnchecked},
	} {
		t.Run(c.name, func(t *testing.T) {
			final := update(t, signed, revision{objs: map[int]string{10: c.annot, 101: "[0 0 9 9]"}})
			p.want(t, "changed-"+c.name, 3, final, c.want)
		})
	}
}
