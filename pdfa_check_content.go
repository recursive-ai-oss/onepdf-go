package onepdf

import "recursiveai.org/go/onepdf/internal/lex"

// The operators ISO 32000-1 defines (Table 51). ISO 19005-2 6.2.2 forbids any other, inside BX/EX too.
var pdfaOperators = func() map[string]bool {
	m := map[string]bool{}
	for _, s := range []string{"b", "B", "b*", "B*", "BDC", "BI", "BMC", "BT", "BX", "c", "cm", "CS", "cs", "d", "d0", "d1", "Do", "DP",
		"EI", "EMC", "ET", "EX", "f", "F", "f*", "G", "g", "gs", "h", "i", "ID", "j", "J", "K", "k", "l", "m", "M", "MP", "n", "q", "Q",
		"re", "RG", "rg", "ri", "s", "S", "SC", "sc", "SCN", "scn", "sh", "T*", "Tc", "Td", "TD", "Tf", "Tj", "TJ", "TL", "Tm", "Tr",
		"Ts", "Tw", "Tz", "v", "w", "W", "W*", "y", "'", "\""} {
		m[s] = true
	}
	return m
}()

// operators that name a resource of the content stream's own dictionary.
var pdfaResourceOps = map[string]bool{"Tf": true, "Do": true, "gs": true, "cs": true, "CS": true, "sh": true}

const pdfaMaxShownBytes = 1 << 20

// scanContent reads a content stream's tokens: operators, q nesting, number and name limits, device colour
// operators, rendering intents, inline images, and the strings shown with each font. owner is the object the
// stream belongs to. noRes says the stream has no /Resources of its own.
func (c *pdfaCheck) scanContent(data []byte, res *Dict, owner int, noRes bool) {
	if len(data) == 0 {
		return
	}
	lx := lex.New(data)
	var ops []lex.Token // operand tokens of the current operator, bounded
	depth, q := 0, 0
	reportedQ, reportedRes := false, false
	var cur *Dict
	var arrStrings [][]byte
	shownTotal := 0
	fonts := res.Dict("Font")
	for {
		tok := lx.Next()
		switch tok.Kind {
		case lex.EOF:
			return
		case lex.ArrayOpen, lex.DictOpen:
			depth++
			continue
		case lex.ArrayClose, lex.DictClose:
			if depth > 0 {
				depth--
			}
			continue
		case lex.Int:
			if tok.Int > 2147483647 || tok.Int < -2147483648 {
				c.add("6.1.13", "integer", owner, "an integer in a content stream is outside the 32-bit range")
			}
		case lex.Real:
			if f := tok.Real; f > 3.403e38 || f < -3.403e38 {
				c.add("6.1.13", "real", owner, "a real number in a content stream is out of range")
			}
		case lex.Name:
			if len(tok.Bytes) > 127 {
				c.add("6.1.13", "name", owner, "a name in a content stream is longer than 127 bytes")
			}
		case lex.String:
			if len(tok.Bytes) > 32767 {
				c.add("6.1.13", "string", owner, "a string in a content stream is longer than 32767 bytes")
			}
			if depth > 0 && shownTotal < pdfaMaxShownBytes {
				arrStrings = append(arrStrings, append([]byte(nil), tok.Bytes...))
				shownTotal += len(tok.Bytes)
			}
		case lex.Keyword:
			kw := string(tok.Bytes)
			if kw == "true" || kw == "false" || kw == "null" {
				continue
			}
			if depth > 0 {
				continue
			}
			if !pdfaOperators[kw] {
				c.add("6.2.2", "operator", owner, "the content stream uses the operator %q, which ISO 32000-1 does not define", kw)
				ops = ops[:0]
				continue
			}
			if noRes && pdfaResourceOps[kw] && !reportedRes {
				reportedRes = true
				c.add("6.2.2", "noresources", owner, "the content stream uses resources (%s) but has no /Resources of its own", kw)
			}
			switch kw {
			case "q":
				q++
				if q > 28 && !reportedQ {
					reportedQ = true
					c.add("6.1.13", "qdepth", owner, "graphics state nesting is deeper than 28 levels")
				}
			case "Q":
				if q > 0 {
					q--
				}
			case "g", "G":
				c.useDevice("DeviceGray", owner)
			case "rg", "RG":
				c.useDevice("DeviceRGB", owner)
			case "k", "K":
				c.useDevice("DeviceCMYK", owner)
			case "cs", "CS":
				if n := len(ops); n > 0 && ops[n-1].Kind == lex.Name {
					c.useDevice(string(ops[n-1].Bytes), owner)
				}
			case "ri":
				if n := len(ops); n > 0 && ops[n-1].Kind == lex.Name && !pdfaIntents[string(ops[n-1].Bytes)] {
					c.add("6.2.6", "ri", owner, "the rendering intent /%s is not one of the four ISO 32000-1 defines", ops[n-1].Bytes)
				}
			case "Tf":
				cur = nil
				if n := len(ops); n >= 2 && ops[n-2].Kind == lex.Name && fonts != nil {
					cur, _ = fonts.Get(string(ops[n-2].Bytes)).(*Dict)
				}
			case "Tj", "'", "\"":
				if n := len(ops); n > 0 && ops[n-1].Kind == lex.String && cur != nil && shownTotal < pdfaMaxShownBytes {
					c.shown(cur, ops[n-1].Bytes)
					shownTotal += len(ops[n-1].Bytes)
				}
			case "TJ":
				if cur != nil {
					for _, s := range arrStrings {
						c.shown(cur, s)
					}
				}
			case "BI":
				c.inlineImage(lx, owner)
				ops = ops[:0]
				arrStrings = arrStrings[:0]
				continue
			}
			ops = ops[:0]
			arrStrings = arrStrings[:0]
			continue
		}
		if len(ops) < 64 && depth == 0 {
			ops = append(ops, tok)
		}
	}
}

// shown records the bytes of a string drawn with font f.
func (c *pdfaCheck) shown(f *Dict, b []byte) {
	m := c.fontStrings[f]
	if len(m) < 1<<16 {
		c.fontStrings[f] = append(m, append([]byte(nil), b...))
	}
}

var pdfaInlineKeys = map[string]string{"CS": "ColorSpace", "F": "Filter", "I": "Interpolate", "BPC": "BitsPerComponent"}

// inlineImage reads BI ... ID data EI after the BI keyword and applies the inline image rules (6.1.10, 6.2.8,
// 6.2.4.3); lx ends after EI.
func (c *pdfaCheck) inlineImage(lx *lex.Lexer, owner int) {
	for {
		tok := lx.Next()
		if tok.Kind == lex.EOF {
			return
		}
		if tok.Kind == lex.Keyword && string(tok.Bytes) == "ID" {
			break
		}
		if tok.Kind != lex.Name {
			continue
		}
		key := string(tok.Bytes)
		if full, ok := pdfaInlineKeys[key]; ok {
			key = full
		}
		vt := lx.Next()
		switch key {
		case "Filter":
			c.inlineFilter(vt, lx, owner)
		case "ColorSpace":
			if vt.Kind == lex.Name {
				c.useDevice(string(vt.Bytes), owner)
			}
		case "Interpolate":
			if vt.Kind == lex.Keyword && string(vt.Bytes) == "true" {
				c.add("6.2.8", "interpolate", owner, "an inline image has /Interpolate true")
			}
		default:
			if vt.Kind == lex.ArrayOpen || vt.Kind == lex.DictOpen {
				skipNested(lx, vt.Kind)
			}
		}
		if vt.Kind == lex.Keyword && string(vt.Bytes) == "ID" {
			break
		}
	}
	buf := lx.Buf()
	pos := lx.Pos()
	if pos < len(buf) && lex.IsSpace(buf[pos]) {
		if buf[pos] == '\r' && pos+1 < len(buf) && buf[pos+1] == '\n' {
			pos++
		}
		pos++
	}
	if k := findEI(buf, pos); k >= 0 {
		lx.SetPos(k + 2)
	} else {
		lx.SetPos(len(buf))
	}
}

func (c *pdfaCheck) inlineFilter(vt lex.Token, lx *lex.Lexer, owner int) {
	check := func(n string) {
		switch n {
		case "LZW", "LZWDecode", "Crypt":
			c.add("6.1.10", "inlinefilter", owner, "an inline image uses the %s filter", n)
		}
	}
	switch vt.Kind {
	case lex.Name:
		check(string(vt.Bytes))
	case lex.ArrayOpen:
		for {
			t := lx.Next()
			if t.Kind == lex.ArrayClose || t.Kind == lex.EOF {
				return
			}
			if t.Kind == lex.Name {
				check(string(t.Bytes))
			}
		}
	}
}

// skipNested skips tokens up to the closer matching an opener already read.
func skipNested(lx *lex.Lexer, open lex.Kind) {
	depth := 1
	for depth > 0 {
		t := lx.Next()
		switch t.Kind {
		case lex.EOF:
			return
		case lex.ArrayOpen, lex.DictOpen:
			depth++
		case lex.ArrayClose, lex.DictClose:
			depth--
		}
	}
}
