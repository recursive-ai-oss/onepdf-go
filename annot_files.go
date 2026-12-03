package onepdf

import (
	"iter"
	"time"
)

// EmbeddedFile is a file attached to the document (ISO 32000-2 7.11.4): an
// entry of the /EmbeddedFiles name tree, or the file of a file-attachment
// annotation. The listing reads only the file specification; the bytes are
// read on request with Content.
type EmbeddedFile struct {
	doc *Document
	// Name is the file name: the specification's /UF, else its /F.
	Name string
	// Description is /Desc, or "".
	Description string
	// MIMEType is the embedded stream's /Subtype, such as "application/pdf", or "".
	MIMEType string
	// Size is /Params /Size, the size the writer states; it is not checked against the data.
	Size Opt[int64]
	// CheckSum is /Params /CheckSum, the MD5 digest the writer states, or nil. It is not verified.
	CheckSum []byte
	// Created and Modified are /Params /CreationDate and /ModDate in UTC; the zero time when absent.
	Created, Modified time.Time
	// Relationship is /AFRelationship (ISO 32000-2 14.13), such as "Source" or "Data", or "".
	Relationship string
	// Page is the zero-based page of the attachment annotation that holds the
	// file, or -1 for a file of the name tree.
	Page int
	// Spec is the file specification dictionary.
	Spec *Dict

	stream *Stream
}

// HasContent reports whether the specification names an embedded stream.
func (f *EmbeddedFile) HasContent() bool { return f.stream != nil }

// Stream returns the embedded file stream, or nil when the specification has none.
func (f *EmbeddedFile) Stream() *Stream { return f.stream }

// Content decodes and returns the file's bytes. It returns nil and no error
// for a specification without an embedded stream. The decoded size is bounded
// by Limits.MaxDecodedStream; an over-limit file gives an error matching ErrLimit.
func (f *EmbeddedFile) Content() ([]byte, error) {
	if f.stream == nil {
		return nil, nil
	}
	return f.stream.Decode()
}

// newEmbeddedFile reads a file specification; nil when o is not one.
func (d *Document) newEmbeddedFile(o Object, page int) *EmbeddedFile {
	f := &EmbeddedFile{doc: d, Page: page}
	switch v := o.(type) {
	case String:
		f.Name = v.Text()
		return f
	case *Dict:
		f.Spec = v
	default:
		return nil
	}
	spec := f.Spec
	f.Name = fileSpecName(spec)
	if s, ok := spec.Text("Desc"); ok {
		f.Description = s.Text()
	}
	if n, ok := spec.Name("AFRelationship"); ok {
		f.Relationship = string(n)
	}
	if ef := spec.Dict("EF"); ef != nil {
		for _, k := range [...]string{"F", "UF", "DOS", "Mac", "Unix"} {
			if s := ef.Stream(k); s != nil {
				f.stream = s
				break
			}
		}
	}
	if f.stream != nil {
		if n, ok := f.stream.Dict().Name("Subtype"); ok {
			f.MIMEType = string(n)
		}
		if p := f.stream.Dict().Dict("Params"); p != nil {
			if n, ok := p.Get("Size").(Int); ok && n >= 0 {
				f.Size = Opt[int64]{int64(n), true}
			}
			if s, ok := p.Text("CheckSum"); ok {
				f.CheckSum = []byte(s)
			}
			if s, ok := p.Text("CreationDate"); ok {
				f.Created, _ = ParseDate(s.Text())
			}
			if s, ok := p.Text("ModDate"); ok {
				f.Modified, _ = ParseDate(s.Text())
			}
		}
	}
	return f
}

// EmbeddedFiles iterates over the files of the /Names /EmbeddedFiles name
// tree in tree order. An entry that is not a file specification is skipped.
func (d *Document) EmbeddedFiles() iter.Seq[*EmbeddedFile] {
	return func(yield func(*EmbeddedFile) bool) {
		root := d.Catalog().Dict("Names").Dict("EmbeddedFiles")
		for _, v := range nameTree(root) {
			if f := d.newEmbeddedFile(d.Resolve(v), -1); f != nil {
				if !yield(f) {
					return
				}
			}
		}
	}
}

// Attachments iterates over every attached file: the files of the name tree
// that EmbeddedFiles lists, then the files of file-attachment annotations page
// by page (their Page field says which). Use EmbeddedFiles for the name tree
// alone.
func (d *Document) Attachments() iter.Seq[*EmbeddedFile] {
	return func(yield func(*EmbeddedFile) bool) {
		for f := range d.EmbeddedFiles() {
			if !yield(f) {
				return
			}
		}
		for p := range d.Pages() {
			for _, a := range p.Annotations() {
				if a.AttachedFile != nil && !yield(a.AttachedFile) {
					return
				}
			}
		}
	}
}
