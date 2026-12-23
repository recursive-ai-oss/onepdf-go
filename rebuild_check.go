package onepdf

// Some readers set the cross-reference data aside and collect the objects from
// the file themselves. When bytes follow a signature, this checks that such a
// reading comes to the same objects as the tables give. It searches the whole
// file for object headers, inside stream data, strings and comments like
// everywhere else.

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"slices"

	"recursiveai.org/go/onepdf/internal/hook"
	"recursiveai.org/go/onepdf/internal/lex"
)

func init() { hook.CheckRebuild = checkRebuild }

// Bounds on the search. Reaching one is reported like any other finding.
const (
	maxRebuildBytes   = 1 << 30
	maxRebuildHeaders = 1 << 21 // headers and object stream members together
	maxRebuildPending = 1 << 16 // readings of a header that are open at once
	maxRebuildStored  = 1 << 27 // stored plus decoded bytes of all object streams
	maxRebuildFilters = 4       // filters of one object stream
	rebuildBudget     = 64 << 20
	// What a reader can hold in a header (ISO 32000-2 Annex C).
	maxHeaderNum = 8388607
	maxHeaderGen = 65535
)

const (
	rebuildUnreadable  = "the file cannot be read"
	rebuildTooLarge    = "the file is too large or too complex to search for objects"
	rebuildBadNumbers  = "an object header is not written in plain digits within range"
	rebuildBadHeader   = "the header of an object in use is not in the standard form"
	rebuildHidden      = "an object in use lies inside stream data, a string or a comment"
	rebuildMissing     = "an object in use is not where the cross-reference data places it"
	rebuildAnother     = "the file holds another version of an object in use"
	rebuildFreed       = "the file holds a version of an object that is referred to but not in use"
	rebuildBadStream   = "an object stream cannot be read"
	rebuildBadObject   = "an object found in the file cannot be read"
	rebuildOtherRoot   = "the file names another document catalog or encryption dictionary than the current one"
	rebuildDamaged     = "the cross-reference data is damaged"
	rebuildCancelled   = "the search for objects was cancelled"
	rebuildStopped     = "the search for objects was not finished"
	rebuildBadTrailer  = "a trailer cannot be read"
	rebuildBareTrailer = "a trailer names the catalog without the encryption dictionary"
)

func checkRebuild(ctx context.Context, doc, shared any, work func(int) bool) (num int, problem string) {
	d := doc.(*Document)
	size := d.src.size()
	if size > maxRebuildBytes {
		return 0, rebuildTooLarge
	}
	// A reading of its own, so that edits and diagnostics of the caller's
	// document have no part in it.
	// A budget that runs out shows as reads that fail: whatever was found
	// after that is no finding about the file.
	store, _ := shared.(*sharedDecodes)
	defer func() {
		if problem != "" && store != nil && store.meter.Spent() {
			num, problem = 0, rebuildStopped
		}
	}()
	p, _, err := openPrefix(ctx, d, size, shared)
	if err != nil {
		return 0, rebuildUnreadable
	}
	v := p.(*Document)
	if v.rep.rebuilt {
		return 0, rebuildDamaged
	}
	buf, err := v.src.window(0, int(size))
	if err != nil || int64(len(buf)) != size {
		return 0, rebuildUnreadable
	}
	// Charged as opening a revision is, and by the length of the search.
	if !work(v.ObjectCount()>>2 + int(size>>6)) {
		return 0, rebuildStopped
	}
	c := &rebuildCheck{ctx: ctx, work: work, d: v, buf: buf, budget: rebuildBudget + 4*size,
		referred: make([]uint64, maxHeaderNum/64+1), parsed: map[streamKey]bool{}}
	for _, step := range []func() *updateProblem{c.search, c.objects, c.catalogs, c.judge} {
		if p := step(); p != nil {
			return p.num, p.text
		}
		if ctx.Err() != nil {
			return 0, rebuildCancelled
		}
	}
	return 0, ""
}

// found is one version of an object: a header in the file, or a member of an
// object stream that has one.
type found struct {
	num, gen int
	at       int    // offset of the "obj" keyword, or of the stream's for a member
	start    int    // offset of the number; unused for a member
	kwEnd    int    // offset after the keyword; unused for a member
	member   []byte // a member's value without the white space around it
	index    int    // a member's place in its stream
	inStream bool
}

type streamKey struct{ at, num, gen int }

type rebuildCheck struct {
	ctx      context.Context
	work     func(int) bool // the caller's budget
	d        *Document
	buf      []byte
	found    []found
	referred []uint64 // bit set of the numbers some "n g R" names
	parsed   map[streamKey]bool
	budget   int64 // bytes left to parse and compare
	stored   int64 // bytes of object streams read and decoded so far
}

// spend takes n bytes from the budget and reports false once it is used up.
func (c *rebuildCheck) spend(n int) bool {
	c.budget -= int64(n)
	return c.budget >= 0
}

func (c *rebuildCheck) isReferred(num int) bool {
	return uint(num) <= maxHeaderNum && c.referred[num/64]&(1<<(num%64)) != 0
}

// reading is one way a header or a reference may be under way: the run taken as
// the number and, once seen, the run taken as the generation.
type reading struct{ s1, e1, s2, e2 int }

// join empties src into dst. The order of readings does not matter, so the
// shorter list is always the one copied.
func join(dst, src *[]reading) {
	if len(*src) == 0 {
		return
	}
	if len(*dst) < len(*src) {
		*dst, *src = *src, *dst
	}
	*dst = append(*dst, *src...)
	*src = (*src)[:0]
}

// runBytes are the characters a number, well formed or not, is written with.
var runBytes = func() (t [256]bool) {
	for _, b := range []byte("0123456789+-.") {
		t[b] = true
	}
	return t
}()

func isRunByte(b byte) bool { return runBytes[b] }

// keywordStart reports whether b can open a keyword scanHeaders looks for.
func keywordStart(b byte) bool { return b == 'o' || b == '#' || b == 'R' }

// keywordObj returns the length of "obj" at the start of b, any letter of it
// possibly written as a "#" escape, or 0.
func keywordObj(b []byte) int {
	n := 0
	for _, want := range [...]byte{'o', 'b', 'j'} {
		switch {
		case n < len(b) && b[n] == want:
			n++
		case n+2 < len(b) && b[n] == '#' && hexDigit(b[n+1]) == int(want>>4) && hexDigit(b[n+2]) == int(want&15):
			n += 3
		default:
			return 0
		}
	}
	return n
}

func hexDigit(b byte) int {
	switch {
	case b >= '0' && b <= '9':
		return int(b - '0')
	case b >= 'a' && b <= 'f':
		return int(b-'a') + 10
	case b >= 'A' && b <= 'F':
		return int(b-'A') + 10
	}
	return -1
}

// plainNumber reads a run of digits, holding at a value above any that is in range.
func plainNumber(b []byte) (int, bool) {
	n := 0
	for _, x := range b {
		if x < '0' || x > '9' {
			return 0, false
		}
		n = min(n*10+int(x-'0'), 1<<30)
	}
	return n, true
}

// scanHeaders looks for two runs of number characters followed by the keyword
// obj or R, with any white space and comments between them. Every run starts a
// reading of its own, so a "%" that one reading takes for a comment is plain
// data to another. With header nil only references are collected.
func (c *rebuildCheck) scanHeaders(b []byte, header func(h reading, at, kwEnd int) *updateProblem) *updateProblem {
	// Readings between the runs (sep1) and after the second (sep2), outside and
	// inside a comment.
	var sep1, com1, run2, sep2, com2 []reading
	keyword := func(list *[]reading, i int) *updateProblem {
		if len(*list) == 0 {
			return nil
		}
		if n := keywordObj(b[i:]); n != 0 && header != nil {
			for _, h := range *list {
				if p := header(h, i, i+n); p != nil {
					return p
				}
			}
			*list = (*list)[:0]
		} else if b[i] == 'R' && (i+1 >= len(b) || !lex.IsRegular(b[i+1])) {
			for _, h := range *list {
				num, ok1 := plainNumber(b[h.s1:h.e1])
				_, ok2 := plainNumber(b[h.s2:h.e2])
				if ok1 && ok2 && num <= maxHeaderNum {
					c.referred[num/64] |= 1 << (num % 64)
				}
			}
			*list = (*list)[:0]
		}
		return nil
	}
	checked := 0
	for i := 0; i < len(b); {
		if i-checked >= 1<<16 {
			if checked = i; c.ctx.Err() != nil {
				return bad(0, rebuildCancelled)
			}
		}
		// With no reading open, nothing matters until the next number. This
		// is most of a file.
		if len(sep1)+len(com1)+len(sep2)+len(com2) == 0 {
			for stop := min(len(b), i+1<<16); i < stop && !isRunByte(b[i]); {
				i++
			}
			if i >= len(b) || !isRunByte(b[i]) {
				continue
			}
		}
		x := b[i]
		switch {
		case isRunByte(x):
			j := i + 1
			for j < len(b) && isRunByte(b[j]) {
				j++
			}
			sep2 = sep2[:0]
			run2 = append(run2[:0], sep1...)
			sep1 = sep1[:0]
			for k := range run2 {
				run2[k].s2, run2[k].e2 = i, j
			}
			next := byte('x')
			if j < len(b) {
				next = b[j]
				if keywordStart(next) {
					if p := keyword(&run2, j); p != nil {
						return p
					}
				}
			}
			switch {
			case lex.IsSpace(next):
				sep1 = append(sep1, reading{s1: i, e1: j})
				join(&sep2, &run2)
			case next == '%':
				com1 = append(com1, reading{s1: i, e1: j})
				join(&com2, &run2)
			}
			run2 = run2[:0]
			i = j
			if len(com1)+len(com2)+len(sep1)+len(sep2) > maxRebuildPending {
				return bad(0, rebuildTooLarge)
			}
			continue
		case x == '%':
			join(&com1, &sep1)
			join(&com2, &sep2)
		case x == '\r' || x == '\n':
			join(&sep1, &com1)
			join(&sep2, &com2)
		case lex.IsSpace(x):
		default:
			if keywordStart(x) {
				if p := keyword(&sep2, i); p != nil {
					return p
				}
			}
			sep1, sep2 = sep1[:0], sep2[:0]
		}
		i++
	}
	return nil
}

// search collects every header of the file.
func (c *rebuildCheck) search() *updateProblem {
	return c.scanHeaders(c.buf, func(h reading, at, kwEnd int) *updateProblem {
		num, ok1 := plainNumber(c.buf[h.s1:h.e1])
		gen, ok2 := plainNumber(c.buf[h.s2:h.e2])
		if !ok1 || !ok2 || num > maxHeaderNum || gen > maxHeaderGen {
			return bad(0, rebuildBadNumbers)
		}
		if len(c.found) >= maxRebuildHeaders {
			return bad(0, rebuildTooLarge)
		}
		c.found = append(c.found, found{num: num, gen: gen, at: at, start: h.s1, kwEnd: kwEnd})
		return nil
	})
}

// skipBlank returns the offset after the white space and comments at pos.
func skipBlank(b []byte, pos int) int {
	for pos < len(b) {
		switch {
		case lex.IsSpace(b[pos]):
			pos++
		case b[pos] == '%':
			for pos < len(b) && b[pos] != '\n' && b[pos] != '\r' {
				pos++
			}
		default:
			return pos
		}
	}
	return pos
}

// dictAt returns the position of the dictionary that follows pos, or -1.
func (c *rebuildCheck) dictAt(pos int) int {
	// Charged, since a long comment can stand before many headers.
	p := skipBlank(c.buf, pos)
	if c.spend(p-pos) && p+1 < len(c.buf) && c.buf[p] == '<' && c.buf[p+1] == '<' {
		return p
	}
	return -1
}

// streamData returns where the data of a stream starts, given the offset after
// its dictionary, or -1 when no stream keyword follows.
func (c *rebuildCheck) streamData(pos int) int {
	lx := lex.New(c.buf)
	lx.SetPos(pos)
	t := lx.Next()
	if t.Kind != lex.Keyword || string(t.Bytes) != "stream" {
		return -1
	}
	q := t.End
	for q < len(c.buf) && (c.buf[q] == ' ' || c.buf[q] == '\t') {
		q++
	}
	switch {
	case q+1 < len(c.buf) && c.buf[q] == '\r' && c.buf[q+1] == '\n':
		return q + 2
	case q < len(c.buf) && (c.buf[q] == '\r' || c.buf[q] == '\n'):
		return q + 1
	}
	return t.End
}

// length returns the /Length of a stream whose data starts at from, when
// "endstream" does follow that many bytes.
func (c *rebuildCheck) length(dict *Dict, from int) (int, bool) {
	v := dict.Raw("Length")
	if r, ok := v.(Ref); ok {
		v, _ = c.d.loadObject(r.Number, c.d.newest, 0)
	}
	n, ok := v.(Int)
	if !ok || n < 0 || int64(n) > int64(len(c.buf)-from) {
		return 0, false
	}
	end := from + int(n)
	for i := 0; i < 2 && end < len(c.buf) && lex.IsSpace(c.buf[end]); i++ {
		end++
	}
	return int(n), bytes.HasPrefix(c.buf[end:], []byte("endstream"))
}

// objects reads the dictionary behind each header: object streams add their
// members, and a trailer in a cross-reference stream is checked.
func (c *rebuildCheck) objects() *updateProblem {
	encrypt := c.d.trailer.Raw("Encrypt")
	lastAt, lastDict := -1, (*Dict)(nil)
	lastFrom := -1
	for i, n := 0, len(c.found); i < n; i++ {
		f := c.found[i]
		if !c.work(1) {
			return bad(0, rebuildStopped)
		}
		if i&0xfff == 0 && c.ctx.Err() != nil {
			return bad(0, rebuildCancelled)
		}
		// Readings that share a keyword share what follows it.
		if f.at != lastAt {
			lastAt, lastDict, lastFrom = f.at, nil, -1
			pos := c.dictAt(f.kwEnd)
			if c.budget < 0 {
				return bad(0, rebuildTooLarge)
			}
			if pos < 0 {
				continue
			}
			p := newParser(c.buf, c.d, c.d.newest)
			p.lx.SetPos(pos)
			obj, kw, err := p.next()
			end := p.lx.Pos()
			odd := p.dup || p.recovered
			p.release()
			if !c.spend(end - pos) {
				return bad(0, rebuildTooLarge)
			}
			dict, ok := obj.(*Dict)
			if err != nil || kw != "" || !ok {
				return bad(f.num, rebuildBadObject)
			}
			from := c.streamData(end)
			if from < 0 {
				continue
			}
			t, _ := dict.Name("Type")
			if t == "XRef" && dict.Has("Root") && encrypt != nil && dict.Raw("Encrypt") != encrypt {
				return bad(f.num, rebuildBareTrailer)
			}
			// A dictionary that reads in more than one way may name another type.
			if t == "ObjStm" || (odd || t == "") && dict.Has("N") && dict.Has("First") {
				lastDict, lastFrom = dict, from
			}
		}
		if lastDict == nil {
			continue
		}
		key := streamKey{at: f.at}
		if c.d.sec != nil {
			key.num, key.gen = f.num, f.gen // the key of the stream depends on them
		}
		if !c.parsed[key] {
			c.parsed[key] = true
			if p := c.members(f, lastDict, lastFrom); p != nil {
				return p
			}
		}
	}
	return nil
}

// members decodes the object stream behind header f.
func (c *rebuildCheck) members(f found, dict *Dict, from int) *updateProblem {
	n, ok := c.length(dict, from)
	if !ok || dict.Has("F") {
		return bad(f.num, rebuildBadStream)
	}
	s := &Stream{dict: dict, doc: c.d, rev: c.d.newest, ref: Ref{Number: f.num, Generation: f.gen}, off: int64(from), n: int64(n)}
	if len(s.Filters()) > maxRebuildFilters || c.stored+int64(n) >= maxRebuildStored {
		return bad(f.num, rebuildTooLarge)
	}
	c.stored += int64(n)
	// The bound holds before the decoded bytes are allocated.
	data, rest, err := s.decodePartial(c.ctx, maxRebuildStored-c.stored)
	if errors.Is(err, ErrLimit) {
		return bad(f.num, rebuildTooLarge)
	}
	if err != nil || len(rest) > 0 {
		return bad(f.num, rebuildBadStream)
	}
	c.stored += int64(len(data))
	if !c.work(int((int64(n) + int64(len(data))) >> 6)) {
		return bad(0, rebuildStopped)
	}
	nums, offs, body, ok := parseObjStm(dict, data)
	if !ok {
		return bad(f.num, rebuildBadStream)
	}
	if len(c.found)+len(nums) > maxRebuildHeaders {
		return bad(f.num, rebuildTooLarge)
	}
	for i, num := range nums {
		if num > maxHeaderNum {
			return bad(f.num, rebuildBadNumbers)
		}
		end := len(body)
		if i+1 < len(offs) {
			end = offs[i+1]
		}
		if !c.work(1) {
			return bad(0, rebuildStopped)
		}
		c.found = append(c.found, found{num: int(num), at: f.at, inStream: true, index: i, member: trimSpace(body[offs[i]:end])})
	}
	return c.scanHeaders(body, nil)
}

func trimSpace(b []byte) []byte {
	for len(b) > 0 && lex.IsSpace(b[0]) {
		b = b[1:]
	}
	for len(b) > 0 && lex.IsSpace(b[len(b)-1]) {
		b = b[:len(b)-1]
	}
	return b
}

// catalogs looks for every /Root and /Encrypt in the file. A reader that
// collects the objects takes the catalog from whichever trailer it comes to.
func (c *rebuildCheck) catalogs() *updateProblem {
	root, _ := c.d.trailer.Raw("Root").(Ref)
	encrypt, hasEncrypt := c.d.trailer.Raw("Encrypt").(Ref)
	var name []byte
	for i := 0; ; {
		k := bytes.IndexByte(c.buf[i:], '/')
		if k < 0 {
			break
		}
		i += k + 1
		j := i
		for j < len(c.buf) && j-i <= 32 && lex.IsRegular(c.buf[j]) {
			j++
		}
		if j-i > 32 {
			continue // longer than either name, however it is escaped
		}
		name = name[:0]
		for p := i; p < j; p++ {
			if c.buf[p] == '#' && p+2 < j && hexDigit(c.buf[p+1]) >= 0 && hexDigit(c.buf[p+2]) >= 0 {
				name = append(name, byte(hexDigit(c.buf[p+1])<<4|hexDigit(c.buf[p+2])))
				p += 2
				continue
			}
			name = append(name, c.buf[p])
		}
		var want Ref
		switch string(name) {
		case "Root":
			want = root
		case "Encrypt":
			if hasEncrypt {
				want = encrypt
			}
		default:
			continue
		}
		got, ok := c.refAt(j)
		if c.budget < 0 {
			return bad(0, rebuildTooLarge)
		}
		if !ok || got != want || want.Number == 0 {
			return bad(got.Number, rebuildOtherRoot)
		}
	}
	if c.d.trailer.Raw("Encrypt") == nil {
		return nil
	}
	for i := 0; ; {
		k := bytes.Index(c.buf[i:], []byte("trailer"))
		if k < 0 {
			return nil
		}
		i += k + len("trailer")
		pos := c.dictAt(i)
		if c.budget < 0 {
			return bad(0, rebuildTooLarge)
		}
		if pos < 0 {
			continue
		}
		p := newParser(c.buf, c.d, c.d.newest)
		p.lx.SetPos(pos)
		obj, _, err := p.next()
		end := p.lx.Pos()
		p.release()
		if !c.spend(end - pos) {
			return bad(0, rebuildTooLarge)
		}
		dict, ok := obj.(*Dict)
		if err != nil || !ok {
			return bad(0, rebuildBadTrailer)
		}
		if dict.Has("Root") && dict.Raw("Encrypt") != c.d.trailer.Raw("Encrypt") {
			return bad(0, rebuildBareTrailer)
		}
	}
}

// refAt reads the reference written at pos, after any white space and comments.
func (c *rebuildCheck) refAt(pos int) (Ref, bool) {
	lx := lex.New(c.buf)
	lx.SetPos(pos)
	a, b, r := lx.Next(), lx.Next(), lx.Next()
	c.spend(lx.Pos() - pos)
	if a.Kind != lex.Int || b.Kind != lex.Int || r.Kind != lex.Keyword || string(r.Bytes) != "R" {
		return Ref{}, false
	}
	return Ref{Number: int(clampInt32(a.Int)), Generation: int(clampInt32(b.Int))}, true
}

// extent returns the offset of "endobj" and the offset after it for the object
// whose header keyword ends at kwEnd.
func (c *rebuildCheck) extent(kwEnd int) (at, end int, ok bool) {
	p := newParser(c.buf, c.d, c.d.newest)
	p.strict = true
	p.lx.SetPos(kwEnd)
	obj, kw, err := p.next()
	pos := p.lx.Pos()
	bad := p.recovered
	p.release()
	if !c.spend(pos-kwEnd) || err != nil || bad {
		return 0, 0, false
	}
	if kw == "endobj" {
		return pos - len(kw), pos, true
	}
	if kw != "" {
		return 0, 0, false
	}
	if from := c.streamData(pos); from >= 0 {
		dict, isDict := obj.(*Dict)
		if !isDict {
			return 0, 0, false
		}
		n, ok := c.length(dict, from)
		if !ok {
			return 0, 0, false
		}
		pos = from + n
		lx := lex.New(c.buf)
		lx.SetPos(pos)
		if t := lx.Next(); t.Kind != lex.Keyword || string(t.Bytes) != "endstream" {
			return 0, 0, false
		}
		pos = lx.Pos()
	}
	lx := lex.New(c.buf)
	lx.SetPos(pos)
	t := lx.Next()
	if t.Kind != lex.Keyword || string(t.Bytes) != "endobj" {
		return 0, 0, false
	}
	return t.Start, t.End, true
}

// plainHeader reports whether "n g obj" stands at pos on one line, with only
// spaces or tabs between its parts and white space or the start of the file
// before it. Readers that look for headers agree on no other form.
func (c *rebuildCheck) plainHeader(pos int) bool {
	b := c.buf
	if pos > 0 && !lex.IsSpace(b[pos-1]) {
		return false
	}
	skip := func(match func(byte) bool) bool {
		start := pos
		for pos < len(b) && match(b[pos]) {
			pos++
		}
		return pos > start
	}
	digit := func(x byte) bool { return x >= '0' && x <= '9' }
	blank := func(x byte) bool { return x == ' ' || x == '\t' }
	return skip(digit) && skip(blank) && skip(digit) && skip(blank) && bytes.HasPrefix(b[pos:], []byte("obj"))
}

// inUse is one object as the current cross-reference data gives it.
type inUse struct {
	num, gen int
	at       int    // offset of its keyword, or of its stream's
	start    int    // offset of its number, when it stands in the file
	whole    []byte // from after "obj" to the end of "endobj"
	value    []byte // its value without the white space around it
	direct   bool
}

// judge compares every version found with the one in use.
func (c *rebuildCheck) judge() *updateProblem {
	slices.SortStableFunc(c.found, func(a, b found) int {
		return cmp.Or(cmp.Compare(a.num, b.num), cmp.Compare(a.at, b.at), cmp.Compare(a.index, b.index))
	})
	encrypted := c.d.sec != nil || c.d.trailer.Has("Encrypt")

	// Direct objects first: a member is placed by where its stream stands.
	direct := map[int]*inUse{}
	var missing *updateProblem
	var starts []int
	var numbers []int
	c.d.merged.each(func(num int, e xrefEntry) {
		if num > 0 && e.kind != 0 {
			numbers = append(numbers, num)
		}
	})
	slices.Sort(numbers)
	for _, num := range numbers {
		e, _ := c.d.merged.get(num)
		if e.kind != 1 || e.a == 0 {
			continue
		}
		pos := e.a + c.d.base
		for pos >= 0 && pos < int64(len(c.buf)) && lex.IsSpace(c.buf[pos]) {
			pos++
		}
		vs := c.versions(num)
		if len(vs) == 0 {
			continue // no reader can find an object with this number
		}
		i := slices.IndexFunc(vs, func(f found) bool { return !f.inStream && int64(f.start) == pos && f.gen == int(e.b) })
		if i < 0 {
			if missing == nil {
				missing = bad(num, rebuildMissing)
			}
			continue
		}
		f := vs[i]
		u := &inUse{num: num, gen: f.gen, at: f.at, start: f.start, direct: true}
		if at, end, ok := c.extent(f.kwEnd); ok {
			u.whole, u.value = c.buf[f.kwEnd:end], trimSpace(c.buf[f.kwEnd:at])
		}
		direct[num] = u
	}
	if missing != nil {
		return missing
	}
	exempt := map[int]bool{}
	// A number held by a cross-reference stream that nothing refers to is
	// free to appear again: writers reuse it from update to update.
	for _, num := range numbers {
		if u := direct[num]; u != nil && !c.isReferred(num) && c.isXRefStream(u) {
			delete(direct, num)
			exempt[num] = true
			continue
		}
		if u := direct[num]; u != nil {
			if !c.plainHeader(u.start) {
				return bad(num, rebuildBadHeader)
			}
			starts = append(starts, u.start)
		}
	}
	if p := c.hidden(starts); p != nil {
		return p
	}

	for first := 0; first < len(c.found); {
		num := c.found[first].num
		vs := c.versions(num)
		first += len(vs)
		if exempt[num] {
			continue
		}
		e, ok := c.d.merged.get(num)
		var u *inUse
		switch {
		case !ok || e.kind == 0 || e.kind == 1 && e.a == 0 || num == 0:
			if c.isReferred(num) {
				return bad(num, rebuildFreed)
			}
			continue
		case e.kind == 1:
			if u = direct[num]; u == nil {
				return bad(num, rebuildMissing)
			}
		default:
			container := direct[int(e.a)]
			if container == nil {
				return bad(num, rebuildMissing)
			}
			i := slices.IndexFunc(vs, func(f found) bool { return f.inStream && f.at == container.at && f.index == int(e.b) })
			if i < 0 {
				return bad(num, rebuildMissing)
			}
			u = &inUse{num: num, at: container.at, value: vs[i].member}
		}
		for i := range vs {
			f := &vs[i]
			if !u.direct && f.inStream && f.at == u.at && f.index == int(e.b) || u.direct && !f.inStream && f.start == u.start {
				continue
			}
			copied, ok := c.same(u, f, encrypted)
			if !ok {
				return bad(num, rebuildTooLarge)
			}
			switch {
			case f.gen != u.gen:
				return bad(num, rebuildAnother)
			case copied:
			case u.direct && f.at >= u.at:
				return bad(num, rebuildAnother)
			case !u.direct && (!f.inStream || f.at >= u.at):
				return bad(num, rebuildAnother)
			}
		}
	}
	return nil
}

// versions returns the sorted entries of c.found for num.
func (c *rebuildCheck) versions(num int) []found {
	lo, _ := slices.BinarySearchFunc(c.found, num, func(f found, n int) int { return cmp.Compare(f.num, n) })
	hi := lo
	for hi < len(c.found) && c.found[hi].num == num {
		hi++
	}
	return c.found[lo:hi]
}

func (c *rebuildCheck) isXRefStream(u *inUse) bool {
	obj, err := c.d.loadObject(u.num, c.d.newest, 0)
	s, ok := obj.(*Stream)
	if err != nil || !ok {
		return false
	}
	t, _ := s.dict.Name("Type")
	return t == "XRef"
}

// same reports whether version f is the one in use written again, byte for
// byte. ok is false when the budget for comparing is used up.
func (c *rebuildCheck) same(u *inUse, f *found, encrypted bool) (copied, ok bool) {
	switch {
	case f.gen != u.gen:
		return false, true
	case f.inStream:
		// Strings are encrypted differently inside an object stream.
		if u.direct && encrypted || u.value == nil {
			return false, true
		}
		return bytes.Equal(f.member, u.value), c.spend(min(len(f.member), len(u.value)))
	case u.direct:
		if u.whole == nil {
			return false, true
		}
		if !c.spend(commonPrefix(c.buf[f.kwEnd:], u.whole)) {
			return false, false
		}
		return bytes.HasPrefix(c.buf[f.kwEnd:], u.whole), true
	}
	if encrypted || len(u.value) == 0 {
		return false, true
	}
	p := f.kwEnd
	for p < len(c.buf) && lex.IsSpace(c.buf[p]) {
		p++
	}
	if !c.spend(commonPrefix(c.buf[p:], u.value)) {
		return false, false
	}
	if !bytes.HasPrefix(c.buf[p:], u.value) {
		return false, true
	}
	for p += len(u.value); p < len(c.buf) && lex.IsSpace(c.buf[p]); p++ {
	}
	return bytes.HasPrefix(c.buf[p:], []byte("endobj")), true
}

func commonPrefix(a, b []byte) int {
	n := min(len(a), len(b))
	i := 0
	for ; i+8 <= n && string(a[i:i+8]) == string(b[i:i+8]); i += 8 {
	}
	for i < n && a[i] == b[i] {
		i++
	}
	return i
}

// hidden reads the file from front to back and reports an object in use whose
// header is not met as two tokens of the file: it lies in stream data, a string
// or a comment, where a reader that goes through the file does not see it.
func (c *rebuildCheck) hidden(starts []int) *updateProblem {
	slices.Sort(starts)
	lx := lex.New(c.buf)
	var t lex.Token
	header := -1 // offset after the latest "obj"
	next := 0
	for steps := 0; next < len(starts); steps++ {
		if steps&0xffff == 0 && c.ctx.Err() != nil {
			return bad(0, rebuildCancelled)
		}
		lx.NextInto(&t)
		if t.Kind == lex.EOF || t.Start > starts[next] {
			break
		}
		if t.Start == starts[next] {
			next++
			continue
		}
		if t.Kind != lex.Keyword {
			continue
		}
		switch string(t.Bytes) {
		case "obj":
			header = t.End
		case "stream":
			end := c.skipStream(header, t)
			header = -1
			lx.SetPos(end)
		}
	}
	if next < len(starts) {
		num := 0
		for _, f := range c.found {
			if !f.inStream && f.start == starts[next] {
				num = f.num
				break
			}
		}
		return bad(num, rebuildHidden)
	}
	return nil
}

// skipStream returns where the stream that opens with keyword t ends.
func (c *rebuildCheck) skipStream(header int, t lex.Token) int {
	from := c.streamData(t.Start)
	if from < 0 {
		return t.End
	}
	if header >= 0 {
		// Read no further than the keyword, which the dictionary precedes.
		p := newParser(c.buf[:t.Start], c.d, c.d.newest)
		p.lx.SetPos(header)
		obj, _, err := p.next()
		p.release()
		if dict, ok := obj.(*Dict); err == nil && ok {
			if n, ok := c.length(dict, from); ok {
				return from + n
			}
		}
	}
	if k := bytes.Index(c.buf[from:], []byte("endstream")); k >= 0 {
		return from + k + len("endstream")
	}
	return len(c.buf)
}
