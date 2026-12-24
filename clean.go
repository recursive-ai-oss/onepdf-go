package onepdf

// The comparison of a signed file's revisions has to know whether what it read
// is what other readers read. A revision opened for it notes every object that
// was repaired, and every one a reader could take another way although nothing
// had to be repaired here. Noting changes nothing about what is read.

import (
	"bytes"
	"fmt"
	"unicode/utf8"

	"recursiveai.org/go/onepdf/internal/hook"
	"recursiveai.org/go/onepdf/internal/lex"
)

func init() {
	hook.Unclean = func(doc any) (int, string) {
		if f := doc.(*Document).unclean.Load(); f != nil {
			return f.num, f.why
		}
		return 0, ""
	}
}

// flaw is the first thing noted about a document that could not be read cleanly.
type flaw struct {
	num int
	why string
}

func (d *Document) flawed(num int, format string, args ...any) {
	if d.cfg.noting && d.unclean.Load() == nil {
		d.unclean.CompareAndSwap(nil, &flaw{max(num, 0), fmt.Sprintf(format, args...)})
	}
}

// guessed notes syntax that was read past or read by guess.
func (p *parser) guessed() {
	p.odd = true
	p.recovered = p.recovered || p.strict
}

// unsure reports that the value just read is one that readers can differ over.
func (p *parser) unsure() bool { return p.odd || p.recovered || p.dup }

// spelling notes a string or name that is not written as ISO 32000-2 7.3 says.
func (p *parser) spelling(tok lex.Token) {
	raw := p.lx.Buf()[tok.Start:tok.End]
	if len(raw) == 0 {
		return
	}
	switch {
	case tok.Kind == lex.Name:
		for i := 1; i < len(raw); i++ {
			if raw[i] == '#' && (i+2 >= len(raw) || hexDigit(raw[i+1]) < 0 || hexDigit(raw[i+2]) < 0 || raw[i+1] == '0' && raw[i+2] == '0') {
				p.guessed()
				return
			}
		}
	case raw[0] == '(':
		if len(raw) < 2 || raw[len(raw)-1] != ')' {
			p.guessed()
		}
	case raw[0] == '<':
		if len(raw) < 2 || raw[len(raw)-1] != '>' {
			p.guessed()
			return
		}
		for _, c := range raw[1 : len(raw)-1] {
			if hexDigit(c) < 0 && !lex.IsSpace(c) {
				p.guessed()
				return
			}
		}
	}
}

// sameAsText reports two keys of d that are one to a reader that takes names
// for text, though their bytes differ.
func sameAsText(keys []string) bool {
	seen := make(map[string]bool, len(keys))
	for _, k := range keys {
		if !utf8.ValidString(k) {
			k = internName([]byte(k))
		}
		if seen[k] {
			return true
		}
		seen[k] = true
	}
	return false
}

// streamEnds notes a stream whose data is not followed by endstream and endobj.
func (d *Document) streamEnds(num int, at int64) {
	if !d.cfg.noting {
		return
	}
	buf, err := d.src.window(at, 256)
	if err == nil {
		var lx lex.Lexer
		lx.Reset(buf)
		if t := lx.Next(); t.Kind == lex.Keyword && string(t.Bytes) == "endstream" {
			if t = lx.Next(); t.Kind == lex.Keyword && string(t.Bytes) == "endobj" {
				return
			}
		}
	}
	d.flawed(num, "object %d is not closed by endstream and endobj", num)
}

// memberEnds notes a member of an object stream that is not one value, alone
// from pos up to where the next one starts, at end. Once anything is noted
// there is nothing more to find, and nothing is gone through: offsets out of
// order make members overlap, and checking each would read the same bytes over
// and over. In a stream whose header is in order the members lie side by side.
func (d *Document) memberEnds(p *parser, num, pos, end int, v Object, kw string, err error) {
	if !d.cfg.noting || d.unclean.Load() != nil {
		return
	}
	data := p.lx.Buf()
	end = max(pos, min(end, len(data)))
	// A budget that runs out shows in the reads that follow.
	_ = d.charge((end - pos) >> stepShift)
	d.checked.Add(int64(end - pos))
	_, reference := v.(Ref)
	if err == nil && kw == "" && !reference && !p.unsure() && p.lx.Pos() <= end && !oddComment(data[pos:end]) {
		var rest lex.Lexer
		rest.Reset(data[p.lx.Pos():end])
		if rest.Next().Kind == lex.EOF {
			return
		}
	}
	d.flawed(num, "object %d is not one plain value in its object stream", num)
}

// objStmClean notes an object stream whose header readers can differ over: it
// has to be the numbers and offsets of its members, each once and in order.
func (d *Document) objStmClean(num int, s *Stream, os *objStream) {
	if !d.cfg.noting || d.unclean.Load() != nil {
		return
	}
	n := os.first
	if len(os.offs) > 0 {
		n += os.offs[0]
	}
	_ = d.charge(min(n, len(os.data)) >> stepShift)
	if !d.objStmPlain(s, os) {
		d.flawed(num, "the header of object stream %d is not in the standard form", num)
	}
}

func (d *Document) objStmPlain(s *Stream, os *objStream) bool {
	if t, _ := s.dict.Name("Type"); t != "ObjStm" || s.dict.IntOr("N", -1) != int64(len(os.nums)) || os.first > len(os.data) {
		return false
	}
	seen := make(map[int]bool, len(os.nums))
	for i, n := range os.nums {
		if seen[n] || i > 0 && os.offs[i] <= os.offs[i-1] {
			return false
		}
		seen[n] = true
	}
	var lx lex.Lexer
	lx.Reset(os.data[:os.first])
	for range 2 * len(os.nums) {
		if lx.Next().Kind != lex.Int {
			return false
		}
	}
	if lx.Next().Kind != lex.EOF {
		return false
	}
	if len(os.offs) == 0 {
		return true
	}
	rest := os.data[os.first:]
	if os.offs[0] > len(rest) {
		return false
	}
	lx.Reset(rest[:os.offs[0]])
	return lx.Next().Kind == lex.EOF
}

// oddComment reports a comment among the tokens of b that holds more than
// printable ASCII and tabs.
func oddComment(b []byte) bool {
	if bytes.IndexByte(b, '%') < 0 {
		return false
	}
	var lx lex.Lexer
	lx.Reset(b)
	for end := 0; ; {
		t := lx.Next()
		start := t.Start
		if t.Kind == lex.EOF {
			start = len(b)
		}
		comment := false
		for _, c := range b[end:max(end, start)] {
			switch {
			case c == '\r' || c == '\n':
				comment = false
			case comment && c != '\t' && (c < ' ' || c > '~'):
				return true
			case c == '%':
				comment = true
			}
		}
		if t.Kind == lex.EOF {
			return false
		}
		end = t.End
	}
}
