package sign

// A value set on a field is also the value of every field below it that has
// none of its own, so it may be set only if each of those may be filled in.

import (
	"bytes"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"
	"testing"
)

// parentPDF is a signed one-page file with the field "order" above the widget
// "total". widget, sigField and sigDict are more entries of the signed
// widget, the signature field and the signature.
func (p *testPKI) parentPDF(tb testing.TB, widget, sigField, sigDict string) []byte {
	tb.Helper()
	return p.formPDF(tb, sigField, sigDict, map[int]string{
		9: "<</Type/Annot/Subtype/Widget/Parent 8 0 R/Rect[10 10 90 30]/P 3 0 R" + widget + ">>",
	})
}

// formPDF is a signed one-page file with a signature field, object 5, the
// field 8 and its widget 9. set replaces or adds objects.
func (p *testPKI) formPDF(tb testing.TB, sigField, sigDict string, set map[int]string) []byte {
	tb.Helper()
	w := newPDFWriter()
	objs := map[int]string{
		1: "<</Type/Catalog/Pages 2 0 R/AcroForm 4 0 R>>",
		2: "<</Type/Pages/Kids[3 0 R]/Count 1>>",
		3: "<</Type/Page/Parent 2 0 R/MediaBox[0 0 100 100]/Annots[5 0 R 9 0 R]/Contents 7 0 R>>",
		4: "<</Fields[5 0 R 8 0 R]/SigFlags 3>>",
		5: "<</Type/Annot/Subtype/Widget/FT/Sig/T(Sig1)/Rect[0 0 0 0]/P 3 0 R/V 6 0 R" + sigField + ">>",
		6: fmt.Sprintf("<</Type/Sig/Filter/Adobe.PPKLite/SubFilter/adbe.pkcs7.detached%s/ByteRange[0 0000000000 0000000000 0000000000]/Contents<%s>>>",
			sigDict, strings.Repeat("0", 2*sigReserve)),
		7: "<</Length 0>>\nstream\n\nendstream",
		8: "<</T(order)/FT/Tx/Kids[9 0 R]>>",
	}
	maps.Copy(objs, set)
	size := 0
	for _, n := range slices.Sorted(maps.Keys(objs)) {
		w.obj(n, objs[n])
		size = n + 1
	}
	w.finish(fmt.Sprintf("/Size %d/Root 1 0 R", size), true)
	b := w.buf.Bytes()
	lt := bytes.Index(b, []byte("/Contents<")) + len("/Contents")
	gt := lt + 1 + 2*sigReserve
	copy(b[bytes.Index(b, []byte("[0 0000000000")):], fmt.Sprintf("[0 %010d %010d %010d]", lt, gt+1, len(b)-gt-1))
	cmsDER := p.buildCMS(tb, append(append([]byte{}, b[:lt]...), b[gt+1:]...), nil)
	copy(b[lt+1:], fmt.Sprintf("%X", cmsDER))
	return b
}

func TestValueInheritedFromParent(t *testing.T) {
	p := newTestPKI(t, false)
	const total = "/T(total)"
	mdp := func(action string) string {
		return "/Reference[<</Type/SigRef/TransformMethod/FieldMDP/TransformParams<</Type/TransformParams/V/1.2/Action/" + action + ">>/Data 1 0 R>>]"
	}
	for _, c := range []struct {
		name, widget, sigField, sigDict string
		allowed                         bool
	}{
		{name: "free", widget: total, allowed: true},
		{name: "widget without a name", allowed: true},
		{name: "read-only child", widget: total + "/Ff 1"},
		{name: "read-only widget without a name", widget: "/Ff 1"},
		{name: "locked child", widget: total, sigField: "/Lock<</Action/Include/Fields[(order.total)]>>"},
		{name: "all but others locked", widget: total, sigField: "/Lock<</Action/Exclude/Fields[(order.other)]>>"},
		{name: "locked child by transform", widget: total, sigDict: mdp("Include/Fields[(order.total)]")},
		{name: "another field locked", widget: total, sigDict: mdp("Include/Fields[(other)]"), allowed: true},
		{name: "button below", widget: total + "/FT/Btn"},
		{name: "read-only child with its own value", widget: total + "/Ff 1/V(1)"},
	} {
		t.Run(c.name, func(t *testing.T) {
			signed := p.parentPDF(t, c.widget, c.sigField, c.sigDict)
			final := appendUpdate(signed, map[int]string{8: "<</T(order)/FT/Tx/Kids[9 0 R]/V(999)>>"}, 10, "1 0 R")
			if dir := os.Getenv("KEEP_DIR"); dir != "" {
				name := dir + "/" + strings.ReplaceAll(c.name, " ", "-")
				os.WriteFile(name+".pdf", final, 0o644)
				os.WriteFile(name+".der", p.root.Raw, 0o644)
			}
			v := verifyAll(openPDF(t, final), p.opts()...).Signatures[0]
			want := CoverageDisallowedChanges
			if c.allowed {
				want = CoverageAllowedChanges
			}
			if v.Coverage != want || v.IsValid != c.allowed {
				t.Errorf("coverage %v, valid %v; want %v: %+v %q", v.Coverage, v.IsValid, want, v.Changes, v.Warnings)
			}
		})
	}
}

// The value of a signature field is a dictionary; anything else is not known to
// show nothing.
func TestSignatureFieldGivenAnotherValue(t *testing.T) {
	p := newTestPKI(t, false)
	w := newPDFWriter()
	signed := p.signedPDF(t, signOpts{})
	for _, c := range []struct{ name, value string }{{"string", "(Pay 999)"}, {"name", "/Pay999"}, {"number", "999"}} {
		w.buf.Reset()
		w.buf.Write(signed)
		w.obj(4, "<</Fields[5 0 R 8 0 R]/SigFlags 3>>")
		w.obj(8, "<</FT/Sig/T(Sig2)>>")
		prev := bytes.LastIndex(signed, []byte("startxref\n"))
		var at int
		fmt.Sscanf(string(signed[prev+len("startxref\n"):]), "%d", &at)
		w.finish(fmt.Sprintf("/Size 9/Root 1 0 R/Prev %d", at), false)
		empty := bytes.Clone(w.buf.Bytes())
		final := appendUpdate(empty, map[int]string{8: "<</FT/Sig/T(Sig2)/V " + c.value + ">>"}, 9, "1 0 R")
		if v := verifyAll(openPDF(t, final), p.opts()...).Signatures[0]; v.IsValid || v.Coverage != CoverageUncheckedContent {
			t.Errorf("%s: coverage %v, valid %v: %+v", c.name, v.Coverage, v.IsValid, v.Changes)
		}
	}
}
