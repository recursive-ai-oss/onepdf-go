package textlayout

import (
	"math"
	"slices"
)

// Scratch holds the work arrays of the layout so that one worker analysing
// page after page does not allocate them again for each page. A Scratch is
// used by one goroutine at a time; the zero value is ready.
type Scratch struct {
	dup, dupTmp                      []dupEntry
	floats                           []float64
	xy                               []float64
	counts                           []int32
	items                            []item
	evs, evTmp                       []sweepEvent
	segs                             []glyphSegment
	cellX, cellY, cellNext, cellHead []int32
	// cls holds the work arrays of each direction class; a page uses a class
	// once, so the slot of the class is free while the page is analysed.
	cls [4]classScratch
}

// classScratch is the part of a [Scratch] that one direction class of a page
// uses: the order of its items, the line clusters and the words of its
// fragments. The words are copied into the page's result before the next
// page starts, so the arrays are free for it.
type classScratch struct {
	order []int
	spans []lineSpan
	cl    []cluster
	words []visWord
}

// grow returns *p resized to n elements, reallocating only when it is too small.
// The contents are undefined.
func grow[T any](p *[]T, n int) []T {
	if cap(*p) < n {
		*p = make([]T, n)
	}
	return (*p)[:n]
}

// Trim drops the buffers that grew large, so that one huge page does not keep
// its memory for the rest of the worker's life.
func (s *Scratch) Trim() {
	const big = 1 << 17
	for k := range s.cls {
		if cap(s.cls[k].order) > big || cap(s.cls[k].words) > big {
			s.cls[k] = classScratch{}
		}
	}
	if cap(s.dup) > big || cap(s.floats) > 2*big || cap(s.items) > big || cap(s.evs) > 2*big || cap(s.segs) > 2*big {
		*s = Scratch{}
	}
}

// bucketSort sorts s with cmp, whose primary order is the float key: it is
// the order slices.SortFunc(s, cmp) gives (cmp must be a strict total order, so
// the result is unique), reached in linear time for evenly spread keys. The
// elements are counted into buckets by key, then each bucket is sorted on its
// own, so a key distribution that piles up still ends in an ordinary sort of
// the pile. tmp is scratch of the same length.
func bucketSort[T any](sc *Scratch, s, tmp []T, key func(*T) float64, cmp func(a, b T) int) {
	n := len(s)
	if n < 48 {
		slices.SortFunc(s, cmp)
		return
	}
	lo, hi := math.Inf(1), math.Inf(-1)
	for i := range s {
		k := key(&s[i])
		if k < lo {
			lo = k
		}
		if k > hi {
			hi = k
		}
	}
	span := hi - lo
	if !(span > 0) || math.IsInf(span, 0) || math.IsNaN(span) {
		slices.SortFunc(s, cmp)
		return
	}
	nb := n
	scale := float64(nb-1) / span
	both := grow(&sc.counts, 2*nb+1)
	count, pos := both[:nb+1], both[nb+1:]
	clear(count)
	for i := range s {
		count[int((key(&s[i])-lo)*scale)+1]++
	}
	for b := 1; b <= nb; b++ {
		count[b] += count[b-1]
	}
	// count[b] is now where bucket b starts; place stably.
	copy(pos, count[:nb])
	for i := range s {
		b := int((key(&s[i]) - lo) * scale)
		tmp[pos[b]] = s[i]
		pos[b]++
	}
	copy(s, tmp)
	for b := 0; b < nb; b++ {
		a, e := int(count[b]), int(count[b+1])
		switch {
		case e-a < 2:
		case e-a <= 16:
			insertionSort(s[a:e], cmp)
		default:
			slices.SortFunc(s[a:e], cmp)
		}
	}
}

func insertionSort[T any](s []T, cmp func(a, b T) int) {
	for i := 1; i < len(s); i++ {
		v := s[i]
		j := i
		for j > 0 && cmp(v, s[j-1]) < 0 {
			s[j] = s[j-1]
			j--
		}
		s[j] = v
	}
}
