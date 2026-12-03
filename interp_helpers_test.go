package onepdf

import (
	"fmt"
	"strings"
	"testing"
)

// interpFile describes a one-page document for interpreter tests: the page's
// content, its resource dictionary body and any further numbered objects
// (from 5 up) as full object bodies; a body starting with "stream:" followed
// by the dictionary entries, a newline and the data makes a stream.
type interpFile struct {
	content   string
	resources string
	pageExtra string
	catalog   string // further catalog entries
	objs      []string
}

func (f interpFile) bytes() []byte {
	b := newPDF("1.7")
	offs := map[int]int{0: 0}
	offs[1] = b.obj(1, 0, "<</Type/Catalog/Pages 2 0 R"+f.catalog+">>")
	offs[2] = b.obj(2, 0, "<</Type/Pages/Kids[3 0 R]/Count 1>>")
	offs[3] = b.obj(3, 0, fmt.Sprintf("<</Type/Page/Parent 2 0 R/MediaBox[0 0 100 100]/Contents 4 0 R/Resources<<%s>>%s>>", f.resources, f.pageExtra))
	offs[4] = b.stream(4, "", []byte(f.content))
	for i, o := range f.objs {
		n := 5 + i
		if rest, ok := strings.CutPrefix(o, "stream:"); ok {
			extra, data, _ := strings.Cut(rest, "\n")
			offs[n] = b.stream(n, extra, []byte(data))
		} else {
			offs[n] = b.obj(n, 0, o)
		}
	}
	b.table(offs, "/Size 64/Root 1 0 R")
	return b.bytes()
}

// run interprets page 0 into a display list text and the document.
func (f interpFile) run(t *testing.T, opts ...InterpretOption) (string, *Document) {
	t.Helper()
	d, err := OpenBytes(f.bytes())
	if err != nil {
		t.Fatal(err)
	}
	p, err := d.Page(0)
	if err != nil {
		t.Fatal(err)
	}
	l, err := p.InterpretToList(opts...)
	if err != nil {
		t.Fatalf("interpret: %v", err)
	}
	return l.Text(), d
}

func (f interpFile) text(t *testing.T, opts ...InterpretOption) string {
	t.Helper()
	s, _ := f.run(t, opts...)
	return s
}

// linesOf returns the display list lines that start with kind.
func linesOf(text, kind string) []string {
	var out []string
	for _, l := range strings.Split(text, "\n") {
		l = strings.TrimSpace(l)
		if l == kind || strings.HasPrefix(l, kind+" ") {
			out = append(out, l)
		}
	}
	return out
}
