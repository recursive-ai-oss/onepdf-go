package onepdf

import (
	"bytes"
	"time"
)

// pdfaXMP builds the XMP packet of a PDF/A file from the information dictionary and the identification
// (ISO 19005-2 6.6.2.3, 6.6.4). Only properties the XMP specification itself defines are written, so no extension
// schema is needed. No clock is read: dates come from the document. The packet is UTF-8 and unfiltered when stored.
func (d *Document) pdfaXMP(o PDFAOptions) []byte {
	info := d.Info()
	var b bytes.Buffer
	esc := func(s string) string {
		var e bytes.Buffer
		for _, r := range s {
			switch {
			case r == '&':
				e.WriteString("&amp;")
			case r == '<':
				e.WriteString("&lt;")
			case r == '>':
				e.WriteString("&gt;")
			case r == '"':
				e.WriteString("&quot;")
			case r < 0x20 && r != '\t' && r != '\n' && r != '\r', r == 0xFFFE, r == 0xFFFF:
			default:
				e.WriteRune(r)
			}
		}
		return e.String()
	}
	b.WriteString("<?xpacket begin=\"\xef\xbb\xbf\" id=\"W5M0MpCehiHzreSzNTczkc9d\"?>\n")
	b.WriteString("<x:xmpmeta xmlns:x=\"adobe:ns:meta/\">\n<rdf:RDF xmlns:rdf=\"http://www.w3.org/1999/02/22-rdf-syntax-ns#\">\n")
	b.WriteString("<rdf:Description rdf:about=\"\" xmlns:pdfaid=\"http://www.aiim.org/pdfa/ns/id/\">\n")
	b.WriteString("<pdfaid:part>" + string(rune('0'+o.part())) + "</pdfaid:part>\n")
	b.WriteString("<pdfaid:conformance>" + o.Conformance.String() + "</pdfaid:conformance>\n</rdf:Description>\n")
	dc := ""
	if t := info.Title(); t != "" {
		dc += "<dc:title><rdf:Alt><rdf:li xml:lang=\"x-default\">" + esc(t) + "</rdf:li></rdf:Alt></dc:title>\n"
	}
	if a := info.Author(); a != "" {
		dc += "<dc:creator><rdf:Seq><rdf:li>" + esc(a) + "</rdf:li></rdf:Seq></dc:creator>\n"
	}
	if s := info.Subject(); s != "" {
		dc += "<dc:description><rdf:Alt><rdf:li xml:lang=\"x-default\">" + esc(s) + "</rdf:li></rdf:Alt></dc:description>\n"
	}
	if dc != "" {
		b.WriteString("<rdf:Description rdf:about=\"\" xmlns:dc=\"http://purl.org/dc/elements/1.1/\">\n" + dc + "</rdf:Description>\n")
	}
	pdf := ""
	if k := info.Keywords(); k != "" {
		pdf += "<pdf:Keywords>" + esc(k) + "</pdf:Keywords>\n"
	}
	if p := info.Producer(); p != "" {
		pdf += "<pdf:Producer>" + esc(p) + "</pdf:Producer>\n"
	}
	if pdf != "" {
		b.WriteString("<rdf:Description rdf:about=\"\" xmlns:pdf=\"http://ns.adobe.com/pdf/1.3/\">\n" + pdf + "</rdf:Description>\n")
	}
	xmp := ""
	if ct := info.Creator(); ct != "" {
		xmp += "<xmp:CreatorTool>" + esc(ct) + "</xmp:CreatorTool>\n"
	}
	if t, ok := info.CreationDate(); ok {
		xmp += "<xmp:CreateDate>" + t.Format(time.RFC3339) + "</xmp:CreateDate>\n"
	}
	if t, ok := info.ModDate(); ok {
		xmp += "<xmp:ModifyDate>" + t.Format(time.RFC3339) + "</xmp:ModifyDate>\n"
	}
	if xmp != "" {
		b.WriteString("<rdf:Description rdf:about=\"\" xmlns:xmp=\"http://ns.adobe.com/xap/1.0/\">\n" + xmp + "</rdf:Description>\n")
	}
	b.WriteString("</rdf:RDF>\n</x:xmpmeta>\n<?xpacket end=\"w\"?>")
	return b.Bytes()
}
