package onepdf

import "sync"

// defaultObjectCacheBytes is the approximate memory the document's cache of
// loaded objects, decoded object streams and decoded stream data may hold when
// WithObjectCacheBytes is not used.
const defaultObjectCacheBytes = 128 << 20

// cacheKind says what a cache entry holds.
type cacheKind uint8

const (
	cacheObject   cacheKind = iota // a parsed object
	cacheObjStm                    // a decoded object stream
	cacheObjIndex                  // the header of an object stream, as objStmIndex reads it
	cacheKinds
)

// cacheKey names a parsed object or a decoded object stream. It is three words
// with no padding so that the map hashes it as plain memory, which is what keeps
// a cache hit cheap. The offset or container goes in b; the object number, revision,
// entry kind, generation or index and cache kind are packed around it.
type cacheKey struct {
	a, b, c uint64
}

func makeCacheKey(kind cacheKind, k objKey) cacheKey {
	return cacheKey{
		a: uint64(uint32(k.num))<<32 | uint64(uint32(k.rev)),
		b: uint64(k.e.a),
		c: uint64(uint32(k.e.b))<<16 | uint64(k.e.kind)<<8 | uint64(kind),
	}
}

type cacheEntry struct {
	key        cacheKey
	stm        *Stream // set for the decoded data of a stream, which is keyed by the stream
	stamp      decodeStamp
	val        any
	size       int64
	over       bool // larger than the whole budget: held apart from the list
	prev, next *cacheEntry
}

// flight is a load in progress that other goroutines wanting the same object wait for.
type flight struct {
	done chan struct{}
	obj  Object
	err  error
}

// objCache is a least-recently-used cache with a byte budget. Its zero value
// is ready to use. It is safe for concurrent use.
type objCache struct {
	mu         sync.Mutex
	budget     int64 // bytes; zero means the default, negative means unbounded
	used       int64
	m          map[cacheKey]*cacheEntry
	decoded    map[*Stream]*cacheEntry
	head, tail *cacheEntry // head is the most recently used
	flights    map[objKey]*flight
	// keepLarge keeps the newest entry of each kind that is larger than the
	// budget, so that it is not read again at every use.
	keepLarge bool
	large     [cacheKinds]*cacheEntry
	largeUsed int64
}

func (c *objCache) limit() int64 {
	switch {
	case c.budget < 0:
		return -1
	case c.budget == 0:
		return defaultObjectCacheBytes
	}
	return c.budget
}

func (c *objCache) unlink(e *cacheEntry) {
	if e.prev != nil {
		e.prev.next = e.next
	} else {
		c.head = e.next
	}
	if e.next != nil {
		e.next.prev = e.prev
	} else {
		c.tail = e.prev
	}
	e.prev, e.next = nil, nil
}

func (c *objCache) pushFront(e *cacheEntry) {
	e.next = c.head
	if c.head != nil {
		c.head.prev = e
	}
	c.head = e
	if c.tail == nil {
		c.tail = e
	}
}

// get returns the value for an object or object stream and marks it as recently used.
func (c *objCache) get(k cacheKey) (any, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.m[k]
	if !ok {
		return nil, false
	}
	c.touch(e)
	return e.val, true
}

// getDecoded returns the decoded data of a stream and marks it as recently used.
func (c *objCache) getDecoded(s *Stream, st decodeStamp) ([]byte, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.decoded[s]
	if !ok || e.stamp != st {
		return nil, false
	}
	c.touch(e)
	return e.val.([]byte), true
}

func (c *objCache) touch(e *cacheEntry) {
	if c.head != e && !e.over {
		c.unlink(e)
		c.pushFront(e)
	}
}

// putObject adds an object or object stream; see add.
func (c *objCache) putObject(k cacheKey, v any, size int64) {
	c.add(&cacheEntry{key: k, val: v, size: size})
}

// putDecoded adds the decoded data of a stream; see add.
func (c *objCache) putDecoded(s *Stream, st decodeStamp, data []byte, size int64) {
	c.add(&cacheEntry{stm: s, stamp: st, val: data, size: size})
}

// remove takes an entry out of the list and its map.
func (c *objCache) remove(e *cacheEntry) {
	if e.over {
		c.large[e.key.c&0xff] = nil
		c.largeUsed -= e.size
	} else {
		c.unlink(e)
		c.used -= e.size
	}
	if e.stm != nil {
		delete(c.decoded, e.stm)
	} else {
		delete(c.m, e.key)
	}
}

// add keeps the entry, evicting the least recently used entries until it
// fits. A value larger than the whole budget is not kept, unless keepLarge.
func (c *objCache) add(n *cacheEntry) {
	c.mu.Lock()
	defer c.mu.Unlock()
	lim := c.limit()
	n.over = lim >= 0 && n.size > lim
	if n.over && (!c.keepLarge || n.stm != nil) {
		return
	}
	if n.stm != nil {
		if old, ok := c.decoded[n.stm]; ok {
			c.remove(old)
		}
	} else if old, ok := c.m[n.key]; ok {
		c.remove(old)
	}
	if n.over {
		if old := c.large[n.key.c&0xff]; old != nil {
			c.remove(old)
		}
	} else if lim >= 0 {
		for c.used+n.size > lim && c.tail != nil {
			c.remove(c.tail)
		}
	}
	if n.stm != nil {
		if c.decoded == nil {
			c.decoded = make(map[*Stream]*cacheEntry)
		}
		c.decoded[n.stm] = n
	} else {
		if c.m == nil {
			c.m = make(map[cacheKey]*cacheEntry)
		}
		c.m[n.key] = n
	}
	if n.over {
		c.large[n.key.c&0xff] = n
		c.largeUsed += n.size
		return
	}
	c.pushFront(n)
	c.used += n.size
}

// held returns about how many bytes the cache holds.
func (c *objCache) held() int64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.used + c.largeUsed
}

// reset empties the cache, as after the file's structure was rebuilt. Loads
// in progress finish normally.
func (c *objCache) reset() {
	c.mu.Lock()
	c.m, c.decoded, c.head, c.tail, c.used = nil, nil, nil, nil, 0
	c.large, c.largeUsed = [cacheKinds]*cacheEntry{}, 0
	c.mu.Unlock()
}

// begin joins or starts the load of key k. When another goroutine is already
// loading it, begin waits for it and returns its result with led false.
// Otherwise the caller leads: it must load the object and call end.
func (c *objCache) begin(k objKey) (f *flight, led bool) {
	c.mu.Lock()
	if f = c.flights[k]; f != nil {
		c.mu.Unlock()
		<-f.done
		return f, false
	}
	if c.flights == nil {
		c.flights = make(map[objKey]*flight)
	}
	f = &flight{done: make(chan struct{})}
	c.flights[k] = f
	c.mu.Unlock()
	return f, true
}

func (c *objCache) end(k objKey, f *flight, obj Object, err error) {
	f.obj, f.err = obj, err
	c.mu.Lock()
	delete(c.flights, k)
	c.mu.Unlock()
	close(f.done)
}

// fits reports whether a value of the given size is small enough to cache
// without pushing out a large part of what is there: a quarter of the budget at most.
func (c *objCache) fits(size int64) bool {
	c.mu.Lock()
	lim := c.limit()
	c.mu.Unlock()
	return lim < 0 || size <= lim/4
}
