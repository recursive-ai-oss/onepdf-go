package sign

// A viewer reads the dictionary of a stream where a dictionary belongs.

import "testing"

const courier = "<</Type/Font/Subtype/Type1/BaseFont/Courier>>"

func streamOf(entries string) string {
	return "<<" + entries + "/Length 0>>\nstream\n\nendstream"
}

func TestDefaultResourcesAsStream(t *testing.T) {
	p := newTestPKI(t, false)
	form := func(dr string) string { return "<</Fields[5 0 R 8 0 R]/SigFlags 3" + dr + ">>" }
	const fonts = "/Font<</F9 12 0 R>>"
	for _, c := range []struct {
		name, signed, update string
		set                  map[int]string
		want                 Coverage
	}{
		{name: "added as a dictionary", update: "/DR<<" + fonts + ">>", want: CoverageUncheckedContent},
		{name: "added as a stream", update: "/DR 13 0 R", set: map[int]string{13: streamOf(fonts)}, want: CoverageDisallowedChanges},
		{name: "category added as a stream", signed: "/DR<<>>", update: "/DR<</Font 13 0 R>>", set: map[int]string{13: streamOf("/F9 12 0 R")}, want: CoverageUncheckedContent},
		{name: "dictionary made a stream", signed: "/DR<<" + fonts + ">>", update: "/DR 13 0 R", set: map[int]string{13: streamOf(fonts)}, want: CoverageDisallowedChanges},
		{name: "stream made a dictionary", signed: "/DR 14 0 R", update: "/DR<<" + fonts + ">>", want: CoverageDisallowedChanges},
		{name: "category made a stream", signed: "/DR<<" + fonts + ">>", update: "/DR<</Font 13 0 R>>", set: map[int]string{13: streamOf("/F9 12 0 R")}, want: CoverageDisallowedChanges},
		{name: "stream category made a dictionary", signed: "/DR<</Font 14 0 R>>", update: "/DR<<" + fonts + ">>", want: CoverageDisallowedChanges},
	} {
		t.Run(c.name, func(t *testing.T) {
			signed := p.formPDF(t, "", "", map[int]string{
				4: form(c.signed), 9: kidWidget + "/V(1)>>", 12: courier, 14: streamOf(fonts),
			})
			objs := map[int]string{4: form(c.update)}
			for n, o := range c.set {
				objs[n] = o
			}
			p.wantCoverage(t, appendUpdate(signed, objs, 15, "1 0 R"), c.want)
		})
	}
}

// The fields of a page written as a stream count as any others.
func TestFieldOnStreamPage(t *testing.T) {
	p := newTestPKI(t, false)
	signed := p.formPDF(t, "", "", map[int]string{
		2:  "<</Type/Pages/Kids[3 0 R 11 0 R]/Count 2>>",
		4:  "<</Fields[5 0 R]/SigFlags 3>>",
		11: streamOf("/Type/Page/Parent 2 0 R/MediaBox[0 0 100 100]/Annots[13 0 R]"),
		13: "<</Type/Annot/Subtype/Widget/FT/Tx/T(x)/Rect[10 10 90 30]>>",
	})
	final := appendUpdate(signed, map[int]string{4: "<</Fields[5 0 R]/SigFlags 3/DR<</Font<</F9 12 0 R>>>>>>", 12: courier}, 14, "1 0 R")
	p.wantCoverage(t, final, CoverageUncheckedContent)
}

// A stream is no signature, whatever its dictionary says.
func TestAddedSignatureFieldWithStreamValue(t *testing.T) {
	p := newTestPKI(t, false)
	signed := p.formPDF(t, "", "", nil)
	final := appendUpdate(signed, map[int]string{
		4:  "<</Fields[5 0 R 8 0 R 10 0 R]/SigFlags 3>>",
		10: "<</Type/Annot/Subtype/Widget/FT/Sig/T(n)/Rect[0 0 0 0]/V 11 0 R>>",
		11: streamOf("/Type/Sig"),
	}, 12, "1 0 R")
	p.wantCoverage(t, final, CoverageUncheckedContent)
}

// A form that was a stream is not replaced unnoticed.
func TestStreamFormReplaced(t *testing.T) {
	p := newTestPKI(t, false)
	signed := p.formPDF(t, "", "", map[int]string{
		1: "<</Type/Catalog/Pages 2 0 R/AcroForm 4 0 R>>",
		4: streamOf("/Fields[5 0 R 8 0 R]/SigFlags 3"),
	})
	final := appendUpdate(signed, map[int]string{1: "<</Type/Catalog/Pages 2 0 R/AcroForm<</Fields[5 0 R 8 0 R]/SigFlags 3>>>>"}, 10, "1 0 R")
	v := verifyAll(openPDF(t, final), p.opts()...).Signatures[0]
	if v.IsValid {
		t.Errorf("valid: %v %+v", v.Coverage, v.Changes)
	}
}
