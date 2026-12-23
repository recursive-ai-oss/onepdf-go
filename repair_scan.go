package onepdf

import (
	"bytes"
	"math"
	"sync"

	"recursiveai.org/go/onepdf/internal/lex"
)

// repairScan is what one pass over the whole file found: the object headers,
// the trailers and the catalogs. It is built once per document, from a copy
// that has no cross-reference data, so that the pass itself never reads
// through (or reports on) the damaged tables.
type repairScan struct {
	offs     map[int]int64 // object number to the offset of its last "n g obj" header
	gens     map[int]int
	objstms  []scanHit // object streams, in file order
	trailers []*Dict   // trailer dictionaries and cross-reference stream dictionaries, in file order
	catalogs []scanHit // objects whose /Type is /Catalog, in file order
	highest  int
	err      error // a limit reached during the pass
}

type scanHit struct {
	num int
	off int64
}

const (
	scanChunk   = 1 << 20
	scanBack    = 48 // bytes kept before a chunk so that a header cut by its edge is still seen
	scanMaxHdrs = math.MaxInt32

	scanObjectWindow = 64 << 10
	scanParseBudget  = 64 << 20
)

// scanFile makes the repair scan. ISO 32000-2 7.5.4 gives no way to find an
// object without the table, so this is the tolerant reading every repairing
// reader falls back on: an object starts where "n g obj" does.
func (d *Document) scanFile() *repairScan {
	sc := &repairScan{offs: map[int]int64{}, gens: map[int]int{}}
	shadow := &Document{src: d.src, cfg: d.cfg, limits: d.limits, hdrOff: d.hdrOff}
	shadow.cache.budget = d.cfg.cacheBytes
	shadow.rep.winCap = scanObjectWindow
	// Objects are parsed only to find stream data and types. The budget keeps a hostile file
	// (a million headers, each followed by an unterminated string) from costing quadratic time.
	budget := int64(scanParseBudget) + 4*d.src.size()
	size := d.src.size()
	maxObj := int64(math.MaxInt32)
	if lim := d.limits.MaxObjects; lim > 0 {
		maxObj = int64(lim)
	}
	nextObj, nextTrl := int64(-1), int64(-1)
	var buf []byte
	var ws, lo int64 // offset of buf[0]; first offset this buffer is responsible for
	atEnd := false
	find := func(pat string, from int64) int64 {
		i := bytes.Index(buf[from-ws:], []byte(pat))
		if i < 0 {
			return math.MaxInt64
		}
		return from + int64(i)
	}
	pos := int64(0)
	for pos < size {
		if buf == nil || pos < lo || (pos >= lo+scanChunk && !atEnd) {
			ws = pos - scanBack
			if ws < 0 {
				ws = 0
			}
			b, err := d.src.window(ws, scanChunk+2*scanBack)
			if err != nil || len(b) == 0 {
				break
			}
			buf, lo = b, pos
			atEnd = ws+int64(len(buf)) >= size
			nextObj, nextTrl = -1, -1
		}
		if nextObj < pos {
			nextObj = find("obj", pos)
		}
		if nextTrl < pos {
			nextTrl = find("trailer", pos)
		}
		hit := nextObj
		isTrl := false
		if nextTrl < hit {
			hit, isTrl = nextTrl, true
		}
		if hit == math.MaxInt64 || (!atEnd && hit >= lo+scanChunk) {
			if atEnd {
				break
			}
			pos = lo + scanChunk
			continue
		}
		rel := int(hit - ws)
		if isTrl {
			pos = hit + int64(len("trailer"))
			if shadow.rep.winUsed > budget {
				continue
			}
			if tr := shadow.scanTrailer(hit + int64(len("trailer"))); tr != nil {
				rebindObject(tr, d, 0)
				sc.trailers = append(sc.trailers, tr)
			}
			nextTrl = -2
			continue
		}
		pos = hit + 3
		after := rel + 3
		if after < len(buf) && !lex.IsSpace(buf[after]) && !lex.IsDelim(buf[after]) {
			continue
		}
		numStart, num, gen, ok := headerBefore(buf, rel)
		if !ok || num <= 0 || num > scanMaxHdrs {
			continue
		}
		abs := ws + int64(numStart)
		if int64(num) >= maxObj && d.limits.MaxObjects > 0 {
			sc.err = limitErr("MaxObjects", maxObj)
			return sc
		}
		if _, seen := sc.offs[num]; !seen && int64(len(sc.offs)) >= maxObj && d.limits.MaxObjects > 0 {
			sc.err = limitErr("MaxObjects", maxObj)
			return sc
		}
		sc.offs[num], sc.gens[num] = abs, gen
		if num > sc.highest {
			sc.highest = num
		}
		if shadow.rep.winUsed > budget {
			continue
		}
		obj, _, err := shadow.readIndirectAt(abs, num, 0, 0)
		if err != nil {
			continue
		}
		switch v := obj.(type) {
		case *Dict:
			if t, _ := v.Name("Type"); t == "Catalog" {
				sc.catalogs = append(sc.catalogs, scanHit{num, abs})
			}
		case *Stream:
			// The data of a stream is skipped, so that bytes inside it (an embedded PDF, say) are not taken for objects.
			if end := v.off + v.n; end > pos {
				pos = end
			}
			switch t, _ := v.dict.Name("Type"); t {
			case "ObjStm":
				sc.objstms = append(sc.objstms, scanHit{num, abs})
			case "XRef":
				rebindObject(v.dict, d, 0)
				sc.trailers = append(sc.trailers, v.dict)
			}
		}
	}
	return sc
}

// headerBefore reads "<number> <generation> " backwards from the "obj" keyword at buf[j:].
func headerBefore(buf []byte, j int) (start, num, gen int, ok bool) {
	k := j
	for k > 0 && lex.IsSpace(buf[k-1]) {
		k--
	}
	genEnd := k
	for k > 0 && buf[k-1] >= '0' && buf[k-1] <= '9' {
		k--
	}
	if k == genEnd || genEnd-k > 10 {
		return
	}
	g := atoiBytes(buf[k:genEnd])
	sp := k
	for k > 0 && lex.IsSpace(buf[k-1]) {
		k--
	}
	if k == sp {
		return
	}
	numEnd := k
	for k > 0 && buf[k-1] >= '0' && buf[k-1] <= '9' {
		k--
	}
	if k == numEnd || numEnd-k > 10 {
		return
	}
	n := atoiBytes(buf[k:numEnd])
	if n > math.MaxInt32 || g > math.MaxInt32 {
		return
	}
	return k, int(n), int(g), true
}

func atoiBytes(b []byte) int64 {
	var v int64
	for _, c := range b {
		v = v*10 + int64(c-'0')
	}
	return v
}

// scanTrailer reads the dictionary after a "trailer" keyword that ends at off, or nil when none follows.
func (d *Document) scanTrailer(off int64) *Dict {
	var out *Dict
	d.withWindow(off, 1<<14, func(buf []byte, atEnd bool) (bool, error) {
		p := newParser(buf, d, 0)
		defer p.release()
		v, _, err := p.next()
		if err != nil {
			return false, nil
		}
		if p.lx.RanOff() && !atEnd {
			return true, nil
		}
		out, _ = v.(*Dict)
		return false, nil
	})
	return out
}

// scanned returns the repair scan, making it on first use. The scan is
// shared by every later lookup (a table entry that points elsewhere, a
// rebuild).
func (d *Document) scanned() *repairScan {
	d.rep.once.Do(func() {
		d.rep.scan = d.scanFile()
	})
	return d.rep.scan
}

// repairState holds what repair keeps on a document.
type repairState struct {
	once     sync.Once
	scan     *repairScan
	rebuilt  bool
	defPos   map[int]int64 // rebuild only: where each object number was last defined
	members  []memberRef
	expanded bool
	winCap   int   // the scan's copy only: the most bytes one object is read through
	winUsed  int64 // the scan's copy only: bytes read through objects so far
}
