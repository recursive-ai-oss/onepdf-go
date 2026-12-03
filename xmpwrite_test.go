package onepdf

import (
	"bytes"
	"os"
	"strings"
	"testing"
)

func TestXMPPacketBuildAndRead(t *testing.T) {
	p := NewXMPPacket()
	p.Set(XMPNSDublinCore, "title", XMPLangAlt("x-default", "A <title> & more"))
	p.Set(XMPNSDublinCore, "creator", XMPSeq("Ann", "Bo"))
	p.Set(XMPNSDublinCore, "subject", XMPBag("a", "b"))
	p.Set(XMPNSPDFUA, "part", XMPText("1"))
	p.Set("urn:example:ns", "thing", XMPText("v"))
	raw := p.Bytes()
	x := parseXMP(raw)
	if !x.WellFormed || x.Title != "A <title> & more" || len(x.Creators) != 2 || len(x.Subjects) != 2 || x.PDFUAPart != 1 {
		t.Fatalf("%+v\n%s", x, raw)
	}
	if !bytes.HasPrefix(raw, []byte("<?xpacket begin=")) || !bytes.HasSuffix(raw, []byte("<?xpacket end=\"w\"?>")) {
		t.Errorf("wrapper:\n%s", raw)
	}
	if !strings.Contains(string(raw), "xmlns:ns1=\"urn:example:ns\"") {
		t.Errorf("unknown namespace not declared:\n%s", raw)
	}
	if !bytes.Equal(raw, p.Bytes()) {
		t.Error("the same packet serialises differently")
	}
}

// Reading a packet and writing it again keeps what the caller did not touch, and xml:lang stays xml:lang.
func TestXMPPacketUpdateKeepsOtherProperties(t *testing.T) {
	src := NewXMPPacket()
	src.Set(XMPNSDublinCore, "title", XMPLangAlt("x-default", "Old"))
	src.Set(XMPNSPDF, "Producer", XMPText("Tool 1"))
	p, err := ParseXMPPacket(src.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	p.Set(XMPNSPDFUA, "part", XMPText("2"))
	out := p.Bytes()
	x := parseXMP(out)
	if x.Title != "Old" || x.Producer != "Tool 1" || x.PDFUAPart != 2 {
		t.Fatalf("%+v\n%s", x, out)
	}
	if strings.Contains(string(out), "ns1:lang") || !strings.Contains(string(out), `xml:lang="x-default"`) {
		t.Errorf("xml:lang was renamed:\n%s", out)
	}
	if !p.Remove(XMPNSPDFUA, "part") || p.Has(XMPNSPDFUA, "part") {
		t.Error("Remove")
	}
	if v, ok := p.Text(XMPNSDublinCore, "title"); !ok || v != "Old" {
		t.Errorf("Text %q %v", v, ok)
	}
}

func TestXMPPacketAttributeFormAndErrors(t *testing.T) {
	const attrForm = `<x:xmpmeta xmlns:x="adobe:ns:meta/"><rdf:RDF xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#">` +
		`<rdf:Description rdf:about="" xmlns:pdfaid="http://www.aiim.org/pdfa/ns/id/" pdfaid:part="2" pdfaid:conformance="B"/></rdf:RDF></x:xmpmeta>`
	p, err := ParseXMPPacket([]byte(attrForm))
	if err != nil {
		t.Fatal(err)
	}
	if v, _ := p.Text(XMPNSPDFA, "part"); v != "2" {
		t.Errorf("part %q", v)
	}
	if x := parseXMP(p.Bytes()); x.PDFAPart != 2 || x.PDFAConformance != "B" {
		t.Errorf("%+v", x)
	}
	for _, bad := range []string{"", "not xml", "<a><b></a>", `<x:xmpmeta xmlns:x="adobe:ns:meta/"/>`} {
		if _, err := ParseXMPPacket([]byte(bad)); err == nil {
			t.Errorf("%q: no error", bad)
		}
	}
	// Characters XML 1.0 forbids are dropped, not written.
	q := NewXMPPacket()
	q.Set(XMPNSPDF, "Keywords", XMPText("a\x00b\x01c"))
	if x := parseXMP(q.Bytes()); !x.WellFormed || x.Keywords != "abc" {
		t.Errorf("%+v", x)
	}
}

func FuzzXMPPacket(f *testing.F) {
	f.Add([]byte(`<x:xmpmeta xmlns:x="adobe:ns:meta/"><rdf:RDF xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#"><rdf:Description rdf:about="" xmlns:dc="http://purl.org/dc/elements/1.1/"><dc:title><rdf:Alt><rdf:li xml:lang="x-default">T</rdf:li></rdf:Alt></dc:title></rdf:Description></rdf:RDF></x:xmpmeta>`))
	f.Fuzz(func(t *testing.T, b []byte) {
		p, err := ParseXMPPacket(b)
		if err != nil {
			return
		}
		p.Set(XMPNSPDFUA, "part", XMPText("1"))
		out := p.Bytes()
		again, err := ParseXMPPacket(out)
		if err != nil {
			t.Fatalf("own output does not parse: %v\n%s", err, out)
		}
		if !bytes.Equal(out, again.Bytes()) {
			t.Fatalf("not stable:\n%s\n%s", out, again.Bytes())
		}
	})
}

func FuzzCheckPDFUA(f *testing.F) {
	for _, n := range []string{"ok1", "ok2", "ok-rich", "every-finding", "headers-unscoped", "page-dest", "notdef-invisible"} {
		if b, err := os.ReadFile("testdata/pdfua/" + n + ".pdf"); err == nil {
			f.Add(b)
		}
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		d, err := Open(bytes.NewReader(b), int64(len(b)), WithEditing())
		if err != nil {
			return
		}
		a := d.CheckPDFUA(PDFUA1)
		if again := d.CheckPDFUA(PDFUA1); len(a) != len(again) {
			t.Fatalf("not deterministic: %d then %d findings", len(a), len(again))
		}
		d.CheckPDFUA(PDFUA2)
		d.PreparePDFUA(PDFUAOptions{Part: PDFUA2, Language: "en"})
		var out bytes.Buffer
		d.Save(&out, WithPDFUA(PDFUAOptions{Language: "en"}))
	})
}
