package onepdf

import (
	"bytes"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"
)

func uaOpen(t testing.TB, name string, edit bool) *Document {
	t.Helper()
	b, err := os.ReadFile("testdata/pdfua/" + name + ".pdf")
	if err != nil {
		t.Fatal(err)
	}
	var opts []Option
	if edit {
		opts = append(opts, WithEditing())
	}
	d, err := Open(bytes.NewReader(b), int64(len(b)), opts...)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func uaClauses(vs []UAViolation) string {
	var out []string
	for _, v := range vs {
		out = append(out, v.Clause)
	}
	return strings.Join(out, " ")
}

func TestCheckPDFUAConforming(t *testing.T) {
	for _, tc := range []struct {
		file string
		part PDFUAPart
	}{{"ok1", PDFUA1}, {"ok-rich", PDFUA1}, {"ok2", PDFUA2}, {"aes256", PDFUA1}} {
		if vs := uaOpen(t, tc.file, false).CheckPDFUA(tc.part); len(vs) != 0 {
			t.Errorf("%s: %v", tc.file, vs)
		}
	}
}

func TestCheckPDFUAFindings(t *testing.T) {
	for _, tc := range []struct {
		file   string
		part   PDFUAPart
		clause string
	}{
		{"untagged", PDFUA1, "7.1"},
		{"figure-no-alt", PDFUA1, "7.3"},
		{"headers-unscoped", PDFUA1, "7.5"},
		{"widget-no-tu", PDFUA1, "7.18.1"},
		{"font-not-embedded", PDFUA1, "7.21.4.1"},
		{"lang-missing", PDFUA1, "7.2"},
		{"rc4-no-access", PDFUA1, "7.16"},
		{"page-dest", PDFUA2, "8.8"},
		{"ok1", PDFUA2, "5"}, // a part 1 file asked for part 2
		{"notdef-invisible", PDFUA1, "7.21.8"},
	} {
		vs := uaOpen(t, tc.file, false).CheckPDFUA(tc.part)
		found := false
		for _, v := range vs {
			found = found || v.Clause == tc.clause || strings.HasPrefix(v.Clause, tc.clause+".")
		}
		if !found {
			t.Errorf("%s: want clause %s, got %s", tc.file, tc.clause, uaClauses(vs))
		}
	}
}

// Every finding is listed, with the object and the page it was found on.
func TestCheckPDFUAEveryFinding(t *testing.T) {
	vs := uaOpen(t, "every-finding", false).CheckPDFUA(PDFUA1)
	if got := uaClauses(vs); got != "7.2 7.3 7.4.2 7.21.4.1" && got != "7.2 7.21.4.1 7.3 7.4.2" && len(vs) != 4 {
		t.Fatalf("clauses %q", got)
	}
	for _, v := range vs {
		switch v.Clause {
		case "7.2":
			if v.Object != -1 || v.Page != -1 {
				t.Errorf("a finding about the catalog names %d, page %d", v.Object, v.Page)
			}
		case "7.3":
			if v.Object <= 0 {
				t.Errorf("a figure finding names no element: %+v", v)
			}
		}
	}
}

func TestPreparePDFUARepairs(t *testing.T) {
	d := uaOpen(t, "clerical", true)
	left, err := d.PreparePDFUA(PDFUAOptions{Language: "fr"})
	if err != nil || len(left) != 0 {
		t.Fatalf("left %v, err %v", left, err)
	}
	if d.Language() != "fr" || !d.IsTagged() {
		t.Errorf("language %q, tagged %v", d.Language(), d.IsTagged())
	}
	if x := d.XMP(); x == nil || x.PDFUAPart != 1 || x.Title != "Kit document" {
		t.Errorf("xmp %+v", x)
	}
	// Without an option the language stays a violation: it is never guessed.
	d = uaOpen(t, "lang-missing", true)
	left, _ = d.PreparePDFUA(PDFUAOptions{})
	if uaClauses(left) != "7.2" {
		t.Errorf("left %q", uaClauses(left))
	}
	if _, err := uaOpen(t, "clerical", false).PreparePDFUA(PDFUAOptions{}); !errors.Is(err, ErrNotEditable) {
		t.Errorf("read-only prepare: %v", err)
	}
}

func TestPreparePDFUALinkContentsAndScopes(t *testing.T) {
	d := uaOpen(t, "link-contents", true)
	if left, err := d.PreparePDFUA(PDFUAOptions{}); err != nil || len(left) != 0 {
		t.Fatalf("%v %v", left, err)
	}
	p, _ := d.Page(0)
	if c := p.Annotations()[0].Contents; c == "" {
		t.Error("the link has no /Contents after the repair")
	}
	d = uaOpen(t, "headers-row", true)
	if left, err := d.PreparePDFUA(PDFUAOptions{}); err != nil || len(left) != 0 {
		t.Fatalf("%v %v", left, err)
	}
}

func TestSaveWithPDFUA(t *testing.T) {
	var out bytes.Buffer
	d := uaOpen(t, "clerical", true)
	if err := d.Save(&out, WithPDFUA(PDFUAOptions{Language: "fr"})); err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(out.Bytes(), []byte("%PDF-1.")) {
		t.Errorf("header %q", out.Bytes()[:8])
	}
	back, err := Open(bytes.NewReader(out.Bytes()), int64(out.Len()))
	if err != nil {
		t.Fatal(err)
	}
	if vs := back.CheckPDFUA(PDFUA1); len(vs) != 0 {
		t.Errorf("the saved file fails its own check: %v", vs)
	}
	// The same bytes twice.
	var again bytes.Buffer
	d2 := uaOpen(t, "clerical", true)
	if err := d2.Save(&again, WithPDFUA(PDFUAOptions{Language: "fr"})); err != nil || !bytes.Equal(out.Bytes(), again.Bytes()) {
		t.Errorf("saving twice differs (%v)", err)
	}
}

func TestSaveWithPDFUARefusals(t *testing.T) {
	var out bytes.Buffer
	err := uaOpen(t, "every-finding", true).Save(&out, WithPDFUA(PDFUAOptions{}))
	var ue *PDFUAError
	if !errors.Is(err, ErrPDFUA) || !errors.As(err, &ue) || len(ue.Violations) != 4 || out.Len() != 0 {
		t.Fatalf("err %v, written %d", err, out.Len())
	}
	if err := uaOpen(t, "ok1", false).Save(&out, WithPDFUA(PDFUAOptions{})); !errors.Is(err, ErrNotEditable) {
		t.Errorf("read-only: %v", err)
	}
	if err := uaOpen(t, "ok1", true).SaveIncremental(&out, WithPDFUA(PDFUAOptions{})); !errors.Is(err, ErrArgument) {
		t.Errorf("incremental: %v", err)
	}
	// Encryption must keep the accessibility permission (ISO 14289-1 7.16).
	err = uaOpen(t, "ok1", true).Save(&out, WithPDFUA(PDFUAOptions{}), WithEncryption(CipherAES256, "", "o", EncryptPermissions(PermPrint)))
	if !errors.Is(err, ErrPDFUA) || !strings.Contains(err.Error(), "7.16") {
		t.Errorf("new encryption without the permission: %v", err)
	}
}

// ISO 14289-1 6.1 wants a %PDF-1.n header, so AES-256 is written as 1.7 with the Adobe extension entry.
func TestSavePDFUA1KeepsAES256AsVersion17(t *testing.T) {
	var out bytes.Buffer
	if err := uaOpen(t, "aes256", true).Save(&out, WithPDFUA(PDFUAOptions{})); err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(out.Bytes(), []byte("%PDF-1.7")) {
		t.Fatalf("header %q", out.Bytes()[:8])
	}
	back, err := Open(bytes.NewReader(out.Bytes()), int64(out.Len()))
	if err != nil {
		t.Fatal(err)
	}
	if lvl := back.Catalog().Dict("Extensions").Dict("ADBE").Int("ExtensionLevel", 0); lvl != 8 {
		t.Errorf("extension level %d", lvl)
	}
	out.Reset()
	d := uaOpen(t, "ok1", true)
	if err := d.Save(&out, WithPDFUA(PDFUAOptions{}), WithEncryption(CipherAES256, "", "o", EncryptPermissions(PermAccessibility))); err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(out.Bytes(), []byte("%PDF-1.7")) {
		t.Errorf("new AES-256: header %q", out.Bytes()[:8])
	}
}

// A part 2 preparation and save write PDF 2.0 with namespaces; the file reads as PDF 2.0 only after the save,
// so neither the preparation nor the save may count the old header as a violation.
func TestPDFUA2PrepareAndSave(t *testing.T) {
	d := uaOpen(t, "note", true)
	left, err := d.PreparePDFUA(PDFUAOptions{Part: PDFUA2})
	if err != nil || len(left) != 0 {
		t.Fatalf("left %v, err %v", left, err)
	}
	var out bytes.Buffer
	if err := d.Save(&out, WithPDFUA(PDFUAOptions{Part: PDFUA2})); err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(out.Bytes(), []byte("%PDF-2.0")) {
		t.Errorf("header %q", out.Bytes()[:8])
	}
	back, _ := Open(bytes.NewReader(out.Bytes()), int64(out.Len()))
	if vs := back.CheckPDFUA(PDFUA2); len(vs) != 0 {
		t.Errorf("the saved file fails its own check: %v", vs)
	}
	var types []string
	for _, c := range back.Structure().Children {
		for _, k := range c.Elem.Children {
			if k.Kind == StructElement {
				types = append(types, k.Elem.Type)
			}
		}
	}
	if !slices.Contains(types, "FENote") || slices.Contains(types, "Note") {
		t.Errorf("types %v", types)
	}
	if x := back.XMP(); x.PDFUAPart != 2 || x.PDFUARevision != 2024 {
		t.Errorf("xmp %+v", x)
	}
	// A TOCI gets its /Ref from the structure destination of its link.
	d = uaOpen(t, "toci", true)
	if left, err := d.PreparePDFUA(PDFUAOptions{Part: PDFUA2}); err != nil || len(left) != 0 {
		t.Errorf("toci: %v %v", left, err)
	}
	// A page destination cannot be repaired.
	if left, _ := uaOpen(t, "page-dest", true).PreparePDFUA(PDFUAOptions{Part: PDFUA2}); !strings.Contains(uaClauses(left), "8.8") {
		t.Errorf("page destination: %q", uaClauses(left))
	}
}

func TestPDFUARemovesInvisibleNotdefOnRequest(t *testing.T) {
	var out bytes.Buffer
	if err := uaOpen(t, "notdef-invisible", true).Save(&out, WithPDFUA(PDFUAOptions{})); !errors.Is(err, ErrPDFUA) {
		t.Fatalf("without the option: %v", err)
	}
	if err := uaOpen(t, "notdef-invisible", true).Save(&out, WithPDFUA(PDFUAOptions{RemoveInvisibleNotdef: true})); err != nil {
		t.Fatalf("with the option: %v", err)
	}
}

// A standard font added by AddStandardFont has no /Widths; once a face is embedded for it the dictionary must
// carry the widths, or a validator reads them as 0 (ISO 14289-1 7.21.5).
func TestPDFUAEmbeddedStandardFontHasWidths(t *testing.T) {
	face, err := os.ReadFile("testdata/embed/kit-text.ttf")
	if err != nil {
		t.Fatal(err)
	}
	d := uaOpen(t, "ok1", true)
	d.SetFontProvider(uaTestProvider{face})
	f, err := d.AddStandardFont("Helvetica")
	if err != nil {
		t.Fatal(err)
	}
	pc, err := d.BeginContent(0, PlaceOver)
	if err != nil {
		t.Fatal(err)
	}
	pc.BeginArtifact(ArtifactLayout, ArtifactSubtypeNone, nil)
	pc.SetFont(f, 12)
	pc.DrawText("Page footer", 72, 40)
	pc.EndMarkedContent()
	if err := pc.Commit(); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := d.Save(&out, WithPDFUA(PDFUAOptions{})); err != nil {
		t.Fatal(err)
	}
	back, _ := Open(bytes.NewReader(out.Bytes()), int64(out.Len()))
	p, _ := back.Page(0)
	fonts := p.Resources().Dict("Font")
	seen := 0
	for _, k := range fonts.Keys() {
		fd := fonts.Dict(k)
		if bn, _ := fd.Name("BaseFont"); !strings.HasSuffix(string(bn), "Helvetica") {
			continue
		}
		seen++
		if fd.Array("Widths").Len() == 0 || fd.Dict("FontDescriptor").Stream("FontFile2") == nil {
			t.Errorf("%s: widths %d, program %v", k, fd.Array("Widths").Len(), fd.Dict("FontDescriptor").Stream("FontFile2") != nil)
		}
	}
	if seen == 0 {
		t.Error("the Helvetica font is not on the page")
	}
	// With the option off the font stays as it is and the save refuses it.
	d = uaOpen(t, "ok1", true)
	d.SetFontProvider(uaTestProvider{face})
	f, _ = d.AddStandardFont("Helvetica")
	pc, _ = d.BeginContent(0, PlaceOver)
	pc.BeginArtifact(ArtifactLayout, ArtifactSubtypeNone, nil)
	pc.SetFont(f, 12)
	pc.DrawText("x", 72, 40)
	pc.EndMarkedContent()
	pc.Commit()
	if err := d.Save(&out, WithPDFUA(PDFUAOptions{LeaveStandardFontsUnembedded: true})); !errors.Is(err, ErrPDFUA) {
		t.Errorf("unembedded: %v", err)
	}
}

type uaTestProvider struct{ face []byte }

func (p uaTestProvider) FindFont(FontRequest) (*Substitute, bool) {
	return &Substitute{Name: "KitText", Data: p.face}, true
}

func TestPDFUALimitsFindingsPerKind(t *testing.T) {
	c := newUAChecker(uaOpen(t, "ok1", false), PDFUA1, nil)
	for i := 0; i < 50; i++ {
		c.add("13", "7.3", "x", i+1, 0)
	}
	if len(c.out) != uaMaxPerKind {
		t.Errorf("%d findings of one kind listed", len(c.out))
	}
}
