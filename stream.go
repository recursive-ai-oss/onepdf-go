package onepdf

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strconv"

	"recursiveai.org/go/onepdf/internal/filter"
)

// Stream is a PDF stream (7.3.8): a dictionary and a run of bytes.
//
// Raw gives the bytes as stored (after decryption); Decode runs the stream's
// filters. Neither is read from the file until it is called.
type Stream struct {
	doc   *Document
	rev   int
	ref   Ref
	dict  *Dict
	off   int64  // where the stored bytes start in the document's source
	n     int64  // how many bytes are stored
	data  []byte // the stored bytes, for a stream not read from a document or one whose data was replaced
	mem   bool   // data holds the stored bytes, whatever the source says
	plain []byte // what data decodes to, when SetData made it before the stream had a document; used once, on adoption
	extN  int64  // for a stream with an /F entry: the bytes the file stores after the keyword, which are never used as the data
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
	if ctx == nil {
		ctx = context.Background()
	}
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
	if ctx == nil {
		ctx = context.Background()
	}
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
	// A stream of a document decodes the same way every time while its stored bytes and its filters stay the
	// same, so its result is kept within the cache budget under a stamp of what the decoding depended on. An
	// edit that changes either makes the stamp differ, and the entry is not used.
	cacheable := s.doc != nil && s.dict.Has("Filter")
	var stamp decodeStamp
	if cacheable {
		stamp, cacheable = s.decodeStamp()
	}
	if cacheable && maxOut == 0 {
		if v, ok := s.doc.cache.getDecoded(s, stamp); ok {
			return v, nil, nil
		}
	}
	// Prefixes of one document share what they decode, under any output bound.
	var shared *sharedDecodes
	var key sharedKey
	if cacheable && stamp.p == nil && s.doc.cfg.shared != nil {
		shared, key = s.doc.cfg.shared, s.sharedKey(stamp)
		if v, ok := shared.get(key); ok {
			if maxOut > 0 && int64(len(v.data)) > maxOut {
				return nil, nil, &LimitError{Limit: "MaxDecodedStream", Max: maxOut, Object: s.ref.Number, Offset: s.off}
			}
			return v.data, nil, v.err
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
		if s.doc.meter().Spent() {
			return nil, nil, errSpent
		}
		out, err := filter.Decode(string(f.Name), data, filterParams(f.Params), lim)
		if !s.chargeDecode(len(data), len(out), err, lim.MaxOutput) {
			return nil, nil, errSpent
		}
		if err != nil {
			err = mapFilterError(err, s)
			// A failure under a tighter bound may be the bound's.
			if shared != nil && maxOut == 0 && ctx.Err() == nil {
				shared.put(key, out, err)
			}
			if out != nil {
				return out, nil, err
			}
			return nil, nil, err
		}
		data = out
	}
	if shared != nil {
		shared.put(key, data, nil)
	} else if cacheable && maxOut == 0 && s.doc.cache.fits(int64(len(data))) {
		s.doc.cache.putDecoded(s, stamp, data, int64(len(data))+64)
	}
	return data, nil, nil
}

// chargeDecode charges one filter stage and reports whether budget is left.
func (s *Stream) chargeDecode(in, out int, err error, limit int64) bool {
	m := s.doc.meter()
	if m == nil {
		return true
	}
	n := int64(out)
	// A stage refused for its size ran up to the limit.
	if errors.Is(err, filter.ErrLimit) && limit > n {
		n = limit
	}
	m.Decoded += n
	return m.Spend(int((int64(in) + n) >> stepShift))
}

// decodeStamp identifies the input of a stream's decoding: where its stored bytes are and the filters, with
// their integer, real and boolean parameters, that apply to them.
type decodeStamp struct {
	p      *byte // the first stored byte of a stream whose bytes are held in memory
	off, n int64 // the stored bytes of a stream read from the source
	filt   string
}

// decodeStamp returns the stamp of the stream's current state; ok is false when it cannot be stamped.
func (s *Stream) decodeStamp() (st decodeStamp, ok bool) {
	if s.mem || s.data != nil {
		if len(s.data) == 0 {
			return st, false
		}
		st.p, st.n = &s.data[0], int64(len(s.data))
	} else {
		st.off, st.n = s.off, s.n
	}
	var b []byte
	for _, f := range s.Filters() {
		b = strconv.AppendQuote(b, string(f.Name))
		b = append(b, '(')
		if f.Params != nil {
			for k := range f.Params.All() {
				switch v := f.Params.Get(k).(type) {
				case Int, Real:
					b = strconv.AppendQuote(b, k)
					b = append(b, '=')
					b = strconv.AppendInt(b, toInt(v, 0), 10)
				case Bool:
					b = strconv.AppendQuote(b, k)
					if v {
						b = append(b, "=t"...)
					} else {
						b = append(b, "=f"...)
					}
				}
				b = append(b, ',')
			}
		}
		b = append(b, ')')
	}
	st.filt = string(b)
	return st, true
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
