package onepdf

import "time"

// pdfaXMP builds the XMP packet of a PDF/A file from the information dictionary and the identification
// (ISO 19005-2 6.6.2.3, 6.6.4). Only properties the XMP specification itself defines are written, so no extension
// schema is needed. No clock is read: dates come from the document. The packet is UTF-8 and unfiltered when stored.
func (d *Document) pdfaXMP(o PDFAOptions) []byte {
	p := NewXMPPacket()
	p.Set(XMPNSPDFA, "part", XMPText(string(rune('0'+o.part()))))
	p.Set(XMPNSPDFA, "conformance", XMPText(o.Conformance.String()))
	info := d.Info()
	if t := info.Title(); t != "" {
		p.Set(XMPNSDublinCore, "title", XMPLangAlt("x-default", t))
	}
	if a := info.Author(); a != "" {
		p.Set(XMPNSDublinCore, "creator", XMPSeq(a))
	}
	if s := info.Subject(); s != "" {
		p.Set(XMPNSDublinCore, "description", XMPLangAlt("x-default", s))
	}
	if k := info.Keywords(); k != "" {
		p.Set(XMPNSPDF, "Keywords", XMPText(k))
	}
	if v := info.Producer(); v != "" {
		p.Set(XMPNSPDF, "Producer", XMPText(v))
	}
	if v := info.Creator(); v != "" {
		p.Set(XMPNSBasic, "CreatorTool", XMPText(v))
	}
	// The dates keep the offset the information dictionary gave them.
	if t, ok := info.CreationDate(); ok {
		p.Set(XMPNSBasic, "CreateDate", XMPText(t.Format(time.RFC3339)))
	}
	if t, ok := info.ModDate(); ok {
		p.Set(XMPNSBasic, "ModifyDate", XMPText(t.Format(time.RFC3339)))
	}
	return p.Bytes()
}

// pdfaUAExtension is the extension schema that declares the pdfuaid properties, which ISO 19005-2 6.6.2.3.1
// requires of every property outside the predefined schemas.
func pdfaUAExtension() XMPValue {
	prop := func(name, desc string) []XMPField {
		return []XMPField{
			{XMPNSPDFAProperty, "name", XMPText(name)}, {XMPNSPDFAProperty, "valueType", XMPText("Integer")},
			{XMPNSPDFAProperty, "category", XMPText("internal")}, {XMPNSPDFAProperty, "description", XMPText(desc)},
		}
	}
	return XMPBagOfStructs([]XMPField{
		{XMPNSPDFASchema, "schema", XMPText("PDF/UA identification schema")},
		{XMPNSPDFASchema, "namespaceURI", XMPText(XMPNSPDFUA)},
		{XMPNSPDFASchema, "prefix", XMPText("pdfuaid")},
		{XMPNSPDFASchema, "property", XMPSeqOfStructs(
			prop("part", "Indicates, which part of ISO 14289 standard is followed"),
			prop("rev", "Indicates, which revision of ISO 14289 standard is followed"))},
	})
}

// xmpDeclaresPDFUA reports whether the packet carries an extension schema for the pdfuaid namespace.
func xmpDeclaresPDFUA(p *XMPPacket) bool {
	for _, pr := range p.props {
		if pr.ns == XMPNSPDFAExtension && pr.name == "schemas" {
			found := false
			pr.node.walk(func(n *xnode) bool {
				if n.name.Space == XMPNSPDFASchema && n.name.Local == "namespaceURI" && n.text.String() == XMPNSPDFUA {
					found = true
				}
				return !found
			})
			return found
		}
	}
	return false
}

// pdfaDeclareUA adds the pdfuaid extension schema to a packet that claims PDF/A and carries pdfuaid properties.
func pdfaDeclareUA(p *XMPPacket) {
	if p.Has(XMPNSPDFA, "part") && p.Has(XMPNSPDFUA, "part") && !xmpDeclaresPDFUA(p) && !p.Has(XMPNSPDFAExtension, "schemas") {
		p.Set(XMPNSPDFAExtension, "schemas", pdfaUAExtension())
	}
}
