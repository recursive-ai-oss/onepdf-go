package onepdf

import (
	"errors"
	"fmt"
)

// Error categories. Every error this package returns matches one of them with
// errors.Is; the typed errors below carry the detail.
var (
	// ErrFormat means the data is not a PDF, or its damage could not be repaired.
	ErrFormat = errors.New("onepdf: not a valid PDF")
	// ErrLimit means a bound (see Limits) was reached before the work was done.
	ErrLimit = errors.New("onepdf: limit exceeded")
	// ErrPassword means the document needs a password, or the one given is wrong.
	ErrPassword = errors.New("onepdf: password required or wrong")
	// ErrEncryption means the document uses a security handler this library cannot use, or its encryption is damaged.
	ErrEncryption = errors.New("onepdf: unsupported or damaged encryption")
	// ErrSourceChanged means the bytes behind a document changed after it was opened.
	ErrSourceChanged = errors.New("onepdf: source changed since the document was opened")
	// ErrArgument means a call was given a value it cannot use: an index out of range, an object number that does
	// not exist, a value that belongs to another document, a size that is not positive.
	ErrArgument = errors.New("onepdf: invalid argument")
	// ErrNotEditable means the call would change a document that was not opened with WithEditing, or an object
	// that belongs to an earlier revision, or the call is one the document's state forbids.
	ErrNotEditable = errors.New("onepdf: the document or object cannot be edited")
	// ErrBuilderState means a content builder, streaming writer, page or structure element was used
	// when its state forbids the call: after it was closed or finished, a restore with nothing saved,
	// text drawn before a font was set, a page begun while another is open. It is a programming error
	// in the caller's sequence of calls, not a property of the document, which is why it is not
	// ErrNotEditable.
	ErrBuilderState = errors.New("onepdf: the builder is not in a state that allows the call")
	// ErrNoFontProvider means a call needed substitute fonts and no font provider is set, on the document or
	// registered. The substitute faces are in the nested fonts module.
	ErrNoFontProvider = errors.New("onepdf: no font provider")
	// ErrUnsupported means the request names something this library does not do, such as a stream filter it cannot decode.
	ErrUnsupported = errors.New("onepdf: unsupported")
)

// FormatError describes where a document is damaged. It matches ErrFormat.
type FormatError struct {
	// Object is the number of the object where the damage was found, or -1.
	Object int
	// Offset is the byte offset of the damage in the source, or -1.
	Offset int64
	// Message says what is wrong.
	Message string
}

// Error returns the problem, with the byte offset and object number where they are known.
func (e *FormatError) Error() string {
	s := "onepdf: " + e.Message
	if e.Object >= 0 {
		s += fmt.Sprintf(" (object %d)", e.Object)
	}
	if e.Offset >= 0 {
		s += fmt.Sprintf(" (offset %d)", e.Offset)
	}
	return s
}

// Is reports a match with ErrFormat.
func (e *FormatError) Is(target error) bool { return target == ErrFormat }

// LimitError names the bound that stopped a read. It matches ErrLimit.
type LimitError struct {
	// Limit is the name of the Limits field.
	Limit string
	// Max is the bound that was reached.
	Max int64
	// Object is the number of the object whose data hit the bound, or 0 when
	// the bound is not about one object.
	Object int
	// Offset is the byte offset in the source where that object's data
	// starts; it means something only when Object is not 0.
	Offset int64
}

// Error names the limit that was exceeded and where.
func (e *LimitError) Error() string {
	s := fmt.Sprintf("onepdf: limit %s (%d) exceeded", e.Limit, e.Max)
	if e.Object > 0 {
		s += fmt.Sprintf(" (object %d, offset %d)", e.Object, e.Offset)
	}
	return s
}

// Is reports a match with ErrLimit.
func (e *LimitError) Is(target error) bool { return target == ErrLimit }

func formatErr(obj int, off int64, format string, args ...any) error {
	return &FormatError{Object: obj, Offset: off, Message: fmt.Sprintf(format, args...)}
}

func limitErr(name string, max int64) error { return &LimitError{Limit: name, Max: max} }

func argErr(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrArgument, sprintf(format, args...))
}

func builderErr(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrBuilderState, sprintf(format, args...))
}

func editErr(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrNotEditable, sprintf(format, args...))
}
