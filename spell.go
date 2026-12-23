package onepdf

// How objects are written. A later revision leaves a signed object unchanged
// only if it writes it as before, white space between tokens aside: readers
// differ over too many spellings for equal values to be enough.

import (
	"bytes"
	"math/bits"
	"slices"
	"strings"

	"recursiveai.org/go/onepdf/internal/hook"
	"recursiveai.org/go/onepdf/internal/lex"
)

func init() {
	hook.Written = writtenEntry
	hook.Tokens = objectTokens
}

// writtenEntry returns how an entry of a *Dict or an item of an *Array was
// written, its key included, or "" where that was not kept.
func writtenEntry(container any, key string, index int) string {
	switch c := container.(type) {
	case *Dict:
		if c == nil || c.written == nil {
			return ""
		}
		if i := c.find(key); i >= 0 && i < len(c.written) {
			return c.written[i]
		}
	case *Array:
		if c != nil && index >= 0 && index < len(c.written) {
			return c.written[index]
		}
	}
	return ""
}

// spell joins the tokens of b. In an encrypted file strings are left out, since
// enciphering them again changes their bytes: they are compared as decrypted.
func spell(b []byte, encrypted bool) string {
	var (
		lx  lex.Lexer
		out strings.Builder
	)
	lx.Reset(b)
	for {
		tok := lx.Next()
		if tok.Kind == lex.EOF {
			return out.String()
		}
		if tok.Kind == lex.String && encrypted {
			out.WriteString("() ")
			continue
		}
		out.Write(b[tok.Start:tok.End])
		out.WriteByte(' ')
	}
}

// writtenValue is spell for the value at s, "" for a container: those keep
// their own entries.
func (p *parser) writtenValue(v Object, s span) string {
	switch v.(type) {
	case *Dict, *Array:
		return ""
	}
	return spell(p.lx.Buf()[s.from:s.to], p.doc.trailer.Has("Encrypt"))
}

// objectTokens returns a function that reads how the objects of a *Document are
// written: all tokens of an object, and apart from them what its values do not
// show, which is its comments and its keys given null. It is not safe for
// concurrent use.
func objectTokens(doc any) func(num int) (tokens, unseen string, ok bool) {
	d := doc.(*Document)
	return func(num int) (string, string, bool) {
		e, ok := d.XRef(num)
		if !ok {
			return "", "", false
		}
		encrypted := d.trailer.Has("Encrypt")
		switch e.Kind {
		case EntryCompressed:
			s := d.objStmSpans(e.Container)
			i := e.Index
			if !s.ok || i < 0 || i >= len(s.offs) {
				return "", "", false
			}
			end := len(s.body)
			if i+1 < len(s.offs) {
				end = s.offs[i+1]
			}
			if s.offs[i] > end || end > len(s.body) {
				return "", "", false
			}
			tokens, rest, read, _ := scanTokens(s.body[s.offs[i]:end], 0, encrypted)
			if d.chargeTokens(tokens, read, rest) != nil {
				return "", "", false
			}
			return tokens, sortedLines(rest), true
		case EntryInUse:
			var tokens string
			var rest []string
			found := false
			err := d.withWindow(e.Offset+d.base, 4096, func(buf []byte, atEnd bool) (bool, error) {
				var done bool
				var read int
				tokens, rest, read, done = scanTokens(buf, 3, encrypted)
				if err := d.chargeTokens(tokens, read, rest); err != nil {
					return false, err
				}
				found = done || atEnd
				return !found, nil
			})
			if !found || err != nil {
				return "", "", false
			}
			return tokens, sortedLines(rest), true
		}
		return "", "", false
	}
}

// chargeTokens charges one tokenising: a step for about each token and for the
// bytes passed over, and what sorting the comments and null entries will take,
// by their number and their length.
func (d *Document) chargeTokens(tokens string, read int, rest []string) error {
	size := 0
	for _, s := range rest {
		size += len(s)
	}
	sorting := (len(rest) + size>>stepShift) * bits.Len(uint(len(rest))) / 2
	return d.charge(len(tokens)>>2 + read>>stepShift + sorting)
}

// sortedLines joins s in sorted order, since the keys of a dictionary may be
// written in any order. It reorders s.
func sortedLines(s []string) string {
	slices.Sort(s)
	return strings.Join(s, "\n")
}

// scanTokens spells the object in b after the header tokens, up to endobj or
// the keyword that starts stream data, and reports whether it got that far.
// rest holds the comments and the null entries, in the order met.
func scanTokens(b []byte, header int, encrypted bool) (tokens string, rest []string, read int, done bool) {
	var (
		lx   lex.Lexer
		all  strings.Builder
		last []byte // the token before, if a name
	)
	lx.Reset(b)
	for range header {
		lx.Next()
	}
	for {
		from := lx.Pos()
		tok := lx.Next()
		to := len(b)
		if tok.Kind != lex.EOF {
			to = tok.Start
		}
		// Between two tokens stand only white space and comments.
		for gap := b[from:to]; ; {
			i := bytes.IndexByte(gap, '%')
			if i < 0 {
				break
			}
			gap = gap[i:]
			n := bytes.IndexAny(gap, "\r\n")
			if n < 0 {
				n = len(gap)
			}
			rest = append(rest, string(gap[:n]))
			gap = gap[n:]
		}
		if tok.Kind == lex.EOF {
			return all.String(), rest, lx.Pos(), false
		}
		raw := b[tok.Start:tok.End]
		if tok.Kind == lex.Keyword {
			switch string(raw) {
			case "endobj", "stream":
				return all.String(), rest, lx.Pos(), true
			case "null":
				if last != nil {
					rest = append(rest, string(last)+" null")
				}
			}
		}
		last = nil
		if tok.Kind == lex.Name {
			last = raw
		}
		if tok.Kind == lex.String && encrypted {
			raw = []byte("()")
		}
		all.Write(raw)
		all.WriteByte(' ')
	}
}

// objStmSpans is where the members of an object stream stand.
type objStmSpans struct {
	offs []int
	body []byte
	ok   bool
}

// objStmSpans reads them once and keeps them in the object cache, whose bound
// thereby covers the decoded bytes held here.
func (d *Document) objStmSpans(num int) *objStmSpans {
	e, _ := d.entryAt(num, d.newest)
	key := makeCacheKey(cacheObjIndex, objKey{num: num, rev: d.newest, e: e})
	if v, hit := d.cache.get(key); hit {
		return v.(*objStmSpans)
	}
	s := &objStmSpans{}
	_, s.offs, s.body, s.ok = d.objStmIndex(num)
	d.cache.putObject(key, s, 64+8*int64(len(s.offs))+int64(cap(s.body)))
	return s
}
