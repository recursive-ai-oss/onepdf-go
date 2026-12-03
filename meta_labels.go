package onepdf

import (
	"sort"
	"strings"
)

// LabelStyle is the numbering style of a page-label range (ISO 32000-2 12.4.2, Table 159).
type LabelStyle byte

// Numbering styles. LabelNone numbers nothing: the label is the prefix alone.
const (
	LabelNone       LabelStyle = 0
	LabelDecimal    LabelStyle = 'D'
	LabelUpperRoman LabelStyle = 'R'
	LabelLowerRoman LabelStyle = 'r'
	LabelUpperAlpha LabelStyle = 'A'
	LabelLowerAlpha LabelStyle = 'a'
)

// LabelRange is one entry of the page-label tree: pages from FirstPage (zero-based) until the next range.
type LabelRange struct {
	FirstPage int
	Style     LabelStyle
	// Prefix is put before the number.
	Prefix string
	// Start is the number of the first page in the range, at least 1.
	Start int
}

// PageLabels is the document's page-label tree (ISO 32000-2 12.4.2).
type PageLabels struct {
	ranges []LabelRange
}

// PageLabels returns the page labels the catalog's /PageLabels number tree
// defines, or nil when the catalog has none. Ranges are in page order; a
// damaged entry (not a dictionary, a negative first page) is skipped and two
// ranges for one page keep the first in the tree.
func (d *Document) PageLabels() *PageLabels {
	d.model.mu.Lock()
	defer d.model.mu.Unlock()
	if d.model.labelsDone {
		return d.model.labels
	}
	d.model.labelsDone = true
	cat := d.Catalog()
	root := cat.Dict("PageLabels")
	if root == nil {
		return nil
	}
	l := &PageLabels{}
	seen := map[int]bool{}
	for k, v := range numberTree(root) {
		if k < 0 || k > 1<<31-1 || seen[int(k)] {
			continue
		}
		e, ok := d.resolveAt(v, d.newest).(*Dict)
		if !ok {
			continue
		}
		r := LabelRange{FirstPage: int(k), Start: 1}
		if n, ok := e.Name("S"); ok && len(n) == 1 {
			switch LabelStyle(n[0]) {
			case LabelDecimal, LabelUpperRoman, LabelLowerRoman, LabelUpperAlpha, LabelLowerAlpha:
				r.Style = LabelStyle(n[0])
			}
		}
		if s, ok := e.String("P"); ok {
			r.Prefix = s.Text()
		}
		if st := e.Int("St", 1); st >= 1 && st <= 1<<30 {
			r.Start = int(st)
		}
		seen[int(k)] = true
		l.ranges = append(l.ranges, r)
	}
	sort.SliceStable(l.ranges, func(i, j int) bool { return l.ranges[i].FirstPage < l.ranges[j].FirstPage })
	d.model.labels = l
	return l
}

// Ranges returns the label ranges in page order. The slice must not be modified.
func (l *PageLabels) Ranges() []LabelRange {
	if l == nil {
		return nil
	}
	return l.ranges
}

// Label returns the label of page i (zero-based). A page before the first
// range, or any page of a document with no ranges, is labelled with its
// decimal number, i+1.
func (l *PageLabels) Label(i int) string {
	if l == nil || len(l.ranges) == 0 || i < l.ranges[0].FirstPage {
		return itoa(i + 1)
	}
	k := sort.Search(len(l.ranges), func(k int) bool { return l.ranges[k].FirstPage > i }) - 1
	r := l.ranges[k]
	n := r.Start + (i - r.FirstPage)
	switch r.Style {
	case LabelDecimal:
		return r.Prefix + itoa(n)
	case LabelUpperRoman:
		return r.Prefix + roman(n, true)
	case LabelLowerRoman:
		return r.Prefix + roman(n, false)
	case LabelUpperAlpha:
		return r.Prefix + alpha(n, true)
	case LabelLowerAlpha:
		return r.Prefix + alpha(n, false)
	}
	return r.Prefix
}

// Label returns the page's label, and false when the document has no page-label tree.
func (p *Page) Label() (string, bool) {
	l := p.doc.PageLabels()
	if l == nil {
		return "", false
	}
	return l.Label(p.index), true
}

func roman(n int, upper bool) string {
	vals := [...]int{1000, 900, 500, 400, 100, 90, 50, 40, 10, 9, 5, 4, 1}
	syms := [...]string{"M", "CM", "D", "CD", "C", "XC", "L", "XL", "X", "IX", "V", "IV", "I"}
	var sb strings.Builder
	for i, v := range vals {
		if i == 0 && n > 1<<16 {
			// Absurd values would make a huge run of M; fall back to digits.
			return itoa(n)
		}
		for n >= v {
			sb.WriteString(syms[i])
			n -= v
		}
	}
	s := sb.String()
	if !upper {
		s = strings.Map(func(r rune) rune { return r + 'a' - 'A' }, s)
	}
	return s
}

// alpha numbers 1..26 as A..Z, then 27 as AA, 28 as BB: the letter repeats
// once per pass through the alphabet (ISO 32000-2 12.4.2, Table 159).
func alpha(n int, upper bool) string {
	n--
	c := byte('a')
	if upper {
		c = 'A'
	}
	reps := n/26 + 1
	if reps > 1<<12 {
		return itoa(n + 1)
	}
	return strings.Repeat(string(rune(c)+rune(n%26)), reps)
}
