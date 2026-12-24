package onepdf

import (
	"context"
	"sync"

	"recursiveai.org/go/onepdf/internal/hook"
)

func init() {
	hook.OpenPrefix = openPrefix
	hook.Revision = revisionSize
	hook.DecodeWithin = decodeWithin
	hook.NewShared = newSharedDecodes
	hook.Held = func(doc any) int64 { return doc.(*Document).cache.held() }
	hook.Drop = func(doc any) { doc.(*Document).cache.reset() }
}

func revisionSize(stream any) int64 {
	if s := stream.(*Stream); s.doc != nil {
		return s.doc.src.size()
	}
	return 0
}

func decodeWithin(stream any, max int64) ([]byte, error) {
	s := stream.(*Stream)
	tooLong := &LimitError{Limit: "MaxDecodedStream", Max: max, Object: s.ref.Number, Offset: s.off}
	// Without a filter the stored bytes are the result.
	if !s.dict.Has("Filter") && s.StoredLength() > max {
		return nil, tooLong
	}
	data, rest, err := s.decodePartial(context.Background(), max)
	switch {
	case err != nil:
		return nil, err
	case len(rest) > 0:
		return nil, ErrUnsupported
	case int64(len(data)) > max:
		return nil, tooLong
	}
	return data, nil
}

// prefixCacheBytes bounds the object cache of one prefix: several are open at once.
const prefixCacheBytes = 64 << 20

// prefixSource is the start of another source. It does not own it.
type prefixSource struct {
	s source
	n int64
}

func (p prefixSource) size() int64 { return p.n }

func (p prefixSource) window(off int64, n int) ([]byte, error) {
	if off < 0 || off > p.n || n < 0 {
		return nil, nil
	}
	if rest := p.n - off; int64(n) > rest {
		n = int(rest)
	}
	return p.s.window(off, n)
}

func (p prefixSource) close() error { return nil }

// meteredSource charges for every byte it hands out, each time, and before it
// reads it: a revision read under a work budget gets none for nothing.
type meteredSource struct {
	source
	meter *hook.Meter
}

func (m meteredSource) window(off int64, n int) ([]byte, error) {
	if rest := m.size() - off; off >= 0 && n >= 0 && rest >= 0 && !m.meter.Read(int(min(int64(n), rest))) {
		return nil, errSpent
	}
	return m.source.window(off, n)
}

func openPrefix(ctx context.Context, doc any, end int64, shared any) (any, func() int64, error) {
	d := doc.(*Document)
	if end < 0 || end > d.src.size() {
		return nil, nil, formatErr(-1, -1, "a revision ends outside the file")
	}
	cfg := d.cfg
	cfg.strict, cfg.editing, cfg.rawNames, cfg.spelled = false, false, true, true
	cfg.noting = true
	if limit := d.cache.limit(); limit < 0 || limit > prefixCacheBytes {
		cfg.cacheBytes = prefixCacheBytes
	}
	cfg.shared, _ = shared.(*sharedDecodes)
	if cfg.shared != nil && cfg.shared.meter.Spent() {
		return nil, nil, errSpent
	}
	var src source = prefixSource{d.src, end}
	if cfg.shared != nil && cfg.shared.meter != nil {
		src = meteredSource{src, cfg.shared.meter}
	}
	p, err := openSourceContext(ctx, src, cfg)
	if err != nil {
		return nil, nil, err
	}
	// The cross-reference data is read whole.
	n := p.merged.len()
	for i := range p.sections {
		n += p.sections[i].entries.len()
	}
	if err := p.charge(n >> 2); err != nil {
		return nil, nil, err
	}
	return p, p.damage.Load, nil
}

// sharedDecodes holds decoded stream data for documents that read prefixes of
// one source. An entry is named by everything its bytes depend on, so a prefix
// that would decode differently has an entry of its own.
type sharedDecodes struct {
	mu     sync.Mutex
	m      map[sharedKey]sharedData
	order  []sharedKey // oldest first
	used   int64
	budget int64
	meter  *hook.Meter // of whoever reads the prefixes; nil for no bound
}

type sharedKey struct {
	off, n   int64
	num, gen int
	method   cryptMethod
	fileKey  string
	filters  string
}

type sharedData struct {
	data []byte
	err  error
}

// The cost of one entry besides its data.
const sharedEntryBytes = 256

func newSharedDecodes(doc any, meter *hook.Meter) any {
	budget := doc.(*Document).cache.limit()
	if budget < 0 || budget > defaultObjectCacheBytes {
		budget = defaultObjectCacheBytes
	}
	return &sharedDecodes{m: map[sharedKey]sharedData{}, budget: budget, meter: meter}
}

func (s *Stream) sharedKey(st decodeStamp) sharedKey {
	k := sharedKey{off: st.off, n: st.n, num: s.ref.Number, gen: s.ref.Generation, filters: st.filt}
	if h, ok := s.doc.sec.(*standardHandler); ok && h != nil {
		k.method, k.fileKey = h.streamMethod(s.dict), string(h.key)
	}
	return k
}

func (c *sharedDecodes) get(k sharedKey) (sharedData, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	v, ok := c.m[k]
	return v, ok
}

// put keeps the outcome of one decoding, dropping the oldest ones to make room.
// The newest is kept whatever its size, which the stream limit bounds, so that
// it is not decoded again for each prefix.
func (c *sharedDecodes) put(k sharedKey, data []byte, err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, ok := c.m[k]; ok {
		return
	}
	size := int64(len(data)) + sharedEntryBytes
	for len(c.order) > 0 && c.used+size > c.budget {
		old := c.order[0]
		c.order = c.order[1:]
		c.used -= int64(len(c.m[old].data)) + sharedEntryBytes
		delete(c.m, old)
	}
	c.m[k] = sharedData{data, err}
	c.order = append(c.order, k)
	c.used += size
}
