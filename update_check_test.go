package onepdf

import (
	"bytes"
	"context"
	"fmt"
	"strings"
	"testing"
)

// checkedBase is a small file to append updates to.
func checkedBase() []byte {
	var b bytes.Buffer
	b.WriteString("%PDF-1.7\n")
	var offs []int
	for i, body := range []string{"<</Type/Catalog/Pages 2 0 R>>", "<</Type/Pages/Kids[3 0 R]/Count 1>>", "<</Type/Page/Parent 2 0 R/MediaBox[0 0 9 9]>>"} {
		offs = append(offs, b.Len())
		fmt.Fprintf(&b, "%d 0 obj\n%s\nendobj\n", i+1, body)
	}
	at := b.Len()
	b.WriteString("xref\n0 4\n0000000000 65535 f \n")
	for _, o := range offs {
		fmt.Fprintf(&b, "%010d 00000 n \n", o)
	}
	fmt.Fprintf(&b, "trailer\n<</Size 4/Root 1 0 R>>\nstartxref\n%d\n%%%%EOF\n", at)
	return b.Bytes()
}

// Ways to append fuzzed bytes to checkedBase.
const (
	asObject  = iota // body is object 20, listed by a table
	asMembers        // body is the data of an object stream, listed by a cross-reference stream
	asIs             // body is the whole update
	updateKinds
)

func appendUpdate(base []byte, kind int, body, extra []byte) []byte {
	prev := bytes.LastIndex(base, []byte("xref\n0 4"))
	b := bytes.NewBuffer(bytes.Clone(base))
	at := b.Len()
	switch kind {
	case asObject:
		fmt.Fprintf(b, "20 0 obj\n%s\nendobj\n", body)
		table := b.Len()
		fmt.Fprintf(b, "xref\n20 1\n%010d 00000 n \ntrailer\n<</Size 21/Root 1 0 R/Prev %d%s>>\nstartxref\n%d\n%%%%EOF", at, prev, extra, table)
	case asMembers:
		fmt.Fprintf(b, "20 0 obj\n<</Type/ObjStm/N 2/First 10/Length %d%s>>\nstream\n%s\nendstream\nendobj\n", len(body), extra, body)
		x := b.Len()
		rows := []byte{1, byte(at >> 8), byte(at), 0, 2, 0, 20, 0, 2, 0, 20, 1, 1, byte(x >> 8), byte(x), 0}
		fmt.Fprintf(b, "23 0 obj\n<</Type/XRef/Size 24/W[1 2 1]/Index[20 4]/Root 1 0 R/Prev %d/Length %d>>\nstream\n%s\nendstream\nendobj\nstartxref\n%d\n%%%%EOF", prev, len(rows), rows, x)
	default:
		b.Write(body)
	}
	return b.Bytes()
}

// checkAppended runs the check over what follows from, with at most steps of work.
func checkAppended(t testing.TB, file []byte, from, steps int) (problem string, asked int, ok bool) {
	limits := DefaultLimits()
	limits.MaxDecodedStream = 1 << 20
	parent, err := OpenBytes(file, WithLimits(limits))
	if err != nil {
		return "", 0, false
	}
	shared := newSharedDecodes(parent, nil)
	doc, _, err := openPrefix(context.Background(), parent, int64(len(file)), shared)
	if err != nil {
		return "", 0, false
	}
	_, problem = doc.(*Document).checkUpdate(int64(from), func(n int) bool {
		asked++
		return asked <= steps
	})
	return problem, asked, true
}

func FuzzCheckUpdate(f *testing.F) {
	for _, body := range []string{"<</A 1>>", "<</A<<", "<</A/B/C<</D 1", "[<</A[", "<</K 1/K 2>>", "(x) 1 0 R", "<</Length 3>>\nstream\nabc\nendstream"} {
		f.Add(uint8(asObject), []byte(body), []byte(""))
		f.Add(uint8(asIs), []byte(body), []byte(""))
	}
	f.Add(uint8(asObject), []byte("<<>>"), []byte("/X <</A<<"))
	f.Add(uint8(asMembers), []byte("21 0 22 4 <<>> <</A<<"), []byte(""))
	f.Add(uint8(asMembers), []byte("21 0 22 4 null null"), []byte("/Filter/FlateDecode"))
	base := checkedBase()
	f.Fuzz(func(t *testing.T, kind uint8, body, extra []byte) {
		if len(body)+len(extra) > 1<<14 {
			return
		}
		// The strict parser alone, over the bytes as they are.
		p := newParser(body, nil, 0)
		p.strict, p.maxNest = true, 64
		p.next()
		p.release()
		file := appendUpdate(base, int(kind)%updateKinds, body, extra)
		first, _, ok := checkAppended(t, file, len(base), 1<<20)
		if !ok {
			return
		}
		if again, _, _ := checkAppended(t, file, len(base), 1<<20); again != first {
			t.Fatalf("%q and then %q", first, again)
		}
	})
}

// The check asks before it goes on, and stops when told to.
func TestCheckUpdateStops(t *testing.T) {
	base := checkedBase()
	file := appendUpdate(base, asObject, []byte("<<>>"), nil)
	if problem, _, ok := checkAppended(t, file, len(base), 1<<20); !ok || problem != "" {
		t.Fatalf("%v %q", ok, problem)
	}
	_, all, _ := checkAppended(t, file, len(base), 1<<20)
	for steps := range all {
		if problem, asked, _ := checkAppended(t, file, len(base), steps); problem != stopped || asked != steps+1 {
			t.Errorf("told to stop after %d steps: %q, asked %d times", steps, problem, asked)
		}
	}
}

// What is held for several revisions at once counts what hangs inside an object.
func TestFullSize(t *testing.T) {
	file := appendUpdate(checkedBase(), asObject, []byte("<</A[<</B("+strings.Repeat("x", 1<<16)+")>>]>>"), nil)
	parent, err := OpenBytes(file)
	if err != nil {
		t.Fatal(err)
	}
	shared := newSharedDecodes(parent, nil)
	doc, _, err := openPrefix(context.Background(), parent, int64(len(file)), shared)
	if err != nil {
		t.Fatal(err)
	}
	d := doc.(*Document)
	if _, err := d.Object(20); err != nil || d.cache.held() < 1<<16 {
		t.Errorf("%v: the cache says it holds %d bytes", err, d.cache.held())
	}
}

// Short comments may stand where white space may; each and all of them together
// are limited, and none may look like syntax of the file.
func TestCheckUpdateComments(t *testing.T) {
	base := checkedBase()
	comment := func(n int) string { return "%" + strings.Repeat("c", n-1) + "\n" }
	plain := appendUpdate(base, asObject, []byte("<<>>"), nil)
	before := func(word, text string) []byte {
		i := bytes.LastIndex(plain, []byte(word))
		return append(append(bytes.Clone(plain[:i]), text...), plain[i:]...)
	}
	body := func(s string) []byte { return appendUpdate(base, asObject, []byte(s), nil) }
	members := func(s string) []byte { return appendUpdate(base, asMembers, []byte(s), nil) }
	four := strings.Repeat(comment(128), 4)
	for _, c := range []struct {
		name string
		file []byte
		ok   bool
	}{
		{"none", plain, true},
		{"longest", before("startxref", comment(128)), true},
		{"too long", before("startxref", comment(129)), false},
		{"most in all", before("startxref", four), true},
		{"too much in all", before("startxref", four+"%\n"), false},
		{"many short", before("startxref", strings.Repeat("%x\n", 100)), true},
		{"after an object", body("<<>>\n%c"), true},
		{"inside an object", body("<</A [%c\n1]>>"), true},
		{"too long inside an object", body("<</A " + comment(129) + "1>>"), false},
		{"too much inside and outside", body("<</A " + comment(128) + comment(128) + "1>>\n" + comment(128) + comment(128) + "%"), false},
		{"percent in a string", body("<</A (" + strings.Repeat("%obj", 200) + ")>>"), true},
		{"obj", before("startxref", "% obj\n"), false},
		{"xref", before("startxref", "% xref\n"), false},
		{"trailer", before("startxref", "% trailer\n"), false},
		{"stream", before("startxref", "% stream\n"), false},
		{"EOF", before("startxref", "% EOF\n"), false},
		{"almost a word", before("startxref", "% ob j EO F\n"), true},
		{"before the offset", bytes.Replace(plain, []byte("startxref\n"), []byte("startxref\n%c\n"), 2), false},
		{"before the end mark", before("%%EOF", "%c\n"), false},
		{"object stream", members("21 0 22 4 <<>> null"), true},
		{"comment in an object stream", members("21 0 22 4 <<>> null %c"), false},
		{"comment in a member", members("21 0 22 9 <<%c\n>> null"), false},
	} {
		problem, _, ok := checkAppended(t, c.file, len(base), 1<<20)
		if !ok || (problem == "") != c.ok {
			t.Errorf("%s: %v %q", c.name, ok, problem)
		}
	}
}
