package layout

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
)

// Style sheets of an SVG document: type, class, id and attribute selectors,
// the universal selector, descendant, child and sibling combinators, the
// pseudo-classes :first-child, :last-child, :only-child, :root, :nth-child()
// and :not(), !important and inherit. Rules inside at-rules are skipped.
// Custom properties (var()) are not supported.

type cssAttr struct {
	name, op, val string
}

type cssCompound struct {
	tag     string // "" or "*" matches any element
	id      string
	classes []string
	attrs   []cssAttr
	pseudos []cssPseudo
	comb    byte // how this compound relates to the one on its left: ' ', '>', '+', '~' (0 for the first)
}

type cssPseudo struct {
	name string
	a, b int          // for nth-child: an+b
	not  *cssCompound // for :not()
}

type cssDecl struct {
	prop, val string
	important bool
}

type cssRule struct {
	sel   []cssCompound
	decls []cssDecl
	spec  int
	order int
}

// parseSheet reads a style sheet. It counts rules against the limit as it goes.
func parseSheet(src string, order *int, rules *[]cssRule, limit int) error {
	src = stripCSSComments(src)
	i := 0
	for i < len(src) {
		for i < len(src) && (src[i] == ' ' || src[i] == '\t' || src[i] == '\n' || src[i] == '\r') {
			i++
		}
		if i >= len(src) {
			break
		}
		if src[i] == '@' {
			// An at-rule ends at ';' or after its block.
			j := i
			depth := 0
			for j < len(src) {
				if src[j] == '{' {
					depth++
				} else if src[j] == '}' {
					depth--
					if depth <= 0 {
						j++
						break
					}
				} else if src[j] == ';' && depth == 0 {
					j++
					break
				}
				j++
			}
			i = j
			continue
		}
		open := strings.IndexByte(src[i:], '{')
		if open < 0 {
			break
		}
		sels := src[i : i+open]
		i += open + 1
		end := strings.IndexByte(src[i:], '}')
		var body string
		if end < 0 {
			body, i = src[i:], len(src)
		} else {
			body, i = src[i:i+end], i+end+1
		}
		decls := parseDecls(body)
		for _, one := range strings.Split(sels, ",") {
			sel, spec, ok := parseSelector(strings.TrimSpace(one))
			if !ok {
				continue
			}
			if len(*rules)+1 > limit {
				return fmt.Errorf("%w: %w: more than %d style rules", ErrSVG, ErrLimit, limit)
			}
			*order++
			*rules = append(*rules, cssRule{sel: sel, decls: decls, spec: spec, order: *order})
		}
	}
	return nil
}

func stripCSSComments(s string) string {
	if !strings.Contains(s, "/*") {
		return s
	}
	var b strings.Builder
	for {
		i := strings.Index(s, "/*")
		if i < 0 {
			b.WriteString(s)
			break
		}
		b.WriteString(s[:i])
		j := strings.Index(s[i+2:], "*/")
		if j < 0 {
			break
		}
		s = s[i+2+j+2:]
	}
	return b.String()
}

func parseDecls(body string) []cssDecl {
	var out []cssDecl
	for _, d := range strings.Split(body, ";") {
		k, v, ok := strings.Cut(d, ":")
		if !ok {
			continue
		}
		k, v = asciiLower(strings.TrimSpace(k)), strings.TrimSpace(v)
		imp := false
		if j := strings.LastIndex(v, "!"); j >= 0 && asciiLower(strings.TrimSpace(v[j+1:])) == "important" {
			imp, v = true, strings.TrimSpace(v[:j])
		}
		if k != "" && v != "" {
			out = append(out, cssDecl{prop: k, val: v, important: imp})
		}
	}
	return out
}

func isIdentByte(c byte) bool {
	return c == '-' || c == '_' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= 0x80
}

// parseSelector reads one complex selector. ok is false for a selector this
// reader does not handle, whose rule is then ignored.
func parseSelector(s string) (sel []cssCompound, spec int, ok bool) {
	if s == "" {
		return nil, 0, false
	}
	i := 0
	comb := byte(0)
	for i < len(s) {
		for i < len(s) && s[i] == ' ' {
			i++
			if comb == 0 {
				comb = ' '
			}
		}
		if i >= len(s) {
			break
		}
		if c := s[i]; c == '>' || c == '+' || c == '~' {
			comb = c
			i++
			continue
		}
		if len(sel) == 0 {
			comb = 0
		} else if comb == 0 {
			return nil, 0, false
		}
		c, n, sp, ok := parseCompound(s[i:])
		if !ok || n == 0 {
			return nil, 0, false
		}
		c.comb = comb
		sel = append(sel, c)
		spec += sp
		i += n
		comb = 0
		if len(sel) > 64 {
			return nil, 0, false
		}
	}
	if len(sel) == 0 || comb != 0 {
		return nil, 0, false
	}
	return sel, spec, true
}

func parseCompound(s string) (c cssCompound, n int, spec int, ok bool) {
	i := 0
	ident := func() string {
		j := i
		for j < len(s) && isIdentByte(s[j]) {
			j++
		}
		r := s[i:j]
		i = j
		return r
	}
	if i < len(s) && s[i] == '*' {
		c.tag = "*"
		i++
	} else if i < len(s) && isIdentByte(s[i]) {
		c.tag = asciiLower(ident())
		spec++
	}
loop:
	for i < len(s) {
		switch s[i] {
		case '#':
			i++
			c.id = ident()
			spec += 10000
		case '.':
			i++
			c.classes = append(c.classes, ident())
			spec += 100
		case '[':
			j := strings.IndexByte(s[i:], ']')
			if j < 0 {
				return c, 0, 0, false
			}
			body := s[i+1 : i+j]
			i += j + 1
			a := cssAttr{}
			if k := strings.IndexAny(body, "=~|^$*"); k >= 0 {
				a.name = asciiLower(strings.TrimSpace(body[:k]))
				rest := body[k:]
				if strings.HasPrefix(rest, "=") {
					a.op, rest = "=", rest[1:]
				} else if len(rest) >= 2 && rest[1] == '=' {
					a.op, rest = rest[:2], rest[2:]
				} else {
					return c, 0, 0, false
				}
				a.val = strings.Trim(strings.TrimSpace(rest), "\"'")
			} else {
				a.name = asciiLower(strings.TrimSpace(body))
			}
			c.attrs = append(c.attrs, a)
			spec += 100
		case ':':
			i++
			if i < len(s) && s[i] == ':' {
				return c, 0, 0, false // pseudo-elements never match an element
			}
			name := asciiLower(ident())
			p := cssPseudo{name: name}
			if i < len(s) && s[i] == '(' {
				j := strings.IndexByte(s[i:], ')')
				if j < 0 {
					return c, 0, 0, false
				}
				arg := strings.TrimSpace(s[i+1 : i+j])
				i += j + 1
				switch name {
				case "nth-child":
					a, b, ok := parseNth(arg)
					if !ok {
						return c, 0, 0, false
					}
					p.a, p.b = a, b
				case "not":
					in, _, sp, ok := parseCompound(arg)
					if !ok {
						return c, 0, 0, false
					}
					p.not = &in
					spec += sp - 0
					c.pseudos = append(c.pseudos, p)
					continue loop
				default:
					return c, 0, 0, false
				}
			} else {
				switch name {
				case "first-child", "last-child", "only-child", "root":
				default:
					return c, 0, 0, false
				}
			}
			c.pseudos = append(c.pseudos, p)
			spec += 100
		default:
			break loop
		}
	}
	return c, i, spec, true
}

func parseNth(s string) (a, b int, ok bool) {
	s = strings.ReplaceAll(asciiLower(s), " ", "")
	switch s {
	case "odd":
		return 2, 1, true
	case "even":
		return 2, 0, true
	}
	if k := strings.IndexByte(s, 'n'); k >= 0 {
		as := s[:k]
		switch as {
		case "", "+":
			a = 1
		case "-":
			a = -1
		default:
			v, err := strconv.Atoi(as)
			if err != nil {
				return 0, 0, false
			}
			a = v
		}
		if rest := s[k+1:]; rest != "" {
			v, err := strconv.Atoi(rest)
			if err != nil {
				return 0, 0, false
			}
			b = v
		}
		return a, b, true
	}
	v, err := strconv.Atoi(s)
	return 0, v, err == nil
}

// cssMatcher matches rules against elements and counts the steps it takes.
type cssMatcher struct {
	steps, limit int
	err          error
	root         *svgNode
}

func (m *cssMatcher) step() bool {
	m.steps++
	if m.steps > m.limit {
		if m.err == nil {
			m.err = fmt.Errorf("%w: %w: more than %d style matching steps", ErrSVG, ErrLimit, m.limit)
		}
		return false
	}
	return true
}

func (m *cssMatcher) compound(c *cssCompound, n *svgNode) bool {
	if !m.step() {
		return false
	}
	if c.tag != "" && c.tag != "*" && c.tag != n.name {
		return false
	}
	if c.id != "" && n.attrs["id"] != c.id {
		return false
	}
	if len(c.classes) > 0 {
		have := strings.Fields(n.attrs["class"])
		for _, want := range c.classes {
			found := false
			for _, h := range have {
				if h == want {
					found = true
					break
				}
			}
			if !found {
				return false
			}
		}
	}
	for _, a := range c.attrs {
		v, ok := n.attrs[a.name]
		if !ok {
			return false
		}
		switch a.op {
		case "=":
			ok = v == a.val
		case "~=":
			ok = false
			for _, f := range strings.Fields(v) {
				if f == a.val {
					ok = true
				}
			}
		case "|=":
			ok = v == a.val || strings.HasPrefix(v, a.val+"-")
		case "^=":
			ok = a.val != "" && strings.HasPrefix(v, a.val)
		case "$=":
			ok = a.val != "" && strings.HasSuffix(v, a.val)
		case "*=":
			ok = a.val != "" && strings.Contains(v, a.val)
		}
		if !ok {
			return false
		}
	}
	for _, p := range c.pseudos {
		var ok bool
		switch p.name {
		case "first-child":
			ok = n.parent != nil && n.index == 0
		case "last-child":
			ok = n.parent != nil && n.index == n.parent.nElems-1
		case "only-child":
			ok = n.parent != nil && n.parent.nElems == 1
		case "root":
			ok = n == m.root
		case "nth-child":
			pos := n.index + 1
			if n.parent == nil {
				ok = false
			} else if p.a == 0 {
				ok = pos == p.b
			} else {
				d := pos - p.b
				ok = d%p.a == 0 && d/p.a >= 0
			}
		case "not":
			ok = !m.compound(p.not, n)
		}
		if !ok {
			return false
		}
	}
	return true
}

// elementBefore returns the previous element sibling of n.
func elementBefore(n *svgNode) *svgNode { return n.prevEl }

// match reports whether the complex selector sel[:k+1] matches n, trying
// the combinators right to left. Backtracking is bounded by the step budget.
func (m *cssMatcher) match(sel []cssCompound, k int, n *svgNode) bool {
	if m.err != nil || !m.compound(&sel[k], n) {
		return false
	}
	if k == 0 {
		return true
	}
	switch sel[k].comb {
	case '>':
		return n.parent != nil && m.match(sel, k-1, n.parent)
	case '+':
		p := elementBefore(n)
		return p != nil && m.match(sel, k-1, p)
	case '~':
		for p := elementBefore(n); p != nil; p = elementBefore(p) {
			if m.match(sel, k-1, p) {
				return true
			}
			if m.err != nil {
				return false
			}
		}
		return false
	default:
		for p := n.parent; p != nil; p = p.parent {
			if m.match(sel, k-1, p) {
				return true
			}
			if m.err != nil {
				return false
			}
		}
		return false
	}
}

// applyStyleSheets reads the document's style elements and writes what their
// rules set into the attributes of the elements they match, below the style
// attribute and above the presentation attributes (!important above both).
func (img *SVGImage) applyStyleSheets() error {
	var sheets []string
	total := 0
	var stack []*svgNode
	var all []*svgNode
	stack = append(stack, img.root)
	for len(stack) > 0 {
		n := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if n.name == "#text" {
			continue
		}
		all = append(all, n)
		if n.name == "style" {
			if t := strings.ToLower(strings.TrimSpace(n.attrs["type"])); t != "" && t != "text/css" {
				continue
			}
			var sb strings.Builder
			for _, c := range n.children {
				if c.name == "#text" {
					sb.WriteString(c.text)
				}
			}
			total += sb.Len()
			if total > img.limits.MaxCSSBytes {
				return fmt.Errorf("%w: %w: style sheets of more than %d bytes", ErrSVG, ErrLimit, img.limits.MaxCSSBytes)
			}
			sheets = append(sheets, sb.String())
		}
		for i := len(n.children) - 1; i >= 0; i-- {
			stack = append(stack, n.children[i])
		}
	}
	if len(sheets) == 0 {
		return nil
	}
	var rules []cssRule
	order := 0
	for _, sh := range sheets {
		if err := parseSheet(sh, &order, &rules, img.limits.MaxCSSRules); err != nil {
			return err
		}
	}
	if len(rules) == 0 {
		return nil
	}
	m := &cssMatcher{limit: img.limits.MaxCSSMatchSteps, root: img.root}
	type hit struct {
		d    cssDecl
		spec int
		ord  int
	}
	for _, n := range all {
		var hits []hit
		for ri := range rules {
			r := &rules[ri]
			if m.match(r.sel, len(r.sel)-1, n) {
				for _, d := range r.decls {
					hits = append(hits, hit{d, r.spec, r.order})
				}
			}
			if m.err != nil {
				return m.err
			}
		}
		if len(hits) == 0 {
			continue
		}
		// Ascending precedence: important last, then specificity, then order.
		sort.SliceStable(hits, func(i, j int) bool {
			a, b := hits[i], hits[j]
			if a.d.important != b.d.important {
				return !a.d.important
			}
			if a.spec != b.spec {
				return a.spec < b.spec
			}
			return a.ord < b.ord
		})
		for _, h := range hits {
			if n.important[h.d.prop] && !h.d.important {
				continue
			}
			n.attrs[h.d.prop] = h.d.val
			if h.d.important {
				if n.important == nil {
					n.important = map[string]bool{}
				}
				n.important[h.d.prop] = true
			}
		}
	}
	return nil
}
