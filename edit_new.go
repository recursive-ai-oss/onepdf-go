package onepdf

import "fmt"

// New returns a new document with no pages, opened for editing: a catalog and an empty page tree, PDF 1.7.
// Add pages with InsertBlankPage, then save it with Save. The options are those of Open;
// WithEditing is implied.
func New(opts ...Option) (*Document, error) {
	objs := []string{
		"<</Type/Catalog/Pages 2 0 R>>",
		"<</Type/Pages/Kids[]/Count 0>>",
	}
	b := []byte("%PDF-1.7\n")
	offs := make([]int, len(objs))
	for i, o := range objs {
		offs[i] = len(b)
		b = append(b, fmt.Sprintf("%d 0 obj\n%s\nendobj\n", i+1, o)...)
	}
	xref := len(b)
	b = append(b, fmt.Sprintf("xref\n0 %d\n0000000000 65535 f \n", len(objs)+1)...)
	for _, o := range offs {
		b = append(b, fmt.Sprintf("%010d 00000 n \n", o)...)
	}
	b = append(b, fmt.Sprintf("trailer\n<</Size %d/Root 1 0 R>>\nstartxref\n%d\n%%%%EOF\n", len(objs)+1, xref)...)
	return OpenBytes(b, append(opts[:len(opts):len(opts)], WithEditing())...)
}
