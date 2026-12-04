package onepdf

import (
	"math"
	"sync"
	"unicode/utf8"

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
}

type parseFrame struct {
	dict  bool
	start int // index in items of the frame's first element
}

var parserPool = sync.Pool{New: func() any { return new(parser) }}

// newParser returns a parser over buf. Hand it back with release when done:
// reusing its stacks saves most of the allocations of reading a small object.
func newParser(buf []byte, doc *Document, rev int) *parser {
	p := parserPool.Get().(*parser)
	p.doc, p.rev, p.recovered, p.maxNest, p.latinName = doc, rev, false, 0, false
	p.lx.Reset(buf)
	if doc != nil {
		p.maxNest = int(bound(int64(doc.limits.MaxNesting)))
	}
	return p
}

// release returns p to the pool. The objects it built are not affected; p must not be used again.
func (p *parser) release() {
	clear(p.items)
	p.items, p.stack = p.items[:0], p.stack[:0]
	p.doc = nil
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

func isASCII(b []byte) bool {
	for _, c := range b {
		if c >= 0x80 {
			return false
		}
	}
	return true
}

// next reads one value, with its indirect-reference form "n g R" recognised.
// At depth 0 a keyword other than true, false and null is not a value: it is
// returned as kw (an empty object body, a stray "endobj") with a nil object.
func (p *parser) next() (obj Object, kw string, err error) {
	lx := &p.lx
	p.stack = p.stack[:0]
	p.items = p.items[:0]
	for {
		tok := lx.Next()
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
			v = Name(internName(tok.Bytes))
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
				continue // other junk inside a container is skipped
			}
		case lex.ArrayOpen, lex.DictOpen:
			if p.maxNest > 0 && len(p.stack) >= p.maxNest {
				return nil, "", limitErr("MaxNesting", int64(p.maxNest))
			}
			p.stack = append(p.stack, parseFrame{dict: tok.Kind == lex.DictOpen, start: len(p.items)})
			continue
		case lex.ArrayClose, lex.DictClose:
			if len(p.stack) == 0 {
				continue // a stray closer is skipped
			}
			if (tok.Kind == lex.DictClose) != p.stack[len(p.stack)-1].dict {
				// "]" in a dictionary and ">>" in an array end nothing: they are skipped.
				p.recovered = true
				continue
			}
			v = p.closeTop()
		default:
			continue // stray ")" ">" "{" "}"
		}
		if len(p.stack) == 0 {
			return v, "", nil
		}
		p.items = append(p.items, v)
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
		o = a
	}
	p.items = p.items[:f.start]
	return o
}

// closeAll closes every open container, innermost first, and returns the outermost.
func (p *parser) closeAll() Object {
	p.recovered = true
	var o Object
	for len(p.stack) > 0 {
		o = p.closeTop()
		if len(p.stack) > 0 {
			p.items = append(p.items, o)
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
		i += 2
		if v == nil {
			continue // an entry whose value is null is as if absent (7.3.7)
		}
		key := string(k)
		if j := d.find(key); j >= 0 {
			d.vals[j] = v
			continue
		}
		d.keys = append(d.keys, key)
		d.vals = append(d.vals, v)
		if d.idx != nil {
			d.idx[key] = len(d.keys) - 1
		} else if len(d.keys) >= dictIndexMin {
			d.buildIndex()
		}
	}
	return d
}

type parseEnd struct{}

func (parseEnd) Error() string { return "onepdf: end of data" }

var errEnd error = parseEnd{}
