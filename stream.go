package onepdf

import (
	"context"
	"errors"
	"fmt"
	"math"

	"recursiveai.org/go/onepdf/internal/filter"
)

// Stream is a PDF stream (7.3.8): a dictionary and a run of bytes.
//
// Raw gives the bytes as stored (after decryption); Decode runs the stream's
// filters. Neither is read from the file until it is called.
type Stream struct {
	doc  *Document
	rev  int
	ref  Ref
	dict *Dict
	off  int64  // where the stored bytes start in the document's source
	n    int64  // how many bytes are stored
	data []byte // the stored bytes, for a stream not read from a document or one whose data was replaced
	mem  bool   // data holds the stored bytes, whatever the source says
	extN int64  // for a stream with an /F entry: the bytes the file stores after the keyword, which are never used as the data
}

// NewStream returns a stream with the given dictionary and stored bytes. It
// belongs to no document. The caller must keep dict's /Length in step, or leave it out.
func NewStream(dict *Dict, data []byte) *Stream {
	if dict == nil {
		dict = NewDict()
	}
	return &Stream{dict: dict, data: data}
}

// Dict returns the stream's dictionary.
func (s *Stream) Dict() *Dict { return s.dict }

// Ref returns the reference the stream was read through, or the zero Ref.
func (s *Stream) Ref() Ref { return s.ref }

// StoredLength returns the number of stored bytes, which can differ from the
// dictionary's /Length when that was wrong.
func (s *Stream) StoredLength() int64 {
	if s.mem || s.doc == nil {
		return int64(len(s.data))
	}
	return s.n
}

// Raw returns the stored bytes, still filtered. The result must not be modified.
func (s *Stream) Raw() ([]byte, error) {
	if s.mem || s.doc == nil || s.data != nil {
		return s.data, nil
	}
	if s.n > math.MaxInt32 && s.n > int64(math.MaxInt) {
		return nil, limitErr("stream size", math.MaxInt)
	}
	if s.n == 0 {
		return nil, nil
	}
	// The stored size is checked before the bytes are read (the same bound as the decoded size).
	if lim := bound(s.doc.limits.MaxDecodedStream); lim > 0 && s.n > lim {
		return nil, &LimitError{Limit: "MaxDecodedStream", Max: lim, Object: s.ref.Number, Offset: s.off}
	}
	b, err := s.doc.src.window(s.off, int(s.n))
	if err != nil {
		return nil, err
	}
	if s.doc.sec != nil {
		return s.doc.sec.decryptStream(s.ref.Number, s.ref.Generation, s.dict, b), nil
	}
	return b, nil
}

// externalOwnData returns the bytes a stream with an /F entry stores in the file itself (decrypted), which
// Raw ignores because the data is declared to live elsewhere. It is nil when there are none.
func (s *Stream) externalOwnData() []byte {
	if s.extN <= 0 || s.doc == nil || s.mem {
		return nil
	}
	b, err := s.doc.src.window(s.off, int(s.extN))
	if err != nil {
		return nil
	}
	if s.doc.sec != nil {
		return s.doc.sec.decryptStream(s.ref.Number, s.ref.Generation, s.dict, b)
	}
	return b
}

// Filter is one step of a stream's decoding.
type Filter struct {
	// Name is the filter's full name; an abbreviation such as Fl is expanded.
	Name Name
	// Params is the filter's decode parameters, or nil.
	Params *Dict
}

// Filters returns the stream's filters in the order they were applied when
// writing; decoding runs them in the same order (7.3.8.2: /Filter, /DecodeParms).
func (s *Stream) Filters() []Filter {
	var out []Filter
	switch f := s.dict.Get("Filter").(type) {
	case Name:
		out = append(out, Filter{Name: Name(filter.Canonical(string(f))), Params: s.parmsAt(-1)})
	case *Array:
		for i := 0; i < f.Len(); i++ {
			if n, ok := f.Get(i).(Name); ok {
				out = append(out, Filter{Name: Name(filter.Canonical(string(n))), Params: s.parmsAt(i)})
			}
		}
	}
	return out
}

func (s *Stream) parmsAt(i int) *Dict {
	switch p := s.dict.Get("DecodeParms").(type) {
	case *Dict:
		if i <= 0 {
			return p
		}
	case *Array:
		if i >= 0 {
			if d, ok := p.Get(i).(*Dict); ok {
				return d
			}
		} else if d, ok := p.Get(0).(*Dict); ok && p.Len() == 1 {
			return d
		}
	}
	return nil
}

// Decode returns the stream's data with every filter undone. An image codec
// (DCTDecode, JPXDecode, JBIG2Decode) is not decoded here: Decode then returns
// the bytes as they stand before it together with ErrUnsupported; see
// DecodePartial. The result may alias the stored bytes when there are no
// filters, and must not be modified.
//
// When the data is damaged, Decode returns the bytes it could decode with an
// error matching ErrFormat; a limit gives ErrLimit.
func (s *Stream) Decode() ([]byte, error) {
	data, rest, err := s.DecodePartial()
	if err != nil {
		return data, err
	}
	if len(rest) > 0 {
		return data, fmt.Errorf("%w: image filter %s", ErrUnsupported, rest[0].Name)
	}
	return data, nil
}

// DecodePartial undoes filters up to the first image codec and returns the
// data so far with the filters left to apply (empty when all were undone).
func (s *Stream) DecodePartial() (data []byte, rest []Filter, err error) {
	return s.decodePartial(context.Background(), 0)
}

// DecodeContext is Decode that stops when ctx is done. The context is checked
// before each filter of the chain, so a long chain (or a caller that gives up
// on a page) returns promptly with ctx.Err(); a single filter that has started
// runs to its end, bounded by the document's limits. Data decoded so far is
// not returned on cancellation.
func (s *Stream) DecodeContext(ctx context.Context) ([]byte, error) {
	data, rest, err := s.decodePartial(ctx, 0)
	if err != nil {
		return data, err
	}
	if len(rest) > 0 {
		return data, fmt.Errorf("%w: image filter %s", ErrUnsupported, rest[0].Name)
	}
	return data, nil
}

// DecodePartialContext is DecodePartial that stops when ctx is done, with the
// same checking as DecodeContext.
func (s *Stream) DecodePartialContext(ctx context.Context) (data []byte, rest []Filter, err error) {
	return s.decodePartial(ctx, 0)
}

// decodePartial is DecodePartial with an extra output bound: when maxOut is
// positive and below the document's limit, a stream that decodes to more
// stops there with a limit error, before the rest is allocated.
func (s *Stream) decodePartial(ctx context.Context, maxOut int64) (data []byte, rest []Filter, err error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	// A stream read from the file of a document that is not being edited
	// decodes the same way every time, so its result is kept within the cache budget.
	cacheable := maxOut == 0 && s.doc != nil && s.doc.ed == nil && !s.mem && s.data == nil && s.dict.Has("Filter")
	if cacheable {
		if v, ok := s.doc.cache.getDecoded(s); ok {
			return v, nil, nil
		}
	}
	raw, err := s.Raw()
	if err != nil {
		return nil, nil, err
	}
	filters := s.Filters()
	if len(filters) == 0 {
		return raw, nil, nil
	}
	lim := filter.Limits{}
	if s.doc != nil {
		// Checked before any stage runs, so a chain of thousands of filters costs nothing.
		if n := bound(int64(s.doc.limits.MaxFilterChain)); n > 0 && int64(len(filters)) > n {
			return nil, nil, &LimitError{Limit: "MaxFilterChain", Max: n, Object: s.ref.Number, Offset: s.off}
		}
		lim = filter.Limits{
			MaxOutput:  bound(s.doc.limits.MaxDecodedStream),
			MaxRatio:   bound(s.doc.limits.MaxExpansionRatio),
			RatioFloor: bound(s.doc.limits.ExpansionThreshold),
		}
	}
	if maxOut > 0 && (lim.MaxOutput == 0 || maxOut < lim.MaxOutput) {
		lim.MaxOutput = maxOut
	}
	data = raw
	for i, f := range filters {
		if filter.IsImageCodec(string(f.Name)) {
			return data, filters[i:], nil
		}
		if err := ctx.Err(); err != nil {
			return nil, nil, err
		}
		out, err := filter.Decode(string(f.Name), data, filterParams(f.Params), lim)
		if err != nil {
			err = mapFilterError(err, s)
			if out != nil {
				return out, nil, err
			}
			return nil, nil, err
		}
		data = out
	}
	if cacheable && s.doc.cache.fits(int64(len(data))) {
		s.doc.cache.putDecoded(s, data, int64(len(data))+64)
	}
	return data, nil, nil
}

func filterParams(d *Dict) filter.Params {
	if d == nil || d.Len() == 0 {
		return nil
	}
	p := make(filter.Params, d.Len())
	for k := range d.All() {
		switch v := d.Get(k).(type) {
		case Int:
			p[k] = int64(v)
		case Real:
			p[k] = toInt(v, 0)
		case Bool:
			if v {
				p[k] = 1
			} else {
				p[k] = 0
			}
		}
	}
	return p
}

func mapFilterError(err error, s *Stream) error {
	switch {
	case errors.Is(err, filter.ErrLimit):
		max := int64(0)
		if s.doc != nil {
			max = s.doc.limits.MaxDecodedStream
		}
		return &LimitError{Limit: "MaxDecodedStream", Max: max, Object: s.ref.Number, Offset: s.off}
	case errors.Is(err, filter.ErrUnsupported):
		return fmt.Errorf("%w: %v", ErrUnsupported, err)
	case errors.Is(err, filter.ErrFormat):
		return &FormatError{Object: s.ref.Number, Offset: s.off, Message: "stream data: " + err.Error()}
	}
	return err
}
