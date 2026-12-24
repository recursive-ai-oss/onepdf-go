package onepdf

import (
	"math"
	"sync"
	"unicode/utf8"

	"recursiveai.org/go/onepdf/internal/hook"
	"recursiveai.org/go/onepdf/internal/lex"
)

// parser reads one direct object at a time from a byte slice. It keeps its
// own stack of open arrays and dictionaries, so the depth of the input never
// becomes the depth of the Go call stack.
type parser struct {
	lx      lex.Lexer
	doc     *Document
	rev     int
	maxNest int // 0: no bound
	stack   []parseFrame
	items   []Object
	// recovered is set when an array or dictionary was closed by the end of the
	// input or by a keyword such as endobj instead of its own delimiter.
	recovered bool
	// latinName is set when a name that was not valid UTF-8 was read as Latin-1.
	latinName bool
	// strict makes anything a reader would have to guess at visible: recovered
	// is set for skipped junk too, and dup for a key given again in other bytes.
	// spans then holds where each of items was written.
	strict, dup bool
	// noting looks for the same, and only sets odd.
	noting, odd bool
	// spelled keeps in each container how its values were written.
	spelled bool
	spans   []span
	// meter is charged for what is parsed; tokens counts it.
	meter  *hook.Meter
	tokens int
}

type span struct{ from, to int }

type parseFrame struct {
	dict  bool
	start int // index in items of the frame's first element
	at    int // offset of the opening delimiter
}

var parserPool = sync.Pool{New: func() any { return new(parser) }}

// newParser returns a parser over buf. Hand it back with release when done:
// reusing its stacks saves most of the allocations of reading a small object.
func newParser(buf []byte, doc *Document, rev int) *parser {
	p := parserPool.Get().(*parser)
	p.doc, p.rev, p.recovered, p.maxNest, p.latinName = doc, rev, false, 0, false
	p.strict, p.dup, p.spelled = false, false, doc != nil && doc.cfg.spelled
	p.noting, p.odd = doc != nil && doc.cfg.noting, false
	p.lx.Reset(buf)
	p.meter, p.tokens = doc.meter(), 0
	if doc != nil {
		p.maxNest = int(bound(int64(doc.limits.MaxNesting)))
	}
	return p
}

// release returns p to the pool. The objects it built are not affected; p must not be used again.
func (p *parser) release() {
	clear(p.items)
	p.items, p.stack, p.spans = p.items[:0], p.stack[:0], p.spans[:0]
	p.doc, p.meter = nil, nil
	p.lx.Reset(nil)
	parserPool.Put(p)
}

// commonNames holds the dictionary keys that nearly every file uses, so that
// reading them allocates nothing.
var commonNames = func() map[string]string {
	m := make(map[string]string)
	for _, s := range []string{"Type", "Subtype", "Parent", "Kids", "Count", "Length", "Filter", "DecodeParms",
		"Contents", "MediaBox", "CropBox", "Resources", "Font", "XObject", "ProcSet", "Page", "Pages", "Catalog",
		"Root", "Size", "Prev", "Info", "ID", "Rotate", "Annots", "BaseFont", "Encoding", "FontDescriptor",
		"Widths", "FirstChar", "LastChar", "ExtGState", "ColorSpace", "Name", "N", "First", "W", "Index",
		"FlateDecode", "ObjStm", "XRef", "Width", "Height", "BitsPerComponent", "Rect", "Border", "A", "S", "P",
		"Predictor", "Columns", "Colors", "Version", "Metadata", "StructTreeRoot", "Outlines", "Names"} {
		m[s] = s
	}
	return m
}()

func internName(b []byte) string {
	if s, ok := commonNames[string(b)]; ok {
		return s
	}
	if !utf8.Valid(b) {
		// The family's rule for names: bytes that are not valid UTF-8 are read as Latin-1.
		rs := make([]rune, len(b))
		for i, c := range b {
			rs[i] = rune(c)
		}
		return string(rs)
	}
	return string(b)
}

// name is internName for a name read from d's file.
func (d *Document) name(b []byte) string {
	if d != nil && d.cfg.rawNames {
		if s, ok := commonNames[string(b)]; ok {
			return s
		}
		return string(b)
	}
	return internName(b)
}

func isASCII(b []byte) bool {
	for _, c := range b {
		if c >= 0x80 {
			return false
		}
	}
	return true
}

// The longest number readers agree on: some read only the first bytes of one.
const maxNumberLen = 32

// plain notes a number that is not plainly written, or too long: it had to be
// guessed at.
func (p *parser) plain(tok lex.Token) {
	if (tok.Kind == lex.Int || tok.Kind == lex.Real) && (tok.End-tok.Start > maxNumberLen || !lex.PlainNumber(p.lx.Buf()[tok.Start:tok.End])) {
		p.guessed()
	}
}

// next reads one value, with its indirect-reference form "n g R" recognised.
// At depth 0 a keyword other than true, false and null is not a value: it is
// returned as kw (an empty object body, a stray "endobj") with a nil object.
func (p *parser) next() (obj Object, kw string, err error) {
	if p.meter == nil {
		return p.value()
	}
	if p.meter.Spent() {
		return nil, "", errSpent
	}
	from, before := p.lx.Pos(), p.tokens
	obj, kw, err = p.value()
	n := p.lx.Pos() - from
	p.meter.Parsed += int64(n)
	if !p.meter.Spend(parseSteps*(p.tokens-before) + n>>stepShift) {
		return nil, "", errSpent
	}
	return obj, kw, err
}

// value is next without the charge.
func (p *parser) value() (obj Object, kw string, err error) {
	lx := &p.lx
	p.stack = p.stack[:0]
	p.items = p.items[:0]
	p.spans = p.spans[:0]
	for {
		tok := lx.Next()
		p.tokens++
		from := tok.Start
		if p.strict || p.noting {
			p.plain(tok)
		}
		if p.noting && (tok.Kind == lex.String || tok.Kind == lex.Name) {
			p.spelling(tok)
		}
		var v Object
		switch tok.Kind {
		case lex.EOF:
			if len(p.stack) == 0 {
				return nil, "", errEnd
			}
			return p.closeAll(), "", nil
		case lex.Int:
			// The integer is boxed only once it is known not to start a reference:
			// boxing an int allocates, and most integers in a reference are not values.
			if tok.Int >= 0 && tok.Int <= math.MaxInt32 {
				save := lx.Pos()
				t2 := lx.Next()
				if t2.Kind == lex.Int && t2.Int >= 0 && t2.Int <= math.MaxInt32 {
					t3 := lx.Next()
					if t3.Kind == lex.Keyword && len(t3.Bytes) == 1 && t3.Bytes[0] == 'R' {
						if p.strict || p.noting {
							p.plain(t2)
						}
						v = Ref{Number: int(tok.Int), Generation: int(t2.Int)}
						break
					}
				}
				lx.SetPos(save)
			}
			v = Int(tok.Int)
		case lex.Real:
			v = Real(tok.Real)
		case lex.String:
			v = String(tok.Bytes)
		case lex.Name:
			if !p.latinName && !isASCII(tok.Bytes) && !utf8.Valid(tok.Bytes) {
				p.latinName = true
			}
			v = Name(p.doc.name(tok.Bytes))
		case lex.Keyword:
			switch string(tok.Bytes) {
			case "true":
				v = Bool(true)
			case "false":
				v = Bool(false)
			case "null":
				v = nil
			default:
				if len(p.stack) == 0 {
					return nil, string(tok.Bytes), nil
				}
				switch string(tok.Bytes) {
				case "endobj", "stream", "endstream", "obj", "xref", "trailer", "startxref":
					// A container left open: close what is open and let the caller see the keyword.
					lx.SetPos(tok.Start)
					return p.closeAll(), "", nil
				}
				p.guessed()
				continue // other junk inside a container is skipped
			}
		case lex.ArrayOpen, lex.DictOpen:
			if p.maxNest > 0 && len(p.stack) >= p.maxNest {
				return nil, "", limitErr("MaxNesting", int64(p.maxNest))
			}
			p.stack = append(p.stack, parseFrame{dict: tok.Kind == lex.DictOpen, start: len(p.items), at: from})
			continue
		case lex.ArrayClose, lex.DictClose:
			if len(p.stack) == 0 {
				p.guessed()
				continue // a stray closer is skipped
			}
			if (tok.Kind == lex.DictClose) != p.stack[len(p.stack)-1].dict {
				// "]" in a dictionary and ">>" in an array end nothing: they are skipped.
				p.recovered = true
				continue
			}
			from = p.stack[len(p.stack)-1].at
			v = p.closeTop()
		default:
			p.guessed()
			continue // stray ")" ">" "{" "}"
		}
		if len(p.stack) == 0 {
			return v, "", nil
		}
		p.items = append(p.items, v)
		if p.strict || p.spelled {
			p.spans = append(p.spans, span{from, lx.Pos()})
		}
	}
}

// closeTop closes the innermost open container and returns it.
func (p *parser) closeTop() Object {
	f := p.stack[len(p.stack)-1]
	p.stack = p.stack[:len(p.stack)-1]
	elems := p.items[f.start:]
	var o Object
	if f.dict {
		o = p.makeDict(elems)
	} else {
		a := &Array{doc: p.doc, rev: p.rev}
		if len(elems) > 0 {
			a.items = append(make([]Object, 0, len(elems)), elems...)
		}
		if p.spelled {
			spans := p.spans[len(p.spans)-len(elems):]
			for i, v := range elems {
				a.written = append(a.written, p.writtenValue(v, spans[i]))
			}
		}
		o = a
	}
	p.items = p.items[:f.start]
	if p.strict || p.spelled {
		p.spans = p.spans[:f.start]
	}
	return o
}

func (p *parser) sameBytes(a, b span) bool {
	buf := p.lx.Buf()
	return string(buf[a.from:a.to]) == string(buf[b.from:b.to])
}

// closeAll closes every open container, innermost first, and returns the outermost.
func (p *parser) closeAll() Object {
	p.recovered = true
	var o Object
	for len(p.stack) > 0 {
		at := p.stack[len(p.stack)-1].at
		o = p.closeTop()
		if len(p.stack) > 0 {
			p.items = append(p.items, o)
			if p.strict || p.spelled {
				p.spans = append(p.spans, span{at, p.lx.Pos()}) // one span for every item
			}
		}
	}
	return o
}

// makeDict pairs names with values. An element where a name should be is
// skipped, a key given twice keeps its first position and last value, and an
// entry whose value is null or missing is left out (7.3.7 asks for pairs; a damaged file
// is read as far as it makes sense).
func (p *parser) makeDict(elems []Object) *Dict {
	d := &Dict{doc: p.doc, rev: p.rev}
	if len(elems) == 0 {
		return d
	}
	d.keys = make([]string, 0, len(elems)/2)
	d.vals = make([]Object, 0, len(elems)/2)
	var given map[Name]int // where each key stands in elems, null-valued ones included
	var spans []span
	if p.strict || p.spelled {
		spans = p.spans[len(p.spans)-len(elems):]
	}
	if p.strict {
		given = make(map[Name]int, len(elems)/2)
	}
	var nulls map[string]bool
	for i := 0; i < len(elems); {
		k, ok := elems[i].(Name)
		if !ok {
			i++
			p.recovered = true
			continue
		}
		var v Object
		if i+1 < len(elems) {
			v = elems[i+1]
		} else {
			p.recovered = true // a key with no value
		}
		if given != nil {
			// A key repeated in the very same bytes, with the same value, reads
			// alike whichever of the two a reader takes. Keys that differ only
			// in bytes that one reader takes for UTF-8 and another for Latin-1
			// count as one key given twice.
			as := Name(internName([]byte(k)))
			if j, again := given[as]; again {
				p.dup = p.dup || i+1 >= len(elems) || !p.sameBytes(spans[i], spans[j]) || !p.sameBytes(spans[i+1], spans[j+1])
			}
			given[as] = i
		}
		i += 2
		if p.noting {
			switch {
			case v == nil:
				p.odd = p.odd || d.find(string(k)) >= 0
				if nulls == nil {
					nulls = map[string]bool{}
				}
				nulls[string(k)] = true
			case nulls[string(k)]:
				p.odd = true
			}
		}
		if v == nil {
			continue // an entry whose value is null is as if absent (7.3.7)
		}
		key := string(k)
		written := ""
		if p.spelled {
			// i is past the pair already.
			name := spans[i-2]
			written = string(p.lx.Buf()[name.from:name.to]) + " " + p.writtenValue(v, spans[i-1])
		}
		if j := d.find(key); j >= 0 {
			// The very same entry twice reads alike either way.
			p.odd = p.odd || p.noting && (!p.spelled || d.written[j] != written)
			d.vals[j] = v
			if p.spelled {
				d.written[j] = written
			}
			continue
		}
		if p.spelled {
			d.written = append(d.written, written)
		}
		d.keys = append(d.keys, key)
		d.vals = append(d.vals, v)
		if d.idx != nil {
			d.idx[key] = len(d.keys) - 1
		} else if len(d.keys) >= dictIndexMin {
			d.buildIndex()
		}
	}
	if p.noting && p.latinName && sameAsText(d.keys) {
		p.odd = true
	}
	return d
}

type parseEnd struct{}

func (parseEnd) Error() string { return "onepdf: end of data" }

var errEnd error = parseEnd{}
