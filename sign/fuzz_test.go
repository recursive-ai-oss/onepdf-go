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
	// Later revisions that replace page content and add an annotation.
	f.Add(appendUpdate(good, map[int]string{7: "<</Type/XRef/Length 3>>\nstream\nq Q\nendstream"}, 8, "1 0 R"))
	f.Add(appendUpdate(appendUpdate(good, map[int]string{3: "<</Type/Page/Parent 2 0 R/MediaBox[0 0 100 100]/Annots[5 0 R 8 0 R]/Contents 7 0 R/Resources<<>>>>", 8: "<</Subtype/Highlight/AP<</N 7 0 R>>>>"}, 9, "1 0 R"), map[int]string{8: "null"}, 9, "1 0 R"))
	f.Add(bytes.Replace(good, []byte("/ByteRange[0 "), []byte("/ByteRange[1 "), 1))
	f.Add(bytes.Replace(good, []byte("/Contents<"), []byte("/Contents ("), 1))
	f.Fuzz(func(t *testing.T, b []byte) {
		doc, err := onepdf.OpenBytes(b)
		if err != nil {
			return
		}
		opts := []VerifyOption{WithTrustAnchors(p.root), WithValidationTime(testEpoch)}
		r1 := verifyAll(doc, opts...)
		r2 := verifyAll(doc, opts...)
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
			for _, c := range v.Changes {
				if !c.Allowed && (v.Coverage == CoverageAllowedChanges || v.Coverage == CoverageWholeDocument || v.IsValid) {
					t.Fatal("a refused change did not refuse the signature")
				}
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

// FuzzFill checks that filling a hole in a hostile file never panics, writes nothing when it
// refuses, and writes only inside the hole when it succeeds.
func FuzzFill(f *testing.F) {
	holeFile := []byte("abc<0000000000>def")
	f.Add(holeFile, int64(3), int64(15), []byte{0x30, 0x03, 0x02, 0x01, 0x05})
	f.Add(holeFile, int64(3), int64(15), make([]byte, 6))
	f.Add(holeFile, int64(-1), int64(1<<62), []byte{})
	f.Add([]byte("<>"), int64(0), int64(2), []byte{1})
	f.Fuzz(func(t *testing.T, file []byte, start, end int64, cmsDER []byte) {
		mem := &memFile{b: append([]byte(nil), file...)}
		err := FillHole(mem, int64(len(file)), start, end, cmsDER)
		if err != nil {
			if !bytes.Equal(mem.b, file) {
				t.Fatal("a refused fill wrote bytes")
			}
			return
		}
		for i := range file {
			if (int64(i) <= start || int64(i) >= end-1) && file[i] != mem.b[i] {
				t.Fatalf("byte %d outside the hole changed", i)
			}
		}
	})
}

// FuzzSign checks that signing a hostile document refuses cleanly or produces a signature that verifies.
func FuzzSign(f *testing.F) {
	p := newTestPKI(f, false)
	cred, err := NewCredential(p.leaf, p.key, p.root)
	if err != nil {
		f.Fatal(err)
	}
	f.Add(signBase())
	f.Add(signBaseForm())
	f.Add(p.signedPDF(f, signOpts{}))
	f.Fuzz(func(t *testing.T, b []byte) {
		doc, err := onepdf.OpenBytes(b, onepdf.WithEditing())
		if err != nil {
			return
		}
		var out bytes.Buffer
		res, err := Sign(doc, &out, cred, WithSigningTime(testEpoch), WithRect(onepdf.Rect{X1: 50, Y1: 20}))
		if err != nil {
			if out.Len() != 0 {
				t.Fatal("a refused signature wrote bytes")
			}
			return
		}
		if !bytes.HasPrefix(out.Bytes(), b) {
			t.Fatal("the original bytes are not a prefix")
		}
		signed, err := onepdf.OpenBytes(out.Bytes())
		if err != nil {
			return
		}
		for _, v := range verifyAll(signed, p.opts()...).Signatures {
			// Signatures that were already in the file may be broken; the new one must hold wherever its range reads.
			if v.Signature.FieldName() == res.FieldName && v.ByteRange == ByteRangeValid && v.Integrity == CheckInvalid {
				t.Fatal("a fresh signature fails its integrity check")
			}
		}
	})
}
