// Package onepdf reads PDF files.
//
// It is pure Go with no dependencies. Open a document from a file, a byte
// slice or an io.ReaderAt:
//
//	doc, err := onepdf.OpenFile("report.pdf")
//	if err != nil { ... }
//	defer doc.Close()
//	fmt.Println(doc.Version(), doc.PageCount())
//
// # Objects
//
// The document is a graph of objects (ISO 32000-2 7.3). Object is a closed
// interface over Bool, Int, Real, String, Name, Ref, *Array, *Dict and *Stream;
// the PDF null object is Go's nil. Dict and Array getters follow indirect
// references for you (Get, Int, Name, ...) and have a Raw form that returns
// what the file stored. Document.Object gives any object by number.
//
// # Structure
//
// Open reads the cross-reference tables and streams, hybrid-reference files and
// the /Prev chain of incremental updates, and loads objects lazily. Every
// update is a Revision whose objects, trailer and catalog can be read as they
// were. Linearized files read like any other file.
//
// # Hostile input
//
// A PDF is untrusted input. Limits bound object counts, nesting and decoded
// stream sizes, and are checked before memory is allocated. Errors match one of
// the category values ErrFormat, ErrLimit, ErrPassword, ErrEncryption,
// ErrSourceChanged and ErrUnsupported with errors.Is; FormatError and
// LimitError carry detail for errors.As. Nothing in this package runs
// document code or touches the network.
//
// A Document is safe for concurrent use.
package onepdf
