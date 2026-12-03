package sign

import (
	"bytes"
	"testing"

	"recursiveai.org/go/onepdf"
)

// FuzzVerify checks that verifying a hostile file neither panics nor hangs and
// that its results are deterministic and consistent.
func FuzzVerify(f *testing.F) {
	p := newTestPKI(f, false)
	good := p.signedPDF(f, signOpts{})
	f.Add(good)
	f.Add(appendUpdate(good, map[int]string{4: "<</Fields[5 0 R 8 0 R]/SigFlags 3>>", 8: "<</Type/Annot/Subtype/Widget/FT/Tx/T(N)/P 3 0 R>>"}, 9, "1 0 R"))
	f.Add(bytes.Replace(good, []byte("/ByteRange[0 "), []byte("/ByteRange[1 "), 1))
	f.Add(bytes.Replace(good, []byte("/Contents<"), []byte("/Contents ("), 1))
	f.Fuzz(func(t *testing.T, b []byte) {
		doc, err := onepdf.OpenBytes(b)
		if err != nil {
			return
		}
		opts := []Option{WithTrustAnchors(p.root), WithValidationTime(testEpoch)}
		r1 := Verify(doc, opts...)
		r2 := Verify(doc, opts...)
		if len(r1.Signatures) != len(r2.Signatures) {
			t.Fatal("signature count differs between runs")
		}
		for i, v := range r1.Signatures {
			w := r2.Signatures[i]
			if v.IsValid != w.IsValid || v.ByteRange != w.ByteRange || v.Coverage != w.Coverage || len(v.Changes) != len(w.Changes) {
				t.Fatal("verdict differs between runs")
			}
			if v.IsValid && (v.ByteRange != ByteRangeValid || v.Integrity != CheckValid || v.SignatureCheck != CheckValid) {
				t.Fatal("valid verdict with a failed check")
			}
			if sd, ok := v.Signature.OpenSignedData(); ok {
				br := v.Signature.ByteRange()
				if sd.Size() != br[1]+br[3] || br[2]+br[3] > int64(len(b)) {
					t.Fatal("signed data escapes the file")
				}
			}
		}
	})
}
