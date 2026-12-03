package onepdf

import (
	"bytes"
	"encoding/xml"
	"slices"
	"strconv"
	"strings"
)

// Namespace URIs of the XMP schemas the library reads and writes.
const (
	// XMPNSDublinCore is the Dublin Core schema (dc:title, dc:creator, dc:description).
	XMPNSDublinCore = "http://purl.org/dc/elements/1.1/"
	// XMPNSBasic is the XMP basic schema (xmp:CreatorTool, xmp:CreateDate, xmp:ModifyDate).
	XMPNSBasic = "http://ns.adobe.com/xap/1.0/"
	// XMPNSPDF is the Adobe PDF schema (pdf:Producer, pdf:Keywords).
	XMPNSPDF = "http://ns.adobe.com/pdf/1.3/"
	// XMPNSPDFA is the PDF/A identification schema (pdfaid:part, pdfaid:conformance).
	XMPNSPDFA = "http://www.aiim.org/pdfa/ns/id/"
	// XMPNSPDFUA is the PDF/UA identification schema (pdfuaid:part, pdfuaid:rev).
	XMPNSPDFUA = "http://www.aiim.org/pdfua/ns/id/"
	// XMPNSMediaManagement is the XMP media management schema (xmpMM:DocumentID, xmpMM:InstanceID).
	XMPNSMediaManagement = "http://ns.adobe.com/xap/1.0/mm/"
	// XMPNSPDFAExtension is the PDF/A extension schema container (pdfaExtension:schemas).
	XMPNSPDFAExtension = "http://www.aiim.org/pdfa/ns/extension/"
	// XMPNSPDFASchema is the PDF/A schema description namespace (pdfaSchema:namespaceURI).
	XMPNSPDFASchema = "http://www.aiim.org/pdfa/ns/schema#"
	// XMPNSPDFAProperty is the PDF/A property description namespace (pdfaProperty:name).
	XMPNSPDFAProperty = "http://www.aiim.org/pdfa/ns/property#"
)

// XMPPacket is an XMP packet (ISO 16684-1) held as an ordered list of properties, to be built from nothing or
// read from an existing packet, changed and written again. Properties the packet had and the caller does not
// touch are kept as read, whatever their namespace and shape; a value set by the caller replaces the old one in
// place, and a new property goes at the end.
//
// The zero value is an empty packet. An XMPPacket is not safe for concurrent use.
type XMPPacket struct {
	props    []*xmpProp
	prefixes []xmpPrefix
}

type xmpPrefix struct{ prefix, ns string }

// xmpProp is one top-level property in element form: <prefix:name>...</prefix:name> inside rdf:Description.
type xmpProp struct {
	ns, name string
	node     *xnode
}

// XMPValue is the value of an XMP property: simple text, an ordered or unordered array of text, or a language
// alternative.
type XMPValue struct {
	kind    xmpKind
	text    string
	items   []string
	langs   []string     // language tags of items, for a language alternative
	structs [][]XMPField // the items of a bag of structures
}

type xmpKind uint8

const (
	xmpText xmpKind = iota
	xmpSeq
	xmpBag
	xmpAlt
	xmpStructs
	xmpStructSeq
)

// XMPText is a simple property: <dc:format>application/pdf</dc:format>.
func XMPText(s string) XMPValue { return XMPValue{kind: xmpText, text: s} }

// XMPSeq is an ordered array (rdf:Seq), such as dc:creator.
func XMPSeq(items ...string) XMPValue { return XMPValue{kind: xmpSeq, items: slices.Clone(items)} }

// XMPBag is an unordered array (rdf:Bag), such as dc:subject.
func XMPBag(items ...string) XMPValue { return XMPValue{kind: xmpBag, items: slices.Clone(items)} }

// XMPLangAlt is a language alternative (rdf:Alt) with one item, in the language lang. The default language
// is "x-default", which dc:title and dc:description should always carry (ISO 16684-1 8.2.2.4).
func XMPLangAlt(lang, text string) XMPValue {
	return XMPValue{kind: xmpAlt, items: []string{text}, langs: []string{lang}}
}

// XMPField is one field of a structure value: the property ns:Name with its value.
type XMPField struct {
	NS, Name string
	Value    XMPValue
}

// XMPBagOfStructs is an unordered array whose items are structures (rdf:parseType="Resource"), each an ordered
// list of fields, as the PDF/A extension schema container pdfaExtension:schemas is.
func XMPBagOfStructs(items ...[]XMPField) XMPValue {
	return XMPValue{kind: xmpStructs, structs: slices.Clone(items)}
}

// XMPSeqOfStructs is XMPBagOfStructs as an ordered array (rdf:Seq), as pdfaSchema:property is.
func XMPSeqOfStructs(items ...[]XMPField) XMPValue {
	return XMPValue{kind: xmpStructSeq, structs: slices.Clone(items)}
}

// With returns the alternative with one more item, in the language lang. It applies to a language alternative.
func (v XMPValue) With(lang, text string) XMPValue {
	v.items = append(slices.Clone(v.items), text)
	v.langs = append(slices.Clone(v.langs), lang)
	return v
}

// NewXMPPacket returns an empty packet.
func NewXMPPacket() *XMPPacket { return &XMPPacket{} }

// ParseXMPPacket reads a packet as stored in a metadata stream, in UTF-8 or UTF-16. Properties given as
// attributes of rdf:Description are read as simple properties. It fails with an error that matches ErrFormat
// when the text is not well-formed XML or holds no rdf:Description.
func ParseXMPPacket(raw []byte) (*XMPPacket, error) {
	root := parseXML(xmpUTF8(raw))
	if root == nil {
		return nil, xmpFormatError()
	}
	p := &XMPPacket{}
	var descs []*xnode
	root.walk(func(n *xnode) bool {
		if n.name.Space == nsRDF && n.name.Local == "Description" {
			descs = append(descs, n)
			return false
		}
		return true
	})
	if len(descs) == 0 {
		return nil, xmpFormatError()
	}
	for _, d := range descs {
		for _, a := range d.attrs {
			if a.Name.Space == "xmlns" {
				p.RegisterPrefix(a.Name.Local, a.Value)
			}
		}
	}
	for _, d := range descs {
		for _, a := range d.attrs {
			switch {
			case a.Name.Space == "xmlns", a.Name.Space == "" && a.Name.Local == "xmlns", a.Name.Space == nsRDF:
				continue
			case a.Name.Space == "":
				continue
			}
			n := &xnode{name: xml.Name{Space: a.Name.Space, Local: a.Name.Local}}
			n.text.WriteString(a.Value)
			p.put(&xmpProp{ns: a.Name.Space, name: a.Name.Local, node: n})
		}
		for _, k := range d.kids {
			p.put(&xmpProp{ns: k.name.Space, name: k.name.Local, node: k})
		}
	}
	return p, nil
}

func xmpFormatError() error {
	return formatErr(-1, -1, "the XMP packet is not well-formed or has no rdf:Description")
}

func (p *XMPPacket) put(pr *xmpProp) {
	for i, q := range p.props {
		if q.ns == pr.ns && q.name == pr.name {
			p.props[i] = pr
			return
		}
	}
	p.props = append(p.props, pr)
}

// RegisterPrefix chooses the prefix written for a namespace. The common schemas have their usual prefixes
// (dc, xmp, pdf, pdfaid, pdfuaid, xmpMM, pdfaExtension, pdfaSchema, pdfaProperty); a prefix read from a packet
// is kept. A namespace with no prefix gets ns1, ns2 and so on. A prefix already used for another namespace is
// left alone.
func (p *XMPPacket) RegisterPrefix(prefix, ns string) {
	if prefix == "" || ns == "" || prefix == "xml" || prefix == "xmlns" || prefix == "rdf" {
		return
	}
	for _, e := range p.prefixes {
		if e.prefix == prefix || e.ns == ns {
			return
		}
	}
	p.prefixes = append(p.prefixes, xmpPrefix{prefix, ns})
}

var xmpStandardPrefixes = []xmpPrefix{
	{"dc", XMPNSDublinCore}, {"xmp", XMPNSBasic}, {"pdf", XMPNSPDF}, {"pdfaid", XMPNSPDFA}, {"pdfuaid", XMPNSPDFUA},
	{"xmpMM", XMPNSMediaManagement}, {"pdfaExtension", XMPNSPDFAExtension}, {"pdfaSchema", XMPNSPDFASchema},
	{"pdfaProperty", XMPNSPDFAProperty},
}

// Set gives the property ns:name the value v, replacing an existing one in place. The name is the local name
// without a prefix.
func (p *XMPPacket) Set(ns, name string, v XMPValue) {
	p.put(&xmpProp{ns: ns, name: name, node: v.node(ns, name)})
}

// node builds the element form of the value, named ns:name.
func (v XMPValue) node(ns, name string) *xnode {
	n := &xnode{name: xml.Name{Space: ns, Local: name}}
	switch v.kind {
	case xmpText:
		n.text.WriteString(v.text)
	case xmpStructs, xmpStructSeq:
		kind := "Bag"
		if v.kind == xmpStructSeq {
			kind = "Seq"
		}
		arr := &xnode{name: xml.Name{Space: nsRDF, Local: kind}}
		for _, st := range v.structs {
			li := &xnode{name: xml.Name{Space: nsRDF, Local: "li"}}
			li.attrs = append(li.attrs, xml.Attr{Name: xml.Name{Space: nsRDF, Local: "parseType"}, Value: "Resource"})
			for _, f := range st {
				li.kids = append(li.kids, f.Value.node(f.NS, f.Name))
			}
			arr.kids = append(arr.kids, li)
		}
		n.kids = append(n.kids, arr)
	default:
		kind := "Seq"
		switch v.kind {
		case xmpBag:
			kind = "Bag"
		case xmpAlt:
			kind = "Alt"
		}
		arr := &xnode{name: xml.Name{Space: nsRDF, Local: kind}}
		for i, it := range v.items {
			li := &xnode{name: xml.Name{Space: nsRDF, Local: "li"}}
			if v.kind == xmpAlt {
				lang := "x-default"
				if i < len(v.langs) && v.langs[i] != "" {
					lang = v.langs[i]
				}
				li.attrs = append(li.attrs, xml.Attr{Name: xml.Name{Space: "xml", Local: "lang"}, Value: lang})
			}
			li.text.WriteString(it)
			arr.kids = append(arr.kids, li)
		}
		n.kids = append(n.kids, arr)
	}
	return n
}

// Remove deletes the property ns:name and reports whether it was there.
func (p *XMPPacket) Remove(ns, name string) bool {
	for i, q := range p.props {
		if q.ns == ns && q.name == name {
			p.props = slices.Delete(p.props, i, i+1)
			return true
		}
	}
	return false
}

// Has reports whether the packet has the property ns:name.
func (p *XMPPacket) Has(ns, name string) bool {
	for _, q := range p.props {
		if q.ns == ns && q.name == name {
			return true
		}
	}
	return false
}

// Text returns the text of a simple property, or of the first item (the default language when there is one)
// of an array or language alternative.
func (p *XMPPacket) Text(ns, name string) (string, bool) {
	for _, q := range p.props {
		if q.ns != ns || q.name != name {
			continue
		}
		if li := q.node.items(); len(li) > 0 {
			for _, it := range li {
				for _, a := range it.attrs {
					if a.Name.Local == "lang" && asciiEqualFold(a.Value, "x-default") {
						return it.text.String(), true
					}
				}
			}
			return li[0].text.String(), true
		}
		return q.node.text.String(), true
	}
	return "", false
}

func (p *XMPPacket) prefixFor(ns string, used *[]xmpPrefix) string {
	for _, e := range *used {
		if e.ns == ns {
			return e.prefix
		}
	}
	find := func(list []xmpPrefix) string {
		for _, e := range list {
			if e.ns == ns {
				return e.prefix
			}
		}
		return ""
	}
	pre := find(p.prefixes)
	if pre == "" {
		pre = find(xmpStandardPrefixes)
	}
	taken := func(s string) bool {
		for _, e := range *used {
			if e.prefix == s {
				return true
			}
		}
		return s == "rdf" || s == "xml" || s == "xmlns"
	}
	for i := 1; pre == "" || taken(pre); i++ {
		pre = "ns" + strconv.Itoa(i)
	}
	*used = append(*used, xmpPrefix{pre, ns})
	return pre
}

// Bytes serialises the packet as UTF-8 with the xpacket wrapper (ISO 16684-1 7.3), marked writable
// (end="w"). The output depends only on the packet's content: the same properties in the same order give the
// same bytes.
func (p *XMPPacket) Bytes() []byte {
	var body bytes.Buffer
	var used []xmpPrefix
	for _, pr := range p.props {
		p.writeNode(&body, pr.node, &used, 3)
	}
	var out bytes.Buffer
	out.WriteString("<?xpacket begin=\"\xef\xbb\xbf\" id=\"W5M0MpCehiHzreSzNTczkc9d\"?>\n")
	out.WriteString("<x:xmpmeta xmlns:x=\"adobe:ns:meta/\">\n")
	out.WriteString(" <rdf:RDF xmlns:rdf=\"http://www.w3.org/1999/02/22-rdf-syntax-ns#\">\n")
	out.WriteString("  <rdf:Description rdf:about=\"\"")
	for _, e := range used {
		out.WriteString("\n    xmlns:" + e.prefix + "=\"")
		xmlEscape(&out, e.ns, true)
		out.WriteString("\"")
	}
	out.WriteString(">\n")
	out.Write(body.Bytes())
	out.WriteString("  </rdf:Description>\n </rdf:RDF>\n</x:xmpmeta>\n<?xpacket end=\"w\"?>")
	return out.Bytes()
}

// writeNode writes n and its descendants with an explicit stack, so a packet's depth cannot exhaust the stack.
func (p *XMPPacket) writeNode(w *bytes.Buffer, root *xnode, used *[]xmpPrefix, indent int) {
	type frame struct {
		n      *xnode
		i      int
		indent int
	}
	qname := func(n xml.Name) string {
		switch n.Space {
		case nsRDF:
			return "rdf:" + n.Local
		case "xml", "http://www.w3.org/XML/1998/namespace":
			return "xml:" + n.Local
		case "":
			return n.Local
		}
		return p.prefixFor(n.Space, used) + ":" + n.Local
	}
	open := func(n *xnode, ind int) bool {
		w.WriteString(strings.Repeat(" ", ind) + "<" + qname(n.name))
		for _, a := range n.attrs {
			if a.Name.Space == "xmlns" || a.Name.Local == "xmlns" {
				continue
			}
			w.WriteString(" " + qname(a.Name) + "=\"")
			xmlEscape(w, a.Value, true)
			w.WriteString("\"")
		}
		w.WriteString(">")
		if len(n.kids) == 0 {
			xmlEscape(w, n.text.String(), false)
			w.WriteString("</" + qname(n.name) + ">\n")
			return false
		}
		w.WriteString("\n")
		return true
	}
	stack := []frame{}
	if open(root, indent) {
		stack = append(stack, frame{n: root, indent: indent})
	}
	for len(stack) > 0 && len(stack) < xmpMaxDepth {
		f := &stack[len(stack)-1]
		if f.i >= len(f.n.kids) {
			w.WriteString(strings.Repeat(" ", f.indent) + "</" + qname(f.n.name) + ">\n")
			stack = stack[:len(stack)-1]
			continue
		}
		k := f.n.kids[f.i]
		f.i++
		if open(k, f.indent+1) {
			stack = append(stack, frame{n: k, indent: f.indent + 1})
		}
	}
}

// xmlEscape writes s as XML character data, dropping characters XML 1.0 forbids.
func xmlEscape(w *bytes.Buffer, s string, attr bool) {
	for _, r := range s {
		switch {
		case r == '&':
			w.WriteString("&amp;")
		case r == '<':
			w.WriteString("&lt;")
		case r == '>':
			w.WriteString("&gt;")
		case r == '"' && attr:
			w.WriteString("&quot;")
		case r == '\t' || r == '\n' || r == '\r' || (r >= 0x20 && r <= 0xD7FF) || (r >= 0xE000 && r <= 0xFFFD && r != 0xFFFE) || r >= 0x10000:
			w.WriteRune(r)
		}
	}
}
