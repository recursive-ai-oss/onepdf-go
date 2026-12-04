package tag_test

import (
	"bytes"
	"fmt"
)

// pdfWith builds a one-page file whose content stream is content; extra objects start at number 5.
func pdfWith(content, pageEntries string, extra ...string) []byte {
	var b bytes.Buffer
	b.WriteString("%PDF-1.7\n")
	offs := make([]int, 5+len(extra))
	obj := func(n int, body string) {
		offs[n] = b.Len()
		fmt.Fprintf(&b, "%d 0 obj\n%s\nendobj\n", n, body)
	}
	obj(1, "<</Type /Catalog/Pages 2 0 R>>")
	obj(2, "<</Type /Pages/Kids [3 0 R]/Count 1>>")
	obj(3, "<</Type /Page/Parent 2 0 R/MediaBox [0 0 100 100]/Contents 4 0 R"+pageEntries+">>")
	obj(4, fmt.Sprintf("<</Length %d>>\nstream\n%s\nendstream", len(content), content))
	for i, body := range extra {
		obj(5+i, body)
	}
	x := b.Len()
	fmt.Fprintf(&b, "xref\n0 %d\n0000000000 65535 f \n", len(offs))
	for _, o := range offs[1:] {
		fmt.Fprintf(&b, "%010d 00000 n \n", o)
	}
	fmt.Fprintf(&b, "trailer\n<</Size %d/Root 1 0 R>>\nstartxref\n%d\n%%%%EOF\n", len(offs), x)
	return b.Bytes()
}
