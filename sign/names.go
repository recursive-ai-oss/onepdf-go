package sign

// A field's full name is the /T of every field above it and its own (ISO
// 32000-2 12.7.4.2). Many fields share the ones above them and a /T can be
// long, so the parts are kept as written and linked, not joined: a name is
// decoded only as far as a lock or a message needs.

import (
	"slices"
	"strings"
	"unicode/utf8"

	"recursiveai.org/go/onepdf"
)

// fieldName is one part of a name and what stands above it. The nil name is empty.
type fieldName struct {
	up    *fieldName
	part  onepdf.String // /T as stored
	depth int
	// This part, or one above it, is a /T that is no string: the name cannot
	// be compared, so it counts as every name, and every lock covers it.
	unread bool
	// The name as it is compared (samename.go), once asked for.
	canon    *nameNode
	compared bool
}

type nameKey struct {
	num int
	up  *fieldName
}

// join returns the name of field d, whose /T is part, under up. The same field
// under the same name in one revision gives the same value.
func (v *view) join(up *fieldName, d *onepdf.Dict, part onepdf.String) *fieldName {
	key := nameKey{d.Ref().Number, up}
	if n := v.names[key]; n != nil && key.num != 0 {
		return n
	}
	n := &fieldName{up: up, part: part, depth: 1}
	if up != nil {
		n.depth += up.depth
		n.unread = up.unread
	}
	if key.num != 0 {
		if v.names == nil {
			v.names = map[nameKey]*fieldName{}
		}
		v.names[key] = n
	}
	return n
}

// named returns the name of field d under up: up itself where d has no /T.
func (v *view) named(up *fieldName, d *onepdf.Dict) *fieldName {
	switch t := d.Get("T").(type) {
	case nil:
		return up
	case onepdf.String:
		return v.join(up, d, t)
	}
	n := v.join(up, d, "")
	n.unread = true
	return n
}

// parts returns the parts of n from the top, once they are paid for.
func (st *stepper) parts(n *fieldName) ([]onepdf.String, bool) {
	if n == nil {
		return nil, true
	}
	if !st.spend(n.depth >> 2) {
		return nil, false
	}
	out := make([]onepdf.String, 0, n.depth)
	for ; n != nil; n = n.up {
		out = append(out, n.part)
	}
	slices.Reverse(out)
	return out, true
}

// textStart returns the text of s, or at least its first want bytes. It reports
// false once the budget has run out.
func (st *stepper) textStart(s onepdf.String, want int) (string, bool) {
	// No byte of text takes more than two of the string, but for the escapes
	// that are left out of it (ISO 32000-2 7.9.2.2): those need the whole.
	if n := (2*want + 16) &^ 1; n < len(s) && strings.IndexByte(string(s[:n]), 0x1b) < 0 {
		if !st.spend(n >> 6) {
			return "", false
		}
		return s[:n].Text(), true
	}
	if !st.spend(len(s) >> 6) {
		return "", false
	}
	return s.Text(), true
}

// maxShownName bounds the name a message quotes.
const maxShownName = 256

// title returns the name as a message quotes it, a long one cut short.
func (st *stepper) title(n *fieldName) string {
	parts, ok := st.parts(n)
	if !ok {
		return ""
	}
	var b strings.Builder
	for _, p := range parts {
		if b.Len() > 0 {
			b.WriteByte('.')
		}
		text, ok := st.textStart(p, maxShownName+1-b.Len())
		if !ok {
			break
		}
		if b.Len()+len(text) > maxShownName {
			cut := max(maxShownName-b.Len(), 0)
			for cut > 0 && !utf8.RuneStart(text[cut]) {
				cut--
			}
			b.WriteString(text[:cut])
			b.WriteString("…")
			break
		}
		b.WriteString(text)
	}
	return b.String()
}
