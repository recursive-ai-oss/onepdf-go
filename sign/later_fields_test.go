package sign_test

import (
	"bytes"
	"crypto/x509"
	"fmt"
	"maps"
	"strings"
	"testing"

	"recursiveai.org/go/onepdf"
	"recursiveai.org/go/onepdf/sign"
)

// drawnAP is a field appearance with the given content.
func drawnAP(content string) string {
	return stream("/Type/XObject/Subtype/Form/BBox[0 0 100 14]/Resources<</Font<</F1 6 0 R>>/ExtGState<</Half<</ca 0.5>>/Soft<</SMask<</S/Alpha/G 26 0 R>>>>>>>>", content)
}

// TestFieldShowedSomething: a field with no value is free to fill only if its
// appearances painted nothing when it was signed.
func TestFieldShowedSomething(t *testing.T) {
	p := newLaterPKI(t)
	for _, c := range []struct{ name, content, want string }{
		{"nothing", "/Tx BMC EMC", vAllowed},
		{"empty-text-object", "/Tx BMC q 1 1 98 12 re W n BT /F1 10 Tf 0 g 2 3 Td ET Q EMC", vAllowed},
		{"path-not-painted", "q 0 0 m 5 5 l 9 0 1 1 2 2 c h W* n /Half gs 0.5 G 2 w Q", vAllowed},
		{"empty-string", "BT /F1 10 Tf () Tj ET", vUnchecked},
		{"background", "1 g 0 0 100 14 re f", vUnchecked},
		{"border", "0 G 0.5 0.5 99 13 re S", vUnchecked},
		{"text", "BT /F1 10 Tf 2 3 Td (Pay 100) Tj ET", vUnchecked},
		{"text-in-array", "BT /F1 10 Tf 2 3 Td [(Pay) -200 (100)] TJ ET", vUnchecked},
		{"lines", "0 G 2 2 m 2 12 l S", vUnchecked},
		{"form", "/Fm Do", vUnchecked},
		{"inline-image", "BI /W 1 /H 1 /CS /G /BPC 8 ID x EI", vUnchecked},
		{"shading", "/Sh sh", vUnchecked},
		{"unknown-operator", "0 0 100 14 reW", vUnchecked},
	} {
		t.Run(c.name, func(t *testing.T) {
			objs := formBase()
			objs[fEmpty] = widget(10, "/FT/Tx/T(Name)/AP<</N 28 0 R>>")
			objs[28] = drawnAP(c.content)
			signed := p.sign(t, buildBase(objs, nil), 0)
			final := update(t, signed, revision{objs: map[int]string{fEmpty: widget(10, "/FT/Tx/T(Name)/V(Pay 999)/AP<</N 101 0 R>>"), 101: textAP("Pay 999")}})
			p.want(t, "showed-"+c.name, 0, final, c.want)
		})
	}
}

// TestButtonsAndSplitFields covers the state of a button, a field drawn by a
// widget below it and a field without area.
func TestButtonsAndSplitFields(t *testing.T) {
	p := newLaterPKI(t)
	tick := widget(50, "/FT/Btn/T(Agree)/V/Yes/AS/Yes")
	split := map[int]string{
		fEmpty: "<</FT/Tx/T(Name)/Kids[29 0 R]>>",
		29:     widget(10, "/Parent 20 0 R/AP<</N 28 0 R>>"),
	}
	noArea := "<</Type/Annot/Subtype/Widget/F 4/Rect[0 0 0 0]/FT/Tx/T(Name)"
	fill := map[int]string{101: textAP("Pay 999")}
	with := func(objs map[int]string) map[int]string {
		m := maps.Clone(fill)
		maps.Copy(m, objs)
		return m
	}
	for _, c := range []struct {
		name     string
		base, up map[int]string
		want     string
	}{
		{"box-off", nil, map[int]string{fCheck: tick}, vUnchecked},
		{"name-off-filled", map[int]string{fEmpty: widget(10, "/FT/Tx/T(Name)/V/Off")}, with(map[int]string{fEmpty: widget(10, "/FT/Tx/T(Name)/V(Ada)/AP<</N 101 0 R>>")}), vUnchecked},
		{"box-on-without-value", map[int]string{fCheck: widget(50, "/FT/Btn/T(Agree)/V/Off/AS/Yes")}, map[int]string{fCheck: widget(50, "/FT/Btn/T(Agree)/V/Yes/AS/Off")}, vUnchecked},
		{"kid-blank-value", map[int]string{fEmpty: split[fEmpty], 29: split[29], 28: drawnAP("")},
			with(map[int]string{fEmpty: "<</FT/Tx/T(Name)/V(Pay 999)/Kids[29 0 R]>>", 29: widget(10, "/Parent 20 0 R/AP<</N 101 0 R>>")}), vAllowed},
		{"kid-shown-value", map[int]string{fEmpty: split[fEmpty], 29: split[29], 28: drawnAP("BT /F1 10 Tf (Pay 100) Tj ET")},
			map[int]string{fEmpty: "<</FT/Tx/T(Name)/V(Pay 999)/Kids[29 0 R]>>"}, vUnchecked},
		{"kid-shown-appearance", map[int]string{fEmpty: split[fEmpty], 29: split[29], 28: drawnAP("BT /F1 10 Tf (Pay 100) Tj ET")},
			with(map[int]string{29: widget(10, "/Parent 20 0 R/AP<</N 101 0 R>>")}), vUnchecked},
		{"no-area-blank", map[int]string{fEmpty: noArea + ">>"}, map[int]string{fEmpty: noArea + "/V(Pay 999)/AP<</N 101 0 R>>>>", 101: drawnAP("/Tx BMC EMC")}, vAllowed},
		{"no-area-painted", map[int]string{fEmpty: noArea + ">>"}, with(map[int]string{fEmpty: noArea + "/V(Pay 999)/AP<</N 101 0 R>>>>"}), vUnchecked},
		{"no-area-shown", map[int]string{fEmpty: noArea + "/AP<</N 28 0 R>>>>", 28: drawnAP("BT /F1 10 Tf (Pay 100) Tj ET")},
			with(map[int]string{fEmpty: noArea + "/V(Pay 999)/AP<</N 101 0 R>>>>"}), vUnchecked},
	} {
		t.Run(c.name, func(t *testing.T) {
			objs := formBase()
			maps.Copy(objs, c.base)
			signed := p.sign(t, buildBase(objs, nil), 0)
			p.want(t, "split-"+c.name, 0, update(t, signed, revision{objs: c.up}), c.want)
		})
	}
}

// TestValueBytes: a value set when signed is compared byte for byte.
func TestValueBytes(t *testing.T) {
	p := newLaterPKI(t)
	plain := "<FEFF003100300030>"
	for _, c := range []struct{ name, signedValue, value, want string }{
		{"same-bytes-in-hex", "(100)", "<313030>", vUnchecked},
		{"same-bytes", plain, plain, vAllowed},
		{"escape", plain, "<FEFF001B003900390039001B003100300030>", vUnchecked},
		{"other-encoding", "(100)", plain, vUnchecked},
		{"only-an-escape", "<FEFF001B0039001B>", "(100)", vUnchecked},
		{"lone-mark", "<FEFF>", "(100)", vAllowed},
	} {
		t.Run(c.name, func(t *testing.T) {
			for _, flags := range []string{"", "/Ff 1"} {
				if flags != "" && c.want == vAllowed && c.name == "lone-mark" {
					continue
				}
				objs := formBase()
				objs[fEmpty] = widget(10, "/FT/Tx/T(Name)"+flags+"/V"+c.signedValue)
				signed := p.sign(t, buildBase(objs, nil), 0)
				want := c.want
				if flags != "" && want == vUnchecked {
					want = vDisallowed
				}
				final := update(t, signed, revision{objs: map[int]string{fEmpty: widget(10, "/FT/Tx/T(Name)"+flags+"/V "+c.value)}})
				p.want(t, "bytes-value-"+c.name+flags, 0, final, want)
			}
		})
	}
}

// TestSignatureAppearanceRemoved: taking an appearance away from an unsigned
// signature field changes what the page shows.
func TestSignatureAppearanceRemoved(t *testing.T) {
	p := newLaterPKI(t)
	head := "<</Type/Annot/Subtype/Widget/F 4/Rect[20 130 120 144]"
	merged := head + "/FT/Sig/T(Second)"
	parent := "<</FT/Sig/T(Second)/Kids[29 0 R]>>"
	kid := head + "/Parent 30 0 R"
	split := func(k string) map[int]string { return map[int]string{30: parent, 29: k} }
	noArea := strings.Replace(merged, "20 130 120 144", "0 0 0 0", 1)
	shown := drawnAP("BT /F1 10 Tf (Not approved) Tj ET")
	for _, c := range []struct {
		name     string
		field    int
		base, up map[int]string
		want     string
	}{
		{"merged", 30, map[int]string{30: merged + "/AP<</N 28 0 R>>>>", 28: shown}, map[int]string{30: merged + ">>"}, vDisallowed},
		{"merged-rewritten", 30, map[int]string{30: merged + "/AP<</N 28 0 R>>>>", 28: shown}, map[int]string{30: merged + " /AP <</N 28 0 R>> >>"}, vAllowed},
		{"kid", 30, split(kid + "/AP<</N 28 0 R>>>>"), map[int]string{29: kid + ">>"}, vDisallowed},
		{"no-area-added", 30, map[int]string{30: noArea + ">>"}, map[int]string{30: noArea + "/AP<</N 101 0 R>>>>", 101: shown}, vDisallowed},
		{"no-area-unchanged", 30, map[int]string{30: noArea + ">>"}, map[int]string{30: noArea + " >>"}, vAllowed},
	} {
		t.Run(c.name, func(t *testing.T) {
			objs := formBase()
			objs[1] = strings.Replace(objs[1], "27 0 R]", "27 0 R 30 0 R]", 1)
			annot := "30 0 R"
			if _, ok := c.base[29]; ok {
				annot = "29 0 R"
			}
			objs[3] = strings.Replace(objs[3], "27 0 R]", "27 0 R "+annot+"]", 1)
			maps.Copy(objs, c.base)
			if objs[28] == "" {
				objs[28] = shown
			}
			doc, err := onepdf.OpenBytes(buildBase(objs, nil), onepdf.WithEditing())
			if err != nil {
				t.Fatal(err)
			}
			var out bytes.Buffer
			if _, err := sign.Sign(doc, &out, p.cred, sign.WithSigningTime(laterEpoch)); err != nil {
				t.Fatal(err)
			}
			p.want(t, "removed-"+c.name, 0, update(t, out.Bytes(), revision{objs: c.up}), c.want)
		})
	}
}

// TestMissingObject: what an added annotation refers to and the file does not
// hold could be defined later.
func TestMissingObject(t *testing.T) {
	p := newLaterPKI(t)
	signed := p.sign(t, buildBase(baseObjects(), nil), 3)
	popup := "<</Type/Annot/Subtype/Popup/F 4/Rect[0 0 200 200]/Open "
	for _, c := range []struct {
		name   string
		fields bool
		objs   map[int]string
		want   string
	}{
		{"popup-closed", false, map[int]string{added: popup + "false>>"}, vAllowed},
		{"popup-closed-indirect", false, map[int]string{added: popup + "101 0 R>>", 101: "false"}, vAllowed},
		{"popup-open-missing", false, map[int]string{added: popup + "150 0 R>>"}, vUnchecked},
		{"link-border-missing", false, map[int]string{added: markup("Link", "/Rect[0 0 9 9]/Border[0 0 0 150 0 R]")}, vUnchecked},
		{"field-missing", true, map[int]string{added: "<</Type/Annot/Subtype/Widget/FT/Tx/T(X)/F 4/Rect[0 0 0 0]/DA 150 0 R>>"}, vUnchecked},
		{"field", true, map[int]string{added: "<</Type/Annot/Subtype/Widget/FT/Tx/T(X)/F 4/Rect[0 0 0 0]>>"}, vAllowed},
	} {
		t.Run(c.name, func(t *testing.T) {
			p.want(t, "missing-"+c.name, 3, update(t, signed, appended(t, signed, c.fields, c.objs)), c.want)
		})
	}
}

// TestListedAgain: a signed annotation put on the page a second time counts as
// an added one.
func TestListedAgain(t *testing.T) {
	p := newLaterPKI(t)
	for _, c := range []struct{ name, annot, want string }{
		{"highlight", markup("Highlight", "/C[1 1 0]"+line(96, 16)), vUnchecked},
		{"stamp", markup("Stamp", "/Rect[0 0 200 200]/AP<</N 8 0 R>>"), vUnchecked},
		{"link", markup("Link", "/Rect[0 0 9 9]/Border[0 0 0]"), vAllowed},
	} {
		t.Run(c.name, func(t *testing.T) {
			objs := baseObjects()
			objs[10] = c.annot
			signed := p.sign(t, buildBase(objs, nil), 3)
			final := update(t, signed, revision{objs: map[int]string{3: pageWith("[10 0 R " + widgetRef(t, signed) + " 10 0 R]")}})
			p.want(t, "again-"+c.name, 3, final, c.want)
		})
	}
}

// TestReorderedAnnotations: at level 3 a list may be rewritten, but what was
// there keeps its order.
func TestReorderedAnnotations(t *testing.T) {
	p := newLaterPKI(t)
	objs := baseObjects()
	objs[10] = markup("Stamp", "/Rect[0 0 50 50]/AP<</N 8 0 R>>")
	objs[11] = markup("Stamp", "/Rect[0 0 60 60]/AP<</N 8 0 R>>")
	objs[12] = markup("Link", "/Rect[0 0 9 9]/Border[0 0 0]")
	objs[3] = strings.Replace(pageObj, "/Annots[10 0 R]", "/Annots[10 0 R 11 0 R 12 0 R]", 1)
	signed := p.sign(t, buildBase(objs, nil), 3)
	sig := widgetRef(t, signed)
	for _, c := range []struct{ name, list, want string }{
		{"link-removed", "[10 0 R 11 0 R " + sig + "]", vAllowed},
		{"link-moved", "[12 0 R 10 0 R 11 0 R " + sig + "]", vUnchecked},
		{"stamps-swapped", "[11 0 R 10 0 R 12 0 R " + sig + "]", vUnchecked},
	} {
		final := update(t, signed, revision{objs: map[int]string{3: pageWith(c.list)}})
		p.want(t, "order-"+c.name, 3, final, c.want)
	}
}

// TestUncheckedContentOption: the option accepts what could not be checked, and
// nothing else.
func TestUncheckedContentOption(t *testing.T) {
	p := newLaterPKI(t)
	signed := p.sign(t, buildBase(baseObjects(), nil), 0)
	highlight := appended(t, signed, false, map[int]string{added: markup("Highlight", "/C[1 1 0]"+line(96, 16))})
	changed := revision{objs: maps.Clone(highlight.objs)}
	changed.objs[4] = stream("", newContent)
	// The same update with bytes that its table does not list.
	trailer := trailerFor(t, signed, highlight)
	b := bytes.NewBuffer(append(bytes.Clone(signed), "\nPay 999\n"...))
	start := writeTable(b, writeObjects(b, highlight.objs), nil)
	fmt.Fprintf(b, "trailer\n%s\nstartxref\n%d\n%%%%EOF\n", trailer, start)
	noisy := b.Bytes()
	for _, c := range []struct {
		name             string
		file             []byte
		strict, optional sign.Coverage
	}{
		{"highlight", update(t, signed, highlight), sign.CoverageUncheckedContent, sign.CoverageAllowedChanges},
		{"page-changed", update(t, signed, changed), sign.CoverageDisallowedChanges, sign.CoverageDisallowedChanges},
		{"stray-bytes", noisy, sign.CoverageUncheckedContent, sign.CoverageUnknown},
	} {
		for _, allow := range []bool{false, true} {
			opts := []sign.VerifyOption{sign.WithTrustAnchors(p.root), sign.WithValidationTime(laterEpoch.AddDate(0, 0, 1))}
			want := c.strict
			if allow {
				opts, want = append(opts, sign.WithUncheckedContentAllowed()), c.optional
			}
			rep, err := sign.Verify(mustOpen(t, c.file), opts...)
			if err != nil {
				t.Fatal(err)
			}
			v := rep.Signatures[0]
			if v.Coverage != want || v.IsValid != (want == sign.CoverageAllowedChanges) {
				t.Errorf("%s, allow %v: coverage %v, valid %v, changes %+v", c.name, allow, v.Coverage, v.IsValid, v.Changes)
			}
			marked := false
			for _, ch := range v.Changes {
				if ch.Unchecked {
					marked = true
					if ch.Allowed != allow {
						t.Errorf("%s, allow %v: unchecked change allowed %v", c.name, allow, ch.Allowed)
					}
				}
			}
			if !marked {
				t.Errorf("%s, allow %v: no change is marked unchecked: %+v", c.name, allow, v.Changes)
			}
		}
	}
}

// TestChangeListFull: when not every change can be listed the comparison is not
// finished.
func TestChangeListFull(t *testing.T) {
	if testing.Short() {
		t.Skip("builds tens of thousands of list entries")
	}
	p := newLaterPKI(t)
	objs := baseObjects()
	objs[20] = "<</Type/Page/Parent 2 0 R/MediaBox[0 0 200 200]>>"
	objs[21] = markup("Link", "/Rect[0 0 9 9]/Border[0 0 0]")
	objs[2] = "<</Type/Pages/Kids[3 0 R 20 0 R]/Count 2>>"
	signed := p.sign(t, buildBase(objs, nil), 3)
	for _, c := range []struct {
		n    int
		want string
	}{{100, vAllowed}, {1<<16 + 1, vUnknown}} {
		page := "<</Type/Page/Parent 2 0 R/MediaBox[0 0 200 200]/Annots[" + strings.Repeat("21 0 R ", c.n) + "]>>"
		p.want(t, fmt.Sprint("list-full-", c.n), 3, update(t, signed, revision{objs: map[int]string{20: page}}), c.want)
	}
}

// TestLaterSignerResources: what a later signature's appearance draws with may
// not be changed by an unsigned update, whatever the resources are called.
func TestLaterSignerResources(t *testing.T) {
	p := newLaterPKI(t)
	signed := p.sign(t, buildBase(baseObjects(), nil), 0)
	root, build := sign.SignerForTest(t)
	drawn := func(text string) string { return formXObject(50, text) }
	rev := appended(t, signed, true, map[int]string{
		added: "<</Type/Annot/Subtype/Widget/FT/Sig/T(Second)/F 4/Rect[0 0 200 200]/V 102 0 R/AP<</N 101 0 R>>>>",
		101:   stream("/Type/XObject/Subtype/Form/BBox[0 0 200 200]/Resources<</XObject<</P 103 0 R/V 104 0 R/Parent 105 0 R>>>>", "/P Do /V Do /Parent Do"),
	})
	rev.objs[103], rev.objs[104], rev.objs[105] = drawn("one"), drawn("two"), drawn("three")
	second := handSigned(t, signed, rev, build, 102)

	check := func(name string, file []byte, want sign.Coverage) {
		rep, err := sign.Verify(mustOpen(t, file), sign.WithTrustAnchors(p.root, root), sign.WithValidationTime(laterEpoch.AddDate(0, 0, 1)))
		if err != nil {
			t.Fatal(err)
		}
		if v := rep.Signatures[0]; v.Coverage != want {
			t.Errorf("%s: coverage %v, changes %+v, warnings %q", name, v.Coverage, v.Changes, v.Warnings)
		}
	}
	check("signed twice", second, sign.CoverageAllowedChanges)
	for _, n := range []int{101, 103, 104, 105} {
		now := drawn("Pay 999")
		check(fmt.Sprint("changed ", n), update(t, second, revision{objs: map[int]string{n: now}}), sign.CoverageDisallowedChanges)
	}
}

// TestTrustedAppearanceNames: what a later signature draws with has to be
// named in its own resources, or the form could give the name another meaning.
func TestTrustedAppearanceNames(t *testing.T) {
	p := newLaterPKI(t)
	signed := p.sign(t, buildBase(baseObjects(), nil), 0)
	root, build := sign.SignerForTest(t)
	font := "/Resources<</Font<</F1 6 0 R>>>>"
	res := "/Resources<</Font<</F1 6 0 R/T3 105 0 R/T3x 106 0 R>>/ExtGState<</Bare<</SMask<</S/Alpha/G 110 0 R>>>>/Plain<</ca 1>>/Soft<</SMask<</S/Alpha/G 103 0 R>>>>>>/Shading<</S0 104 0 R>>/ColorSpace<</CS0/DeviceRGB>>/Pattern<</P0 103 0 R/S1<</PatternType 2/Shading 104 0 R>>>>/XObject<</Fm 103 0 R/Ext 107 0 R/Img 108 0 R/ImgKept 111 0 R>>>>"
	text := "BT /F1 9 Tf (Signed) Tj ET /Tx BMC /OC <</T/F9>> BDC EMC EMC"
	inner := func(res, content string) string {
		return stream("/Type/XObject/Subtype/Form/BBox[0 0 200 200]"+res, content)
	}
	for _, c := range []struct {
		name, ap, form string
		want           sign.Coverage
	}{
		{"own", inner(font, text), "", sign.CoverageAllowedChanges},
		// The limit on what paints nothing does not hold for a trusted signature.
		{"over-1-MiB", inner(font, text+strings.Repeat(" ", 1<<20)), "", sign.CoverageAllowedChanges},
		{"font-from-elsewhere", inner("", text), "", sign.CoverageUncheckedContent},
		{"form-with-its-own", inner("/Resources<</XObject<</Fm 103 0 R>>>>", "/Fm Do"), inner(font, text), sign.CoverageAllowedChanges},
		{"form-without", inner("/Resources<</XObject<</Fm 103 0 R>>/Font<</F1 6 0 R>>>>", "/Fm Do"), inner("", text), sign.CoverageUncheckedContent},
		{"colour-space-from-elsewhere", inner(font, "/CS0 cs 0 0 9 9 re f"), "", sign.CoverageUncheckedContent},
		{"gs-sh-scn", inner(res, "/Plain gs /Soft gs /S0 sh /CS0 cs 1 0 0 scn /Pattern CS /S1 SCN /Img Do"), inner(font, text), sign.CoverageAllowedChanges},
		{"gs-elsewhere", inner(res, "/Other gs 0 0 9 9 re f"), inner(font, text), sign.CoverageUncheckedContent},
		{"two-gs", inner(res, "/Soft /Plain gs 0 0 9 9 re f"), inner(font, text), sign.CoverageUncheckedContent},
		{"shading-elsewhere", inner(res, "/S9 sh"), inner(font, text), sign.CoverageUncheckedContent},
		{"two-shadings", inner(res, "/S9 /S0 sh"), inner(font, text), sign.CoverageUncheckedContent},
		{"pattern-elsewhere", inner(res, "/Pattern cs /P9 scn 0 0 9 9 re f"), inner(font, text), sign.CoverageUncheckedContent},
		{"glyphs", inner(res, "BT /T3 9 Tf (a) Tj ET"), inner(font, text), sign.CoverageAllowedChanges},
		{"glyphs-elsewhere", inner(res, "BT /T3x 9 Tf (a) Tj ET"), inner(font, text), sign.CoverageUncheckedContent},
		{"inline-image", inner(res, "BI /W 1 /H 1 /CS /G /BPC 8 ID x EI"), inner(font, text), sign.CoverageUncheckedContent},
		{"form-kept-elsewhere", inner(res, "/Ext Do"), inner(font, text), sign.CoverageUncheckedContent},
		{"operator-in-array", inner(res, "[ 0 0 9 9 re f ]"), inner(font, text), sign.CoverageUncheckedContent},
		{"array-left-open", inner(res, "0 0 9 9 re f ["), inner(font, text), sign.CoverageUncheckedContent},
		{"external-data", inner(font+"/F (x)", text), "", sign.CoverageUncheckedContent},
		{"compressed", inner(font+"/Filter/FlateDecode", deflate(t, text)), "", sign.CoverageAllowedChanges},
		{"other-filter", inner(font+"/Filter/ASCIIHexDecode", "3020670A>"), "", sign.CoverageAllowedChanges},
		{"soft-mask-elsewhere", inner(res, "/Bare gs 0 0 9 9 re f"), inner(font, text), sign.CoverageUncheckedContent},
		{"image-kept-elsewhere", inner(res, "/ImgKept Do"), inner(font, text), sign.CoverageUncheckedContent},
		{"own-operands", inner(res, "/CS0 cs 1 0 0 scn /Pattern cs /P0 scn /Fm Do"), inner(font, text), sign.CoverageAllowedChanges},
		{"two-fonts", inner(res, "BT /F9 /F1 9 Tf (Signed) Tj ET"), inner(font, text), sign.CoverageUncheckedContent},
		{"two-forms", inner(res, "/Other /Fm Do"), inner(font, text), sign.CoverageUncheckedContent},
		{"form-and-number", inner(res, "/Fm 1 Do"), inner(font, text), sign.CoverageUncheckedContent},
		{"two-colour-spaces", inner(res, "/DeviceRGB /CS0 cs 0 0 9 9 re f"), inner(font, text), sign.CoverageUncheckedContent},
		{"two-patterns", inner(res, "/Pattern cs /P9 /P0 scn 0 0 9 9 re f"), inner(font, text), sign.CoverageUncheckedContent},
		{"pattern-then-number", inner(res, "/Pattern cs /P0 1 scn 0 0 9 9 re f"), inner(font, text), sign.CoverageUncheckedContent},
		{"properties-without-tag", inner(res, "/OC BDC EMC 0 0 9 9 re f"), inner(font, text), sign.CoverageUncheckedContent},
		{"stray-closing-bracket", inner(font, "0 0 9 9 re f ]"), "", sign.CoverageUncheckedContent},
		{"braces", inner(font, "{ } 0 0 9 9 re f"), "", sign.CoverageUncheckedContent},
		{"damaged-number", inner(font, "1.2.3 w 0 0 9 9 re f"), "", sign.CoverageUncheckedContent},
		{"image-as-appearance", stream("/Type/XObject/Subtype/Image/Width 1/Height 1/ColorSpace/DeviceGray/BitsPerComponent 8/BBox[0 0 1 1]"+font, "% x"), "", sign.CoverageUncheckedContent},
	} {
		objs := map[int]string{101: c.ap}
		if c.form != "" {
			objs[103] = c.form
			objs[104] = "<</ShadingType 2/ColorSpace/DeviceGray/Coords[0 0 9 9]/Function<</FunctionType 2/Domain[0 1]/N 1>>>>"
			objs[105] = type3(font)
			objs[106] = type3("")
			objs[107] = inner(font+"/F (x)", "")
			objs[108] = stream("/Type/XObject/Subtype/Image/Width 1/Height 1/ColorSpace/DeviceGray/BitsPerComponent 8", "x")
			objs[109] = inner(res, "BT /F1 9 Tf (a) Tj ET")
			objs[110] = inner("", text)
			objs[111] = stream("/Type/XObject/Subtype/Image/Width 1/Height 1/ColorSpace/DeviceGray/BitsPerComponent 8/F (x)", "x")
		}
		objs[added] = "<</Type/Annot/Subtype/Widget/FT/Sig/T(Second)/F 4/Rect[0 0 200 200]/V 102 0 R/AP<</N 101 0 R>>>>"
		file := handSigned(t, signed, appended(t, signed, true, objs), build, 102)
		rep, err := sign.Verify(mustOpen(t, file), sign.WithTrustAnchors(p.root, root), sign.WithValidationTime(laterEpoch.AddDate(0, 0, 1)))
		if err != nil {
			t.Fatal(err)
		}
		if v := rep.Signatures[0]; v.Coverage != c.want {
			t.Errorf("%s: coverage %v, changes %+v, warnings %q", c.name, v.Coverage, v.Changes, v.Warnings)
		}
	}
}

// type3 is a font of one glyph, drawn by object 109 with the given resources.
func type3(res string) string {
	return "<</Type/Font/Subtype/Type3/FontBBox[0 0 9 9]/FontMatrix[1 0 0 1 0 0]/CharProcs<</a 109 0 R>>/Encoding<</Differences[97/a]>>/FirstChar 97/LastChar 97/Widths[9]" + res + ">>"
}

// handSigned appends rev with a signature dictionary as object num and signs
// it with build, so a test may choose everything the signed update holds.
func handSigned(t *testing.T, prev []byte, rev revision, build func([]byte) []byte, num int) []byte {
	t.Helper()
	const zeros = 8192
	rev.objs[num] = "<</Type/Sig/Filter/Adobe.PPKLite/SubFilter/adbe.pkcs7.detached/ByteRange[0 1111111111 2222222222 3333333333]/Contents<" + strings.Repeat("0", zeros) + ">>>"
	file := update(t, prev, rev)
	start := bytes.LastIndex(file, []byte("/Contents<")) + len("/Contents")
	end := start + zeros + 2
	ranges := fmt.Sprintf("%010d %010d %010d", start, end, len(file)-end)
	at := bytes.LastIndex(file, []byte("1111111111 2222222222 3333333333"))
	copy(file[at:], ranges)
	cms := build(append(bytes.Clone(file[:start]), file[end:]...))
	copy(file[start+1:], fmt.Sprintf("%X", cms))
	return file
}

// signatureBox is a visible signature widget with its appearance.
func signatureBox(name string, value, ap int) map[int]string {
	return map[int]string{
		added: fmt.Sprintf("<</Type/Annot/Subtype/Widget/FT/Sig/T(%s)/F 4/Rect[0 0 200 200]/V %d 0 R/AP<</N %d 0 R>>>>", name, value, ap),
		ap:    formXObject(50, name),
	}
}

// TestSignatureBoxListedAgain: a signature box that existed before an update
// and is listed once more by it is painted twice, whoever signed it.
func TestSignatureBoxListedAgain(t *testing.T) {
	p := newLaterPKI(t)
	root, build := sign.SignerForTest(t)
	for _, level := range []int{0, 3} {
		// The first signature has a box of its own.
		doc, err := onepdf.OpenBytes(buildBase(baseObjects(), nil), onepdf.WithEditing())
		if err != nil {
			t.Fatal(err)
		}
		opts := []sign.SignOption{sign.WithSigningTime(laterEpoch), sign.WithPage(0), sign.WithRect(onepdf.NewRect(0, 0, 100, 40))}
		if level > 0 {
			opts = append(opts, sign.WithCertification(level))
		}
		var out bytes.Buffer
		if _, err := sign.Sign(doc, &out, p.cred, opts...); err != nil {
			t.Fatal(err)
		}
		signed := out.Bytes()
		second := handSigned(t, signed, appended(t, signed, true, signatureBox("Second", 102, 101)), build, 102)

		// relist is the page listing what it did, and ref once more.
		relist := func(file []byte, ref string, more map[int]string) revision {
			page, err := mustOpen(t, file).Page(0)
			if err != nil {
				t.Fatal(err)
			}
			var refs []string
			for _, a := range page.Annotations() {
				refs = append(refs, fmt.Sprintf("%d 0 R", a.Dict.Ref().Number))
			}
			if more == nil {
				more = map[int]string{}
			}
			more[3] = pageWith("[" + strings.Join(append(refs, ref), " ") + "]")
			return revision{objs: more}
		}
		own := widgetRef(t, signed)
		theirs := fmt.Sprintf("%d 0 R", added)
		want := sign.CoverageDisallowedChanges
		if level == 3 {
			want = sign.CoverageUncheckedContent
		}
		thirdPage := relist(second, theirs, map[int]string{})
		form := entriesOf(mustOpen(t, second).Catalog().Dict("AcroForm"))
		form["Fields"] = strings.TrimSuffix(form["Fields"], "]") + " 110 0 R]"
		thirdPage.objs[1] = catalogWith(t, second, map[string]string{"AcroForm": dictString(form)})
		thirdPage.objs[110] = "<</Type/Annot/Subtype/Widget/FT/Sig/T(Third)/F 4/Rect[0 0 0 0]/V 112 0 R>>"
		third := handSigned(t, second, thirdPage, build, 112)
		for _, c := range []struct {
			name string
			file []byte
			want sign.Coverage
		}{
			{"signed twice", second, sign.CoverageAllowedChanges},
			{"own box again", update(t, signed, relist(signed, own, nil)), want},
			{"later box again", update(t, second, relist(second, theirs, nil)), want},
			{"later box again, signed", third, want},
		} {
			rep, err := sign.Verify(mustOpen(t, c.file), sign.WithTrustAnchors(p.root, root), sign.WithValidationTime(laterEpoch.AddDate(0, 0, 1)))
			if err != nil {
				t.Fatal(err)
			}
			if v := rep.Signatures[0]; v.Coverage != c.want || v.IsValid != (c.want == sign.CoverageAllowedChanges) {
				t.Errorf("level %d, %s: coverage %v, changes %+v, warnings %q", level, c.name, v.Coverage, v.Changes, v.Warnings)
			}
		}
	}
}

// TestSignatureBoxOnEveryPage: the update that adds a signature may list its
// one widget on several pages.
func TestSignatureBoxOnEveryPage(t *testing.T) {
	p := newLaterPKI(t)
	root, build := sign.SignerForTest(t)
	objs := baseObjects()
	kids := []string{"3 0 R"}
	for n := 20; n < 28; n++ {
		objs[n] = "<</Type/Page/Parent 2 0 R/MediaBox[0 0 200 200]>>"
		kids = append(kids, fmt.Sprintf("%d 0 R", n))
	}
	objs[2] = fmt.Sprintf("<</Type/Pages/Kids[%s]/Count %d>>", strings.Join(kids, " "), len(kids))
	signed := p.sign(t, buildBase(objs, nil), 0)
	rev := appended(t, signed, true, signatureBox("Second", 102, 101))
	for n := 20; n < 28; n++ {
		rev.objs[n] = fmt.Sprintf("<</Type/Page/Parent 2 0 R/MediaBox[0 0 200 200]/Annots[%d 0 R]>>", added)
	}
	file := handSigned(t, signed, rev, build, 102)
	for _, c := range []struct {
		name    string
		anchors []*x509.Certificate
		want    sign.Coverage
	}{
		{"trusted", []*x509.Certificate{p.root, root}, sign.CoverageAllowedChanges},
		{"not trusted", []*x509.Certificate{p.root}, sign.CoverageUncheckedContent},
	} {
		rep, err := sign.Verify(mustOpen(t, file), sign.WithTrustAnchors(c.anchors...), sign.WithValidationTime(laterEpoch.AddDate(0, 0, 1)))
		if err != nil {
			t.Fatal(err)
		}
		if v := rep.Signatures[0]; v.Coverage != c.want {
			t.Errorf("%s: coverage %v, changes %+v, warnings %q", c.name, v.Coverage, v.Changes, v.Warnings)
		}
	}
}

// TestSignedAndListedAgain: a trusted signature put into a field that was
// there does not excuse listing that field's widget once more.
func TestSignedAndListedAgain(t *testing.T) {
	p := newLaterPKI(t)
	root, build := sign.SignerForTest(t)
	widget := "<</Type/Annot/Subtype/Widget/F 4/Rect[0 0 200 200]/FT/Sig/T(Second)"
	objs := baseObjects()
	objs[1] = "<</Type/Catalog/Pages 2 0 R/AcroForm<</Fields[30 0 R]>>>>"
	objs[3] = strings.Replace(pageObj, "/Annots[10 0 R]", "/Annots[10 0 R 30 0 R]", 1)
	objs[30] = widget + ">>"
	signed := p.sign(t, buildBase(objs, nil), 3)
	for _, c := range []struct {
		name, again string
		want        sign.Coverage
	}{
		{"signed", "", sign.CoverageAllowedChanges},
		{"signed and listed again", " 30 0 R", sign.CoverageUncheckedContent},
	} {
		rev := revision{objs: map[int]string{30: widget + "/V 102 0 R/AP<</N 101 0 R>>>>", 101: formXObject(50, "Second")}}
		if c.again != "" {
			rev.objs[3] = pageWith("[10 0 R 30 0 R " + widgetRef(t, signed) + c.again + "]")
		}
		rep, err := sign.Verify(mustOpen(t, handSigned(t, signed, rev, build, 102)), sign.WithTrustAnchors(p.root, root), sign.WithValidationTime(laterEpoch.AddDate(0, 0, 1)))
		if err != nil {
			t.Fatal(err)
		}
		if v := rep.Signatures[0]; v.Coverage != c.want {
			t.Errorf("%s: coverage %v, changes %+v, warnings %q", c.name, v.Coverage, v.Changes, v.Warnings)
		}
	}
}
