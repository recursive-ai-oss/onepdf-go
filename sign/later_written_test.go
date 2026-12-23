package sign_test

import (
	"bytes"
	"fmt"
	"strings"
	"testing"

	"recursiveai.org/go/onepdf"
)

// TestWrittenAsBefore: a signed object that an update writes again is unchanged
// only if it is written as before, white space and the order of keys aside.
func TestWrittenAsBefore(t *testing.T) {
	p := newLaterPKI(t)
	objs := baseObjects()
	objs[6] = "<</Type/Font/Subtype/Type1/BaseFont/Helvetica/Widths[10 20.0]/Note(ab)/More<</A 1/B 2>>>>"
	objs[9] = "100"
	objs[1] = strings.Replace(objs[1], "<<", "<</Extra 6 0 R/Count 9 0 R", 1)
	signed := p.sign(t, buildBase(objs, nil), 0)
	font := func(old, new string) map[int]string {
		return map[int]string{6: strings.Replace(objs[6], old, new, 1)}
	}
	for _, c := range []struct {
		name string
		objs map[int]string
		want string
	}{
		{"as-before", font("", ""), vAllowed},
		{"other-white-space", font("/Widths[10 20.0]", "\r\n/Widths [ 10\n20.0 ] "), vAllowed},
		{"number", font("20.0", "20"), vDisallowed},
		{"number-with-sign", font("[10", "[+10"), vDisallowed},
		{"string", font("(ab)", "<6162>"), vDisallowed},
		{"name", font("/Helvetica", "/Helvetic#61"), vDisallowed},
		{"key-order", font("/Type/Font/Subtype/Type1", "/Subtype/Type1/Type/Font"), vAllowed},
		{"nested-key-order", font("/A 1/B 2", "/B 2/A 1"), vAllowed},
		{"array-order", font("[10 20.0]", "[20.0 10]"), vDisallowed},
		{"comment", font("/Note", "%x\n/Note"), vDisallowed},
		{"comment-after", map[int]string{6: objs[6] + " %x"}, vDisallowed},
		{"null-entry", font("/Note", "/Gone null/Note"), vDisallowed},
		{"scalar-object", map[int]string{9: "0100"}, vDisallowed},
		// A list that may gain entries keeps the ones it has as they were.
		{"page-reference", map[int]string{3: strings.Replace(pageWith("[10 0 R "+widgetRef(t, signed)+"]"), "/Contents 4 0 R", "/Contents 04 0 R", 1)}, vDisallowed},
		{"annots-item", map[int]string{3: pageWith("[010 0 R " + widgetRef(t, signed) + "]")}, vDisallowed},
		{"page-key-order", map[int]string{3: strings.Replace(pageWith("[10 0 R "+widgetRef(t, signed)+"]"), "<</Type/Page/Parent 2 0 R", "<</Parent 2 0 R/Type/Page", 1)}, vAllowed},
		{"page-comment", map[int]string{3: strings.Replace(pageWith("[10 0 R "+widgetRef(t, signed)+"]"), "/Parent", "%x\n/Parent", 1)}, vDisallowed},
		// The document information may change anyway.
		{"information", map[int]string{7: "<</Title <41> %x\n>>"}, vAllowed},
	} {
		t.Run(c.name, func(t *testing.T) {
			p.want(t, "written-"+c.name, 0, update(t, signed, revision{objs: c.objs}), c.want)
		})
	}
	// Moved into an object stream with the same tokens, or with others.
	for _, c := range []struct{ name, font, want string }{
		{"stream-as-before", objs[6], vAllowed},
		{"stream-other-number", strings.Replace(objs[6], "20.0", "20", 1), vDisallowed},
	} {
		t.Run(c.name, func(t *testing.T) {
			u := newAppendix(signed)
			u.objectStream(30, 0, map[int]string{6: c.font})
			p.want(t, "written-"+c.name, 0, u.stream(t, signed, 31, 0), c.want)
		})
	}
}

// TestWrittenEncrypted: in an encrypted file a string that an update enciphers
// again is unchanged, and another string is a change.
func TestWrittenEncrypted(t *testing.T) {
	p := newLaterPKI(t)
	objs := baseObjects()
	objs[6] = "<</Type/Font/Subtype/Type1/BaseFont/Helvetica/Note(ab)/Notes[(cd)<6566>]>>"
	objs[1] = strings.Replace(objs[1], "<<", "<</Extra 6 0 R", 1)
	doc, err := onepdf.OpenBytes(buildBase(objs, nil), onepdf.WithEditing())
	if err != nil {
		t.Fatal(err)
	}
	var enc bytes.Buffer
	if err := doc.Save(&enc, onepdf.WithEncryption(onepdf.CipherAES128, "", "owner")); err != nil {
		t.Fatal(err)
	}
	signed := p.sign(t, enc.Bytes(), 0)
	for _, c := range []struct{ name, note, want string }{
		{"enciphered-again", "ab", vAllowed},
		{"changed", "xy", vDisallowed},
	} {
		t.Run(c.name, func(t *testing.T) {
			doc, err := onepdf.OpenBytes(signed, onepdf.WithEditing())
			if err != nil {
				t.Fatal(err)
			}
			font := doc.Catalog().Dict("Extra")
			if err := font.Set("Note", onepdf.String(c.note)); err != nil {
				t.Fatal(err)
			}
			var out bytes.Buffer
			if err := doc.SaveIncremental(&out); err != nil {
				t.Fatal(err)
			}
			ref := doc.Catalog().Raw("Extra").(onepdf.Ref)
			if !bytes.Contains(out.Bytes()[len(signed):], fmt.Appendf(nil, "%d 0 obj", ref.Number)) {
				t.Fatal("the update does not write the object again")
			}
			p.want(t, "encrypted-"+c.name, 0, out.Bytes(), c.want)
		})
	}
}
