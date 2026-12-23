package sign

// The reader behind "paints nothing" and behind what a fill may draw. It takes no part of the library's own
// forgiving reading of files: viewers repair broken syntax and odd streams each
// in their own way, so it accepts one plain spelling of a few things and fails
// on every other byte.

import (
	"errors"
	"math"
	"strconv"

	"recursiveai.org/go/onepdf"
	"recursiveai.org/go/onepdf/internal/hook"
	"recursiveai.org/go/onepdf/internal/lex"
)

const (
	maxNumberBytes = 32    // how long a number may be written
	maxFillNumber  = 32767 // how large one may be where a fill draws
	maxFillSaves   = 8     // how deep a fill may nest q
	minFillSide    = 1     // how short a side of a fill's bounding box may be
	// How many bytes an appearance may decode to and still be read.
	maxAppearanceBytes = 1 << 20
)

// otherData reports stream entries that can give a viewer other bytes than the
// ones read here: data kept in another file (ISO 32000-2 7.3.8.2), and the
// short key some viewers take for the filter parameters.
func otherData(d *onepdf.Dict) bool {
	return d.Has("F") || d.Has("FFilter") || d.Has("FDecodeParms") || d.Has("DP")
}

// plainStream reports a stream that is stored as it is read, or compressed with
// Flate alone and without parameters.
func plainStream(d *onepdf.Dict) bool {
	if otherData(d) || d.Has("DecodeParms") {
		return false
	}
	if !d.Has("Filter") {
		return true
	}
	switch f := d.Get("Filter").(type) {
	case onepdf.Name:
		return f == "FlateDecode"
	case *onepdf.Array:
		name, ok := f.Get(0).(onepdf.Name)
		return f.Len() == 1 && ok && name == "FlateDecode"
	}
	return false
}

// isForm reports a stream that no viewer takes for anything but a form: an
// image or a PostScript fragment in its place is drawn by some of them.
func isForm(d *onepdf.Dict) bool {
	if !d.Has("Subtype") {
		return true
	}
	t, _ := d.Name("Subtype")
	return t == "Form"
}

// verdictKey is what the answer about one stream depends on: the stream, the
// revision it was read from and the one whose default resources a fill may use,
// the test and how many more forms it may draw.
type verdictKey struct {
	revision, newer int64
	ref             onepdf.Ref
	test            look
	depth           int
}

// passes reports whether the content of a stream is all among what the test
// knows. A stream that many widgets share is read once for all of them.
func (st *stepper) passes(s *onepdf.Stream, test look, depth int) bool {
	if !st.spend(1) {
		return false
	}
	key := verdictKey{revision: hook.Revision(s), ref: s.Ref(), test: test, depth: depth}
	if test == fillDraws {
		key.newer = st.b.end
	}
	if ok, known := st.v.verdicts[key]; known {
		return ok
	}
	ok := st.read(s, test, depth)
	if !st.ranOut() && st.v.cfg.ctx.Err() == nil {
		if st.v.verdicts == nil {
			st.v.verdicts = map[verdictKey]bool{}
		}
		st.v.verdicts[key] = ok
	}
	return ok
}

// read reads the content for passes: white space, comments of printable ASCII,
// plain numbers and names, and the listed operators. Where a fill draws, there
// are also strings, the arrays of numbers and strings that TJ takes, the
// operators that show text and those that paint paths, and at most one cm.
// There are never dictionaries.
func (st *stepper) read(s *onepdf.Stream, test look, depth int) bool {
	if !isForm(s.Dict()) || !plainStream(s.Dict()) {
		return false
	}
	st.v.reads++
	data, err := hook.DecodeWithin(s, maxAppearanceBytes)
	if errors.Is(err, onepdf.ErrLimit) {
		st.spend(maxAppearanceBytes >> 6) // inflated that far before it was given up
	}
	if err != nil || !st.spend(1+len(data)>>6) {
		return false
	}
	fill := test == fillDraws
	var (
		operands int    // since the last operator
		name     []byte // the last operand, if it is a name
		first    []byte // the first one, if it is a name
		named    bool   // whether a name is among them
		array    bool   // whether one is an array
		open     bool   // inside an array
		text     bool   // between BT and ET
		saves    int    // of q over Q
		moved    bool   // by a cm
	)
	for i := 0; i < len(data); {
		switch c := data[i]; {
		case isSpace(c):
			i++
			continue
		case c == '%':
			for i++; i < len(data) && data[i] != '\r' && data[i] != '\n'; i++ {
				if c := data[i]; c != '\t' && (c < ' ' || c > '~') {
					return false
				}
			}
			continue
		case fill && (c == '(' || c == '<'):
			end, ok := stringEnd(data, i)
			if !ok || !st.spend(1+(end-i)>>6) {
				return false
			}
			i = end
			if !open {
				operands, name = operands+1, nil
			}
			continue
		case fill && (c == '[' || c == ']'):
			if open != (c == ']') {
				return false
			}
			open = !open
			if !open {
				operands, name, array = operands+1, nil, true
			}
			i++
			continue
		}
		// A token ends at white space, a name, a comment or the end, and
		// before a string or an array where those may stand.
		j := i + 1
		for j < len(data) && !isSpace(data[j]) && data[j] != '/' && data[j] != '%' &&
			!(fill && (data[j] == '(' || data[j] == '<' || data[j] == '[' || data[j] == ']')) {
			j++
		}
		word := data[i:j]
		i = j
		if !st.spend(1) {
			return false
		}
		switch c := word[0]; {
		case c == '/':
			if open || !plainName(word[1:]) {
				return false
			}
			if operands == 0 {
				first = word[1:]
			}
			operands, name, named = operands+1, word[1:], true
		case c >= '0' && c <= '9' || c == '+' || c == '-' || c == '.':
			if len(word) > maxNumberBytes || !lex.PlainNumber(word) || fill && !fillNumber(word) {
				return false
			}
			if !open {
				operands, name = operands+1, nil
			}
		default:
			op := string(word)
			if open || array && op != "TJ" {
				return false
			}
			switch op {
			case // Marked content, text state and position, graphics state,
				// clipping and path building paint nothing.
				"BMC", "BDC", "EMC", "MP", "DP", "BX", "EX",
				"Tc", "Tw", "Tz", "TL", "Tr", "Ts", "Td", "TD", "Tm", "T*",
				"w", "J", "j", "M", "d", "ri", "i",
				"W", "W*", "m", "l", "c", "v", "y", "h", "re", "n",
				"g", "G", "rg", "RG", "k", "K":
			case "cm":
				// Large scales multiply, and some viewers give up on the page.
				if fill && moved {
					return false
				}
				moved = true
			case "cs", "CS", "sc", "SC", "scn", "SCN":
				if fill && named {
					return false // a colour space or a pattern from the resources
				}
			case "BT", "ET":
				text = op == "BT"
			case "q", "Q":
				if !fill {
					break
				}
				if op == "q" {
					saves++
				} else {
					saves--
				}
				if text || saves < 0 || saves > maxFillSaves {
					return false
				}
			case "Tf":
				if fill && (operands != 2 || first == nil || name != nil || !st.fillFont(s, string(first))) {
					return false
				}
			case "gs":
				if fill {
					return false
				}
			case "f", "F", "f*", "B", "B*", "b", "b*", "S", "s":
				if test == paintsNothing {
					return false
				}
			case "Tj", "TJ", "'", `"`:
				if !fill {
					return false
				}
			case "Do":
				if operands != 1 || name == nil || test != paintsNothing || depth == maxFormDepth {
					return false
				}
				form, ok := s.Dict().Dict("Resources").Dict("XObject").Get(string(name)).(*onepdf.Stream)
				if !ok {
					return false
				}
				if t, _ := form.Dict().Name("Subtype"); t != "Form" {
					return false
				}
				if !st.passes(form, test, depth+1) {
					return false
				}
			default:
				return false
			}
			operands, name, first, named, array = 0, nil, nil, false, false
		}
	}
	return !open && !array && saves == 0
}

// fillNumber reports a number, already known to be plainly written, that is
// small enough for a fill.
func fillNumber(word []byte) bool {
	f, err := strconv.ParseFloat(string(word), 64)
	return err == nil && math.Abs(f) <= maxFillNumber
}

// stringEnd returns the offset after the literal or hexadecimal string that
// starts at data[i], if it is written in the one plain way: closed, a literal
// one without an unescaped parenthesis inside and with only the standard
// escapes, a hexadecimal one of digits and white space alone.
func stringEnd(data []byte, i int) (int, bool) {
	if data[i] == '<' {
		for i++; i < len(data); i++ {
			switch c := data[i]; {
			case c == '>':
				return i + 1, true
			case isSpace(c), c >= '0' && c <= '9', c >= 'a' && c <= 'f', c >= 'A' && c <= 'F':
			default:
				return 0, false
			}
		}
		return 0, false
	}
	for i++; i < len(data); i++ {
		switch data[i] {
		case ')':
			return i + 1, true
		case '(':
			return 0, false
		case '\\':
			i++
			if i == len(data) {
				return 0, false
			}
			// An octal escape's further digits are ordinary bytes here.
			switch c := data[i]; c {
			case 'n', 'r', 't', 'b', 'f', '(', ')', '\\', '0', '1', '2', '3', '4', '5', '6', '7':
			default:
				return 0, false
			}
		}
	}
	return 0, false
}

// fillFont reports that a fill's font is one its appearance, or else the
// form's default resources, defines, and that is not drawn by content of its own.
func (st *stepper) fillFont(s *onepdf.Stream, name string) bool {
	fonts := s.Dict().Dict("Resources").Dict("Font")
	if !fonts.Has(name) {
		fonts = st.b.doc.Catalog().Dict("AcroForm").Dict("DR").Dict("Font")
	}
	t, ok := fonts.Dict(name).Name("Subtype")
	return ok && t != "Type3"
}

// isSpace reports one of the six white-space characters (ISO 32000-2 7.2.3).
func isSpace(c byte) bool {
	return c == 0 || c == '\t' || c == '\n' || c == '\f' || c == '\r' || c == ' '
}

// plainName reports a name, without its slash, that every reader takes the same
// way: letters, digits and . _ - + with no # escape.
func plainName(b []byte) bool {
	for _, c := range b {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' ||
			c == '.' || c == '_' || c == '-' || c == '+') {
			return false
		}
	}
	return len(b) > 0
}
