package onepdf

// Language returns the catalog's /Lang, the document's natural language as a
// language tag such as "en-US" (ISO 32000-2 14.9.2.2), or "" when it is
// missing or empty.
func (d *Document) Language() string {
	s, _ := textOf(d.Catalog().Get("Lang"))
	return s
}

// IsTagged reports whether the catalog's /MarkInfo says the document is tagged
// (/Marked true, ISO 32000-2 14.7.1).
func (d *Document) IsTagged() bool {
	return d.Catalog().Dict("MarkInfo").Bool("Marked", false)
}

// StructTreeRoot returns the catalog's /StructTreeRoot dictionary, or nil
// when it is missing or not a dictionary. See Document.Structure for the tree as data.
func (d *Document) StructTreeRoot() *Dict { return d.Catalog().Dict("StructTreeRoot") }

// LibraryName is the product name, "OnePDF".
const LibraryName = "OnePDF"
