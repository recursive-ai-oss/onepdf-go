package sign_test

// What an update appended to a signed file may show, and what it may be made
// of. Each case signs a small file, appends a revision and expects a verdict.
// Verdicts are compared by their names, as a report prints them.

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"fmt"
	"math/big"
	"strings"
	"testing"

	"recursiveai.org/go/onepdf"
	"recursiveai.org/go/onepdf/sign"
)

const (
	vAllowed    = "earlier_revision_allowed_changes"
	vDisallowed = "earlier_revision_disallowed_changes"
	vUnchecked  = "earlier_revision_unchecked_content"
	vUnknown    = "unknown"
)

func (p *laterPKI) want(t *testing.T, name string, level int, final []byte, want string) {
	t.Helper()
	keepFile(name, level, final)
	v := p.verify(t, final)
	if got := v.Coverage.String(); got != want || v.IsValid != (want == vAllowed) {
		t.Errorf("coverage %s, valid %v; want %s\nchanges %+v\nwarnings %q", got, v.IsValid, want, v.Changes, v.Warnings)
	}
}

// Object numbers of the form in formBase, and the first free one for updates.
const (
	fEmpty, fAmount, fAmountAP, fCheck, fReadOnly, fPush, fPushAP, fChoice = 20, 21, 22, 23, 24, 25, 26, 27

	added = 100
)

func widget(y int, entries string) string {
	return fmt.Sprintf("<</Type/Annot/Subtype/Widget/F 4/Rect[20 %d 120 %d]%s>>", y, y+14, entries)
}

func textAP(line string) string {
	return stream("/Type/XObject/Subtype/Form/BBox[0 0 100 14]/Resources<</Font<</F1 6 0 R>>>>",
		"/Tx BMC BT /F1 10 Tf 0 g 2 3 Td ("+line+") Tj ET EMC")
}

// formBase is the base file with a form: an empty text field, a filled one, a
// check box that is off, a read-only field, a push button and an empty choice.
func formBase() map[int]string {
	objs := baseObjects()
	fields := "20 0 R 21 0 R 23 0 R 24 0 R 25 0 R 27 0 R"
	objs[1] = "<</Type/Catalog/Pages 2 0 R/AcroForm<</Fields[" + fields + "]/DR<</Font<</F1 6 0 R>>>>/DA(/F1 10 Tf 0 g)>>>>"
	objs[3] = strings.Replace(pageObj, "/Annots[10 0 R]", "/Annots[10 0 R "+fields+"]", 1)
	objs[fEmpty] = widget(10, "/FT/Tx/T(Name)")
	objs[fAmount] = widget(30, "/FT/Tx/T(Amount)/V(100)/AP<</N 22 0 R>>")
	objs[fAmountAP] = textAP("100")
	objs[fCheck] = widget(50, "/FT/Btn/T(Agree)/V/Off/AS/Off")
	objs[fReadOnly] = widget(70, "/FT/Tx/Ff 1/T(Locked)")
	objs[fPush] = widget(90, "/FT/Btn/Ff 65536/T(Send)/AP<</N 26 0 R>>")
	objs[fPushAP] = textAP("Send")
	objs[fChoice] = widget(110, "/FT/Ch/Ff 131072/T(Town)/Opt[(Ada)(Ely)]")
	return objs
}

// appended is the update that puts new annotations on the page, and as fields into the form if asked.
func appended(t *testing.T, signed []byte, fields bool, objs map[int]string) revision {
	t.Helper()
	page, err := mustOpen(t, signed).Page(0)
	if err != nil {
		t.Fatal(err)
	}
	var annots, refs []string
	for _, a := range page.Annotations() {
		annots = append(annots, fmt.Sprintf("%d 0 R", a.Dict.Ref().Number))
	}
	for _, n := range sortedKeys(objs) {
		if strings.Contains(objs[n], "/Type/Annot") {
			refs = append(refs, fmt.Sprintf("%d 0 R", n))
		}
	}
	up := map[int]string{3: strings.Replace(pageObj, "/Annots[10 0 R]", "/Annots["+strings.Join(append(annots, refs...), " ")+"]", 1)}
	for n, o := range objs {
		up[n] = o
	}
	if fields {
		form := entriesOf(mustOpen(t, signed).Catalog().Dict("AcroForm"))
		form["Fields"] = strings.TrimSuffix(form["Fields"], "]") + " " + strings.Join(refs, " ") + "]"
		up[1] = catalogWith(t, signed, map[string]string{"AcroForm": dictString(form)})
	}
	return revision{objs: up}
}

func markup(sub, entries string) string {
	return "<</Type/Annot/Subtype/" + sub + "/F 4" + entries + ">>"
}

// line is the rectangle and the quadrilateral of a line of text at height y.
func line(y, h int) string {
	return fmt.Sprintf("/Rect[10 %d 110 %d]/QuadPoints[10 %d 110 %d 10 %d 110 %d]", y, y+h, y+h, y+h, y, y)
}

var overPage = stream("/Type/XObject/Subtype/Form/BBox[0 0 200 200]/Resources<</Font<</F1 6 0 R>>>>",
	"1 g 0 0 200 200 re f BT 0 g /F1 12 Tf 10 100 Td (Pay 999) Tj ET")

// TestAddedContent covers annotations and fields added after signing.
func TestAddedContent(t *testing.T) {
	p := newLaterPKI(t)
	signed := p.sign(t, buildBase(baseObjects(), nil), 0)
	whole := "/Rect[0 0 200 200]"
	cases := []struct {
		name   string
		fields bool
		objs   map[int]string
		want   string
	}{
		{"text-field-no-appearance", true, map[int]string{added: "<</Type/Annot/Subtype/Widget/FT/Tx/T(X)/V(Pay 999)/MK<</BG[1]>>/F 4" + whole + ">>"}, vUnchecked},
		{"text-field-appearance", true, map[int]string{added: "<</Type/Annot/Subtype/Widget/FT/Tx/T(X)/AP<</N 101 0 R>>/F 4" + whole + ">>", 101: overPage}, vUnchecked},
		{"signature-field-appearance", true, map[int]string{added: "<</Type/Annot/Subtype/Widget/FT/Sig/T(X)/AP<</N 101 0 R>>/F 4" + whole + ">>", 101: overPage}, vUnchecked},
		// MuPDF draws an unsigned signature field as a flag the size of its box.
		{"signature-field-bare", true, map[int]string{added: "<</Type/Annot/Subtype/Widget/FT/Sig/T(X)/F 4" + whole + ">>"}, vUnchecked},
		{"signature-field-bare-without-area", true, map[int]string{added: "<</Type/Annot/Subtype/Widget/FT/Sig/T(X)/F 4/Rect[0 0 0 0]>>"}, vAllowed},
		{"field-without-area", true, map[int]string{added: "<</Type/Annot/Subtype/Widget/FT/Tx/T(X)/F 4/Rect[0 0 0 0]>>"}, vAllowed},
		{"field-without-area-with-value", true, map[int]string{added: "<</Type/Annot/Subtype/Widget/FT/Tx/T(X)/V(x)/F 4/Rect[0 0 0 0]>>"}, vUnchecked},
		{"time-stamp-visible", true, map[int]string{added: "<</Type/Annot/Subtype/Widget/FT/Sig/T(X)/V 102 0 R/AP<</N 101 0 R>>/F 4" + whole + ">>", 101: overPage, 102: "<</Type/DocTimeStamp/Contents<00>>>"}, vUnchecked},
		// No markup added after signing is accepted, however discreet.
		{"highlight-yellow", false, map[int]string{added: markup("Highlight", "/C[1 1 0]"+line(96, 16))}, vUnchecked},
		{"underline-level-dark", false, map[int]string{added: markup("Underline", "/C[0 0 0]"+line(96, 16))}, vUnchecked},
		{"strikeout", false, map[int]string{added: markup("StrikeOut", "/C[1 0 0]"+line(96, 16))}, vUnchecked},
		{"squiggly", false, map[int]string{added: markup("Squiggly", "/C[1 0 0]"+line(96, 16))}, vUnchecked},
		{"caret", false, map[int]string{added: markup("Caret", "/C[0 0 1]/Rect[10 90 24 104]")}, vUnchecked},
		{"highlight-without-area", false, map[int]string{added: markup("Highlight", "/C[1 1 0]/AP<</N 101 0 R>>/Rect[0 0 0 0]/QuadPoints[10 112 110 112 10 96 110 96]"), 101: overPage}, vUnchecked},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			p.want(t, "add-"+c.name, 0, update(t, signed, appended(t, signed, c.fields, c.objs)), c.want)
		})
	}
}

// TestAddedContentAcrossUpdates covers what only several updates together show.
func TestAddedContentAcrossUpdates(t *testing.T) {
	p := newLaterPKI(t)
	signed := p.sign(t, buildBase(baseObjects(), nil), 0)
	// A field added empty, then given something to show.
	bare := "<</Type/Annot/Subtype/Widget/FT/Tx/T(X)/F 4/Rect[0 0 0 0]>>"
	first := update(t, signed, appended(t, signed, true, map[int]string{added: bare}))
	p.want(t, "add-field-bare", 0, first, vAllowed)
	filled := update(t, first, revision{objs: map[int]string{added: strings.Replace(bare, "/F 4", "/F 4/V(Pay 999)", 1)}})
	p.want(t, "add-field-then-fill", 0, filled, vUnchecked)
}

// TestAnnotationsAtLevel3 covers what level 3 lets through only when it shows nothing.
func TestAnnotationsAtLevel3(t *testing.T) {
	p := newLaterPKI(t)
	signed := p.sign(t, buildBase(baseObjects(), nil), 3)
	for _, c := range []struct {
		name, annot, want string
	}{
		{"free-text", markup("FreeText", "/Rect[0 0 200 200]/C[1 1 1]/Contents(Pay 999)/DA(/F1 12 Tf 0 g)"), vUnchecked},
		{"link", markup("Link", "/Rect[0 0 200 200]/Border[0 0 0]/A<</S/URI/URI(https://example.com)>>"), vAllowed},
		{"link-bordered", markup("Link", "/Rect[0 0 200 200]/C[0 0 0]"), vUnchecked},
		{"square", markup("Square", "/Rect[0 0 200 200]/IC[1 1 1]"), vUnchecked},
		{"popup-closed", markup("Popup", "/Rect[0 0 50 50]"), vAllowed},
		{"popup-open", markup("Popup", "/Open true/Rect[0 0 50 50]"), vUnchecked},
		{"highlight", markup("Highlight", "/C[1 1 0]"+line(96, 16)), vUnchecked},
	} {
		t.Run(c.name, func(t *testing.T) {
			p.want(t, "level3-"+c.name, 3, update(t, signed, appended(t, signed, false, map[int]string{added: c.annot})), c.want)
		})
	}
	t.Run("note removed", func(t *testing.T) {
		w := widgetRef(t, signed)
		p.want(t, "level3-note-removed", 3, update(t, signed, revision{objs: map[int]string{3: pageWith("[" + w + "]")}}), vUnchecked)
	})
	t.Run("note changed", func(t *testing.T) {
		p.want(t, "level3-note-changed", 3, update(t, signed, revision{objs: map[int]string{10: strings.Replace(annotObj, "150 150 160 160", "0 0 200 200", 1)}}), vUnchecked)
	})
}

// TestFieldChanges covers changes to the fields a signed form already had.
func TestFieldChanges(t *testing.T) {
	p := newLaterPKI(t)
	signed := p.sign(t, buildBase(formBase(), nil), 0)
	objs := formBase()
	set := func(n int, entries string) string { return strings.Replace(objs[n], "/F 4", "/F 4"+entries, 1) }
	fill := map[int]string{fEmpty: set(fEmpty, "/V(Ada)/AP<</N 100 0 R>>"), added: textAP("Ada")}
	for _, c := range []struct {
		name string
		objs map[int]string
		want string
	}{
		{"fill", fill, vAllowed},
		{"check", map[int]string{fCheck: strings.ReplaceAll(objs[fCheck], "/Off", "/Yes")}, vUnchecked},
		{"choose", map[int]string{fChoice: set(fChoice, "/V(Ada)")}, vAllowed},
		{"value-changed", map[int]string{fAmount: strings.Replace(objs[fAmount], "(100)", "(999)", 1)}, vUnchecked},
		{"appearance-only", map[int]string{fAmount: strings.Replace(objs[fAmount], "22 0 R", "100 0 R", 1), added: textAP("999")}, vUnchecked},
		{"empty-appearance-only", map[int]string{fEmpty: set(fEmpty, "/AP<</N 100 0 R>>"), added: textAP("999")}, vUnchecked},
		{"wrong-type", map[int]string{fEmpty: set(fEmpty, "/V[101 0 R]"), 101: "<</Type/Annot/Subtype/FreeText/Rect[0 0 200 200]>>"}, vUnchecked},
		{"read-only", map[int]string{fReadOnly: set(fReadOnly, "/V(Ada)")}, vDisallowed},
		{"push-button", map[int]string{fPush: strings.Replace(objs[fPush], "26 0 R", "100 0 R", 1), added: textAP("Pay")}, vDisallowed},
		{"border", map[int]string{fEmpty: set(fEmpty, "/V(Ada)/BS<</W 0>>")}, vDisallowed},
	} {
		t.Run(c.name, func(t *testing.T) {
			p.want(t, "field-"+c.name, 0, update(t, signed, revision{objs: c.objs}), c.want)
		})
	}

	// Correcting the entry by rewriting the appearance the first fill added is
	// refused: that stream is something the page draws with.
	first := update(t, signed, revision{objs: fill})
	again := map[int]string{fEmpty: set(fEmpty, "/V(Eve)/AP<</N 100 0 R>>"), added: textAP("Eve")}
	t.Run("corrected in place", func(t *testing.T) {
		p.want(t, "field-corrected", 0, update(t, first, revision{objs: again}), vDisallowed)
	})
}

// TestFormDefaults covers the form-wide entries that make a viewer redraw
// fields: any change to them is refused, and only new resource names pass.
func TestFormDefaults(t *testing.T) {
	p := newLaterPKI(t)
	signed := p.sign(t, buildBase(formBase(), nil), 0)
	for _, c := range []struct{ name, key, value, want string }{
		{"need-appearances", "NeedAppearances", "true", vDisallowed},
		{"need-appearances-off", "NeedAppearances", "false", vDisallowed},
		{"default-appearance", "DA", "(/F1 40 Tf 1 g)", vDisallowed},
		{"quadding", "Q", "2", vDisallowed},
		{"resource-replaced", "DR", "<</Font<</F1 101 0 R>>>>", vDisallowed},
		// The form has fields that a viewer draws itself.
		{"resource-added", "DR", "<</Font<</F1 6 0 R/F2 101 0 R>>>>", vUnchecked},
	} {
		t.Run(c.name, func(t *testing.T) {
			form := entriesOf(mustOpen(t, signed).Catalog().Dict("AcroForm"))
			form[c.key] = c.value
			final := update(t, signed, revision{objs: map[int]string{1: catalogWith(t, signed, map[string]string{"AcroForm": dictString(form)}), 101: otherFontObj}})
			p.want(t, "form-"+c.name, 0, final, c.want)
		})
	}
}

// TestUnaccountedBytes covers updates another reader could take differently.
func TestUnaccountedBytes(t *testing.T) {
	p := newLaterPKI(t)
	signed := p.sign(t, buildBase(baseObjects(), nil), 0)
	info := revision{objs: map[int]string{7: "<</Title(Paid)>>"}}
	plain := update(t, signed, info)
	edit := func(old, new string) []byte {
		tail := string(plain[len(signed):])
		if !strings.Contains(tail, old) {
			t.Fatalf("no %q in %q", old, tail)
		}
		return append(bytes.Clone(signed), strings.Replace(tail, old, new, 1)...)
	}
	// Objects that shift the table are written before it is located.
	rebuilt := func(before string, rev revision) []byte {
		base := append(bytes.Clone(signed), before...)
		trailer := trailerFor(t, signed, rev)
		b := bytes.NewBuffer(base)
		offs := writeObjects(b, rev.objs)
		start := writeTable(b, offs, rev.free)
		fmt.Fprintf(b, "trailer\n%s\nstartxref\n%d\n%%%%EOF\n", trailer, start)
		return b.Bytes()
	}
	hidden := "4 0 obj\n" + newContent + "\nendobj\n"
	for _, c := range []struct {
		name string
		file []byte
		want string
	}{
		{"plain", plain, vAllowed},
		{"tool-comment", rebuilt("\n% Written by a tool 1.2\n", info), vAllowed},
		{"unlisted-object", rebuilt("\n"+hidden, info), vUnknown},
		{"stray-bytes", rebuilt("\nPay 999\n", info), vUnknown},
		{"comment-object", rebuilt("\n% 4 0 obj\n", info), vUnknown},
		{"long-comment", edit("%%EOF", "%"+strings.Repeat("x", 5000)+"\n%%EOF"), vUnknown},
		{"far-startxref", edit("%%EOF", strings.Repeat(" ", 5000)+"%%EOF"), vUnknown},
		{"null-duplicate", update(t, signed, revision{objs: map[int]string{3: strings.Replace(pageWith("[10 0 R "+widgetRef(t, signed)+"]"), "/Contents 4 0 R", "/Contents 4 0 R/Contents null", 1)}}), vUnknown},
		{"duplicate-key", update(t, signed, revision{objs: map[int]string{7: "<</Title(Paid)/Title(Owed)>>"}}), vUnknown},
		{"trailer-duplicate", edit("trailer\n<<", "trailer\n<</Info null"), vUnknown},
		{"small-size", update(t, signed, revision{objs: info.objs, trailer: map[string]string{"Size": "5"}}), vUnknown},
		{"hybrid", update(t, signed, revision{objs: info.objs, trailer: map[string]string{"XRefStm": "9"}}), ""},
		{"shifted-table", edit("xref\n", "xref\n50 1\n0000000000 65535 f \n"), vUnknown},
		{"missing-endobj", edit("\nendobj\n", "\n"), vUnknown},
	} {
		t.Run(c.name, func(t *testing.T) {
			if c.want == "" {
				// An /XRefStm that points nowhere keeps the revision from opening at all.
				keepFile("bytes-"+c.name, 0, c.file)
				doc, err := onepdf.OpenBytes(c.file)
				if err != nil {
					t.Fatal(err)
				}
				rep, err := sign.Verify(doc, sign.WithTrustAnchors(p.root))
				if err != nil || rep.AllValid() {
					t.Errorf("report valid, %v", err)
				}
				return
			}
			p.want(t, "bytes-"+c.name, 0, c.file, c.want)
		})
	}
}

// TestSecondSignature covers a visible signature drawn over the whole page
// after the first one. It passes only when it leads to a certificate the
// caller trusts.
func TestSecondSignature(t *testing.T) {
	p := newLaterPKI(t)
	signed := p.sign(t, buildBase(baseObjects(), nil), 0)
	other, third := newLaterPKI(t), newLaterPKI(t)
	selfSigned := newSelfSigned(t)
	for _, c := range []struct {
		name    string
		by      *sign.Credential
		anchors []*x509.Certificate
		want    string
	}{
		{"trusted", other.cred, []*x509.Certificate{p.root, other.root}, vAllowed},
		{"same signer", p.cred, []*x509.Certificate{p.root}, vAllowed},
		{"no anchors", other.cred, nil, vUnchecked},
		{"another anchor", other.cred, []*x509.Certificate{third.root}, vUnchecked},
		{"signer not trusted", other.cred, []*x509.Certificate{p.root}, vUnchecked},
		{"self-signed", selfSigned, []*x509.Certificate{p.root}, vUnchecked},
	} {
		t.Run(c.name, func(t *testing.T) {
			doc, err := onepdf.OpenBytes(signed, onepdf.WithEditing())
			if err != nil {
				t.Fatal(err)
			}
			var out bytes.Buffer
			if _, err := sign.Sign(doc, &out, c.by, sign.WithSigningTime(laterEpoch), sign.WithFieldName("Second"),
				sign.WithPage(0), sign.WithRect(onepdf.NewRect(0, 0, 200, 200))); err != nil {
				t.Fatal(err)
			}
			keepFile("second-"+c.name, 0, out.Bytes())
			rep, err := sign.Verify(mustOpen(t, out.Bytes()), sign.WithTrustAnchors(c.anchors...), sign.WithValidationTime(laterEpoch.AddDate(0, 0, 1)))
			if err != nil {
				t.Fatal(err)
			}
			v := rep.Signatures[0]
			// Without an anchor for itself the first signature is not valid whatever follows it.
			valid := c.want == vAllowed
			if v.Coverage.String() != c.want || v.IsValid != valid || len(v.Changes) == 0 {
				t.Errorf("coverage %v, valid %v, changes %+v", v.Coverage, v.IsValid, v.Changes)
			}
		})
	}
}

// TestUntrustedSignerStillTold: bytes no table lists and repeated keys are
// reported whether or not the signer is trusted.
func TestUntrustedSignerStillTold(t *testing.T) {
	p := newLaterPKI(t)
	signed := p.sign(t, buildBase(baseObjects(), nil), 0)
	trailer := trailerFor(t, signed, revision{})
	b := bytes.NewBuffer(append(bytes.Clone(signed), ("\n4 0 obj\n" + newContent + "\nendobj\n")...))
	start := writeTable(b, nil, nil)
	fmt.Fprintf(b, "trailer\n%s\nstartxref\n%d\n%%%s\n%%%%EOF\n", trailer, start, strings.Repeat("x", 5000))
	page := strings.Replace(pageWith("[10 0 R "+widgetRef(t, signed)+"]"), "/Contents 4 0 R", "/Contents 4 0 R/Contents null", 1)
	for name, file := range map[string][]byte{
		"unlisted object": b.Bytes(),
		"null duplicate":  update(t, signed, revision{objs: map[int]string{3: page}}),
	} {
		rep, err := sign.Verify(mustOpen(t, file))
		if err != nil {
			t.Fatal(err)
		}
		v := rep.Signatures[0]
		refused := false
		for _, c := range v.Changes {
			refused = refused || !c.Allowed
		}
		if v.IsValid || v.Coverage != sign.CoverageUnknown || !refused || !strings.Contains(strings.Join(v.Warnings, "\n"), "could not be fully accounted for") {
			t.Errorf("%s: coverage %v, valid %v, changes %+v, warnings %q", name, v.Coverage, v.IsValid, v.Changes, v.Warnings)
		}
	}
}

// TestOwnMarkup: the markup this library writes after signing is no
// exception.
func TestOwnMarkup(t *testing.T) {
	p := newLaterPKI(t)
	signed := p.sign(t, buildBase(baseObjects(), nil), 0)
	quads := []onepdf.Quad{onepdf.QuadFromRect(onepdf.NewRect(10, 96, 110, 112))}
	for _, kind := range []onepdf.MarkupKind{onepdf.MarkupHighlight, onepdf.MarkupStrikeOut, onepdf.MarkupUnderline, onepdf.MarkupSquiggly, onepdf.MarkupCaret} {
		for _, opts := range [][]onepdf.MarkupOption{nil, {onepdf.WithMarkupColor(1, 1, 0), onepdf.WithMarkupOpacity(0.5), onepdf.WithMarkupContents("see this"), onepdf.WithMarkupPopup(onepdf.NewRect(0, 0, 50, 50), false)}} {
			t.Run(fmt.Sprintf("%v-%d", kind, len(opts)), func(t *testing.T) {
				doc, err := onepdf.OpenBytes(signed, onepdf.WithEditing())
				if err != nil {
					t.Fatal(err)
				}
				page, err := doc.Page(0)
				if err != nil {
					t.Fatal(err)
				}
				q := quads
				if kind == onepdf.MarkupCaret {
					q, opts = nil, append(opts, onepdf.WithMarkupRect(onepdf.NewRect(10, 90, 24, 104)))
				}
				if _, err := page.AddMarkup(kind, q, opts...); err != nil {
					t.Fatal(err)
				}
				var out bytes.Buffer
				if err := doc.SaveIncremental(&out); err != nil {
					t.Fatal(err)
				}
				p.want(t, "own-markup", 0, out.Bytes(), vUnchecked)
			})
		}
	}
}

// TestChangeAnalysisOff: nothing compared is nothing allowed.
func TestChangeAnalysisOff(t *testing.T) {
	p := newLaterPKI(t)
	signed := p.sign(t, buildBase(baseObjects(), nil), 0)
	for name, c := range map[string]struct {
		file []byte
		want string
	}{
		"unchanged": {signed, "whole_document"},
		"changed":   {update(t, signed, revision{objs: map[int]string{4: newContent}}), vUnknown},
	} {
		doc := mustOpen(t, c.file)
		rep, err := sign.Verify(doc, sign.WithTrustAnchors(p.root), sign.WithChangeAnalysis(false))
		if err != nil {
			t.Fatal(err)
		}
		v := rep.Signatures[0]
		if v.Coverage.String() != c.want || v.IsValid != (c.want == "whole_document") {
			t.Errorf("%s: coverage %v, valid %v", name, v.Coverage, v.IsValid)
		}
		if said := strings.Contains(strings.Join(v.Warnings, "\n"), "change analysis is switched off"); said != (c.want == vUnknown) {
			t.Errorf("%s: warnings %q", name, v.Warnings)
		}
	}
}

// TestSignatureNoLongerListed: a later catalog written in place lists no
// signature, which must not read as a file that was never signed.
func TestSignatureNoLongerListed(t *testing.T) {
	p := newLaterPKI(t)
	signed := p.sign(t, buildBase(baseObjects(), nil), 0)
	final := update(t, signed, revision{trailer: map[string]string{"Root": "<</Type/Catalog/Pages 2 0 R/AcroForm<</Fields[]>>>>"}})
	rep, err := sign.Verify(mustOpen(t, final), sign.WithTrustAnchors(p.root))
	if err != nil {
		t.Fatal(err)
	}
	if rep.AllValid() || len(rep.Signatures) == 0 && !strings.Contains(strings.Join(rep.Notes, "\n"), "earlier revision holds a signature") {
		t.Errorf("signatures %d, notes %q", len(rep.Signatures), rep.Notes)
	}
}

func newSelfSigned(tb testing.TB) *sign.Credential {
	tb.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		tb.Fatal(err)
	}
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(7), Subject: pkix.Name{CommonName: "Self"},
		NotBefore: laterEpoch.AddDate(-1, 0, 0), NotAfter: laterEpoch.AddDate(1, 0, 0), KeyUsage: x509.KeyUsageDigitalSignature}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		tb.Fatal(err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		tb.Fatal(err)
	}
	cred, err := sign.NewCredential(cert, key)
	if err != nil {
		tb.Fatal(err)
	}
	return cred
}

// regenerate appends an update that writes objects under the given generation,
// or with free set, drops them from the file under that generation.
func regenerate(t *testing.T, prev []byte, gen int, free bool, objs, plain map[int]string) []byte {
	t.Helper()
	trailer := trailerFor(t, prev, revision{objs: objs})
	b := bytes.NewBuffer(append(bytes.Clone(prev), '\n'))
	rows := map[int]string{}
	for _, n := range sortedKeys(objs) {
		if free {
			rows[n] = fmt.Sprintf("0000000000 %05d f \n", gen)
			continue
		}
		rows[n] = fmt.Sprintf("%010d %05d n \n", b.Len(), gen)
		fmt.Fprintf(b, "%d %d obj\n%s\nendobj\n", n, gen, objs[n])
	}
	for n, off := range writeObjects(b, plain) {
		rows[n] = fmt.Sprintf("%010d 00000 n \n", off)
	}
	start := b.Len()
	b.WriteString("xref\n")
	for _, n := range sortedKeys(rows) {
		fmt.Fprintf(b, "%d 1\n%s", n, rows[n])
	}
	fmt.Fprintf(b, "trailer\n%s\nstartxref\n%d\n%%%%EOF\n", trailer, start)
	return b.Bytes()
}

// TestNewGeneration: a signed object rewritten under another generation number
// while references keep the old one, which readers resolve in different ways.
func TestNewGeneration(t *testing.T) {
	p := newLaterPKI(t)
	t.Run("link reused", func(t *testing.T) {
		// A link that shows nothing may go at level 3, but not come back renumbered.
		objects := baseObjects()
		objects[10] = markup("Link", "/Rect[0 0 9 9]/Border[0 0 0]")
		signed := p.sign(t, buildBase(objects, nil), 3)
		freed := regenerate(t, signed, 1, true, map[int]string{10: ""}, nil)
		p.want(t, "generation-link", 3, regenerate(t, freed, 1, false, map[int]string{10: objects[10]}, nil), vUnknown)
	})
	objects := baseObjects()
	objects[1] = "<</Type/Catalog/Pages 2 0 R/Metadata 40 0 R>>"
	objects[40] = stream("/Type/Metadata/Subtype/XML", "<a/>")
	for _, level := range []int{0, 1, 3} {
		signed := p.sign(t, buildBase(objects, nil), level)
		page := pageWith("[10 0 R " + widgetRef(t, signed) + "]")
		meta := map[int]string{40: stream("/Type/Metadata/Subtype/XML", "<b/>")}
		for name, o := range map[string]struct {
			num           int
			same, changed string
		}{
			"content": {4, objects[4], newContent},
			"font":    {6, fontObj, otherFontObj},
			"page":    {3, page, strings.Replace(page, "200 200", "200 100", 1)},
			"info":    {7, infoObj, "<</Title(Paid)>>"},
			"note":    {10, annotObj, strings.Replace(annotObj, "note", "paid", 1)},
		} {
			freed := regenerate(t, signed, 1, true, map[int]string{o.num: ""}, nil)
			for kind, file := range map[string][]byte{
				"same":           regenerate(t, signed, 1, false, map[int]string{o.num: o.same}, nil),
				"changed":        regenerate(t, signed, 1, false, map[int]string{o.num: o.changed}, nil),
				"reused":         regenerate(t, freed, 1, false, map[int]string{o.num: o.same}, nil),
				"reused-changed": regenerate(t, freed, 1, false, map[int]string{o.num: o.changed}, nil),
				"with-metadata":  regenerate(t, signed, 1, false, map[int]string{o.num: o.same}, meta),
				"freed":          freed,
			} {
				full := fmt.Sprintf("generation-%s-%s-%d", name, kind, level)
				keepFile(full, level, file)
				v := p.verify(t, file)
				if v.IsValid || v.Coverage == sign.CoverageAllowedChanges || v.Coverage == sign.CoverageWholeDocument {
					t.Errorf("%s: coverage %v, valid %v, changes %+v", full, v.Coverage, v.IsValid, v.Changes)
				}
			}
		}
	}
}

// TestRepeatedBytes: an object or a dictionary entry written twice in the very
// same bytes reads alike for everyone; in other bytes it does not.
func TestRepeatedBytes(t *testing.T) {
	p := newLaterPKI(t)
	signed := p.sign(t, buildBase(baseObjects(), nil), 0)
	twice := func(first, second string) []byte {
		trailer := trailerFor(t, signed, revision{})
		b := bytes.NewBuffer(append(bytes.Clone(signed), ("\n" + first)...))
		off := b.Len()
		b.WriteString(second)
		start := writeTable(b, map[int]int{7: off}, nil)
		fmt.Fprintf(b, "trailer\n%s\nstartxref\n%d\n%%%%EOF\n", trailer, start)
		return b.Bytes()
	}
	copyOf := func(title string) string { return "7 0 obj\n<</Title(" + title + ")>>\nendobj\n" }
	info := func(body string) []byte { return update(t, signed, revision{objs: map[int]string{7: body}}) }
	for _, c := range []struct {
		name string
		file []byte
		want string
	}{
		{"same-copy", twice(copyOf("Paid"), copyOf("Paid")), vAllowed},
		{"other-copy", twice(copyOf("Owed"), copyOf("Paid")), vUnknown},
		{"other-spacing", twice("7 0 obj\n<</Title (Paid)>>\nendobj\n", copyOf("Paid")), vUnknown},
		{"same-entry", info("<</Title(Paid)/Title(Paid)/K[1 0 R]/K[1 0 R]/N null/N null>>"), vAllowed},
		{"other-value", info("<</Title(Paid)/Title(Owed)>>"), vUnknown},
		{"other-bytes", info("<</Title(Paid)/Title <50616964>>>"), vUnknown},
		{"nested", info("<</A<</K[1]/K[2]>>>>"), vUnknown},
	} {
		t.Run(c.name, func(t *testing.T) { p.want(t, "repeated-"+c.name, 0, c.file, c.want) })
	}
}

// TestPadding: once anything follows the signed bytes, the last startxref must
// be where readers look for it.
func TestPadding(t *testing.T) {
	p := newLaterPKI(t)
	signed := p.sign(t, buildBase(baseObjects(), nil), 0)
	pad := func(b string, n int) []byte { return append(bytes.Clone(signed), strings.Repeat(b, n)...) }
	for _, c := range []struct {
		name, want string
		file       []byte
	}{
		{"none", "whole_document", signed},
		{"blanks-near", "whole_document", pad(" ", 900)},
		{"blanks", vUnknown, pad(" ", 5000)},
		{"nul", vUnknown, pad("\x00", 5000)},
		{"blanks-after-update", vUnknown, append(update(t, signed, revision{objs: map[int]string{7: "<</Title(Paid)>>"}}), strings.Repeat(" ", 2000)...)},
	} {
		t.Run(c.name, func(t *testing.T) {
			keepFile("padding-"+c.name, 0, c.file)
			for _, analyze := range []bool{true, false} {
				rep, err := sign.Verify(mustOpen(t, c.file), sign.WithTrustAnchors(p.root), sign.WithValidationTime(laterEpoch.AddDate(0, 0, 1)), sign.WithChangeAnalysis(analyze))
				if err != nil {
					t.Fatal(err)
				}
				v := rep.Signatures[0]
				want := c.want
				if !analyze && c.name == "blanks-after-update" {
					want = vUnknown
				}
				if v.Coverage.String() != want || v.IsValid != (want == "whole_document") {
					t.Errorf("analysis %v: coverage %v, valid %v, warnings %q", analyze, v.Coverage, v.IsValid, v.Warnings)
				}
			}
		})
	}
}

// TestReferenceGeneration: a reference whose generation is not its target's is
// followed by some readers and taken for null by others.
func TestReferenceGeneration(t *testing.T) {
	p := newLaterPKI(t)
	signed := p.sign(t, buildBase(baseObjects(), nil), 0)
	empty := "<</Type/Annot/Subtype/Widget/FT/Tx/T(X)/F 4/Rect[0 0 0 0]>>"
	up := appended(t, signed, false, map[int]string{added: empty})
	p.want(t, "reference-right", 0, update(t, signed, up), vAllowed)
	up.objs[3] = strings.Replace(up.objs[3], "100 0 R", "100 1 R", 1)
	p.want(t, "reference-wrong", 0, update(t, signed, up), vUnknown)
	p.want(t, "reference-in-metadata", 0, update(t, signed, revision{objs: map[int]string{7: "<</Title(Paid)/K 6 1 R>>"}}), vUnknown)
}
