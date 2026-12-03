package onepdf

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/xml"
	"errors"
	"io"
	"strings"
	"time"
	"unicode/utf16"
)

// XMP is the document's XMP metadata packet (ISO 32000-2 14.3.2) read as data:
// the raw bytes and the properties every PDF reader wants. Fields hold the
// zero value when the packet lacks the property. A packet that is not
// well-formed XML keeps its Raw bytes and has WellFormed false; its other fields are empty.
//
// The packet is never expanded beyond the five predefined XML entities and
// character references, and nothing external is fetched.
type XMP struct {
	// Raw is the decoded stream bytes exactly as stored, padding included.
	Raw []byte
	// WellFormed is true when Raw parses as XML.
	WellFormed bool

	// Title is dc:title; the x-default language alternative when there is one, otherwise the first.
	Title string
	// Creators is dc:creator in order.
	Creators []string
	// Subjects is dc:subject in order.
	Subjects []string
	// Description is dc:description, chosen like Title.
	Description string
	// Keywords is pdf:Keywords.
	Keywords string
	// Producer is pdf:Producer.
	Producer string
	// CreatorTool is xmp:CreatorTool.
	CreatorTool string
	// CreateDate, ModifyDate and MetadataDate are xmp:CreateDate, xmp:ModifyDate
	// and xmp:MetadataDate in UTC; the zero time when absent or unreadable.
	// A date without a zone is UTC.
	CreateDate, ModifyDate, MetadataDate time.Time
	// PDFAPart and PDFAConformance are pdfaid:part and pdfaid:conformance, the PDF/A
	// identification; 0 and "" when absent.
	PDFAPart        int
	PDFAConformance string
	// PDFUAPart and PDFUARevision are pdfuaid:part and pdfuaid:rev, the PDF/UA
	// identification; 0 when absent.
	PDFUAPart, PDFUARevision int
}

// XMP returns the metadata stream the catalog's /Metadata names, read as XMP,
// or nil when the catalog has none, it is not a stream, or it cannot be
// decoded within Limits.MaxMetadata (the reason is a diagnostic).
func (d *Document) XMP() *XMP {
	cat := d.Catalog()
	if cat == nil {
		return nil
	}
	s := cat.Stream("Metadata")
	if s == nil {
		return nil
	}
	if max := d.limits.MaxMetadata; max > 0 && s.StoredLength() > max {
		d.note(DiagWarning, s.Ref().Number, -1, "metadata stream is larger than MaxMetadata; ignored")
		return nil
	}
	// The decoder stops at MaxMetadata, so a small compressed packet cannot
	// grow past the bound before it is checked.
	data, rest, err := s.decodePartial(context.Background(), d.limits.MaxMetadata)
	if errors.Is(err, ErrLimit) {
		d.note(DiagWarning, s.Ref().Number, -1, "metadata is larger than MaxMetadata; ignored")
		return nil
	}
	if (err != nil && len(data) == 0) || len(rest) > 0 {
		d.note(DiagWarning, s.Ref().Number, -1, "metadata stream cannot be decoded: %v", err)
		return nil
	}
	if max := d.limits.MaxMetadata; max > 0 && int64(len(data)) > max {
		d.note(DiagWarning, s.Ref().Number, -1, "metadata is larger than MaxMetadata; ignored")
		return nil
	}
	return parseXMP(data)
}

// xnode is one element of the parsed packet.
type xnode struct {
	name  xml.Name
	attrs []xml.Attr
	kids  []*xnode
	text  strings.Builder
}

const (
	xmpMaxDepth = 128
	xmpMaxNodes = 1 << 20
)

func parseXMP(raw []byte) *XMP {
	x := &XMP{Raw: raw}
	root := parseXML(xmpUTF8(raw))
	if root == nil {
		return x
	}
	x.WellFormed = true
	const (
		nsDC    = "http://purl.org/dc/elements/1.1/"
		nsPDF   = "http://ns.adobe.com/pdf/1.3/"
		nsXMP   = "http://ns.adobe.com/xap/1.0/"
		nsPDFA  = "http://www.aiim.org/pdfa/ns/id/"
		nsPDFUA = "http://www.aiim.org/pdfua/ns/id/"
	)
	x.Title = root.alt(nsDC, "title")
	x.Creators = root.list(nsDC, "creator")
	x.Subjects = root.list(nsDC, "subject")
	x.Description = root.alt(nsDC, "description")
	x.Keywords, _ = root.simple(nsPDF, "Keywords")
	x.Producer, _ = root.simple(nsPDF, "Producer")
	x.CreatorTool, _ = root.simple(nsXMP, "CreatorTool")
	date := func(name string) time.Time {
		if s, ok := root.simple(nsXMP, name); ok {
			if t, ok := parseXMPDate(strings.TrimSpace(s)); ok {
				return t
			}
		}
		return time.Time{}
	}
	x.CreateDate, x.ModifyDate, x.MetadataDate = date("CreateDate"), date("ModifyDate"), date("MetadataDate")
	if s, ok := root.simple(nsPDFA, "part"); ok {
		x.PDFAPart = atoiSmall(s)
	}
	x.PDFAConformance, _ = root.simple(nsPDFA, "conformance")
	if s, ok := root.simple(nsPDFUA, "part"); ok {
		x.PDFUAPart = atoiSmall(s)
	}
	if s, ok := root.simple(nsPDFUA, "rev"); ok {
		x.PDFUARevision = atoiSmall(s)
	}
	return x
}

func atoiSmall(s string) int {
	s = strings.TrimSpace(s)
	n := 0
	for i := 0; i < len(s) && i < 9; i++ {
		if s[i] < '0' || s[i] > '9' {
			return 0
		}
		n = n*10 + int(s[i]-'0')
	}
	return n
}

// xmpUTF8 turns a UTF-16 packet (found by its byte-order mark, or by the zero
// bytes of ASCII text, ISO 32000-2 14.3.2 leaves the encoding to XMP) into UTF-8.
func xmpUTF8(b []byte) []byte {
	var order binary.ByteOrder
	switch {
	case len(b) >= 2 && b[0] == 0xfe && b[1] == 0xff:
		order, b = binary.BigEndian, b[2:]
	case len(b) >= 2 && b[0] == 0xff && b[1] == 0xfe:
		order, b = binary.LittleEndian, b[2:]
	case len(b) >= 4 && b[0] == 0 && b[1] == '<' && b[2] == 0:
		order = binary.BigEndian
	case len(b) >= 4 && b[0] == '<' && b[1] == 0 && b[2] == '?' && b[3] == 0:
		order = binary.LittleEndian
	case len(b) >= 4 && b[0] == '<' && b[1] == 0:
		order = binary.LittleEndian
	case len(b) >= 3 && b[0] == 0xef && b[1] == 0xbb && b[2] == 0xbf:
		return b[3:]
	default:
		return b
	}
	u := make([]uint16, 0, len(b)/2)
	for i := 0; i+1 < len(b); i += 2 {
		u = append(u, order.Uint16(b[i:]))
	}
	return []byte(string(utf16.Decode(u)))
}

// parseXML builds the element tree with an explicit stack. It returns nil
// when the text is not well-formed or has no root element.
func parseXML(b []byte) *xnode {
	dec := xml.NewDecoder(bytes.NewReader(b))
	dec.Strict = true
	dec.CharsetReader = func(_ string, in io.Reader) (io.Reader, error) { return in, nil }
	var root *xnode
	var stack []*xnode
	count := 0
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil
		}
		switch t := tok.(type) {
		case xml.StartElement:
			count++
			if len(stack) >= xmpMaxDepth || count > xmpMaxNodes {
				return nil
			}
			n := &xnode{name: t.Name, attrs: append([]xml.Attr(nil), t.Attr...)}
			if len(stack) == 0 {
				if root != nil {
					return nil // a second root element
				}
				root = n
			} else {
				p := stack[len(stack)-1]
				p.kids = append(p.kids, n)
			}
			stack = append(stack, n)
		case xml.EndElement:
			if len(stack) == 0 {
				return nil
			}
			stack = stack[:len(stack)-1]
		case xml.CharData:
			if len(stack) > 0 {
				top := stack[len(stack)-1]
				if top.text.Len() < 1<<20 {
					top.text.Write(t)
				}
			}
		}
	}
	if len(stack) != 0 {
		return nil
	}
	return root
}

// walk visits n and its descendants in document order without recursion.
func (n *xnode) walk(yield func(*xnode) bool) {
	stack := []*xnode{n}
	for len(stack) > 0 {
		c := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if !yield(c) {
			return
		}
		for i := len(c.kids) - 1; i >= 0; i-- {
			stack = append(stack, c.kids[i])
		}
	}
}

const nsRDF = "http://www.w3.org/1999/02/22-rdf-syntax-ns#"

// property finds the first element named ns:local, or failing that the first
// attribute of that name (XMP allows either form).
func (n *xnode) property(ns, local string) (el *xnode, attr string, ok bool) {
	var found *xnode
	n.walk(func(c *xnode) bool {
		if c.name.Space == ns && c.name.Local == local {
			found = c
			return false
		}
		return true
	})
	if found != nil {
		return found, "", true
	}
	n.walk(func(c *xnode) bool {
		for _, a := range c.attrs {
			if a.Name.Space == ns && a.Name.Local == local {
				attr, ok = a.Value, true
				return false
			}
		}
		return true
	})
	return nil, attr, ok
}

// simple is the text of a simple property.
func (n *xnode) simple(ns, local string) (string, bool) {
	el, attr, ok := n.property(ns, local)
	if !ok {
		return "", false
	}
	if el == nil {
		return attr, true
	}
	if li := el.items(); len(li) > 0 {
		return li[0].text.String(), true
	}
	return el.text.String(), true
}

// items are the rdf:li children of the property's rdf:Alt, rdf:Seq or rdf:Bag.
func (n *xnode) items() []*xnode {
	for _, k := range n.kids {
		if k.name.Space == nsRDF && (k.name.Local == "Alt" || k.name.Local == "Seq" || k.name.Local == "Bag") {
			var out []*xnode
			for _, li := range k.kids {
				if li.name.Space == nsRDF && li.name.Local == "li" {
					out = append(out, li)
				}
			}
			return out
		}
	}
	return nil
}

// alt reads a language alternative: x-default when present, else the first item.
func (n *xnode) alt(ns, local string) string {
	el, attr, ok := n.property(ns, local)
	if !ok {
		return ""
	}
	if el == nil {
		return attr
	}
	li := el.items()
	if len(li) == 0 {
		return el.text.String()
	}
	for _, it := range li {
		for _, a := range it.attrs {
			if a.Name.Local == "lang" && asciiEqualFold(a.Value, "x-default") {
				return it.text.String()
			}
		}
	}
	return li[0].text.String()
}

// list reads every item of an ordered or unordered array property.
func (n *xnode) list(ns, local string) []string {
	el, attr, ok := n.property(ns, local)
	if !ok {
		return nil
	}
	if el == nil {
		return []string{attr}
	}
	li := el.items()
	if len(li) == 0 {
		if s := el.text.String(); strings.TrimSpace(s) != "" {
			return []string{s}
		}
		return nil
	}
	out := make([]string, 0, len(li))
	for _, it := range li {
		out = append(out, it.text.String())
	}
	return out
}

// parseXMPDate reads the ISO 8601 profile XMP uses: YYYY, YYYY-MM,
// YYYY-MM-DD, with an optional THH:MM, :SS, .fraction and a zone (Z or ±HH:MM).
// A missing zone is UTC.
func parseXMPDate(s string) (time.Time, bool) {
	i := 0
	num := func(n int) (int, bool) {
		if i+n > len(s) {
			return 0, false
		}
		v := 0
		for k := 0; k < n; k++ {
			c := s[i+k]
			if c < '0' || c > '9' {
				return 0, false
			}
			v = v*10 + int(c-'0')
		}
		i += n
		return v, true
	}
	year, ok := num(4)
	if !ok {
		return time.Time{}, false
	}
	month, day, hour, minute, sec := 1, 1, 0, 0, 0
	if i < len(s) && s[i] == '-' {
		i++
		if month, ok = num(2); !ok {
			return time.Time{}, false
		}
		if i < len(s) && s[i] == '-' {
			i++
			if day, ok = num(2); !ok {
				return time.Time{}, false
			}
		}
	}
	if i < len(s) && (s[i] == 'T' || s[i] == 't') {
		i++
		if hour, ok = num(2); !ok {
			return time.Time{}, false
		}
		if i >= len(s) || s[i] != ':' {
			return time.Time{}, false
		}
		i++
		if minute, ok = num(2); !ok {
			return time.Time{}, false
		}
		if i < len(s) && s[i] == ':' {
			i++
			if sec, ok = num(2); !ok {
				return time.Time{}, false
			}
			if i < len(s) && s[i] == '.' {
				i++
				for i < len(s) && s[i] >= '0' && s[i] <= '9' {
					i++
				}
			}
		}
	}
	offset := 0
	if i < len(s) {
		switch s[i] {
		case 'Z', 'z':
			i++
		case '+', '-':
			sign := 1
			if s[i] == '-' {
				sign = -1
			}
			i++
			oh, ok := num(2)
			if !ok {
				return time.Time{}, false
			}
			om := 0
			if i < len(s) && s[i] == ':' {
				i++
				if om, ok = num(2); !ok {
					return time.Time{}, false
				}
			}
			if oh > 23 || om > 59 {
				return time.Time{}, false
			}
			offset = sign * (oh*3600 + om*60)
		}
	}
	if i != len(s) || month < 1 || month > 12 || day < 1 || day > daysIn(year, month) || hour > 23 || minute > 59 || sec > 60 {
		return time.Time{}, false
	}
	if sec == 60 {
		sec = 59
	}
	t := time.Date(year, time.Month(month), day, hour, minute, sec, 0, time.UTC)
	return t.Add(-time.Duration(offset) * time.Second), true
}
