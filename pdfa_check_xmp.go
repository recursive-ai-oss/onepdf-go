package onepdf

import "strings"

// pdfaPredefinedXMP lists the namespaces whose properties a PDF/A file may use without an extension schema
// (ISO 19005-2 6.6.2.3.1 and the predefined schemas of ISO 16684-1 and the PDF/A technical notes).
var pdfaPredefinedXMP = map[string]bool{
	XMPNSDublinCore: true, XMPNSBasic: true, XMPNSPDF: true, XMPNSPDFA: true, XMPNSMediaManagement: true,
	XMPNSPDFAExtension:                               true,
	"http://ns.adobe.com/xap/1.0/rights/":            true,
	"http://ns.adobe.com/xap/1.0/bj/":                true,
	"http://ns.adobe.com/xap/1.0/t/pg/":              true,
	"http://ns.adobe.com/photoshop/1.0/":             true,
	"http://ns.adobe.com/tiff/1.0/":                  true,
	"http://ns.adobe.com/exif/1.0/":                  true,
	"http://ns.adobe.com/xmp/1.0/DynamicMedia/":      true,
	"http://ns.adobe.com/xap/1.0/sType/ResourceRef#": true,
	"http://ns.adobe.com/xap/1.0/g/img/":             true,
	"http://www.npes.org/pdfx/ns/id/":                true,
}

// xmpChecks reports properties the XMP packet cannot have in a PDF/A file: a property outside the predefined
// schemas that no extension schema in the packet declares, and a date property that is not an ISO 8601 date
// (6.6.2.3.1). It reads the packet once and touches no other part of the document.
func (c *pdfaCheck) xmpChecks(raw []byte, mnum int) {
	p, err := ParseXMPPacket(raw)
	if err != nil {
		return
	}
	declared := map[string]bool{}
	for _, pr := range p.props {
		if pr.ns == XMPNSPDFAExtension && pr.name == "schemas" {
			pr.node.walk(func(n *xnode) bool {
				if n.name.Space == XMPNSPDFASchema && n.name.Local == "namespaceURI" {
					declared[strings.TrimSpace(n.text.String())] = true
				}
				return true
			})
		}
	}
	undeclared := map[string]bool{}
	for _, pr := range p.props {
		if !pdfaPredefinedXMP[pr.ns] && !declared[pr.ns] && !undeclared[pr.ns] {
			undeclared[pr.ns] = true
			c.add("6.6.2.3.1", "xmpschema", mnum, "the XMP property %s is in the namespace %s, which is not predefined and has no extension schema", pr.name, pr.ns)
		}
		if pr.ns == XMPNSBasic && (pr.name == "CreateDate" || pr.name == "ModifyDate" || pr.name == "MetadataDate") {
			if v, ok := p.Text(pr.ns, pr.name); ok && !xmpValidDate(strings.TrimSpace(v)) {
				c.add("6.6.2.3.1", "xmpdate", mnum, "xmp:%s is %q, which is not a date", pr.name, v)
			}
		}
	}
}

// xmpValidDate accepts the XMP date forms: YYYY, YYYY-MM, YYYY-MM-DD, each optionally followed by
// Thh:mm, Thh:mm:ss or Thh:mm:ss.s and a zone (Z or +hh:mm, -hh:mm).
func xmpValidDate(s string) bool {
	digits := func(t string, n int) (int, string, bool) {
		if len(t) < n {
			return 0, t, false
		}
		v := 0
		for i := 0; i < n; i++ {
			if t[i] < '0' || t[i] > '9' {
				return 0, t, false
			}
			v = v*10 + int(t[i]-'0')
		}
		return v, t[n:], true
	}
	_, s, ok := digits(s, 4)
	if !ok {
		return false
	}
	if s == "" {
		return true
	}
	for _, step := range []struct {
		sep byte
		max int
	}{{'-', 12}, {'-', 31}} {
		if s == "" {
			return true
		}
		if s[0] != step.sep {
			if s[0] == 'T' {
				break
			}
			return false
		}
		v, rest, ok := digits(s[1:], 2)
		if !ok || v < 1 || v > step.max {
			return false
		}
		s = rest
	}
	if s == "" {
		return true
	}
	if s[0] != 'T' {
		return false
	}
	h, s2, ok := digits(s[1:], 2)
	if !ok || h > 23 || len(s2) == 0 || s2[0] != ':' {
		return false
	}
	m, s2, ok := digits(s2[1:], 2)
	if !ok || m > 59 {
		return false
	}
	if len(s2) > 0 && s2[0] == ':' {
		sec, rest, ok := digits(s2[1:], 2)
		if !ok || sec > 60 {
			return false
		}
		s2 = rest
		if len(s2) > 0 && s2[0] == '.' {
			i := 1
			for i < len(s2) && s2[i] >= '0' && s2[i] <= '9' {
				i++
			}
			if i == 1 {
				return false
			}
			s2 = s2[i:]
		}
	}
	switch {
	case s2 == "Z":
		return true
	case len(s2) == 6 && (s2[0] == '+' || s2[0] == '-') && s2[3] == ':':
		zh, _, ok1 := digits(s2[1:], 2)
		zm, _, ok2 := digits(s2[4:], 2)
		return ok1 && ok2 && zh <= 23 && zm <= 59
	}
	return false
}
