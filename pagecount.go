package onepdf

// PageCount answers from a light scan of the page tree: each leaf is only
// recognised, not parsed into a dictionary. The scan accepts one shape of
// leaf, an indirect object in the file body whose dictionary has /Type /Page
// and no /Kids, with a clean end (a stream is not a page). Anything else (a missing, repeated or
// compressed entry, a node without /Type, a damaged object, a tree deeper
// than the limits) makes it give up, and the caller flattens the tree the
// full way, which also records the diagnostics. Where the scan answers, it
// answers what the full flattening would.

// pcSmallObjects is the object count up to which duplicate leaves are found
// with a bit set; a file claiming more uses a map, so a tiny file with a huge
// /Size does not cost a large allocation.
const pcSmallObjects = 1 << 16

// pcFast returns the page count of the newest revision by the light scan.
// ok is false when the scan gave up. The answer is computed once per page table.
func (d *Document) pcFast() (n int, ok bool) {
	t := &d.pageTab
	t.fastOnce.Do(func() { t.fastN, _, t.fastOK = d.pcScan(-1) })
	return t.fastN, t.fastOK
}

// pcFrame is one node's kid list on the scan's stack: either object numbers
// read straight from the file (nums), or a parsed array.
type pcFrame struct {
	nums []int32
	arr  *Array
	i    int
	node *Dict // the page tree node the kids belong to; set only when a page is wanted
}

// pcHit is the leaf a walk stopped at: its object number and the inheritable
// entries of the nodes above it.
type pcHit struct {
	num int
	inh inherited
}

func (f *pcFrame) len() int {
	if f.arr != nil {
		return f.arr.Len()
	}
	return len(f.nums)
}

// next returns the object number of the next kid; ok is false for a kid that is not a plain reference.
func (f *pcFrame) next() (num int, ok bool) {
	i := f.i
	f.i++
	if f.arr == nil {
		return int(f.nums[i]), true
	}
	r, ok := f.arr.Raw(i).(Ref)
	return r.Number, ok
}

// pcScan runs the scan. With target >= 0 it stops at the leaf with that index
// (counting from zero) and returns it in hit, having checked only the leaves
// before it; with target < 0 it counts every leaf. ok is false when the scan
// gave up.
func (d *Document) pcScan(target int) (count int, hit pcHit, ok bool) {
	if d.rep.winCap != 0 || !d.pcUntouched() {
		return 0, pcHit{}, false
	}
	cat := d.Catalog()
	if cat == nil {
		return 0, pcHit{}, false
	}
	rootRef, isRef := cat.Raw("Pages").(Ref)
	if !isRef {
		return 0, pcHit{}, false
	}
	first := pcFrame{}
	if target >= 0 {
		root, isDict := cat.Get("Pages").(*Dict)
		if !isDict {
			return 0, pcHit{}, false
		}
		first.node = root
	}
	if nums, found := d.pcRootKids(rootRef.Number); found {
		first.nums = nums
	} else {
		root, isDict := cat.Get("Pages").(*Dict)
		if !isDict {
			return 0, pcHit{}, false
		}
		if first.arr, _ = root.Get("Kids").(*Array); first.arr == nil {
			return 0, pcHit{}, false
		}
	}
	var seenBits []uint64
	var seenMap map[int]struct{}
	if d.objects <= pcSmallObjects {
		seenBits = make([]uint64, d.objects/64+1)
	} else {
		seenMap = map[int]struct{}{}
	}
	// seen reports whether num was already visited, and marks it.
	seen := func(num int) bool {
		if seenBits != nil {
			if num < 0 || num/64 >= len(seenBits) {
				return true // outside the table: let the full walk decide
			}
			w, m := num/64, uint64(1)<<(uint(num)%64)
			if seenBits[w]&m != 0 {
				return true
			}
			seenBits[w] |= m
			return false
		}
		if _, dup := seenMap[num]; dup {
			return true
		}
		seenMap[num] = struct{}{}
		return false
	}
	seen(rootRef.Number)
	maxDepth := int(bound(int64(d.limits.MaxNesting)))
	limit := d.limits.MaxObjects
	// leaf counts a page; it reports true when the walk is over.
	stack := []pcFrame{first}
	leaf := func(num int) bool {
		if count == target {
			hit.num = num
			for i := range stack {
				hit.inh = pageEnter(stack[i].node, hit.inh)
			}
			return true
		}
		count++
		return false
	}
	for len(stack) > 0 {
		f := &stack[len(stack)-1]
		if f.i >= f.len() {
			stack = stack[:len(stack)-1]
			continue
		}
		num, isRef := f.next()
		if !isRef || seen(num) {
			return 0, pcHit{}, false
		}
		if limit > 0 && count >= limit-1 {
			return 0, pcHit{}, false
		}
		if d.pcLeaf(num) {
			if leaf(num) {
				return count, hit, true
			}
			continue
		}
		n, isDict := d.Resolve(Ref{Number: num}).(*Dict)
		if !isDict {
			return 0, pcHit{}, false
		}
		if k, isArr := n.Get("Kids").(*Array); isArr {
			if maxDepth > 0 && len(stack) >= maxDepth {
				return 0, pcHit{}, false
			}
			stack = append(stack, pcFrame{arr: k, node: n})
			continue
		}
		if tp, _ := n.Name("Type"); tp == "Page" {
			if leaf(num) {
				return count, hit, true
			}
			continue
		}
		return 0, pcHit{}, false
	}
	if target >= 0 {
		return 0, pcHit{}, false // fewer pages than asked for
	}
	return count, hit, true
}

// pcHeadMax is how many pages from the start Page makes without flattening
// the whole tree: each costs a scan of the leaves before it.
const pcHeadMax = 4

// pcHead returns page i for one of the first few pages of a tree not yet
// flattened, or nil to say the caller should flatten. The page is the same
// *Page the flattening later returns for that index.
func (d *Document) pcHead(i int) *Page {
	t := &d.pageTab
	if i < 0 || i >= pcHeadMax || t.built.Load() {
		return nil
	}
	t.headMu.Lock()
	defer t.headMu.Unlock()
	if t.built.Load() {
		return nil
	}
	if p := t.head[i]; p != nil {
		return p
	}
	// The walk reads only the leaves before i, so every page of the tree
	// before it is a clean leaf and index i is its position.
	_, hit, ok := d.pcScan(i)
	if !ok {
		return nil
	}
	n, isDict := d.Resolve(Ref{Number: hit.num}).(*Dict)
	if !isDict {
		return nil
	}
	inh := pageEnter(n, hit.inh) // the page's own entries count too, as in the flattening
	p := &Page{doc: d, index: i, dict: n,
		inhMedia: inh.media, inhCrop: inh.crop, inhRotate: inh.rotate, inhRes: inh.res}
	if t.head == nil {
		t.head = map[int]*Page{}
	}
	t.head[i] = p
	return p
}

// pcRootKids reads the /Kids of object num straight from the file when they
// are references only, with no parsed array in between.
func (d *Document) pcRootKids(num int) (kids []int32, ok bool) {
	e, found := d.entryAt(num, d.newest)
	if !found || e.kind != 1 {
		return nil, false
	}
	abs := e.a + d.base
	if abs < 0 || abs >= d.src.size() {
		return nil, false
	}
	err := d.withWindow(abs, 4096, func(buf []byte, atEnd bool) (bool, error) {
		var ran bool
		kids, ok, ran = pcPeekKids(buf, num)
		return ran && !atEnd, nil
	})
	return kids, err == nil && ok
}

// pcLeaf reports whether object num is a page leaf of the clean shape, by
// reading the bytes at its cross-reference offset.
func (d *Document) pcLeaf(num int) bool {
	e, ok := d.entryAt(num, d.newest)
	if !ok || e.kind != 1 {
		return false
	}
	abs := e.a + d.base
	if abs < 0 || abs >= d.src.size() {
		return false
	}
	leaf := false
	err := d.withWindow(abs, 4096, func(buf []byte, atEnd bool) (bool, error) {
		var ran bool
		leaf, ran = pcPeek(buf, num)
		return ran && !atEnd, nil
	})
	return err == nil && leaf
}

// pcPeek reads "num gen obj << ... >> endobj" over raw bytes, without
// building tokens, and reports whether the dictionary has a single /Type /Page
// entry, no /Kids and nothing the full parser would repair. It is stricter
// than the parser on purpose: a name with a # escape at the top level, a
// comment, a number the lexer would not read plainly, or a keyword other than
// true, false, null and R each make it say no, and the caller then parses the
// object for real. ran is true when the scan reached the end of buf.
func pcPeek(buf []byte, num int) (leaf, ran bool) {
	s := pcScan{b: buf}
	n, ok := s.uint()
	if !ok || n != num {
		return false, s.ran()
	}
	if _, ok = s.uint(); !ok {
		return false, s.ran()
	}
	if !s.word("obj") || !s.open2('<') {
		return false, s.ran()
	}
	seenType := false
	for {
		s.space()
		if s.at('>') {
			if !s.open2('>') {
				return false, s.ran()
			}
			break
		}
		key, ok := s.name()
		if !ok {
			return false, s.ran()
		}
		isType := false
		switch string(key) {
		case "Kids":
			return false, false
		case "Type":
			if seenType {
				return false, false
			}
			isType = true
		}
		s.space()
		if isType {
			v, ok := s.name()
			if !ok || string(v) != "Page" {
				return false, s.ran()
			}
			seenType = true
			continue
		}
		if !s.value() {
			return false, s.ran()
		}
	}
	if !seenType {
		return false, false
	}
	s.space()
	return s.word("endobj"), s.ran()
}

// pcPeekKids reads "num gen obj << ... >> endobj" and returns the object
// numbers of its /Kids, which must be an array of plain references and appear
// once. Other entries are skipped as pcPeek skips them.
func pcPeekKids(buf []byte, num int) (kids []int32, ok, ran bool) {
	s := pcScan{b: buf}
	n, good := s.uint()
	if !good || n != num {
		return nil, false, s.ran()
	}
	if _, good = s.uint(); !good || !s.word("obj") || !s.open2('<') {
		return nil, false, s.ran()
	}
	have := false
	for {
		s.space()
		if s.at('>') {
			if !s.open2('>') {
				return nil, false, s.ran()
			}
			break
		}
		key, good := s.name()
		if !good {
			return nil, false, s.ran()
		}
		s.space()
		if string(key) != "Kids" {
			if !s.value() {
				return nil, false, s.ran()
			}
			continue
		}
		if have || !s.at('[') {
			return nil, false, s.ran()
		}
		have = true
		s.pos++
		for {
			s.space()
			if s.at(']') {
				s.pos++
				break
			}
			k, good := s.uint()
			if !good {
				return nil, false, s.ran()
			}
			if _, good = s.uint(); !good || !s.word("R") {
				return nil, false, s.ran()
			}
			kids = append(kids, int32(k))
		}
	}
	s.space()
	if !have || !s.word("endobj") {
		return nil, false, s.ran()
	}
	return kids, true, s.ran()
}

// pcScan is a cursor over a byte slice for pcPeek.
type pcScan struct {
	b   []byte
	pos int
	off bool // a read hit the end of b
}

func (s *pcScan) ran() bool { return s.off || s.pos >= len(s.b) }

func (s *pcScan) at(c byte) bool {
	if s.pos >= len(s.b) {
		s.off = true
		return false
	}
	return s.b[s.pos] == c
}

// space skips white space. A comment is not skipped, so the next read fails on it.
func (s *pcScan) space() {
	for s.pos < len(s.b) {
		if pcClass[s.b[s.pos]] != pcSpace {
			return
		}
		s.pos++
	}
	s.off = true
}

// Character classes of ISO 32000-2 7.2.3, as a table: the scanner reads every
// byte of a page dictionary through it.
const (
	pcRegularClass = iota // neither white space nor a delimiter
	pcSpace
	pcDelim
)

var pcClass = func() (t [256]uint8) {
	for _, c := range []byte{' ', 0x0a, 0x0d, 0x09, 0x0c, 0} {
		t[c] = pcSpace
	}
	for _, c := range []byte("()<>[]{}/%") {
		t[c] = pcDelim
	}
	return
}()

func pcRegular(c byte) bool { return pcClass[c] == pcRegularClass }

// run returns the regular characters at the cursor, which may be none.
func (s *pcScan) run() []byte {
	i := s.pos
	for i < len(s.b) && pcRegular(s.b[i]) {
		i++
	}
	if i == len(s.b) {
		s.off = true
	}
	r := s.b[s.pos:i]
	s.pos = i
	return r
}

// uint reads white space and then an unsigned decimal of at most nine digits.
func (s *pcScan) uint() (int, bool) {
	s.space()
	r := s.run()
	if len(r) == 0 || len(r) > 9 {
		return 0, false
	}
	n := 0
	for _, c := range r {
		if c < '0' || c > '9' {
			return 0, false
		}
		n = n*10 + int(c-'0')
	}
	return n, true
}

// word reads white space and then exactly the keyword w, delimited.
func (s *pcScan) word(w string) bool {
	s.space()
	return string(s.run()) == w
}

// open2 reads white space and then a doubled delimiter, "<<" or ">>".
func (s *pcScan) open2(c byte) bool {
	s.space()
	if s.pos+1 >= len(s.b) {
		s.off = true
		return false
	}
	if s.b[s.pos] != c || s.b[s.pos+1] != c {
		return false
	}
	s.pos += 2
	return true
}

// name reads a name without "#" escapes and returns it without the slash.
func (s *pcScan) name() ([]byte, bool) {
	if !s.at('/') {
		return nil, false
	}
	s.pos++
	r := s.run()
	for _, c := range r {
		if c == '#' {
			return nil, false
		}
	}
	return r, true
}

// value skips one value: a name, a number or reference, a string, true, false,
// null, or an array or dictionary with everything inside it in plain form.
func (s *pcScan) value() bool {
	var bits uint64 // one bit per open container, 1 for a dictionary
	depth := 0
	for {
		s.space()
		if s.pos >= len(s.b) {
			s.off = true
			return false
		}
		switch c := s.b[s.pos]; c {
		case '/':
			s.pos++
			if len(s.run()) == 0 && s.off {
				return false
			}
		case '(':
			if !s.litString() {
				return false
			}
		case '<':
			if s.pos+1 < len(s.b) && s.b[s.pos+1] == '<' {
				if depth == 64 {
					return false
				}
				s.pos += 2
				bits = bits<<1 | 1
				depth++
				continue
			}
			if !s.hexString() {
				return false
			}
		case '[':
			if depth == 64 {
				return false
			}
			s.pos++
			bits <<= 1
			depth++
			continue
		case ']', '>':
			if depth == 0 {
				return false
			}
			if c == ']' {
				if bits&1 == 1 {
					return false
				}
				s.pos++
			} else {
				if bits&1 == 0 || s.pos+1 >= len(s.b) || s.b[s.pos+1] != '>' {
					return false
				}
				s.pos += 2
			}
			bits >>= 1
			depth--
		default:
			if !pcRegular(c) {
				return false
			}
			if !s.scalar() {
				return false
			}
		}
		if depth == 0 {
			return true
		}
	}
}

// scalar reads a number, a reference "n g R" (as one value), or true, false or null.
// A bare R is refused: the parser skips it as junk, which shifts the pairing of keys and values.
func (s *pcScan) scalar() bool {
	r := s.run()
	if len(r) == 0 {
		return false
	}
	switch c := r[0]; {
	case c == 't':
		return string(r) == "true"
	case c == 'f':
		return string(r) == "false"
	case c == 'n':
		return string(r) == "null"
	}
	if !pcPlainNumber(r) {
		return false
	}
	// A plain integer may start "n g R"; the generation and R are read here
	// so that the pair is one value, as the parser reads it. Anything else
	// leaves the cursor after the integer.
	save := s.pos
	if pcDigits(r) {
		s.space()
		g := s.run()
		if len(g) > 0 && pcDigits(g) {
			s.space()
			if rr := s.run(); len(rr) == 1 && rr[0] == 'R' {
				return true
			}
		}
		s.pos = save
		s.off = false
	}
	return true
}

func pcDigits(r []byte) bool {
	if len(r) == 0 || len(r) > 9 {
		return false
	}
	for _, c := range r {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}

// pcPlainNumber accepts [+-]digits[.digits] with at least one digit.
func pcPlainNumber(r []byte) bool {
	i := 0
	if i < len(r) && (r[i] == '+' || r[i] == '-') {
		i++
	}
	digits := 0
	for i < len(r) && r[i] >= '0' && r[i] <= '9' {
		i++
		digits++
	}
	if i < len(r) && r[i] == '.' {
		i++
		for i < len(r) && r[i] >= '0' && r[i] <= '9' {
			i++
			digits++
		}
	}
	return i == len(r) && digits > 0
}

// litString skips a literal string, whose parentheses nest and whose
// backslash escapes the next byte (7.3.4.2).
func (s *pcScan) litString() bool {
	depth := 0
	for i := s.pos; i < len(s.b); i++ {
		switch s.b[i] {
		case 0x5c:
			i++
		case '(':
			depth++
		case ')':
			depth--
			if depth == 0 {
				s.pos = i + 1
				return true
			}
		}
	}
	s.off = true
	return false
}

// hexString skips "<...>".
func (s *pcScan) hexString() bool {
	for i := s.pos + 1; i < len(s.b); i++ {
		if s.b[i] == '>' {
			s.pos = i + 1
			return true
		}
	}
	s.off = true
	return false
}

// pcUntouched reports whether the file's bytes still say what the document
// holds: always for a read-only document, and for an editable one until the
// first object is changed, added or freed.
func (d *Document) pcUntouched() bool {
	if d.ed == nil {
		return true
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	return len(d.ed.dirty) == 0 && len(d.ed.freed) == 0 && !d.ed.trailer
}
