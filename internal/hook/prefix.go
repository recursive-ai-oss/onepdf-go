package hook

import "context"

// OpenPrefix is set by the root. It opens the first end bytes of an open
// document's source as a document of their own, with the password and limits of
// that document, so that nothing after end can reach what is read. damage
// reports how often reading it has met something it had to repair or give up on.
// shared, if not nil, is a NewShared value of the same document.
var OpenPrefix func(ctx context.Context, doc any, end int64, shared any) (prefix any, damage func() int64, err error)

// NewShared is set by the root. It returns a store of decoded stream data for
// prefixes of one document, which have their stored bytes in common, so that
// each stream is decoded once for all of them. meter, if not nil, is charged
// for all that opening and reading those prefixes takes.
var NewShared func(doc any, meter *Meter) (shared any)

// Meter is one budget of work for several readers of a file. The work is
// charged where it is done, by the bytes or entries handled, every time it is
// done. A nil Meter has no bound. It is not safe for concurrent use.
type Meter struct {
	Left    int             // steps left
	Context context.Context // if not nil, ends the budget once it is done
	Decoded int64           // bytes that decoding streams has produced
	Parsed  int64           // bytes of objects that have been parsed
	spent   bool
	read    int // bytes read that have not yet made a step
}

// Read charges n bytes of the file that are about to be read, 64 of them to a
// step, and reports whether there is budget left.
func (m *Meter) Read(n int) bool {
	if m == nil {
		return true
	}
	m.read += n
	steps := m.read >> 6
	m.read &= 63
	return m.Spend(steps)
}

// Spend charges n steps and reports whether there is budget left. Once there is
// none, there is none again.
func (m *Meter) Spend(n int) bool {
	if m == nil {
		return true
	}
	if !m.spent {
		m.Left -= n
		m.spent = m.Left < 0 || m.Context != nil && m.Context.Err() != nil
	}
	return !m.spent
}

// Spent reports whether the budget has run out.
func (m *Meter) Spent() bool { return m != nil && m.spent }

// Held is set by the root. It returns about how many bytes the cache of a
// document holds, and Drop empties that cache.
var (
	Held func(doc any) int64
	Drop func(doc any)
)

// CheckUpdate is set by the root. It accounts for every byte of the newest
// update of a document OpenPrefix returned, from offset from to its end, and
// says what it cannot account for, naming an object where one is concerned.
// An empty problem means readers have no room to read the update another way.
var CheckUpdate func(prefix any, from int64, work func(n int) bool) (num int, problem string)

// CheckRebuild is set by the root. It searches the whole file of an open
// *Document for what a reader would find that collected the objects itself,
// and returns what it could not account for: the object number and a reason,
// or an empty reason. work is used as by CheckUpdate, and shared as by
// OpenPrefix.
var CheckRebuild func(ctx context.Context, doc, shared any, work func(n int) bool) (num int, problem string)

// Revision is set by the root. It returns the length of the file revision that
// a *Stream was read from.
var Revision func(stream any) int64

// DecodeWithin is set by the root. It decodes a *Stream, failing for one that
// comes to more than max bytes before more than that is allocated.
var DecodeWithin func(stream any, max int64) ([]byte, error)

// Written is set by the root. It returns how an entry of a *Dict, or the item
// at index of an *Array, was written in a document OpenPrefix returned, or "".
var Written func(container any, key string, index int) string

// Tokens is set by the root. It returns a reader of how the objects of a
// document are written: their tokens, and their comments and null entries.
var Tokens func(doc any) func(num int) (tokens, unseen string, ok bool)

// Unclean is the first thing a revision opened by OpenPrefix noted that it could
// not read cleanly, so far: the object's number, or 0, and what it was. The
// text is "" where nothing was noted.
var Unclean func(doc any) (num int, why string)
