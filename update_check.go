package onepdf

// Accounting for the bytes of one incremental update. A reader that takes the
// cross-reference data at its word and one that scans the file for objects see
// the same document only when an update holds nothing but the objects its own
// table lists, that table, the trailer and the startxref lines (ISO 32000-2
// 7.5.5 and 7.5.6).

import (
	"bytes"

	"recursiveai.org/go/onepdf/internal/hook"
	"recursiveai.org/go/onepdf/internal/lex"
)

func init() {
	hook.CheckUpdate = func(prefix any, from int64, work func(int) bool) (int, string) {
		return prefix.(*Document).checkUpdate(from, work)
	}
}

const (
	// Comments are not listed among what an update holds, but MuPDF signs its
	// updates with one. Short ones that hold no PDF syntax are let through: each
	// at most so long, the % included, and so much in all per update.
	maxUpdateCommentLen   = 128
	maxUpdateCommentBytes = 512
	// A reader looks for startxref in the last kilobyte of the file.
	maxStartXRefTail = 1024
	maxUpdateBytes   = 1 << 30
	// The highest /Size an update may state. Readers differ over what they do
	// with more objects than they can hold.
	maxUpdateSize = 1 << 23
	// The white space a listed offset may point into before the update begins:
	// the end-of-line after the previous %%EOF, with room to spare.
	maxBlankBefore = 32
)

// updateCheck is the state of one walk over the bytes of an update.
type updateCheck struct {
	d        *Document
	sec      *xrefSection
	buf      []byte
	from     int64
	pos      int
	comments int           // bytes of them so far
	members  bool          // the bytes are a member of an object stream, which holds none
	visited  map[int]int64 // object number to the offset of its listed header
	copies   map[int]*copyOf
	streams  []int // object streams stored in this update
	xref     bool  // the cross-reference stream of the section was read
	highest  int64 // the highest object number the section's table lists, free ones included
	// work is asked before something that costs: see hook.CheckUpdate.
	work func(int) bool
}

const stopped = "the check was stopped before its end"

// copyOf is what every copy of one object in an update must repeat.
type copyOf struct {
	gen    int64
	bytes  []byte // from "obj" to "endobj"
	listed bool   // the table points at one of the copies
}

type updateProblem struct {
	num  int
	text string
}

func (d *Document) checkUpdate(from int64, work func(int) bool) (num int, problem string) {
	sec := d.sections[d.newest]
	if from < 0 || from >= sec.end || sec.end != d.src.size() || sec.end-from > maxUpdateBytes {
		return 0, "the update does not end where its cross-reference data says"
	}
	// The bytes are read and compared a few times over, and every number of the
	// merged table is looked at.
	if !work(int((sec.end-from)>>6) + d.merged.len()>>4) {
		return 0, stopped
	}
	buf, err := d.src.window(from, int(sec.end-from))
	if err != nil || int64(len(buf)) != sec.end-from {
		return 0, "the update cannot be read"
	}
	c := &updateCheck{d: d, sec: sec, buf: buf, from: from, visited: map[int]int64{}, copies: map[int]*copyOf{}, work: work}
	for _, step := range []func() *updateProblem{c.walk, c.listed, c.entries, c.objectStreams, c.trailer} {
		if p := step(); p != nil {
			return p.num, p.text
		}
	}
	return 0, ""
}

func bad(num int, text string) *updateProblem { return &updateProblem{num, text} }

// skip passes white space and the comments that are let through. It reports
// false at a comment that is not.
func (c *updateCheck) skip() bool {
	for c.pos < len(c.buf) {
		switch b := c.buf[c.pos]; {
		case lex.IsSpace(b):
			c.pos++
		case b == '%':
			n, ok := c.comment(c.buf[c.pos:])
			if !ok {
				return false
			}
			c.pos += n
		default:
			return true
		}
	}
	return true
}

// comment counts the comment that b starts with against the update's limits
// and returns its length.
func (c *updateCheck) comment(b []byte) (int, bool) {
	n := 0
	for n < len(b) && b[n] != '\r' && b[n] != '\n' && n <= maxUpdateCommentLen {
		n++
	}
	c.comments += n
	return n, !c.members && n <= maxUpdateCommentLen && c.comments <= maxUpdateCommentBytes && harmlessComment(b[:n])
}

// within holds the comments between the tokens of a value to the same limits.
func (c *updateCheck) within(value []byte) bool {
	if bytes.IndexByte(value, '%') < 0 {
		return true
	}
	var lx lex.Lexer
	lx.Reset(value)
	for end := 0; ; {
		tok := lx.Next()
		start := tok.Start
		if tok.Kind == lex.EOF {
			start = len(value)
		}
		for i := end; i < start; i++ {
			if value[i] == '%' {
				n, ok := c.comment(value[i:start])
				if !ok {
					return false
				}
				i += n
			}
		}
		if tok.Kind == lex.EOF {
			return true
		}
		end = tok.End
	}
}

func harmlessComment(b []byte) bool {
	for _, x := range b {
		if x < ' ' || x > '~' {
			return false
		}
	}
	for _, word := range []string{"obj", "xref", "trailer", "stream", "EOF", "<<"} {
		if bytes.Contains(b, []byte(word)) {
			return false
		}
	}
	return true
}

// keyword consumes word, which must be followed by white space, a delimiter or the end.
func (c *updateCheck) keyword(word string) bool {
	if !bytes.HasPrefix(c.buf[c.pos:], []byte(word)) {
		return false
	}
	if end := c.pos + len(word); end < len(c.buf) && lex.IsRegular(c.buf[end]) {
		return false
	}
	c.pos += len(word)
	return true
}

func (c *updateCheck) space() bool {
	start := c.pos
	for c.pos < len(c.buf) && lex.IsSpace(c.buf[c.pos]) {
		c.pos++
	}
	return c.pos > start
}

// integer consumes an unsigned decimal number.
func (c *updateCheck) integer() (int64, bool) {
	n, start := int64(0), c.pos
	for c.pos < len(c.buf) && c.buf[c.pos] >= '0' && c.buf[c.pos] <= '9' && c.pos-start < 18 {
		n = n*10 + int64(c.buf[c.pos]-'0')
		c.pos++
	}
	return n, c.pos > start && (c.pos >= len(c.buf) || !lex.IsRegular(c.buf[c.pos]))
}

func (c *updateCheck) header() (num, gen int64, ok bool) {
	num, ok = c.integer()
	if !ok || !c.space() {
		return 0, 0, false
	}
	gen, ok = c.integer()
	if !ok || !c.space() {
		return 0, 0, false
	}
	return num, gen, c.keyword("obj")
}

// value reads one object at the current position and refuses any that had to be guessed at.
func (c *updateCheck) value(num int) (Object, string, *updateProblem) {
	p := newParser(c.buf, c.d, c.d.newest)
	defer p.release()
	p.strict = true
	p.lx.SetPos(c.pos)
	obj, kw, err := p.next()
	switch {
	case err != nil:
		return nil, "", bad(num, "an object cannot be read")
	case p.dup:
		return nil, "", bad(num, "a dictionary gives the same key twice")
	case p.recovered:
		return nil, "", bad(num, "an object is malformed")
	}
	start := c.pos
	c.pos = p.lx.Pos()
	if !c.within(c.buf[start:c.pos]) {
		return nil, "", bad(num, "an object holds a comment that is not let through")
	}
	return obj, kw, nil
}

// walk reads the update from front to back.
func (c *updateCheck) walk() *updateProblem {
	const stray = "there are bytes that belong to no listed object, table or trailer"
	for {
		if !c.skip() {
			return bad(0, stray)
		}
		if !c.work(1) {
			return bad(0, stopped)
		}
		start := c.pos
		switch {
		case c.keyword("xref"):
			if c.sec.stream || c.from+int64(start) != c.sec.offset+c.d.base {
				return bad(0, stray)
			}
			return c.table()
		case c.keyword("startxref"):
			if !c.sec.stream || !c.xref {
				return bad(0, stray)
			}
			c.pos = start
			return c.tail()
		}
		if p := c.object(); p != nil {
			return p
		}
	}
}

func (c *updateCheck) object() *updateProblem {
	at := c.from + int64(c.pos)
	// A listed offset may point at white space in front of the header, which
	// every reader passes over. A comment there is another matter.
	blank := c.pos
	for blank > 0 && lex.IsSpace(c.buf[blank-1]) {
		blank--
	}
	num64, gen, ok := c.header()
	if !ok || num64 > 1<<31-1 {
		return bad(0, "there are bytes that belong to no listed object, table or trailer")
	}
	num := int(num64)
	isXRef := c.sec.stream && at == c.sec.offset+c.d.base
	e, ok := c.sec.entries.get(num)
	low := c.from + int64(blank)
	if blank == 0 {
		low -= c.d.blankBefore(c.from)
	}
	entry := ok && e.kind == 1 && e.a+c.d.base >= low && e.a+c.d.base <= at && int64(e.b) == gen
	listed := isXRef || entry
	start := c.pos - len("obj")
	streams := len(c.streams)
	if p := c.body(num, gen, isXRef); p != nil {
		return p
	}
	// An object written again must be written the same, byte for byte.
	first, again := c.copies[num]
	switch {
	case !again:
		first = &copyOf{gen: gen, bytes: c.buf[start:c.pos]}
		c.copies[num] = first
	case first.gen != gen || !bytes.Equal(first.bytes, c.buf[start:c.pos]):
		return bad(num, "an object is defined twice in one update")
	}
	if listed {
		first.listed = true
		if entry {
			c.visited[num] = e.a + c.d.base
		} else {
			c.visited[num] = at
		}
	} else {
		c.streams = c.streams[:streams] // only the listed copy is looked into
	}
	return nil
}

// blankBefore counts the white space that ends where the update begins.
func (d *Document) blankBefore(from int64) int64 {
	n := min(from, maxBlankBefore)
	b, err := d.src.window(from-n, int(n))
	if err != nil {
		return 0
	}
	blank := int64(0)
	for i := len(b) - 1; i >= 0 && lex.IsSpace(b[i]); i-- {
		blank++
	}
	return blank
}

// body reads what follows an object's header, up to and including endobj.
func (c *updateCheck) body(num int, gen int64, isXRef bool) *updateProblem {
	obj, kw, p := c.value(num)
	if p != nil {
		return p
	}
	if kw == "endobj" {
		return nil // an empty object
	}
	if kw != "" || !c.skip() {
		return bad(num, "an object is malformed")
	}
	if c.keyword("stream") {
		dict, ok := obj.(*Dict)
		if !ok {
			return bad(num, "an object is malformed")
		}
		// The keyword is followed by CR LF or LF (7.3.8.1).
		if c.pos < len(c.buf) && c.buf[c.pos] == '\r' {
			c.pos++
		}
		if c.pos >= len(c.buf) || c.buf[c.pos] != '\n' {
			return bad(num, "a stream does not start on a line of its own")
		}
		c.pos++
		n, ok := dict.Get("Length").(Int)
		if !ok || n < 0 || int64(n) > int64(len(c.buf)-c.pos) {
			return bad(num, "a stream has no usable /Length")
		}
		c.pos += int(n)
		c.space()
		if !c.keyword("endstream") || !c.skip() {
			return bad(num, "a stream's /Length does not match its data")
		}
		t, _ := dict.Name("Type")
		// Objects are found in these by number alone, so readers differ over
		// any other generation.
		if gen != 0 && (isXRef || t == "ObjStm") {
			return bad(num, "an object stream or cross-reference stream has a generation other than 0")
		}
		switch {
		case isXRef:
			c.xref = true
		case t == "ObjStm":
			c.streams = append(c.streams, num)
		}
	}
	if !c.keyword("endobj") {
		return bad(num, "an object does not end with endobj")
	}
	return nil
}

// listed checks that the table points at every object the update holds.
func (c *updateCheck) listed() *updateProblem {
	found := -1
	for num, o := range c.copies {
		if !o.listed && (found < 0 || num < found) {
			found = num
		}
	}
	if found >= 0 {
		return bad(found, "an object is not listed where it stands by the update's own table")
	}
	return nil
}

// table reads a cross-reference table, its trailer and what follows.
func (c *updateCheck) table() *updateProblem {
	const malformed = "the cross-reference table is not in the standard form"
	seen := map[int64]bool{}
	for {
		c.space()
		if c.keyword("trailer") {
			break
		}
		first, ok := c.integer()
		if !ok || !c.space() {
			return bad(0, malformed)
		}
		count, ok := c.integer()
		if !ok || count > int64(len(c.buf)-c.pos)/18 {
			return bad(0, malformed)
		}
		if count > 0 {
			c.highest = max(c.highest, first+count-1)
		}
		for num := first; num < first+count; num++ {
			c.space()
			off, gen, typ, end, ok := xrefFixedEntry(c.buf, c.pos)
			switch {
			case !ok:
				return bad(0, malformed)
			case seen[num]:
				return bad(int(num), "the cross-reference table lists an object twice")
			case typ == 'f' && gen == 65535 && num != 0:
				// Some readers take this to be object 0 and renumber the subsection.
				return bad(int(num), "the cross-reference table's numbering is shifted")
			case typ == 'n' && off == 0:
				return bad(int(num), "the cross-reference table places an object at offset 0")
			}
			seen[num] = true
			c.pos = end
		}
	}
	if !c.skip() {
		return bad(0, "the trailer is malformed")
	}
	obj, _, p := c.value(0)
	if p != nil {
		return p
	}
	if _, ok := obj.(*Dict); !ok || !c.skip() {
		return bad(0, "the trailer is malformed")
	}
	return c.tail()
}

// tail reads "startxref", the offset and "%%EOF", with which the update ends.
func (c *updateCheck) tail() *updateProblem {
	const malformed = "the update does not end with startxref, the offset of its table and %%EOF"
	if len(c.buf)-c.pos > maxStartXRefTail || !c.keyword("startxref") || !c.space() {
		return bad(0, malformed)
	}
	off, ok := c.integer()
	if !ok || off != c.sec.offset || !c.space() || string(c.buf[c.pos:]) != "%%EOF" {
		return bad(0, malformed)
	}
	return nil
}

// entries checks that every object the update's own table places is where it says.
func (c *updateCheck) entries() *updateProblem {
	var found *updateProblem
	type members struct {
		nums []int64
		ok   bool
	}
	containers := map[int]members{}
	c.sec.entries.each(func(num int, e xrefEntry) {
		if found != nil {
			return
		}
		if !c.work(1) {
			found = bad(0, stopped)
			return
		}
		switch e.kind {
		case 1:
			at := e.a + c.d.base
			if at >= c.from {
				if c.visited[num] != at {
					found = bad(num, "the table places an object where there is none")
				}
				return
			}
			win, err := c.d.src.window(at, 64)
			h := &updateCheck{buf: win}
			h.space()
			if n, g, ok := h.header(); err != nil || !ok || n != int64(num) || g != int64(e.b) {
				found = bad(num, "the table places an object where there is none")
			}
		case 2:
			m, ok := containers[int(e.a)]
			if !ok {
				m.nums, _, _, m.ok = c.d.objStmIndex(int(e.a))
				if !c.work(len(m.nums)) {
					found = bad(0, stopped)
					return
				}
				containers[int(e.a)] = m
			}
			if !m.ok || int(e.b) < 0 || int(e.b) >= len(m.nums) || m.nums[e.b] != int64(num) {
				found = bad(num, "the table places an object in an object stream that does not hold it there")
			}
		}
	})
	return found
}

// objStmIndex reads the header of object stream num: its members, their
// offsets and the decoded data from /First on.
func (d *Document) objStmIndex(num int) (nums []int64, offs []int, body []byte, ok bool) {
	obj, err := d.loadObject(num, d.newest, 0)
	s, isStream := obj.(*Stream)
	if err != nil || !isStream {
		return nil, nil, nil, false
	}
	if t, _ := s.dict.Name("Type"); t != "ObjStm" {
		return nil, nil, nil, false
	}
	data, err := s.Decode()
	if err != nil {
		return nil, nil, nil, false
	}
	nums, offs, body, ok = parseObjStm(s.dict, data)
	// The header is read again each time, and its bytes with it.
	if d.charge(parseSteps*len(nums)+int(s.dict.IntOr("First", 0))>>stepShift) != nil {
		return nil, nil, nil, false
	}
	return nums, offs, body, ok
}

// parseObjStm splits the decoded data of an object stream as objStmIndex does.
func parseObjStm(dict *Dict, data []byte) (nums []int64, offs []int, body []byte, ok bool) {
	n, first := dict.IntOr("N", -1), dict.IntOr("First", -1)
	if n < 0 || first < 0 || first > int64(len(data)) || n > first/2 {
		return nil, nil, nil, false
	}
	h := &updateCheck{buf: data[:first]}
	for range n {
		h.space()
		m, ok1 := h.integer()
		h.space()
		off, ok2 := h.integer()
		if !ok1 || !ok2 || off > int64(len(data))-first || len(offs) > 0 && int(off) <= offs[len(offs)-1] {
			return nil, nil, nil, false
		}
		nums, offs = append(nums, m), append(offs, int(off))
	}
	h.space()
	if h.pos != len(h.buf) {
		return nil, nil, nil, false
	}
	return nums, offs, data[first:], true
}

// objectStreams checks the insides of the object streams the update stores:
// every member listed, nothing between the members, no key given twice.
func (c *updateCheck) objectStreams() *updateProblem {
	for _, s := range c.streams {
		nums, offs, body, ok := c.d.objStmIndex(s)
		if !ok {
			return bad(s, "an object stream is malformed")
		}
		for i, n := range nums {
			if !c.work(1) {
				return bad(0, stopped)
			}
			e, listed := c.sec.entries.get(int(n))
			if !listed || e.kind != 2 || e.a != int64(s) || int(e.b) != i {
				return bad(s, "an object stream holds an object the update's table does not list")
			}
			end := len(body)
			if i+1 < len(offs) {
				end = offs[i+1]
			}
			from := offs[i]
			if i == 0 && len(bytes.TrimLeft(body[:from], " \t\r\n\f\x00")) != 0 {
				return bad(s, "an object stream holds bytes that belong to no member")
			}
			m := &updateCheck{d: c.d, buf: body[from:end], members: true}
			if _, kw, p := m.value(int(n)); p != nil {
				return p
			} else if kw != "" || !m.skip() || m.pos != len(m.buf) {
				return bad(s, "an object stream holds bytes that belong to no member")
			}
		}
	}
	return nil
}

// trailer checks the entries that decide how the cross-reference data is read.
func (c *updateCheck) trailer() *updateProblem {
	tr := c.sec.trailer
	if tr.Has("XRefStm") {
		return bad(0, "the update is a hybrid-reference section, which readers resolve in different ways")
	}
	if _, ok := tr.Raw("Root").(Ref); !ok {
		return bad(0, "the trailer does not name the document catalog by reference")
	}
	highest := 0
	c.d.merged.each(func(num int, e xrefEntry) {
		if e.kind != 0 && num > highest {
			highest = num
		}
	})
	size, ok := tr.Raw("Size").(Int)
	if !ok || int64(size) <= int64(highest) {
		return bad(0, "the trailer's /Size is too small for the objects in use")
	}
	if size > maxUpdateSize {
		return bad(0, "the trailer's /Size is larger than readers agree on")
	}
	// Some readers ignore an entry at or above /Size and others follow it.
	const beyond = "the update lists an object number that its /Size does not cover"
	if c.highest >= int64(size) {
		return bad(0, beyond)
	}
	if c.sec.stream {
		return c.xrefStream(int(size))
	}
	return nil
}

// xrefStream checks that the data of a cross-reference stream is exactly the
// entries its /Index announces, each of a known type and no number twice.
func (c *updateCheck) xrefStream(size int) *updateProblem {
	const malformed = "the cross-reference stream is not in the standard form"
	obj, _, err := c.d.readIndirectAt(c.sec.offset+c.d.base, -1, 0, 0)
	s, ok := obj.(*Stream)
	if err != nil || !ok {
		return bad(0, malformed)
	}
	recs, err := c.d.xrefStreamRecs(s)
	if err != nil {
		return bad(0, malformed)
	}
	data, err := s.Decode()
	if err != nil {
		return bad(0, malformed)
	}
	row := 0
	for i := range 3 {
		row += int(s.dict.Array("W").Int(i, 0))
	}
	// An entry of an unknown type is left out of recs, so it shows as a surplus.
	if len(recs)*row != len(data) {
		return bad(0, malformed)
	}
	seen := map[int]bool{}
	for _, r := range recs {
		if r.num >= size {
			return bad(r.num, "the update lists an object number that its /Size does not cover")
		}
		if seen[r.num] {
			return bad(r.num, "the cross-reference stream lists an object twice")
		}
		seen[r.num] = true
	}
	return nil
}
