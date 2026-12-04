package textlayout

// The Unicode Bidirectional Algorithm (UAX #9, Unicode 17): rules P2-P3,
// X1-X10, W1-W7, N0-N2, I1-I2 and L1-L2 over a string of code points.
//
// The text layer is read in visual order and put into logical order by
// reordering it as if it were logical text, so the entry points here take
// code points and give back levels and a display order.

type bidiClass uint8

const (
	bcL bidiClass = iota
	bcR
	bcAL
	bcEN
	bcES
	bcET
	bcAN
	bcCS
	bcNSM
	bcBN
	bcB
	bcS
	bcWS
	bcON
	bcLRE
	bcLRO
	bcRLE
	bcRLO
	bcPDF
	bcLRI
	bcRLI
	bcFSI
	bcPDI
)

type bidiRange struct {
	lo, hi uint32
	c      bidiClass
}

type bidiBracket struct {
	cp, pair uint32
	open     bool
}

// bidiClassOf returns the bidirectional class of r; code points the table
// does not list are L.
func bidiClassOf(r rune) bidiClass {
	c := uint32(r)
	if c < 128 {
		return bidiASCII[c]
	}
	return bidiClassSearch(c)
}

// bidiASCII is the class of each ASCII character, read from the table once.
var bidiASCII = func() (t [128]bidiClass) {
	for c := range t {
		t[c] = bidiClassSearch(uint32(c))
	}
	return
}()

func bidiClassSearch(c uint32) bidiClass {
	lo, hi := 0, len(bidiRanges)
	for lo < hi {
		m := int(uint(lo+hi) >> 1)
		if bidiRanges[m].hi < c {
			lo = m + 1
		} else {
			hi = m
		}
	}
	if lo < len(bidiRanges) && bidiRanges[lo].lo <= c {
		return bidiRanges[lo].c
	}
	return bcL
}

// bidiBracketOf returns the paired-bracket data of r.
func bidiBracketOf(r rune) (pair uint32, open, ok bool) {
	c := uint32(r)
	lo, hi := 0, len(bidiBrackets)
	for lo < hi {
		m := int(uint(lo+hi) >> 1)
		if bidiBrackets[m].cp < c {
			lo = m + 1
		} else {
			hi = m
		}
	}
	if lo < len(bidiBrackets) && bidiBrackets[lo].cp == c {
		return bidiBrackets[lo].pair, bidiBrackets[lo].open, true
	}
	return 0, false, false
}

// bidiCanonicalBracket maps the two brackets with canonical equivalents to
// their equivalents (UAX #9 BD16 note).
func bidiCanonicalBracket(c uint32) uint32 {
	switch c {
	case 0x2329:
		return 0x3008
	case 0x232A:
		return 0x3009
	}
	return c
}

const bidiMaxDepth = 125

// Base directions for [bidiResolve].
const (
	bidiLTR  = 0
	bidiRTL  = 1
	bidiAuto = 2
)

func isIsolateInit(c bidiClass) bool { return c == bcLRI || c == bcRLI || c == bcFSI }
func isRemovedByX9(c bidiClass) bool {
	return c == bcBN || c == bcLRE || c == bcRLE || c == bcLRO || c == bcRLO || c == bcPDF
}
func isNI(c bidiClass) bool {
	return c == bcB || c == bcS || c == bcWS || c == bcON || c == bcFSI || c == bcLRI || c == bcRLI || c == bcPDI
}

// bidiResolve returns the embedding level of every code point of text after
// L1, for the base direction dir. Characters removed by X9 take the level of
// the character before them (UAX #9 5.2). paraLevel is the level of the
// first paragraph.
func bidiResolve(text []rune, dir int) (levels []uint8, paraLevel uint8) {
	levels = make([]uint8, len(text))
	first := true
	start := 0
	for start < len(text) {
		end := start
		for end < len(text) && bidiClassOf(text[end]) != bcB {
			end++
		}
		if end < len(text) {
			end++ // the separator belongs to its paragraph
		}
		pl := bidiParagraph(text[start:end], levels[start:end], dir)
		if first {
			paraLevel = pl
			first = false
		}
		start = end
	}
	return levels, paraLevel
}

type bidiStackEntry struct {
	level    uint8
	override bidiClass // bcON for neutral
	isolate  bool
}

func bidiParagraph(text []rune, levels []uint8, dir int) uint8 {
	n := len(text)
	orig := make([]bidiClass, n)
	for i, r := range text {
		orig[i] = bidiClassOf(r)
	}
	// Matching isolate initiators and PDIs (BD9), with an explicit stack.
	matchPDI := make([]int, n)
	matchInit := make([]int, n)
	for i := range matchPDI {
		matchPDI[i], matchInit[i] = -1, -1
	}
	var stk []int
	for i, c := range orig {
		switch {
		case isIsolateInit(c):
			stk = append(stk, i)
		case c == bcPDI:
			if len(stk) > 0 {
				j := stk[len(stk)-1]
				stk = stk[:len(stk)-1]
				matchPDI[j] = i
				matchInit[i] = j
			}
		}
	}
	// P2, P3.
	var para uint8
	switch dir {
	case bidiLTR:
		para = 0
	case bidiRTL:
		para = 1
	default:
		para = bidiFirstStrong(orig, 0, n, matchPDI)
	}
	// X1-X8.
	types := make([]bidiClass, n)
	copy(types, orig)
	stack := make([]bidiStackEntry, 0, bidiMaxDepth+2)
	stack = append(stack, bidiStackEntry{para, bcON, false})
	overflowIso, overflowEmb, validIso := 0, 0, 0
	for i := 0; i < n; i++ {
		c := orig[i]
		top := stack[len(stack)-1]
		switch c {
		case bcRLE, bcLRE, bcRLO, bcLRO, bcRLI, bcLRI, bcFSI:
			isIso := c == bcRLI || c == bcLRI || c == bcFSI
			if isIso {
				levels[i] = top.level
				if top.override != bcON {
					types[i] = top.override
				}
			}
			rtl := c == bcRLE || c == bcRLO || c == bcRLI
			if c == bcFSI {
				end := matchPDI[i]
				if end < 0 {
					end = n
				}
				rtl = bidiFirstStrong(orig, i+1, end, matchPDI) == 1
			}
			var nl uint8
			if rtl {
				nl = (top.level + 1) | 1
			} else {
				nl = (top.level + 2) &^ 1
			}
			if nl <= bidiMaxDepth && overflowIso == 0 && overflowEmb == 0 {
				ov := bcON
				if c == bcRLO {
					ov = bcR
				} else if c == bcLRO {
					ov = bcL
				}
				if isIso {
					validIso++
				}
				stack = append(stack, bidiStackEntry{nl, ov, isIso})
			} else if isIso {
				overflowIso++
			} else if overflowIso == 0 {
				overflowEmb++
			}
		case bcPDI:
			if overflowIso > 0 {
				overflowIso--
			} else if validIso > 0 {
				overflowEmb = 0
				for !stack[len(stack)-1].isolate {
					stack = stack[:len(stack)-1]
				}
				stack = stack[:len(stack)-1]
				validIso--
			}
			top = stack[len(stack)-1]
			levels[i] = top.level
			if top.override != bcON {
				types[i] = top.override
			}
		case bcPDF:
			if overflowIso > 0 {
				// nothing
			} else if overflowEmb > 0 {
				overflowEmb--
			} else if !top.isolate && len(stack) >= 2 {
				stack = stack[:len(stack)-1]
			}
			levels[i] = stack[len(stack)-1].level
		case bcB:
			levels[i] = para
		case bcBN:
			levels[i] = top.level
		default:
			levels[i] = top.level
			if top.override != bcON {
				types[i] = top.override
			}
		}
	}
	// X9: removed characters stay out of the runs below.
	removed := func(i int) bool { return isRemovedByX9(orig[i]) }
	// X10: level runs and isolating run sequences.
	type run struct{ idx []int }
	var runs []run
	runOf := make([]int, n)
	for i := range runOf {
		runOf[i] = -1
	}
	for i := 0; i < n; i++ {
		if removed(i) {
			continue
		}
		if len(runs) > 0 {
			last := runs[len(runs)-1].idx
			if levels[last[len(last)-1]] == levels[i] {
				runs[len(runs)-1].idx = append(runs[len(runs)-1].idx, i)
				runOf[i] = len(runs) - 1
				continue
			}
		}
		runs = append(runs, run{[]int{i}})
		runOf[i] = len(runs) - 1
	}
	emb := append([]uint8(nil), levels...)
	used := make([]bool, len(runs))
	for ri := range runs {
		if used[ri] {
			continue
		}
		// A sequence starts with a run that does not start with a PDI that matches an initiator.
		f := runs[ri].idx[0]
		if orig[f] == bcPDI && matchInit[f] >= 0 {
			continue
		}
		var seq []int
		cur := ri
		for {
			used[cur] = true
			seq = append(seq, runs[cur].idx...)
			l := seq[len(seq)-1]
			if isIsolateInit(orig[l]) && matchPDI[l] >= 0 {
				nr := runOf[matchPDI[l]]
				if nr >= 0 && !used[nr] {
					cur = nr
					continue
				}
			}
			break
		}
		bidiSequence(text, orig, types, emb, levels, seq, para, removed)
	}
	// Runs that were skipped as continuations of an unmatched structure.
	for ri := range runs {
		if !used[ri] {
			bidiSequence(text, orig, types, emb, levels, runs[ri].idx, para, removed)
		}
	}
	// L1.
	for i := 0; i < n; i++ {
		c := orig[i]
		if c == bcS || c == bcB {
			levels[i] = para
			for j := i - 1; j >= 0; j-- {
				cj := orig[j]
				if cj == bcWS || isIsolateInit(cj) || cj == bcPDI || isRemovedByX9(cj) {
					levels[j] = para
				} else {
					break
				}
			}
		}
	}
	for j := n - 1; j >= 0; j-- {
		cj := orig[j]
		if cj == bcWS || isIsolateInit(cj) || cj == bcPDI || isRemovedByX9(cj) {
			levels[j] = para
		} else {
			break
		}
	}
	// Removed characters take the level of the one before.
	prev := para
	for i := 0; i < n; i++ {
		if removed(i) {
			levels[i] = prev
		} else {
			prev = levels[i]
		}
	}
	return para
}

// bidiFirstStrong implements P2 over orig[from:to], skipping isolates.
func bidiFirstStrong(orig []bidiClass, from, to int, matchPDI []int) uint8 {
	for i := from; i < to; i++ {
		switch c := orig[i]; {
		case c == bcL:
			return 0
		case c == bcR || c == bcAL:
			return 1
		case isIsolateInit(c):
			if matchPDI[i] < 0 {
				return 0
			}
			i = matchPDI[i]
		}
	}
	return 0
}

// bidiSequence resolves one isolating run sequence (W, N, I rules).
func bidiSequence(text []rune, orig, types []bidiClass, emb, levels []uint8, seq []int, para uint8, removed func(int) bool) {
	if len(seq) == 0 {
		return
	}
	level := emb[seq[0]]
	// sos and eos (X10).
	n := len(types)
	prevLevel := para
	for j := seq[0] - 1; j >= 0; j-- {
		if !removed(j) {
			prevLevel = emb[j]
			break
		}
	}
	nextLevel := para
	last := seq[len(seq)-1]
	if !(isIsolateInit(orig[last])) {
		for j := last + 1; j < n; j++ {
			if !removed(j) {
				nextLevel = emb[j]
				break
			}
		}
	}
	dirOf := func(l uint8) bidiClass {
		if l&1 == 1 {
			return bcR
		}
		return bcL
	}
	sos := dirOf(max8(level, prevLevel))
	eos := dirOf(max8(level, nextLevel))
	e := dirOf(level)

	t := make([]bidiClass, len(seq))
	for i, ix := range seq {
		t[i] = types[ix]
	}
	// W1.
	for i := range t {
		if t[i] == bcNSM {
			switch {
			case i == 0:
				t[i] = sos
			case isIsolateInit(t[i-1]) || t[i-1] == bcPDI:
				t[i] = bcON
			default:
				t[i] = t[i-1]
			}
		}
	}
	// W2.
	for i := range t {
		if t[i] == bcEN {
			s := sos
			for j := i - 1; j >= 0; j-- {
				if t[j] == bcL || t[j] == bcR || t[j] == bcAL {
					s = t[j]
					break
				}
			}
			if s == bcAL {
				t[i] = bcAN
			}
		}
	}
	// W3.
	for i := range t {
		if t[i] == bcAL {
			t[i] = bcR
		}
	}
	// W4.
	for i := 1; i+1 < len(t); i++ {
		if t[i] == bcES && t[i-1] == bcEN && t[i+1] == bcEN {
			t[i] = bcEN
		} else if t[i] == bcCS && (t[i-1] == bcEN || t[i-1] == bcAN) && t[i+1] == t[i-1] {
			t[i] = t[i-1]
		}
	}
	// W5.
	for i := 0; i < len(t); {
		if t[i] != bcET {
			i++
			continue
		}
		j := i
		for j < len(t) && t[j] == bcET {
			j++
		}
		if (i > 0 && t[i-1] == bcEN) || (j < len(t) && t[j] == bcEN) {
			for k := i; k < j; k++ {
				t[k] = bcEN
			}
		}
		i = j
	}
	// W6.
	for i := range t {
		if t[i] == bcES || t[i] == bcET || t[i] == bcCS {
			t[i] = bcON
		}
	}
	// W7.
	for i := range t {
		if t[i] == bcEN {
			s := sos
			for j := i - 1; j >= 0; j-- {
				if t[j] == bcL || t[j] == bcR {
					s = t[j]
					break
				}
			}
			if s == bcL {
				t[i] = bcL
			}
		}
	}
	// N0.
	bidiBracketPairs(text, orig, t, seq, e, sos)
	// N1, N2.
	strong := func(c bidiClass) (bidiClass, bool) {
		switch c {
		case bcL:
			return bcL, true
		case bcR, bcEN, bcAN:
			return bcR, true
		}
		return 0, false
	}
	for i := 0; i < len(t); {
		if !isNI(t[i]) {
			i++
			continue
		}
		j := i
		for j < len(t) && isNI(t[j]) {
			j++
		}
		before := sos
		if i > 0 {
			before, _ = strong(t[i-1])
		}
		after := eos
		if j < len(t) {
			after, _ = strong(t[j])
		}
		r := e
		if before == after {
			r = before
		}
		for k := i; k < j; k++ {
			t[k] = r
		}
		i = j
	}
	// I1, I2.
	for i, ix := range seq {
		l := level
		if level&1 == 0 {
			switch t[i] {
			case bcR:
				l = level + 1
			case bcAN, bcEN:
				l = level + 2
			}
		} else {
			switch t[i] {
			case bcL, bcEN, bcAN:
				l = level + 1
			}
		}
		levels[ix] = l
	}
}

func max8(a, b uint8) uint8 {
	if a > b {
		return a
	}
	return b
}

// bidiBracketPairs applies N0 to the sequence's bracket pairs (BD14-BD16).
func bidiBracketPairs(text []rune, orig, t []bidiClass, seq []int, e, sos bidiClass) {
	type pair struct{ o, c int }
	var pairs []pair
	type open struct {
		pair uint32
		pos  int
	}
	var stack []open
	for i, ix := range seq {
		if t[i] != bcON {
			continue
		}
		p, isOpen, ok := bidiBracketOf(text[ix])
		if !ok {
			continue
		}
		if isOpen {
			if len(stack) == 63 {
				break
			}
			stack = append(stack, open{bidiCanonicalBracket(p), i})
			continue
		}
		cc := bidiCanonicalBracket(uint32(text[ix]))
		for k := len(stack) - 1; k >= 0; k-- {
			if stack[k].pair == cc {
				pairs = append(pairs, pair{stack[k].pos, i})
				stack = stack[:k]
				break
			}
		}
	}
	// Sort by opening position (insertion sort: pairs are nearly sorted).
	for i := 1; i < len(pairs); i++ {
		for j := i; j > 0 && pairs[j].o < pairs[j-1].o; j-- {
			pairs[j], pairs[j-1] = pairs[j-1], pairs[j]
		}
	}
	strongOf := func(c bidiClass) (bidiClass, bool) {
		switch c {
		case bcL:
			return bcL, true
		case bcR, bcEN, bcAN:
			return bcR, true
		}
		return 0, false
	}
	for _, p := range pairs {
		foundE, foundO := false, false
		for k := p.o + 1; k < p.c; k++ {
			if s, ok := strongOf(t[k]); ok {
				if s == e {
					foundE = true
					break
				}
				foundO = true
			}
		}
		var res bidiClass
		switch {
		case foundE:
			res = e
		case foundO:
			ctx := sos
			for k := p.o - 1; k >= 0; k-- {
				if s, ok := strongOf(t[k]); ok {
					ctx = s
					break
				}
			}
			if ctx != e {
				res = ctx
			} else {
				res = e
			}
		default:
			continue
		}
		for _, k := range [2]int{p.o, p.c} {
			t[k] = res
			// Characters that were NSM originally and follow the bracket take its type.
			for m := k + 1; m < len(seq) && orig[seq[m]] == bcNSM; m++ {
				t[m] = res
			}
		}
	}
}

// bidiVisualOrder returns, for each display position, the index of the code
// point shown there (L2). levels are per code point.
func bidiVisualOrder(levels []uint8) []int {
	n := len(levels)
	order := make([]int, n)
	for i := range order {
		order[i] = i
	}
	var maxL, minOdd uint8 = 0, 255
	for _, l := range levels {
		if l > maxL {
			maxL = l
		}
		if l&1 == 1 && l < minOdd {
			minOdd = l
		}
	}
	for l := maxL; l >= minOdd && l > 0; l-- {
		for i := 0; i < n; {
			if levels[order[i]] < l {
				i++
				continue
			}
			j := i
			for j < n && levels[order[j]] >= l {
				j++
			}
			for a, b := i, j-1; a < b; a, b = a+1, b-1 {
				order[a], order[b] = order[b], order[a]
			}
			i = j
		}
	}
	return order
}
