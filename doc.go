// Package onepdf reads, edits, signs and creates PDF files in pure Go, with no cgo.
// It opens and repairs files, extracts text, fills forms, redacts, tags and converts to
// PDF/A and PDF/UA (in subpackages), and treats every file as untrusted: it is written
// not to panic or hang on any input.
//
// It has no dependencies. Open a document from a file, a byte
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
// # Editing and saving
//
// A document opened with WithEditing can be changed: Dict.Set and Dict.Delete,
// Array.Append, Insert, SetAt, RemoveAt and Clear, Stream.SetData and
// SetStoredBytes change objects in place, and Document.AddObject, SetObject and
// RemoveObject add, replace and free indirect objects. SetInfo, SetXMP,
// AttachFile, InsertBlankPage and RemovePage are the document-level edits built
// on them. An editable document keeps every object it reads in memory, and each
// change marks the indirect object it lives in, however deeply nested, so that
// nothing is lost and an incremental save knows what to write. A value that is
// already an indirect object is stored as its reference, a stream with no
// document is added as a new object, and a value of another document is refused
// with ErrArgument. Changes on a document opened without WithEditing, or on an
// object of an earlier Revision, return ErrNotEditable. Editing is for one
// goroutine at a time; reading stays concurrent.
//
// Save writes a new, clean file (classic table, or cross-reference stream with
// object streams); SaveIncremental appends an update to the original bytes.
// Both take SaveOption values (WithXRefFormat, WithObjectStreams,
// WithCompressedStreams, WithMinimumVersion, WithDocumentID, WithEncryption and
// WithoutEncryption). The same document and options give the same bytes,
// except that encryption uses random salts and vectors. New makes an empty
// editable document.
//
// # Hostile input
//
// A PDF is untrusted input. Limits bound object counts, nesting and decoded
// stream sizes, and are checked before memory is allocated. Errors match one of
// the category values ErrFormat, ErrLimit, ErrPassword, ErrEncryption,
// ErrSourceChanged and ErrUnsupported with errors.Is; FormatError,
// LimitError and PasswordError (which tells a missing password from a wrong
// one) carry detail for errors.As. Nothing in this package runs document code
// or touches the network.
//
// # Contexts
//
// Every call that loops over pages, objects or streams has an XxxContext twin whose first parameter is a
// context.Context; it stops with an error wrapping the context's error. A nil context is treated as
// context.Background in every exported function and method of every package that takes one, so passing nil never
// panics.
//
// # Concurrency
//
// Any number of goroutines may read one Document: Page, Pages, Object,
// Resolve, Interpret, text extraction and Save are safe together. Editing is
// for one goroutine at a time: the mutators (Dict.Set, Dict.Delete, the Array
// mutators, Stream.SetData, AddObject, SetObject, RemoveObject, SetInfo, SetXMP,
// the page operations, form filling, annotation and content creation) must not
// run while another goroutine reads or saves the same document. Builders
// (ContentBuilder, DocumentWriter and the pages and forms they make) belong to
// one goroutine each.
package onepdf
