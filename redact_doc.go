package onepdf

import (
	"recursiveai.org/go/onepdf/internal/hook"
	"strings"
	"unicode"
)

// Document-level parts of a redaction: metadata that repeats the removed text,
// scripts, embedded files and thumbnails.

// redFold lowers case for matching terms: simple Unicode folding, which is what a person means by "ignoring case".
func redFold(s string) string { return strings.Map(unicode.ToLower, s) }

// redTermHit reports whether s contains any term, ignoring case.
func redTermHit(s string, terms []string) bool {
	f := redFold(s)
	for _, t := range terms {
		if t != "" && strings.Contains(f, redFold(t)) {
			return true
		}
	}
	return false
}

// redactDocument does the parts of a redaction that are not about one page. It reports whether it changed anything.
func (d *Document) redactDocument(cfg *redCfg, res *hook.RedactResult) (bool, error) {
	changed := false
	cat := d.Catalog()
	if cat == nil {
		return false, nil
	}
	if len(cfg.terms) > 0 {
		n, err := d.redactMetadata(cat, cfg.terms)
		if err != nil {
			return false, err
		}
		res.MetadataCleared += n
		changed = changed || n > 0
	}
	if cfg.thumbnails {
		for pi := 0; pi < d.numPages() && pi < 1<<20; pi++ {
			if p, err := d.Page(pi); err == nil && p.dict.Has("Thumb") {
				p.dict.Delete("Thumb")
				changed = true
			}
		}
	}
	if cfg.javascript && d.redactJavaScript(cat) {
		changed = true
	}
	if cfg.embedded && d.redactEmbedded(cat) {
		changed = true
	}
	return changed, nil
}

// redIsScript reports whether an action, or one of the actions that follow it, runs JavaScript.
func redIsScript(a *Dict) bool {
	for n := 0; a != nil && n < 64; n++ {
		if s, _ := a.Name("S"); s == "JavaScript" || a.Has("JS") {
			return true
		}
		a = a.Dict("Next")
	}
	return false
}

// redStripScripts removes the script actions in /A and /AA of d and reports whether it removed any.
func redStripScripts(d *Dict, actionKeys ...string) bool {
	changed := false
	for _, k := range actionKeys {
		if a := d.Dict(k); a != nil && redIsScript(a) {
			d.Delete(k)
			changed = true
		}
	}
	if aa := d.Dict("AA"); aa != nil {
		for _, k := range aa.Keys() {
			if a := aa.Dict(k); a != nil && redIsScript(a) {
				aa.Delete(k)
				changed = true
			}
		}
		if aa.Len() == 0 {
			d.Delete("AA")
		}
	}
	return changed
}

func (d *Document) redactJavaScript(cat *Dict) bool {
	changed := false
	if names := cat.Dict("Names"); names != nil && names.Has("JavaScript") {
		names.Delete("JavaScript")
		changed = true
	}
	if oa := cat.Dict("OpenAction"); oa != nil && redIsScript(oa) {
		cat.Delete("OpenAction")
		changed = true
	}
	if redStripScripts(cat) {
		changed = true
	}
	for pi := 0; pi < d.numPages() && pi < 1<<20; pi++ {
		p, err := d.Page(pi)
		if err != nil {
			continue
		}
		if redStripScripts(p.dict) {
			changed = true
		}
		for _, a := range d.pageAnnotDicts(p) {
			if redStripScripts(a, "A") {
				changed = true
			}
		}
	}
	if af := cat.Dict("AcroForm"); af != nil {
		seen := map[*Dict]bool{}
		var stack []*Array
		if f := af.Array("Fields"); f != nil {
			stack = append(stack, f)
		}
		for len(stack) > 0 && len(seen) < 1<<20 {
			arr := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			for i := 0; i < arr.Len(); i++ {
				x, ok := arr.Get(i).(*Dict)
				if !ok || seen[x] {
					continue
				}
				seen[x] = true
				if redStripScripts(x, "A") {
					changed = true
				}
				if k := x.Array("Kids"); k != nil {
					stack = append(stack, k)
				}
			}
		}
	}
	return changed
}

func (d *Document) redactEmbedded(cat *Dict) bool {
	changed := false
	if names := cat.Dict("Names"); names != nil && names.Has("EmbeddedFiles") {
		names.Delete("EmbeddedFiles")
		changed = true
	}
	if cat.Has("AF") {
		cat.Delete("AF")
		changed = true
	}
	for pi := 0; pi < d.numPages() && pi < 1<<20; pi++ {
		p, err := d.Page(pi)
		if err != nil {
			continue
		}
		if p.dict.Has("AF") {
			p.dict.Delete("AF")
			changed = true
		}
		arr := p.dict.Array("Annots")
		if arr == nil {
			continue
		}
		drop := map[*Dict]bool{}
		for _, a := range d.pageAnnotDicts(p) {
			if st, _ := a.Name("Subtype"); st == "FileAttachment" {
				drop[a] = true
				if pop := a.Dict("Popup"); pop != nil {
					drop[pop] = true
				}
			}
		}
		if len(drop) == 0 {
			continue
		}
		for i := arr.Len() - 1; i >= 0; i-- {
			if x, ok := arr.Get(i).(*Dict); ok && drop[x] {
				arr.RemoveAt(i)
				changed = true
			}
		}
	}
	return changed
}

// redactMetadata clears the document information, the XMP packet and the outline titles that hold a term.
func (d *Document) redactMetadata(cat *Dict, terms []string) (int, error) {
	n := 0
	if info := d.trailer.Dict("Info"); info != nil {
		for _, k := range info.Keys() {
			if s, ok := info.Get(k).(String); ok && redTermHit(s.Text(), terms) {
				if err := info.Delete(k); err != nil {
					return n, err
				}
				n++
			}
		}
	}
	if md := cat.Stream("Metadata"); md != nil {
		data, err := md.Decode()
		if err != nil {
			return n, &hook.RedactError{Page: -1, Reason: hook.RedactMetadataUnreadable, Message: "the XMP metadata could not be decoded"}
		}
		out, k := redCleanXMP(data, terms)
		if k > 0 {
			if err := md.SetData(out, false); err != nil {
				return n, err
			}
			n += k
		}
	}
	if ol := cat.Dict("Outlines"); ol != nil {
		seen := map[*Dict]bool{ol: true}
		stack := []*Dict{ol}
		for len(stack) > 0 && len(seen) < 1<<22 {
			cur := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			for c, i := cur.Dict("First"), 0; c != nil && !seen[c] && i < 1<<20; c, i = c.Dict("Next"), i+1 {
				seen[c] = true
				if s, ok := c.Get("Title").(String); ok && redTermHit(s.Text(), terms) {
					if err := c.Set("Title", String("")); err != nil {
						return n, err
					}
					n++
				}
				stack = append(stack, c)
			}
		}
	}
	return n, nil
}

// redCleanXMP clears the text nodes and attribute values of an XMP packet that hold a term and returns the
// new packet and how many it cleared. It reads the markup as tags and text only, which is enough because a
// cleared value is simply gone: nothing is parsed into a tree and written back.
func redCleanXMP(data []byte, terms []string) ([]byte, int) {
	out := make([]byte, 0, len(data))
	n := 0
	i := 0
	for i < len(data) {
		if data[i] != '<' {
			j := i
			for j < len(data) && data[j] != '<' {
				j++
			}
			if redTermHit(string(data[i:j]), terms) {
				n++
			} else {
				out = append(out, data[i:j]...)
			}
			i = j
			continue
		}
		// A tag, comment, processing instruction or CDATA section.
		switch {
		case strings.HasPrefix(string(data[i:min(i+4, len(data))]), "<!--"):
			j := indexFrom(data, i, "-->")
			out = append(out, data[i:j]...)
			i = j
			continue
		case strings.HasPrefix(string(data[i:min(i+9, len(data))]), "<![CDATA["):
			j := indexFrom(data, i, "]]>")
			body := string(data[i+9 : max(i+9, j-3)])
			if redTermHit(body, terms) {
				n++
				out = append(out, "<![CDATA[]]>"...)
			} else {
				out = append(out, data[i:j]...)
			}
			i = j
			continue
		case i+1 < len(data) && data[i+1] == '?':
			j := indexFrom(data, i, "?>")
			out = append(out, data[i:j]...)
			i = j
			continue
		}
		j := i + 1
		var q byte
		for j < len(data) {
			c := data[j]
			if q != 0 {
				if c == q {
					q = 0
				}
			} else if c == '"' || c == '\'' {
				q = c
			} else if c == '>' {
				break
			}
			j++
		}
		if j < len(data) {
			j++
		}
		tag, k := redCleanTag(data[i:j], terms)
		out = append(out, tag...)
		n += k
		i = j
	}
	return out, n
}

func indexFrom(data []byte, from int, end string) int {
	if k := strings.Index(string(data[from:]), end); k >= 0 {
		return from + k + len(end)
	}
	return len(data)
}

// redCleanTag drops the attributes of one tag whose value holds a term.
func redCleanTag(tag []byte, terms []string) ([]byte, int) {
	out := make([]byte, 0, len(tag))
	n := 0
	i := 0
	// The tag name.
	for i < len(tag) && tag[i] != ' ' && tag[i] != '\t' && tag[i] != '\n' && tag[i] != '\r' && tag[i] != '>' && tag[i] != '/' {
		i++
	}
	out = append(out, tag[:i]...)
	for i < len(tag) {
		c := tag[i]
		if c == ' ' || c == '\t' || c == '\n' || c == '\r' {
			// An attribute: name, =, quoted value.
			ws := i
			for i < len(tag) && (tag[i] == ' ' || tag[i] == '\t' || tag[i] == '\n' || tag[i] == '\r') {
				i++
			}
			for i < len(tag) && tag[i] != '=' && tag[i] != ' ' && tag[i] != '>' && tag[i] != '/' {
				i++
			}
			if i < len(tag) && tag[i] == '=' && i+1 < len(tag) && (tag[i+1] == '"' || tag[i+1] == '\'') {
				q := tag[i+1]
				e := i + 2
				for e < len(tag) && tag[e] != q {
					e++
				}
				if e < len(tag) {
					e++
				}
				val := string(tag[i+2 : max(i+2, e-1)])
				if redTermHit(val, terms) {
					n++
				} else {
					out = append(out, tag[ws:e]...)
				}
				i = e
				continue
			}
			out = append(out, tag[ws:i]...)
			continue
		}
		out = append(out, c)
		i++
	}
	return out, n
}
