package sign

import (
	"bytes"
	"fmt"
	"strings"
	"testing"

	"recursiveai.org/go/onepdf"
)

// spelledForm is a one-page form with an empty text field. extra goes into the
// catalog, the page and the field, the objects a fill or a signature rewrites.
func spelledForm(extra string) []byte {
	objs := []string{
		"<</Type/Catalog/Pages 2 0 R/AcroForm<</Fields[5 0 R]/DA(/Helv 12 Tf 0 g)/DR<</Font<</Helv 4 0 R>>>>>>" + extra + ">>",
		"<</Type/Pages/Kids[3 0 R]/Count 1>>",
		"<</Type/Page/Parent 2 0 R/MediaBox[0 .0 612.00 +792]/Annots[005 0 R]" + extra + ">>",
		"<</Type/Font/Subtype/Type1/BaseFont/Helvetica/Encoding/WinAnsiEncoding>>",
		"<</Type/Annot/Subtype/Widget/FT/Tx/T<6E616D65>/Rect[010 60. 150.00 80]/F 4/P 3 0 R/DA(/Helv 12 Tf 0 g)" + extra + ">>",
	}
	var b bytes.Buffer
	b.WriteString("%PDF-1.7\n")
	offs := make([]int, len(objs))
	for i, o := range objs {
		offs[i] = b.Len()
		fmt.Fprintf(&b, "%d 0 obj\n%s\nendobj\n", i+1, o)
	}
	at := b.Len()
	fmt.Fprintf(&b, "xref\n0 %d\n0000000000 65535 f \n", len(objs)+1)
	for _, o := range offs {
		fmt.Fprintf(&b, "%010d 00000 n \n", o)
	}
	fmt.Fprintf(&b, "trailer\n<</Size %d/Root 1 0 R/ID[<aBcD> <Ef01>]>>\nstartxref\n%d\n%%%%EOF\n", len(objs)+1, at)
	return b.Bytes()
}

// lastObject is the body of the newest copy of object num.
func lastObject(t *testing.T, file []byte, num int) string {
	t.Helper()
	s := string(file)
	head := fmt.Sprintf("\n%d 0 obj\n", num)
	body := s[strings.LastIndex(s, head)+len(head):]
	return body[:strings.Index(body, "\nendobj")]
}

// TestSignatureStaysValidAfterFillAndSignature: filling a field or adding a
// signature writes objects again, and what it did not change in them is written
// as it was, so an earlier signature stays valid.
func TestSignatureStaysValidAfterFillAndSignature(t *testing.T) {
	p := newTestPKI(t, false)
	for name, extra := range map[string]string{
		"real":                 "/K 576.0",
		"real-two-zeros":       "/K 612.00",
		"real-no-zero":         "/K .11",
		"real-no-fraction":     "/K 5.",
		"plus":                 "/K +10",
		"leading-zeros":        "/K 007",
		"minus-zero":           "/K -0",
		"string":               "/K(plain)",
		"hex-mixed-case":       "/K<4aBf>",
		"hex-odd":              "/K<4a4>",
		"hex-spaces":           "/K<4a 4 b\n>",
		"escapes":              `/K(a\(b\051\101\\)`,
		"line-breaks":          "/K(a\r\nb\\\nc\rd)",
		"inner-brackets":       "/K(a(b)c)",
		"name-value":           "/K/A#42",
		"name-key":             "/A#42 1",
		"array":                "/K[576.0 .5 <aB> /A#42]",
		"null":                 "/K null",
		"null-nested":          "/K<</L null/M[<</N null>> null]>>",
		"null-escaped-key":     "/K#41 null",
		"reference-with-zeros": "/K 004 0 R",
	} {
		t.Run(name, func(t *testing.T) {
			signed, _ := signedBy(t, p, spelledForm(extra))
			mustValid(t, p, signed, 0)

			doc := openEdit(t, signed)
			if err := doc.Form().Find("name").SetValue("Ada Lovelace"); err != nil {
				t.Fatal(err)
			}
			var filled bytes.Buffer
			if err := doc.SaveIncremental(&filled); err != nil {
				t.Fatal(err)
			}
			mustValid(t, p, filled.Bytes(), 0)
			field := lastObject(t, filled.Bytes(), 5)
			for _, want := range []string{"/T <6E616D65>", "/Rect [010 60. 150.00 80]"} {
				if !strings.Contains(field, want) {
					t.Errorf("filled field lacks %q: %q", want, field)
				}
			}

			twice, _ := signedBy(t, p, signed)
			mustValid(t, p, twice, 0)
			mustValid(t, p, twice, 1)
			page := lastObject(t, twice, 3)
			for _, want := range []string{"/MediaBox [0 .0 612.00 +792]", "005 0 R"} {
				if !strings.Contains(page, want) {
					t.Errorf("page lacks %q: %q", want, page)
				}
			}
		})
	}
}

// A signature added to an unsigned file keeps its spelling too, so that the
// file differs only where the signature needs it to.
func TestSignKeepsSpelling(t *testing.T) {
	signed, _ := signedBy(t, newTestPKI(t, false), spelledForm("/K<4aBf>/L null"))
	for _, num := range []int{1, 3} {
		if body := lastObject(t, signed, num); !strings.Contains(body, "/K <4aBf>") || !strings.Contains(body, "/L null") {
			t.Errorf("object %d: %q", num, body)
		}
	}
	if tail := string(signed[bytes.LastIndex(signed, []byte("trailer")):]); !strings.Contains(tail, "<aBcD>") {
		t.Errorf("trailer: %q", tail)
	}
	if _, err := onepdf.OpenBytes(signed, onepdf.WithStrict()); err != nil {
		t.Error(err)
	}
}
