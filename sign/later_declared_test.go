package sign

import (
	"testing"
)

// declared signs a file whose signature and catalog carry the given entries,
// and then fills its empty field.
func (p *testPKI) declared(t *testing.T, perms, sigDict string) []byte {
	t.Helper()
	signed := p.formPDF(t, "", sigDict, map[int]string{
		1:  "<</Type/Catalog/Pages 2 0 R/AcroForm 4 0 R" + perms + ">>",
		3:  "<</Type/Page/Parent 2 0 R/MediaBox[0 0 100 100]/Annots[5 0 R 10 0 R]/Contents 7 0 R>>",
		4:  "<</Fields[5 0 R 10 0 R]/SigFlags 3>>",
		10: sameNameWidget(textTotal),
	})
	return appendUpdate(signed, map[int]string{10: sameNameWidget(textTotal + "/V(999)")}, 11, "1 0 R")
}

// What a signature says about later changes is not read as missing where it
// is there and not of its type.
func TestDeclaredEntriesOfTheWrongType(t *testing.T) {
	p := newTestPKI(t, false)
	const perms = "/Perms<</DocMDP 6 0 R>>"
	ref := func(method, params string) string {
		return "/Reference[<</Type/SigRef/TransformMethod" + method + "/TransformParams" + params + ">>]"
	}
	mdp := func(level string) string { return ref("/DocMDP", "<</P "+level+">>") }
	lock := func(params string) string { return ref("/FieldMDP", "<<"+params+">>") }
	other := lock("/Action/Include/Fields[(other)]")
	for _, c := range []struct {
		name            string
		perms, sig      string
		clean, cleanSig string
		want            Coverage // of the clean one
	}{
		{"/P as a string", perms, mdp("(1)"), perms, mdp("1"), CoverageDisallowedChanges},
		{"/P as a name", perms, mdp("/1"), perms, mdp("2"), CoverageAllowedChanges},
		{"/P as a real", perms, mdp("2.0"), perms, mdp("2"), CoverageAllowedChanges},
		{"/Perms", "/Perms[6 0 R]", mdp("2"), perms, mdp("2"), CoverageAllowedChanges},
		{"/DocMDP", "/Perms<</DocMDP(x)>>", mdp("2"), perms, mdp("2"), CoverageAllowedChanges},
		{"/Reference", "", "/Reference<<>>", "", other, CoverageAllowedChanges},
		{"a member of /Reference", "", "/Reference[5]", "", other, CoverageAllowedChanges},
		{"/TransformMethod", "", ref("(FieldMDP)", "<</Action/All>>"), "", other, CoverageAllowedChanges},
		{"/TransformParams", "", ref("/FieldMDP", "(x)"), "", other, CoverageAllowedChanges},
		{"/Action", "", lock("/Action(Include)/Fields[(other)]"), "", other, CoverageAllowedChanges},
		{"/Fields", "", lock("/Action/Include/Fields(total)"), "", other, CoverageAllowedChanges},
		{"a member of /Fields", "", lock("/Action/Exclude/Fields[(total)/x]"), "", other, CoverageAllowedChanges},
	} {
		t.Run(c.name, func(t *testing.T) {
			// A lock that cannot be read covers every field already, which is
			// stricter and stays.
			final := p.declared(t, c.perms, c.sig)
			switch c.name {
			case "/TransformParams", "/Action", "/Fields":
				p.wantEither(t, final, CoverageDisallowedChanges)
			default:
				p.wantEither(t, final, CoverageUnknown)
			}
			p.wantEither(t, p.declared(t, c.clean, c.cleanSig), c.want)
		})
	}
	// Entries of other transform methods have types of their own.
	p.wantEither(t, p.declared(t, "", ref("/UR3", "<</P true>>")), CoverageAllowedChanges)
}

// Some producers give the appearance of an invisible signature as a plain
// dictionary behind a reference, where a stream belongs.
func TestSecondSignatureWithDictionaryAppearance(t *testing.T) {
	p := newTestPKI(t, false)
	signed := p.formPDF(t, "", "", nil)
	final := appendUpdate(signed, map[int]string{
		3:  "<</Type/Page/Parent 2 0 R/MediaBox[0 0 100 100]/Annots[5 0 R 9 0 R 10 0 R]/Contents 7 0 R>>",
		4:  "<</Fields[5 0 R 8 0 R 10 0 R]/SigFlags 3>>",
		10: "<</Type/Annot/Subtype/Widget/FT/Sig/T(Second)/F 132/Rect[0 0 0 0]/P 3 0 R/V 11 0 R/AP 12 0 R>>",
		11: "<</Type/Sig/Filter/Adobe.PPKLite/SubFilter/adbe.pkcs7.detached/ByteRange[0 1 2 3]/Contents<00>>>",
		12: "<</N 13 0 R>>",
		13: "<</Length 0/Type/XObject/Subtype/Form/Bbox[0 0 0 0]>>",
	}, 14, "1 0 R")
	for _, o := range [][]VerifyOption{p.opts(), append(p.opts(), WithUncheckedContentAllowed())} {
		v := verifyAll(openPDF(t, final), o...).Signatures[0]
		if v.Coverage == CoverageUnknown {
			t.Errorf("%v: %+v %q", v.Coverage, v.Changes, v.Warnings)
		}
	}
}

// An entry given as a reference to a value of the right type is as good as the
// value itself.
func TestEntriesByReference(t *testing.T) {
	p := newTestPKI(t, false)
	for key, value := range map[string]string{
		"T": "(other)", "DA": "(/Helv 9 Tf)", "FT": "/Tx", "Ff": "0", "MaxLen": "9", "Q": "1",
		"MK": "<<>>", "I": "[0]", "Opt": "[(a)]", "RV": "(x)", "AP": "<<>>", "V": "()",
		"Lock": "<</Action/All>>", "Kids": "[]", "Parent": "<<>>",
	} {
		t.Run(key, func(t *testing.T) {
			entries := "/FT/Tx/T(other)"
			switch key {
			case "T":
				entries = "/FT/Tx"
			case "FT":
				entries = "/T(other)"
			}
			final := p.filledBeside(t, "", entries+"/"+key+" 12 0 R", map[int]string{12: value})
			p.wantEither(t, final, CoverageAllowedChanges)
		})
	}
	for key, value := range map[string]string{"Subtype": "/Widget", "Rect": "[10 10 90 30]", "F": "4"} {
		t.Run(key, func(t *testing.T) {
			entries := map[string]string{"Type": "/Annot", "Subtype": "/Widget", "Rect": "[10 10 90 30]", "FT": "/Tx", "T": "(other)"}
			entries[key] = "12 0 R"
			widget := "<<"
			for _, k := range []string{"Type", "Subtype", "Rect", "F", "FT", "T"} {
				if e, ok := entries[k]; ok {
					widget += "/" + k + " " + e
				}
			}
			final := p.filledBeside(t, "", "", map[int]string{11: widget + ">>", 12: value})
			p.wantEither(t, final, CoverageAllowedChanges)
		})
	}
}

// A field's /Lock that cannot be read, or a level outside 1 to 3 there or in a
// certification, leaves open what the signature permits, markup included.
func TestUnreadablePermission(t *testing.T) {
	p := newTestPKI(t, false)
	const perms = "/Perms<</DocMDP 6 0 R>>"
	mdp := func(level string) string {
		return "/Reference[<</Type/SigRef/TransformMethod/DocMDP/TransformParams<</P " + level + ">>>>]"
	}
	lock := func(level string) string { return "<</Action/Include/Fields[(other)]" + level + ">>" }
	marked := func(t *testing.T, perms, sig, field string) []byte {
		signed := p.formPDF(t, field, sig, map[int]string{
			1: "<</Type/Catalog/Pages 2 0 R/AcroForm 4 0 R" + perms + ">>",
		})
		return appendUpdate(signed, map[int]string{
			3:  "<</Type/Page/Parent 2 0 R/MediaBox[0 0 100 100]/Annots[5 0 R 9 0 R 10 0 R]/Contents 7 0 R>>",
			10: "<</Type/Annot/Subtype/Highlight/Rect[0 0 10 10]/QuadPoints[0 10 10 10 0 0 10 0]>>",
		}, 11, "1 0 R")
	}
	filled := func(t *testing.T, perms, sig, field string) []byte {
		signed := p.formPDF(t, field, sig, map[int]string{
			1:  "<</Type/Catalog/Pages 2 0 R/AcroForm 4 0 R" + perms + ">>",
			3:  "<</Type/Page/Parent 2 0 R/MediaBox[0 0 100 100]/Annots[5 0 R 10 0 R]/Contents 7 0 R>>",
			4:  "<</Fields[5 0 R 10 0 R]/SigFlags 3>>",
			10: sameNameWidget(textTotal),
		})
		return appendUpdate(signed, map[int]string{10: sameNameWidget(textTotal + "/V(999)")}, 11, "1 0 R")
	}
	opted := append(p.opts(), WithUncheckedContentAllowed())
	coverage := func(t *testing.T, b []byte, o []VerifyOption) Coverage {
		return verifyAll(openPDF(t, b), o...).Signatures[0].Coverage
	}
	for _, c := range []struct{ name, perms, sig, field string }{
		{"/Lock an array", "", "", "/Lock[1]"},
		{"/Lock a string", "", "", "/Lock(x)"},
		{"lock /P a string", "", "", "/Lock" + lock("/P(1)")},
		{"lock /P a name", "", "", "/Lock" + lock("/P/1")},
		{"lock /P 0", "", "", "/Lock" + lock("/P 0")},
		{"lock /P 4", "", "", "/Lock" + lock("/P 4")},
		{"lock /P -1", "", "", "/Lock" + lock("/P -1")},
		{"certification /P 0", perms, mdp("0"), ""},
		{"certification /P 4", perms, mdp("4"), ""},
		{"certification /P -1", perms, mdp("-1"), ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			p.wantEither(t, filled(t, c.perms, c.sig, c.field), CoverageUnknown)
			// A certification refuses markup, which is stricter and stays.
			want := [2]Coverage{CoverageUncheckedContent, CoverageUnknown}
			if c.perms != "" {
				want = [2]Coverage{CoverageDisallowedChanges, CoverageDisallowedChanges}
			}
			b := marked(t, c.perms, c.sig, c.field)
			if got := [2]Coverage{coverage(t, b, p.opts()), coverage(t, b, opted)}; got != want {
				t.Errorf("markup: %v; want %v", got, want)
			}
		})
	}
	// The same for an earlier signature found only from its page.
	for field, want := range map[string]Coverage{"/Lock[1]": CoverageUnknown, "/Lock" + lock("/P 0"): CoverageUnknown,
		"/Lock" + lock("/P 2"): CoverageAllowedChanges} {
		signed := p.formPDF(t, "", "", map[int]string{
			3:  "<</Type/Page/Parent 2 0 R/MediaBox[0 0 100 100]/Annots[5 0 R 10 0 R 12 0 R]/Contents 7 0 R>>",
			4:  "<</Fields[5 0 R 10 0 R]/SigFlags 3>>",
			10: sameNameWidget(textTotal),
			12: "<</Type/Annot/Subtype/Widget/FT/Sig/T(Old)/Rect[0 0 0 0]/P 3 0 R/V 13 0 R" + field + ">>",
			13: "<</Type/Sig/Filter/Adobe.PPKLite>>",
		})
		p.wantEither(t, appendUpdate(signed, map[int]string{10: sameNameWidget(textTotal + "/V(999)")}, 14, "1 0 R"), want)
	}
	// The clean twins: a level of 1 to 3, or none.
	for _, field := range []string{"", "/Lock" + lock(""), "/Lock" + lock("/P 2"), "/Lock" + lock("/P 3")} {
		p.wantEither(t, filled(t, "", "", field), CoverageAllowedChanges)
		if got := coverage(t, marked(t, "", "", field), opted); got == CoverageUnknown {
			t.Errorf("markup, %q: %v", field, got)
		}
	}
	for _, level := range []string{"2", "3"} {
		p.wantEither(t, filled(t, perms, mdp(level), ""), CoverageAllowedChanges)
	}
}
