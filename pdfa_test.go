package onepdf

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"strings"
	"testing"
)

// pdfaPage builds a one-page file whose catalog gets extra entries and whose page gets extra entries; objs adds
// numbered objects from 5 on (each is the body of "n 0 obj").
func pdfaPage(catalog, page string, content string, objs ...string) []byte {
	b := newPDF("1.7")
	offs := map[int]int{0: 0}
	offs[1] = b.obj(1, 0, "<</Type /Catalog/Pages 2 0 R"+catalog+">>")
	offs[2] = b.obj(2, 0, "<</Type /Pages/Kids [3 0 R]/Count 1>>")
	offs[3] = b.obj(3, 0, "<</Type /Page/Parent 2 0 R/MediaBox [0 0 200 200]/Contents 4 0 R"+page+">>")
	offs[4] = b.stream(4, "", []byte(content))
	for i, o := range objs {
		offs[5+i] = b.obj(5+i, 0, o)
	}
	b.table(offs, "/Size "+itoa(5+len(objs))+"/Root 1 0 R/ID [<00112233445566778899AABBCCDDEEFF><00112233445566778899AABBCCDDEEFF>]")
	return b.bytes()
}

func pdfaClauses(vs []PDFAViolation) map[string]bool {
	m := map[string]bool{}
	for _, v := range vs {
		m[v.Clause] = true
	}
	return m
}

func openEditing(t *testing.T, data []byte) *Document {
	t.Helper()
	d, err := OpenBytes(data, WithEditing())
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func TestPDFASavePassesItsOwnCheck(t *testing.T) {
	d := openEditing(t, minimalPDF())
	if got := pdfaClauses(d.CheckPDFA(PDFAOptions{})); !got["6.2.3"] && !got["6.6.2.1"] {
		t.Fatalf("an unprepared file should fail the check, got %v", got)
	}
	id := WithDocumentID(bytes.Repeat([]byte{7}, 16))
	var a, b bytes.Buffer
	if err := d.Save(&a, WithPDFA(PDFAOptions{}), id); err != nil {
		t.Fatal(err)
	}
	back, err := OpenBytes(a.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	if vs := back.CheckPDFA(PDFAOptions{}); len(vs) != 0 {
		t.Fatalf("saved file fails the check: %v", vs)
	}
	if x := back.XMP(); x == nil || x.PDFAPart != 2 || x.PDFAConformance != "B" {
		t.Fatalf("identification: %+v", x)
	}
	if back.Version() != "1.7" {
		t.Fatalf("version %s", back.Version())
	}
	// The same input and identifier give the same bytes.
	d2 := openEditing(t, minimalPDF())
	if err := d2.Save(&b, WithPDFA(PDFAOptions{}), id); err != nil {
		t.Fatal(err)
	}
	if sha256.Sum256(a.Bytes()) != sha256.Sum256(b.Bytes()) {
		t.Fatal("two saves of the same input differ")
	}
}

func TestPDFARefusesWithoutWriting(t *testing.T) {
	// A DeviceN space with 33 colorants cannot be repaired by a save.
	names := strings.Repeat("/C ", 33)
	d := openEditing(t, pdfaPage("", "/Resources<</ColorSpace<</CS0 5 0 R>>>>", "/CS0 cs 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 sc 0 0 10 10 re f",
		"[/DeviceN ["+names+"] /DeviceGray 6 0 R]", "<</FunctionType 2/Domain [0 1]/N 1>>"))
	var out bytes.Buffer
	err := d.Save(&out, WithPDFA(PDFAOptions{}))
	var pe *PDFAError
	if !errors.As(err, &pe) || !errors.Is(err, ErrPDFA) {
		t.Fatalf("want *PDFAError, got %v", err)
	}
	if out.Len() != 0 {
		t.Fatalf("a refused save wrote %d bytes", out.Len())
	}
	found := false
	for _, v := range pe.Violations {
		if v.Clause == "6.1.13" && strings.Contains(v.Message, "33 colorants") {
			found = true
		}
	}
	if !found {
		t.Fatalf("no 6.1.13 DeviceN finding in %v", pe.Violations)
	}
}

func TestPDFANameThatIsNotUTF8(t *testing.T) {
	d, err := OpenBytes(pdfaPage("", "/Resources<</Font<</F1 5 0 R>>>>", "BT ET",
		"<</Type /Font/Subtype /Type1/BaseFont /Kit#FFText>>"))
	if err != nil {
		t.Fatal(err)
	}
	if got := pdfaClauses(d.CheckPDFA(PDFAOptions{})); !got["6.1.8"] {
		t.Fatalf("6.1.8 missing from %v", got)
	}
	ok, _ := OpenBytes(pdfaPage("", "/Resources<</Font<</F1 5 0 R>>>>", "BT ET",
		"<</Type /Font/Subtype /Type1/BaseFont /Kit#C3#A9Text>>"))
	if got := pdfaClauses(ok.CheckPDFA(PDFAOptions{})); got["6.1.8"] {
		t.Fatalf("a valid UTF-8 name was reported")
	}
}

func xmpPacket(inner string) string {
	return "<?xpacket begin=\"\xef\xbb\xbf\" id=\"W5M0MpCehiHzreSzNTczkc9d\"?><x:xmpmeta xmlns:x=\"adobe:ns:meta/\"><rdf:RDF xmlns:rdf=\"http://www.w3.org/1999/02/22-rdf-syntax-ns#\">" +
		"<rdf:Description rdf:about=\"\" xmlns:pdfaid=\"http://www.aiim.org/pdfa/ns/id/\" xmlns:xmp=\"http://ns.adobe.com/xap/1.0/\"><pdfaid:part>2</pdfaid:part><pdfaid:conformance>B</pdfaid:conformance>" +
		inner + "</rdf:Description></rdf:RDF></x:xmpmeta><?xpacket end=\"w\"?>"
}

func withXMP(inner string) []byte {
	p := xmpPacket(inner)
	return pdfaPage("/Metadata 5 0 R", "", "BT ET", "<</Type /Metadata/Subtype /XML/Length "+itoa(len(p))+">>\nstream\n"+p+"\nendstream")
}

func TestPDFAXMPProperties(t *testing.T) {
	cases := []struct {
		name, inner string
		want        bool
	}{
		{"valid date", `<xmp:CreateDate>2024-01-02T03:04:05+01:00</xmp:CreateDate>`, false},
		{"date with year only", `<xmp:ModifyDate>2024</xmp:ModifyDate>`, false},
		{"not a date", `<xmp:CreateDate>notadate</xmp:CreateDate>`, true},
		{"month out of range", `<xmp:CreateDate>2024-13-01</xmp:CreateDate>`, true},
		{"undeclared namespace", `<kit:Level xmlns:kit="http://example.com/kit/1.0/">3</kit:Level>`, true},
	}
	for _, c := range cases {
		d, err := OpenBytes(withXMP(c.inner))
		if err != nil {
			t.Fatal(err)
		}
		got := false
		for _, v := range d.CheckPDFA(PDFAOptions{}) {
			if v.Clause == "6.6.2.3.1" {
				got = true
			}
		}
		if got != c.want {
			t.Errorf("%s: reported %v, want %v", c.name, got, c.want)
		}
	}
}

func TestXMPValidDate(t *testing.T) {
	for s, want := range map[string]bool{
		"2024": true, "2024-02": true, "2024-02-29": true, "2024-02-29T10:20Z": true, "2024-02-29T10:20:30.25-05:00": true,
		"": false, "24": false, "2024-00": false, "2024-02-32": false, "2024-02-29T25:00Z": false, "2024-02-29T10:20": false,
		"2024-02-29T10:20:30+0100": false, "2024-02-29X": false,
	} {
		if xmpValidDate(s) != want {
			t.Errorf("xmpValidDate(%q) = %v, want %v", s, !want, want)
		}
	}
}

func TestPDFAEmbeddedFileMustBeAssociated(t *testing.T) {
	file := "<</Type /Filespec/F (a.txt)/UF (a.txt)/AFRelationship /Data/EF<</F 6 0 R>>>>"
	stream := "<</Type /EmbeddedFile/Subtype /text#2Fplain/Length 0>>\nstream\n\nendstream"
	names := "/Names<</EmbeddedFiles<</Names [(a.txt) 5 0 R]>>>>"
	has := func(data []byte) bool {
		d, err := OpenBytes(data)
		if err != nil {
			t.Fatal(err)
		}
		for _, v := range d.CheckPDFA(PDFAOptions{Part: PDFAPart3}) {
			if v.Clause == "6.8" && strings.Contains(v.Message, "/AF") {
				return true
			}
		}
		return false
	}
	if !has(pdfaPage(names, "", "BT ET", file, stream)) {
		t.Error("an embedded file listed in no /AF array was not reported")
	}
	if has(pdfaPage(names+"/AF [5 0 R]", "", "BT ET", file, stream)) {
		t.Error("an embedded file listed in the catalog's /AF was reported")
	}
}

func TestPDFAConversionGivesUpWhenCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	var out bytes.Buffer
	if _, err := ConvertPDFAContext(ctx, &out, minimalPDF()); !errors.Is(err, context.Canceled) {
		t.Fatalf("convert: %v", err)
	}
	if out.Len() != 0 {
		t.Fatal("a cancelled conversion wrote output")
	}
	d := openEditing(t, minimalPDF())
	if _, err := d.CheckPDFAContext(ctx, PDFAOptions{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("check: %v", err)
	}
	if _, err := d.PreparePDFAContext(ctx, PDFAOptions{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("prepare: %v", err)
	}
	if _, err := ConvertPDFAReaderContext(ctx, &out, bytes.NewReader(minimalPDF()), int64(len(minimalPDF()))); !errors.Is(err, context.Canceled) {
		t.Fatalf("reader: %v", err)
	}
}

func TestPDFAConversionOfAPlainFile(t *testing.T) {
	var out bytes.Buffer
	res, err := ConvertPDFA(&out, minimalPDF(), ConvertDocumentID(bytes.Repeat([]byte{1}, 16)))
	if err != nil {
		t.Fatal(err)
	}
	if res.Profile != "PDF/A-2b" {
		t.Fatalf("profile %q", res.Profile)
	}
	kinds := map[PDFAChangeKind]bool{}
	for _, c := range res.Changes {
		kinds[c.Kind] = true
	}
	if !kinds[ChangeOutputIntentAdded] || !kinds[ChangeMetadataWritten] {
		t.Fatalf("changes %v", res.Changes)
	}
	back, err := OpenBytes(out.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	if vs := back.CheckPDFA(PDFAOptions{}); len(vs) != 0 {
		t.Fatalf("converted file fails the check: %v", vs)
	}
	var again bytes.Buffer
	if _, err := ConvertPDFA(&again, minimalPDF(), ConvertDocumentID(bytes.Repeat([]byte{1}, 16))); err != nil || !bytes.Equal(out.Bytes(), again.Bytes()) {
		t.Fatalf("conversion is not repeatable (%v)", err)
	}
}

func TestPDFAAndPDFUAShareOnePacket(t *testing.T) {
	d := openEditing(t, minimalPDF())
	var out bytes.Buffer
	err := d.Save(&out, WithPDFA(PDFAOptions{}), WithPDFUA(PDFUAOptions{Part: PDFUA2}))
	var pe *PDFAError
	if !errors.As(err, &pe) {
		t.Fatalf("PDF/A with PDF/UA-2 should be refused as PDF/A, got %v", err)
	}
	// The identification PDF/UA adds needs its extension schema in a PDF/A packet.
	p := NewXMPPacket()
	p.Set(XMPNSPDFA, "part", XMPText("2"))
	p.Set(XMPNSPDFUA, "part", XMPText("1"))
	pdfaDeclareUA(p)
	back, err := ParseXMPPacket(p.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	if !xmpDeclaresPDFUA(back) {
		t.Fatalf("the extension schema is missing: %s", p.Bytes())
	}
	before := len(back.Bytes())
	pdfaDeclareUA(back)
	if len(back.Bytes()) != before {
		t.Fatal("declaring the schema twice changed the packet")
	}
}

func TestGeneratedICCProfiles(t *testing.T) {
	for name, p := range map[string][]byte{"sRGB": iccSRGBProfile(), "CMYK": iccCMYKProfile()} {
		h, ok := parseICCHeader(p)
		if !ok {
			t.Fatalf("%s: header does not parse", name)
		}
		if h.Size != len(p) {
			t.Errorf("%s: header says %d bytes, profile has %d", name, h.Size, len(p))
		}
	}
	if !bytes.Equal(iccSRGBProfile(), iccSRGBProfile()) || !bytes.Equal(iccCMYKProfile(), iccCMYKProfile()) {
		t.Fatal("generated profiles differ between calls")
	}
	if len(iccSRGBProfile()) != 2536 {
		t.Errorf("sRGB profile is %d bytes, want 2536", len(iccSRGBProfile()))
	}
}

func FuzzPDFAICCHeader(f *testing.F) {
	f.Add(iccSRGBProfile())
	f.Add(iccCMYKProfile()[:130])
	f.Add([]byte{})
	f.Fuzz(func(t *testing.T, b []byte) {
		h1, ok1 := parseICCHeader(b)
		h2, ok2 := parseICCHeader(b)
		if ok1 != ok2 || h1 != h2 {
			t.Fatal("not deterministic")
		}
	})
}

func FuzzPDFAJPXHeaderChecks(f *testing.F) {
	f.Add([]byte{0, 0, 0, 12, 'j', 'P', ' ', ' ', 0x0d, 0x0a, 0x87, 0x0a})
	f.Add([]byte{0, 0, 0, 0})
	f.Add([]byte{0xff, 0x4f, 0xff, 0x51})
	f.Fuzz(func(t *testing.T, b []byte) {
		a := pdfaJPXProblems(b)
		c := pdfaJPXProblems(b)
		if strings.Join(a, "|") != strings.Join(c, "|") {
			t.Fatal("not deterministic")
		}
	})
}

func BenchmarkConvertPDFA(b *testing.B) {
	var content strings.Builder
	for i := 0; i < 400; i++ {
		content.WriteString("0.2 0.4 0.6 rg ")
		content.WriteString(itoa(i % 190))
		content.WriteString(" 10 5 5 re f 1 0 0 1 RG 0 0 m 10 10 l S\n")
	}
	src := pdfaPage("", "", content.String())
	var warm bytes.Buffer
	if _, err := ConvertPDFA(&warm, src); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	for b.Loop() {
		var out bytes.Buffer
		if _, err := ConvertPDFA(&out, src); err != nil {
			b.Fatal(err)
		}
	}
}
