package sign_test

import (
	"bytes"
	"compress/zlib"
	"fmt"
	"strings"
	"testing"
)

// sizedForm is a form with the given entries and stored bytes.
func sizedForm(entries, data string) string {
	return stream("/Type/XObject/Subtype/Form/BBox[0 0 100 14]"+entries, data)
}

func deflate(t *testing.T, s string) string {
	t.Helper()
	var b bytes.Buffer
	w := zlib.NewWriter(&b)
	if _, err := w.Write([]byte(s)); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

// TestPlainAppearance: an appearance paints nothing only if it is written so
// that there is one way to read it. The box is a signature field without a
// signature or area, added after signing, and the filled field one that was signed with
// the same appearance.
func TestPlainAppearance(t *testing.T) {
	p := newLaterPKI(t)
	plain := func(content string) string { return sizedForm("", content) }
	cases := []struct{ name, ap, want string }{
		{"empty", plain(""), vAllowed},
		{"marked-text", plain("/Tx BMC\r\nBT /Helv 10 Tf\f0 g +1. -.5 Td\x00ET EMC % a comment\twith a tab"), vAllowed},
		{"flate", sizedForm("/Filter/FlateDecode", deflate(t, "/Tx BMC EMC")), vAllowed},
		{"flate-array", sizedForm("/Filter[/FlateDecode]", deflate(t, "/Tx BMC EMC")), vAllowed},
		{"external-data", sizedForm("/F (x)", ""), vUnchecked},
		{"external-filter", sizedForm("/FFilter/FlateDecode", ""), vUnchecked},
		{"external-parameters", sizedForm("/FDecodeParms<<>>", ""), vUnchecked},
		{"short-filter-key", sizedForm("/F/FlateDecode", deflate(t, "n")), vUnchecked},
		{"short-parameter-key", sizedForm("/Filter/FlateDecode/DP<</Predictor 1>>", deflate(t, "n")), vUnchecked},
		{"parameters", sizedForm("/Filter/FlateDecode/DecodeParms<</Predictor 1>>", deflate(t, "n")), vUnchecked},
		{"other-filter", sizedForm("/Filter/ASCIIHexDecode", "6E>"), vUnchecked},
		{"two-filters", sizedForm("/Filter[/ASCIIHexDecode/FlateDecode]", ""), vUnchecked},
		{"filter-string", sizedForm("/Filter(FlateDecode)", deflate(t, "n")), vUnchecked},
		{"short-filter-name", sizedForm("/Filter/Fl", deflate(t, "n")), vUnchecked},
		{"number-and-operator", plain("0 0 100 14 re 1f"), vUnchecked},
		{"point-and-operator", plain("0 0 100 14 re 0.f"), vUnchecked},
		{"two-signs", plain("--1 g"), vUnchecked},
		{"long-number", plain(strings.Repeat("0", 33) + " g"), vUnchecked},
		{"number-at-the-limit", plain(strings.Repeat("0", 32) + " g"), vAllowed},
		{"hex-with-other-bytes", plain("<z 0 g 0 0 100 14 re f >"), vUnchecked},
		{"hex-string", plain("<00> Tc"), vUnchecked},
		{"string", plain("(x) Tc"), vUnchecked},
		{"string-left-open", plain("(x 0 g"), vUnchecked},
		{"array", plain("[3] 0 d"), vUnchecked},
		{"dictionary", plain("/OC <</MCID 0>> BDC EMC"), vUnchecked},
		{"constant", plain("true i"), vUnchecked},
		{"name-escaped", plain("/T#78 BMC EMC"), vUnchecked},
		{"name-empty", plain("/ BMC EMC"), vUnchecked},
		{"comment-with-nul", plain("% a\x00b"), vUnchecked},
		{"comment-with-form-feed", plain("% a\fb"), vUnchecked},
		{"brace", plain("{ n }"), vUnchecked},
	}
	signed := p.sign(t, buildBase(baseObjects(), nil), 0)
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			box := map[int]string{added: "<</Type/Annot/Subtype/Widget/F 4/Rect[0 0 0 0]/FT/Sig/T(X)/AP<</N 101 0 R>>>>", 101: c.ap}
			p.want(t, "plain-"+c.name, 0, update(t, signed, appended(t, signed, true, box)), c.want)

			objs := formBase()
			objs[fEmpty] = widget(10, "/FT/Tx/T(Name)/AP<</N 28 0 R>>")
			objs[28] = c.ap
			form := p.sign(t, buildBase(objs, nil), 0)
			fill := revision{objs: map[int]string{fEmpty: widget(10, "/FT/Tx/T(Name)/V(Pay 999)/AP<</N 101 0 R>>"), 101: textAP("Pay 999")}}
			p.want(t, "plain-filled-"+c.name, 0, update(t, form, fill), c.want)
		})
	}
}

// TestAddedFieldAppearance: only a signature field may bring an appearance, and
// that one has to have a normal appearance to draw.
func TestAddedFieldAppearance(t *testing.T) {
	p := newLaterPKI(t)
	signed := p.sign(t, buildBase(baseObjects(), nil), 0)
	field := func(ft, rect, ap string) string {
		return "<</Type/Annot/Subtype/Widget/F 4/Rect" + rect + "/FT/" + ft + "/T(X)" + ap + ">>"
	}
	const box, none = "[20 8 120 9]", "[0 0 0 0]"
	cases := []struct{ name, field, want string }{
		{"text-without-area", field("Tx", none, ""), vAllowed},
		{"text-without-area-with-appearance", field("Tx", none, "/AP<</N 101 0 R>>"), vUnchecked},
		{"text-blank", field("Tx", box, "/AP<</N 101 0 R>>"), vUnchecked},
		{"button-blank", field("Btn", box, "/AP<</N 101 0 R>>"), vUnchecked},
		{"choice-empty-appearance", field("Ch", box, "/AP<<>>"), vUnchecked},
		{"signature-blank", field("Sig", none, "/AP<</N 101 0 R>>"), vAllowed},
		// A viewer marks an unsigned signature field whatever its appearance holds.
		{"signature-blank-with-area", field("Sig", box, "/AP<</N 101 0 R>>"), vUnchecked},
		// Signed or not, one whose signer is not trusted may have no area.
		{"signature-signed-blank", field("Sig", box, "/V<</Type/Sig>>/AP<</N 101 0 R>>"), vUnchecked},
		{"signature-signed-blank-without-area", field("Sig", none, "/V<</Type/Sig>>/AP<</N 101 0 R>>"), vAllowed},
		{"signature-value-without-type", field("Sig", box, "/V<<>>/AP<</N 101 0 R>>"), vUnchecked},
		{"signature-blank-and-down", field("Sig", none, "/AP<</N 101 0 R/D 101 0 R>>"), vAllowed},
	}
	for name, ap := range map[string]string{
		"empty": "<<>>", "number": "<</N 42>>", "states": "<</N<<>>>>", "a-state": "<</N<</On 101 0 R>>>>",
		"stream": "101 0 R", "not-a-dictionary": "42", "down-only": "<</D 101 0 R>>",
		"other-entry": "<</N 101 0 R/R 42>>", "down-states": "<</N 101 0 R/D<</On 101 0 R>>>>",
	} {
		cases = append(cases, struct{ name, field, want string }{"signature-" + name, field("Sig", none, "/AP "+ap), vUnchecked})
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			objs := map[int]string{added: c.field, 101: sizedForm("", "/Tx BMC EMC")}
			p.want(t, "added-"+c.name, 0, update(t, signed, appended(t, signed, true, objs)), c.want)
		})
	}
}

// TestShowsNothingLists goes through the entries that decide whether something
// added shows nothing.
func TestShowsNothingLists(t *testing.T) {
	p := newLaterPKI(t)
	signed := p.sign(t, buildBase(baseObjects(), nil), 0)
	field := func(flags int, entries string) string {
		return fmt.Sprintf("<</Type/Annot/Subtype/Widget/F %d/Rect[0 0 0 0]/T(X)%s>>", flags, entries)
	}
	// chain is a field below n parents, the last of which gives top.
	chain := func(n int, top string) map[int]string {
		objs := map[int]string{added: field(4, "/Parent 201 0 R")}
		for i := 1; i < n; i++ {
			objs[200+i] = fmt.Sprintf("<</Parent %d 0 R>>", 201+i)
		}
		objs[200+n] = "<</FT/Tx" + top + ">>"
		return objs
	}
	one := func(s string) map[int]string { return map[int]string{added: s} }
	for _, c := range []struct {
		name string
		objs map[int]string
		want string
	}{
		{"printed", one(field(4, "/FT/Tx")), vAllowed},
		{"no-zoom", one(field(8, "/FT/Tx")), vUnchecked},
		{"no-rotate", one(field(16, "/FT/Tx")), vUnchecked},
		{"default-value", one(field(4, "/FT/Tx/DV(x)")), vUnchecked},
		{"rich-value", one(field(4, "/FT/Tx/RV(x)")), vUnchecked},
		{"parents", chain(3, ""), vAllowed},
		{"inherited-value", chain(3, "/V(x)"), vUnchecked},
		{"inherited-default", chain(3, "/DV(x)"), vUnchecked},
		{"parents-beyond-the-limit", chain(40, ""), vUnchecked},
	} {
		t.Run(c.name, func(t *testing.T) {
			p.want(t, "shows-"+c.name, 0, update(t, signed, appended(t, signed, true, c.objs)), c.want)
		})
	}
	certified := p.sign(t, buildBase(baseObjects(), nil), 3)
	for _, c := range []struct{ name, border, want string }{
		{"no-width", "/BS<</W 0>>", vAllowed},
		{"width", "/BS<</W 1>>", vUnchecked},
		{"width-unstated", "/BS<<>>", vUnchecked},
		{"no-border", "/Border[0 0 0]", vAllowed},
		{"border-after-width", "/BS<</W 0>>/Border[0 0 1]", vUnchecked},
		{"nothing-stated", "", vUnchecked},
	} {
		t.Run("link-"+c.name, func(t *testing.T) {
			link := one("<</Type/Annot/Subtype/Link/Rect[10 10 90 30]" + c.border + ">>")
			p.want(t, "link-"+c.name, 3, update(t, certified, appended(t, certified, false, link)), c.want)
		})
	}
}

// TestFillBounds covers what else a fill's appearance, and the one it replaces,
// are held to.
func TestFillBounds(t *testing.T) {
	p := newLaterPKI(t)
	huge := "1" + strings.Repeat("0", 400)
	filled := func(t *testing.T, name, signedAP string, forms map[int]string, ap, want string) {
		objs := formBase()
		objs[fEmpty] = widget(10, "/FT/Tx/T(Name)"+signedAP)
		for n, o := range forms {
			objs[n] = o
		}
		signed := p.sign(t, buildBase(objs, nil), 0)
		final := update(t, signed, revision{objs: map[int]string{fEmpty: widget(10, "/FT/Tx/T(Name)/V(Pay 999)/AP<</N 101 0 R>>"), 101: ap}})
		p.want(t, name, 0, final, want)
	}
	box := func(entries string) string { return stream("/Type/XObject/Subtype/Form"+entries, "/Tx BMC EMC") }
	for _, c := range []struct{ name, entries, want string }{
		{"box", "/BBox[0 0 100 14]/Matrix[1 0 0 1 0 0]", vAllowed},
		{"box-not-numbers", "/BBox[0 0 /A 14]", vUnchecked},
		{"matrix-not-numbers", "/BBox[0 0 100 14]/Matrix[1 0 0 /A 0 0]", vUnchecked},
		{"matrix-too-large", "/BBox[0 0 100 14]/Matrix[" + huge + " 0 0 " + huge + " 0 0]", vUnchecked},
	} {
		t.Run(c.name, func(t *testing.T) { filled(t, "fill-"+c.name, "", nil, box(c.entries), c.want) })
	}
	// The signed appearance draws a form, which draws a form, and so on.
	nested := func(n int) map[int]string {
		forms := map[int]string{}
		for i := range n {
			forms[200+i] = sizedForm(fmt.Sprintf("/Resources<</XObject<</Fm %d 0 R>>>>", 201+i), "/Fm Do")
		}
		forms[200+n] = sizedForm("", "")
		return forms
	}
	for _, c := range []struct {
		name  string
		forms map[int]string
		want  string
	}{
		{"forms-at-the-limit", nested(8), vAllowed},
		{"forms-beyond-the-limit", nested(9), vUnchecked},
		{"not-a-form", map[int]string{200: sizedForm("/Resources<</XObject<</Fm 201 0 R>>>>", "/Fm Do"), 201: stream("/Type/XObject/Subtype/Image/Width 1/Height 1/ColorSpace/DeviceGray/BitsPerComponent 8/Resources<<>>", "")}, vUnchecked},
	} {
		t.Run(c.name, func(t *testing.T) { filled(t, "fill-"+c.name, "/AP<</N 200 0 R>>", c.forms, textAP("Pay 999"), c.want) })
	}
}

// TestValueTypes: a fill gives a field a value of its kind.
func TestValueTypes(t *testing.T) {
	p := newLaterPKI(t)
	signed := p.sign(t, buildBase(formBase(), nil), 0)
	for _, c := range []struct {
		name  string
		field int
		body  string
		want  string
	}{
		{"list", fChoice, widget(110, "/FT/Ch/Ff 131072/T(Town)/Opt[(Ada)(Ely)]/V[(Ada)(Ely)]"), vAllowed},
		{"list-of-names", fChoice, widget(110, "/FT/Ch/Ff 131072/T(Town)/Opt[(Ada)(Ely)]/V[/Ada]"), vUnchecked},
		{"text-as-stream", fEmpty, widget(10, "/FT/Tx/T(Name)/V 101 0 R"), vAllowed},
		{"choice-as-stream", fChoice, widget(110, "/FT/Ch/Ff 131072/T(Town)/Opt[(Ada)(Ely)]/V 101 0 R"), vUnchecked},
		{"text-as-list", fEmpty, widget(10, "/FT/Tx/T(Name)/V[(Pay 999)]"), vUnchecked},
		{"button-as-text", fCheck, widget(50, "/FT/Btn/T(Agree)/V(Yes)/AS/Off"), vUnchecked},
	} {
		t.Run(c.name, func(t *testing.T) {
			objs := map[int]string{c.field: c.body}
			if strings.Contains(c.body, "101 0 R") {
				objs[101] = stream("", "Pay 999")
			}
			p.want(t, "type-"+c.name, 0, update(t, signed, revision{objs: objs}), c.want)
		})
	}
}
