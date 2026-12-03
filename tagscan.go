package onepdf

import (
	"recursiveai.org/go/onepdf/internal/lex"
)

// A standalone reader of content streams. The interpreter finds operators as it
// runs them; the tag and structure calls also have to read streams that nothing
// draws (a pattern cell, an appearance, a form that is never invoked), so they
// need the operators without any graphics state.

// tagOp is one operator of a content stream: its operands, its keyword and
// where they sit in the stream's bytes.
type tagOp struct {
	name     string
	start    int // where the first operand starts (the keyword's start when there are none)
	end      int // after the operator, and after the data of an inline image
	operands []Object
	inline   bool
}

// tagScan reads data and calls visit for every operator, in order, until it
// returns false or the stream ends. Operands are Int, Real, Name, String, Bool,
// *Array and *Dict; a null is a nil entry. A stream that ends in the middle of
// an operator ends the scan without a call.
func tagScan(doc *Document, data []byte, visit func(op *tagOp) bool) {
	p := newParser(data, doc, doc.newest)
	defer p.release()
	lx := &p.lx
	var ops []Object
	opStart := 0
	for {
		tok := lx.Next()
		if len(ops) == 0 {
			opStart = tok.Start
		}
		switch tok.Kind {
		case lex.EOF:
			return
		case lex.Int:
			ops = append(ops, Int(tok.Int))
		case lex.Real:
			ops = append(ops, Real(tok.Real))
		case lex.Name:
			ops = append(ops, Name(string(tok.Bytes)))
		case lex.String:
			ops = append(ops, String(string(tok.Bytes)))
		case lex.ArrayOpen, lex.DictOpen:
			lx.SetPos(tok.Start)
			obj, _, err := p.next()
			if err != nil {
				return
			}
			ops = append(ops, obj)
		case lex.Keyword:
			switch string(tok.Bytes) {
			case "true":
				ops = append(ops, Bool(true))
				continue
			case "false":
				ops = append(ops, Bool(false))
				continue
			case "null":
				ops = append(ops, nil)
				continue
			}
			op := &tagOp{name: string(tok.Bytes), start: opStart, operands: ops}
			if op.name == "BI" {
				op.inline = true
				if !tagScanInline(p, op) {
					return
				}
			}
			op.end = lx.Pos()
			if !visit(op) {
				return
			}
			ops = nil
		default:
			// A stray delimiter: not part of any operator.
		}
		if len(ops) > 1<<12 {
			ops = ops[len(ops)-16:]
		}
	}
}

// tagScanInline moves the lexer past the data and EI of an inline image whose BI has just been read.
func tagScanInline(p *parser, op *tagOp) bool {
	lx := &p.lx
	dict := NewDict()
	for {
		tok := lx.Next()
		if tok.Kind == lex.EOF {
			return false
		}
		if tok.Kind == lex.Keyword && string(tok.Bytes) == "ID" {
			break
		}
		if tok.Kind != lex.Name {
			continue
		}
		key := string(tok.Bytes)
		if full, ok := interpInlineKeys[key]; ok {
			key = full
		}
		vt := lx.Next()
		switch vt.Kind {
		case lex.Int:
			dict.set(key, Int(vt.Int))
		case lex.Real:
			dict.set(key, Real(vt.Real))
		case lex.Name:
			dict.set(key, Name(string(vt.Bytes)))
		case lex.Keyword:
			switch string(vt.Bytes) {
			case "true":
				dict.set(key, Bool(true))
			case "false":
				dict.set(key, Bool(false))
			case "ID":
				goto data
			}
		case lex.ArrayOpen, lex.DictOpen:
			lx.SetPos(vt.Start)
			obj, _, err := p.next()
			if err != nil {
				return false
			}
			dict.set(key, obj)
		case lex.EOF:
			return false
		}
	}
data:
	buf := lx.Buf()
	pos := lx.Pos()
	// One white-space byte separates ID from the data (CR LF counts as one).
	if pos < len(buf) && lex.IsSpace(buf[pos]) {
		if buf[pos] == '\r' && pos+1 < len(buf) && buf[pos+1] == '\n' {
			pos++
		}
		pos++
	}
	start := pos
	after := len(buf)
	if need, ok := tagInlineLength(dict); ok && !dict.Has("Filter") && start+need <= len(buf) {
		q := start + need
		for q < len(buf) && lex.IsSpace(buf[q]) {
			q++
		}
		if q+1 < len(buf) && buf[q] == 'E' && buf[q+1] == 'I' {
			after = q + 2
		} else if k := findEI(buf, start+need); k >= 0 {
			after = k + 2
		}
	} else if k := findEI(buf, start); k >= 0 {
		after = k + 2
	}
	lx.SetPos(after)
	return true
}

// tagInlineLength is the byte size of an unfiltered inline image's data when
// its colour space is one of the device spaces; any other space (a named
// resource, an ICC profile) needs the interpreter, so the caller searches for EI.
func tagInlineLength(dict *Dict) (int, bool) {
	w, h := dict.IntOr("Width", 0), dict.IntOr("Height", 0)
	if w <= 0 || h <= 0 || w > 1<<24 || h > 1<<24 {
		return 0, false
	}
	bpc, n := int64(1), int64(1)
	if !dict.BoolOr("ImageMask", false) {
		bpc = dict.IntOr("BitsPerComponent", 8)
		cs, ok := dict.Get("ColorSpace").(Name)
		if !ok {
			return 0, false
		}
		switch cs {
		case "G", "DeviceGray", "CalGray":
			n = 1
		case "RGB", "DeviceRGB", "CalRGB":
			n = 3
		case "CMYK", "DeviceCMYK":
			n = 4
		default:
			return 0, false
		}
	}
	size := (w*n*bpc + 7) / 8 * h
	if size > 1<<30 {
		return 0, false
	}
	return int(size), true
}

// tagMarkProps returns the tag and property dictionary of a BDC operator, with
// the /Properties resource name when the list came from the resources.
func tagMarkProps(op *tagOp, res *Dict) (tag string, props *Dict, named string) {
	n := len(op.operands)
	if op.name == "BMC" && n >= 1 {
		if t, ok := op.operands[n-1].(Name); ok {
			tag = string(t)
		}
		return
	}
	if op.name != "BDC" || n < 2 {
		return
	}
	if t, ok := op.operands[n-2].(Name); ok {
		tag = string(t)
	}
	switch p := op.operands[n-1].(type) {
	case *Dict:
		props = p
	case Name:
		if res != nil {
			if pd := res.Dict("Properties"); pd != nil {
				if d, ok := pd.Get(string(p)).(*Dict); ok {
					props, named = d, string(p)
				}
			}
		}
	}
	return
}
