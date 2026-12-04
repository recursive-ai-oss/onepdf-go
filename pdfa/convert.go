package pdfa

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"

	"recursiveai.org/go/onepdf"
	"recursiveai.org/go/onepdf/internal/conform"
)

// ChangeKind says what kind of repair a conversion made.
type ChangeKind int

// The kinds of change a conversion reports.
const (
	ChangeEncryptionRemoved ChangeKind = iota + 1
	ChangeActionsRemoved
	ChangeAnnotationsRemoved
	ChangeEmbeddedFilesRemoved
	ChangeEmbeddedFilesCompleted
	ChangeExternalReferencesRemoved
	ChangeStreamsRecompressed
	ChangeFontsEmbedded
	ChangeFontsRepaired
	ChangeOutputIntentAdded
	ChangeColourSpacesAdded
	ChangeForbiddenEntriesRemoved
	ChangeMetadataWritten
	ChangeMetadataRemoved
)

// The numbering must match the engine's.
var _ = [1]struct{}{}[int(ChangeMetadataRemoved)-int(conform.MetadataRemoved)]

var changeNames = [...]string{"", "EncryptionRemoved", "ActionsRemoved", "AnnotationsRemoved", "EmbeddedFilesRemoved",
	"EmbeddedFilesCompleted", "ExternalReferencesRemoved", "StreamsRecompressed", "FontsEmbedded", "FontsRepaired",
	"OutputIntentAdded", "ColourSpacesAdded", "ForbiddenEntriesRemoved", "MetadataWritten", "MetadataRemoved"}

// String returns the kind's name, such as "FontsEmbedded", or "Unknown".
func (k ChangeKind) String() string {
	if k > 0 && int(k) < len(changeNames) {
		return changeNames[k]
	}
	return "Unknown"
}

// Change is one kind of repair and how often it was made.
type Change struct {
	Kind ChangeKind
	// Count is the number of objects or entries changed.
	Count int
	// Description says what was done in words.
	Description string
}

// Conversion is what a conversion did.
type Conversion struct {
	// Changes lists the repairs by kind, in the order the kinds first occurred. A file that needed none has none.
	Changes []Change
	// Warnings lists changes a reader may notice: a stand-in font, a removed signature, a private-use mapping.
	Warnings []string
	// Profile names the flavour written, such as "PDF/A-2b".
	Profile string
}

func (c config) convert() conform.Convert {
	return conform.Convert{
		PDFA:       conform.PDFA{Part: int(c.part), Conformance: int(c.conformance), Language: c.language},
		Provider:   providerAny(c.provider),
		Substitute: c.substitute == nil || *c.substitute,
		Unknown:    !c.unknown,
		RemoveForb: !c.keepForb,
		ID:         c.id,
	}
}

func providerAny(p onepdf.FontProvider) any {
	if p == nil {
		return nil
	}
	return p
}

func conversion(in *conform.Conversion, err error) (*Conversion, error) {
	if err != nil {
		return nil, err
	}
	out := &Conversion{Warnings: in.Warnings, Profile: in.Profile}
	for _, c := range in.Changes {
		out.Changes = append(out.Changes, Change{Kind: ChangeKind(c.Kind), Count: c.Count, Description: c.Description})
	}
	return out, nil
}

// Convert converts the PDF in src, which has size bytes, to PDF/A-2b (or what the options say) and writes it to
// dst. It repairs what it can without changing how the pages look (see [Conversion.Changes]) and refuses the
// rest with an [*Error] listing every reason, in which case nothing is written to dst. An encrypted input needs
// [WithPassword] unless its user password is empty. The converted file is checked with [Check], so the
// converter never writes a file that claims PDF/A and fails the library's own check; the library is still not
// a validator.
//
// Level A is refused with [onepdf.ErrArgument]: it needs a logical structure the converter does not invent.
// Cancellation is checked between fonts, pages and objects; a cancelled conversion returns the context's error
// and writes nothing.
func Convert(ctx context.Context, dst io.Writer, src io.ReaderAt, size int64, opts ...Option) (*Conversion, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	c := newConfig(opts)
	if err := conform.Engine.ConvertCheck(c.convert()); err != nil {
		return nil, err
	}
	oo := []onepdf.Option{onepdf.WithEditing()}
	if c.hasPassword {
		oo = append(oo, onepdf.WithPassword(c.password))
	}
	doc, err := onepdf.Open(src, size, oo...)
	if err != nil {
		return nil, err
	}
	defer doc.Close()
	return ConvertDocument(ctx, doc, dst, opts...)
}

// ConvertFile converts the file at srcPath into dstPath. The output goes to a temporary file beside dstPath and
// is moved into place only when the conversion succeeded, so a refusal or a cancellation leaves an existing
// dstPath untouched. See [Convert].
func ConvertFile(ctx context.Context, dstPath, srcPath string, opts ...Option) (*Conversion, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	data, err := os.ReadFile(srcPath)
	if err != nil {
		return nil, err
	}
	tmp, err := os.CreateTemp(filepath.Dir(dstPath), ".pdfa-*")
	if err != nil {
		return nil, err
	}
	name := tmp.Name()
	res, err := Convert(ctx, tmp, bytes.NewReader(data), int64(len(data)), opts...)
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(name)
		return nil, err
	}
	if err := os.Rename(name, dstPath); err != nil {
		os.Remove(name)
		return nil, err
	}
	return res, nil
}

// ConvertDocument converts an open document, which must be editable ([onepdf.ErrNotEditable] otherwise), and
// writes the result to dst. The document is changed in memory by the repairs, as [Prepare] changes it; the
// repairs made before a cancellation stay in the document. [WithPassword] is ignored: the document is open.
// See [Convert].
func ConvertDocument(ctx context.Context, doc *onepdf.Document, dst io.Writer, opts ...Option) (*Conversion, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	return conversion(conform.Engine.ConvertDoc(ctx, doc, dst, newConfig(opts).convert(), makeError))
}
