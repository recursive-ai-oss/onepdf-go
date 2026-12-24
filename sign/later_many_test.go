package sign

import (
	"bytes"
	"fmt"
	"testing"

	"recursiveai.org/go/onepdf"
)

// Looking at whether an earlier signature's field has a value does not read the
// signature dictionary again for every revision.
func TestManySignaturesWork(t *testing.T) {
	p := newTestPKI(t, false)
	w := newPDFWriter()
	w.obj(1, "<</Type/Catalog/Pages 2 0 R>>")
	w.obj(2, "<</Type/Pages/Kids[3 0 R]/Count 1>>")
	w.obj(3, "<</Type/Page/Parent 2 0 R/MediaBox[0 0 100 100]>>")
	w.finish("/Size 4/Root 1 0 R", true)
	file := w.buf.Bytes()
	const signatures, reserve = 30, 30000
	for i := range signatures {
		doc, err := onepdf.OpenBytes(file, onepdf.WithEditing())
		if err != nil {
			t.Fatal(err)
		}
		var out bytes.Buffer
		if _, err := Sign(doc, &out, p.credential(t), WithFieldName(fmt.Sprint("s", i)), WithSigningTime(testEpoch), WithContentsReserve(reserve)); err != nil {
			t.Fatal(i, err)
		}
		file = out.Bytes()
	}
	m := VerifyMeasured(openPDF(t, file), 0, p.opts()...)
	valid := 0
	for _, v := range m.Signatures {
		if v.IsValid {
			valid++
		}
	}
	t.Logf("spent %d, parsed %d, decoded %d", m.Spent, m.Parsed, m.Decoded)
	if valid != signatures {
		t.Errorf("%d of %d signatures valid", valid, signatures)
	}
	// Each signature dictionary holds twice the reserve in digits. Reading
	// every one in every revision parses some 80 million bytes.
	if m.Parsed > 60<<20 {
		t.Errorf("%d bytes parsed", m.Parsed)
	}
}
