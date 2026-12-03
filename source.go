package onepdf

import (
	"context"
	"fmt"
	"io"
	"os"
	"sync/atomic"
	"time"
)

// source gives the parser read access to the file's bytes.
type source interface {
	// size is the length of the data in bytes.
	size() int64
	// window returns n bytes starting at off, fewer when the data ends first.
	// The result is read-only and may alias the source's memory.
	window(off int64, n int) ([]byte, error)
	// close releases anything the source holds.
	close() error
}

// memSource reads from a byte slice with no copying.
type memSource struct{ data []byte }

func (m *memSource) size() int64 { return int64(len(m.data)) }

func (m *memSource) window(off int64, n int) ([]byte, error) {
	if off < 0 || off > int64(len(m.data)) || n < 0 {
		return nil, nil
	}
	end := off + int64(n)
	if end > int64(len(m.data)) || end < off {
		end = int64(len(m.data))
	}
	return m.data[off:end:end], nil
}

func (m *memSource) close() error { return nil }

// readerSource reads through an io.ReaderAt of known size. A read that falls
// short of the recorded size means the data changed underneath us.
type readerSource struct {
	r io.ReaderAt
	n int64
	// check, when set, is called before each read to compare the current size with the one recorded at open.
	check func() error
	// closer is closed with the document, when the source owns the file.
	closer io.Closer
}

func (s *readerSource) size() int64 { return s.n }

func (s *readerSource) window(off int64, n int) ([]byte, error) {
	if off < 0 || off > s.n || n < 0 {
		return nil, nil
	}
	if rest := s.n - off; int64(n) > rest {
		n = int(rest)
	}
	if n == 0 {
		return nil, nil
	}
	if s.check != nil {
		if err := s.check(); err != nil {
			return nil, err
		}
	}
	buf := make([]byte, n)
	got, err := s.r.ReadAt(buf, off)
	if got == n {
		return buf, nil
	}
	if err == io.EOF || err == io.ErrUnexpectedEOF || err == nil {
		return nil, fmt.Errorf("%w: read %d of %d bytes at offset %d", ErrSourceChanged, got, n, off)
	}
	return nil, err
}

func (s *readerSource) close() error {
	if s.closer != nil {
		return s.closer.Close()
	}
	return nil
}

// mtimeInterval is how often a file's modification time is compared with the one seen at open.
const mtimeInterval = 100 * time.Millisecond

func fileSource(f *os.File) (*readerSource, error) {
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !st.Mode().IsRegular() {
		return nil, fmt.Errorf("onepdf: %s is not a regular file", f.Name())
	}
	n, mtime := st.Size(), st.ModTime()
	var lastCheck atomic.Int64
	lastCheck.Store(time.Now().UnixNano())
	return &readerSource{r: f, n: n, closer: f, check: func() error {
		// ISO 32000-2 gives no rule here; reading a file that grew or shrank, or was
		// rewritten at the same length, would mix two versions of it. The length costs
		// nothing extra beside the Stat call; the time is compared at most every 100 ms.
		cur, err := f.Stat()
		if err != nil {
			return err
		}
		if cur.Size() != n {
			return fmt.Errorf("%w: length was %d, now %d", ErrSourceChanged, n, cur.Size())
		}
		now := time.Now().UnixNano()
		if last := lastCheck.Load(); now-last >= int64(mtimeInterval) && lastCheck.CompareAndSwap(last, now) {
			if !cur.ModTime().Equal(mtime) {
				return fmt.Errorf("%w: modification time was %s, now %s", ErrSourceChanged,
					mtime.UTC().Format(time.RFC3339Nano), cur.ModTime().UTC().Format(time.RFC3339Nano))
			}
		}
		return nil
	}}, nil
}

// ctxSource fails reads once ctx is done. It wraps the source only while a
// document is being opened, so that reading the structure or repairing a large
// file can be cancelled.
type ctxSource struct {
	source
	ctx context.Context
}

func (c ctxSource) window(off int64, n int) ([]byte, error) {
	if err := c.ctx.Err(); err != nil {
		return nil, err
	}
	return c.source.window(off, n)
}
