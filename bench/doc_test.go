package bench

import (
	"bytes"
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"fmt"
	"io"
	"math/big"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	dpdf "github.com/digitorus/pdf"
	pdfsign "github.com/digitorus/pdfsign/sign"
	pdfverify "github.com/digitorus/pdfsign/verify"
	"github.com/pdfcpu/pdfcpu/pkg/api"

	"recursiveai.org/go/onepdf"
	"recursiveai.org/go/onepdf/fonts"
	"recursiveai.org/go/onepdf/pdfa"
	"recursiveai.org/go/onepdf/sign"
	"recursiveai.org/go/onepdf/text"
)

// ---- forms: fill and flatten ----

const formFields = 100

func formValues() map[string]any {
	m := make(map[string]any, formFields)
	for i := 0; i < formFields; i++ {
		m[fmt.Sprintf("f%d", i)] = fmt.Sprintf("value %d", i)
	}
	return m
}

// checkFormValues reads out back with onepdf and compares every field.
func checkFormValues(b *testing.B, out []byte) {
	b.Helper()
	d, err := onepdf.OpenBytes(out)
	must(b, err)
	form := d.Form()
	if form == nil {
		b.Fatal("output has no form")
	}
	for i := 0; i < formFields; i++ {
		f := form.Find(fmt.Sprintf("f%d", i))
		if f == nil {
			b.Fatalf("field f%d missing", i)
		}
		if v, _ := f.Value(); v != fmt.Sprintf("value %d", i) {
			b.Fatalf("field f%d is %q", i, v)
		}
	}
}

func BenchmarkFormFill(b *testing.B) {
	data := input(b, "form.pdf")
	b.Run("100fields/onepdf", func(b *testing.B) {
		fill := func(w io.Writer) error {
			d, err := onepdf.OpenBytes(data, onepdf.WithEditing())
			if err != nil {
				return err
			}
			if err := d.Form().Fill(formValues()); err != nil {
				return err
			}
			return d.Save(w, onepdf.WithDocumentID(fixedID))
		}
		var buf bytes.Buffer
		must(b, fill(&buf))
		checkFormValues(b, buf.Bytes())
		b.ReportAllocs()
		for b.Loop() {
			if err := fill(&discard{}); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("100fields/pdfcpu", func(b *testing.B) {
		// pdfcpu fills from its own JSON form description: export it once,
		// set every text field's value, and feed it back.
		var ex bytes.Buffer
		if err := api.ExportFormJSON(ctx(), rd(data), &ex, "form.pdf", pdfcpuConf()); err != nil {
			na(b, "pdfcpu cannot export the form: "+err.Error())
		}
		var doc map[string]any
		must(b, json.Unmarshal(ex.Bytes(), &doc))
		set := 0
		for _, g := range doc["forms"].([]any) {
			for _, f := range g.(map[string]any)["textfield"].([]any) {
				fm := f.(map[string]any)
				fm["value"] = strings.Replace(fm["name"].(string), "f", "value ", 1)
				set++
			}
		}
		if set != formFields {
			b.Fatalf("exported %d fields", set)
		}
		js, err := json.Marshal(doc)
		must(b, err)
		fill := func(w io.Writer) error { return api.FillForm(ctx(), rd(data), bytes.NewReader(js), w, pdfcpuConf()) }
		var buf bytes.Buffer
		if err := fill(&buf); err != nil {
			na(b, "pdfcpu fill fails: "+err.Error())
		}
		checkFormValues(b, buf.Bytes())
		b.ReportAllocs()
		for b.Loop() {
			if err := fill(&discard{}); err != nil {
				b.Fatal(err)
			}
		}
	})
}

func BenchmarkFormFlatten(b *testing.B) {
	data := input(b, "form.pdf")
	b.Run("100fields/onepdf", func(b *testing.B) {
		flat := func(w io.Writer) error {
			d, err := onepdf.OpenBytes(data, onepdf.WithEditing())
			if err != nil {
				return err
			}
			if err := d.Form().Fill(formValues()); err != nil {
				return err
			}
			if _, err := d.Flatten(); err != nil {
				return err
			}
			return d.Save(w, onepdf.WithDocumentID(fixedID))
		}
		var buf bytes.Buffer
		must(b, flat(&buf))
		d, err := onepdf.OpenBytes(buf.Bytes())
		must(b, err)
		if f := d.Form(); f != nil && len(f.Fields()) != 0 {
			b.Fatalf("%d fields left after flatten", len(f.Fields()))
		}
		pages, err := text.Extract(d)
		must(b, err)
		if !strings.Contains(pages[0].Text(), "value 99") {
			b.Fatal("flattened text missing from the page")
		}
		b.ReportAllocs()
		for b.Loop() {
			if err := flat(&discard{}); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("100fields/pdfcpu", func(b *testing.B) {
		na(b, "pdfcpu has no flatten; LockFormFields only marks fields read-only")
	})
}

// ---- sign and verify ----

type pki struct {
	cert *x509.Certificate
	key  *rsa.PrivateKey
}

func newPKI(tb testing.TB) pki {
	tb.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		tb.Fatal(err)
	}
	tpl := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "Bench Signer", Organization: []string{"Bench"}},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(24 * time.Hour),
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageContentCommitment,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageEmailProtection},
		BasicConstraintsValid: true,
		IsCA:                  true,
	}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &key.PublicKey, key)
	if err != nil {
		tb.Fatal(err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		tb.Fatal(err)
	}
	return pki{cert, key}
}

func (p pki) onepdfSign(data []byte, w io.Writer) error {
	d, err := onepdf.OpenBytes(data, onepdf.WithEditing())
	if err != nil {
		return err
	}
	cred, err := sign.NewCredential(p.cert, p.key)
	if err != nil {
		return err
	}
	_, err = sign.Sign(d, w, cred, sign.WithReason("benchmark"))
	return err
}

func (p pki) pdfsignSign(data []byte, w io.Writer) error {
	r, err := dpdf.NewReader(rd(data), int64(len(data)))
	if err != nil {
		return err
	}
	return pdfsign.Sign(rd(data), w, r, int64(len(data)), pdfsign.SignData{
		Signature: pdfsign.SignDataSignature{
			Info:     pdfsign.SignDataSignatureInfo{Name: "Bench Signer", Reason: "benchmark", Date: time.Now()},
			CertType: pdfsign.ApprovalSignature,
		},
		DigestAlgorithm: crypto.SHA256,
		Signer:          p.key,
		Certificate:     p.cert,
	})
}

func BenchmarkSign(b *testing.B) {
	data := input(b, "text300.pdf")
	p := newPKI(b)
	b.Run("text300/onepdf", func(b *testing.B) {
		var buf bytes.Buffer
		must(b, p.onepdfSign(data, &buf))
		d, err := onepdf.OpenBytes(buf.Bytes())
		must(b, err)
		rep := verifySigned(d, p.cert)
		if !rep.AllValid() || d.PageCount() != 300 {
			b.Fatalf("signed output does not verify: %s", rep.Summary())
		}
		b.ReportAllocs()
		for b.Loop() {
			if err := p.onepdfSign(data, &discard{}); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("text300/pdfsign", func(b *testing.B) {
		var buf bytes.Buffer
		if err := p.pdfsignSign(data, &buf); err != nil {
			na(b, "pdfsign cannot sign: "+err.Error())
		}
		// The signature of the competitor must be one onepdf accepts.
		d, err := onepdf.OpenBytes(buf.Bytes())
		must(b, err)
		if rep := verifySigned(d, p.cert); !rep.HasSignatures() || d.PageCount() != 300 {
			b.Fatalf("pdfsign output has no signature onepdf can read: %s", rep.Summary())
		}
		b.ReportAllocs()
		for b.Loop() {
			if err := p.pdfsignSign(data, &discard{}); err != nil {
				b.Fatal(err)
			}
		}
	})
}

func BenchmarkVerify(b *testing.B) {
	data := input(b, "text300.pdf")
	p := newPKI(b)
	var signed, signed2 bytes.Buffer
	if err := p.onepdfSign(data, &signed); err != nil {
		b.Fatal(err)
	}
	b.Run("text300/onepdf", func(b *testing.B) {
		d, err := onepdf.OpenBytes(signed.Bytes())
		must(b, err)
		if rep := verifySigned(d, p.cert); !rep.AllValid() {
			b.Fatalf("not valid: %s", rep.Summary())
		}
		b.ReportAllocs()
		for b.Loop() {
			d, err := onepdf.OpenBytes(signed.Bytes())
			if err != nil {
				b.Fatal(err)
			}
			if !verifySigned(d, p.cert).AllValid() {
				b.Fatal("not valid")
			}
		}
	})
	b.Run("text300/pdfsign", func(b *testing.B) {
		if err := p.pdfsignSign(data, &signed2); err != nil {
			na(b, "pdfsign cannot sign: "+err.Error())
		}
		// pdfsign verifies from an open file, so the signed bytes go to disk once.
		path := filepath.Join(b.TempDir(), "signed.pdf")
		must(b, os.WriteFile(path, signed.Bytes(), 0o644))
		verify := func() error {
			f, err := os.Open(path)
			if err != nil {
				return err
			}
			defer f.Close()
			resp, err := pdfverify.VerifyFile(f)
			if err != nil {
				return err
			}
			if len(resp.Signers) != 1 || !resp.Signers[0].ValidSignature {
				return fmt.Errorf("pdfsign: %d signers, first valid=%v", len(resp.Signers), len(resp.Signers) > 0 && resp.Signers[0].ValidSignature)
			}
			return nil
		}
		if err := verify(); err != nil {
			na(b, "pdfsign does not verify onepdf's signature: "+err.Error())
		}
		b.ReportAllocs()
		for b.Loop() {
			if err := verify(); err != nil {
				b.Fatal(err)
			}
		}
	})
}

// ---- PDF/A conversion ----

func BenchmarkConvertPDFA(b *testing.B) {
	data := input(b, "small.pdf")
	b.Run("small/onepdf", func(b *testing.B) {
		conv := func(w io.Writer) error {
			_, err := pdfa.Convert(context.Background(), w, bytes.NewReader(data), int64(len(data)), pdfa.WithDocumentID(fixedID), pdfa.WithFontProvider(fonts.Provider()))
			return err
		}
		var buf bytes.Buffer
		must(b, conv(&buf))
		checkPages(b, buf.Bytes(), 1)
		if !bytes.Contains(buf.Bytes(), []byte("pdfaid")) {
			b.Fatal("output has no PDF/A identification")
		}
		b.ReportAllocs()
		for b.Loop() {
			if err := conv(&discard{}); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("small/none", func(b *testing.B) {
		na(b, "no pure-Go library converts to PDF/A; the floor is the C# library")
	})
}

// verifySigned verifies d against one trusted root; an error is a failed run.
func verifySigned(d *onepdf.Document, root *x509.Certificate) *sign.Report {
	rep, err := sign.Verify(d, sign.WithTrustAnchors(root))
	if err != nil {
		panic(err)
	}
	return rep
}
