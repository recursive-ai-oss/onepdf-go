package onepdf

import (
	"bytes"
	"fmt"
	"math/rand/v2"
	"strings"
	"testing"
)

// spelledFile has one object, number 3, written as body.
func spelledFile(body string) []byte {
	b := newPDF("1.5")
	offs := map[int]int{0: 0}
	offs[1] = b.obj(1, 0, "<</Type/Catalog/Pages 2 0 R>>")
	offs[2] = b.obj(2, 0, "<</Type/Pages/Kids[]/Count 0>>")
	offs[3] = b.obj(3, 0, body)
	offs[4] = b.obj(4, 0, "4")
	b.table(offs, "/Size 5/Root 1 0 R/ID[<aBcD> <Ef01>]")
	return b.buf.Bytes()
}

// rewritten saves d as an update and returns the body it gave object num, the
// whole file and the document read from it.
func rewritten(t *testing.T, d *Document, num int) (string, []byte, *Document) {
	t.Helper()
	var out bytes.Buffer
	if err := d.SaveIncremental(&out); err != nil {
		t.Fatal(err)
	}
	s := out.String()
	head := fmt.Sprintf("\n%d 0 obj\n", num)
	at := strings.LastIndex(s, head)
	if at < 0 {
		t.Fatalf("object %d was not written", num)
	}
	body := s[at+len(head):]
	body = body[:strings.Index(body, "\nendobj")]
	again, err := OpenBytes(out.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	return body, out.Bytes(), again
}

// plainValue is an object's value, written without regard to the file.
func plainValue(t testing.TB, d *Document, num int) string {
	t.Helper()
	o, err := d.Object(num)
	if err != nil {
		t.Fatal(err)
	}
	e := objEncoder{}
	if err := e.encode(o); err != nil {
		t.Fatal(err)
	}
	return string(e.buf)
}

// checkRewrite edits object 3, saves, and compares both the bytes written and the values read back.
func checkRewrite(t *testing.T, body string, edit func(*Document, Object), want string) {
	t.Helper()
	d := openEdit(t, spelledFile(body))
	o, err := d.Object(3)
	if err != nil {
		t.Fatal(err)
	}
	if edit != nil {
		edit(d, o)
	}
	d.ed.dirty[3] = true // write it again, changed or not
	got, _, again := rewritten(t, d, 3)
	if got != want {
		t.Errorf("%q written\n as %q\nwant %q", body, got, want)
	}
	if x, y := plainValue(t, d, 3), plainValue(t, again, 3); x != y {
		t.Errorf("%q: value %q read back as %q", body, x, y)
	}
}

func TestUpdateKeepsSpelling(t *testing.T) {
	for _, v := range []string{
		"576.0", "612.00", ".11", "5.", "+10", "007", "-0", "-0.0", "+.5",
		"(abc)", "<4aB1>", "<4aB>", "<41 4 2\n>", "<>", `(a\(b\051\\)`, "(x\r\ny)", "(x\\\ny)", "(a(b)c)", `(\q)`,
		"/A#42", "/#c3#a9", "/#e9", "004 0 R", "4  00 R",
		"true", "[1.50 (a) /B#20 [<6a> []] <<>>]", "<</K#41 .0/L [null 1.0]>>",
	} {
		checkRewrite(t, "<</V "+v+">>", nil, "<</V "+strings.ReplaceAll(strings.ReplaceAll(v, "4  00 R", "4 00 R"), "<</K#41 .0/L [null 1.0]>>", "<</K#41 .0/L [null 1.0]>>")+">>")
		checkRewrite(t, "["+v+"]", nil, "["+strings.ReplaceAll(v, "4  00 R", "4 00 R")+"]")
	}
	// Keys, and a value that is the whole object.
	checkRewrite(t, "<</A#42 1/#54ype/X>>", nil, "<</A#42 1/#54ype /X>>")
	checkRewrite(t, ".110", nil, ".110")
}

func TestUpdateKeepsNullEntries(t *testing.T) {
	checkRewrite(t, "<</A null/B 1>>", nil, "<</B 1/A null>>")
	checkRewrite(t, "<</B <</C#31 null/D [<</E null>> null]>>>>", nil, "<</B <</D [<</E null>> null]/C#31 null>>>>")
	checkRewrite(t, "[<</A null>>]", nil, "[<</A null>>]")
	// A key given a value later is not also written as null.
	checkRewrite(t, "<</A null>>", func(_ *Document, o Object) { o.(*Dict).Set("A", Int(2)) }, "<</A 2>>")
	checkRewrite(t, "<</A 1/A null>>", nil, "<</A 1>>")
	checkRewrite(t, "<</A null/A 01>>", nil, "<</A 01>>")
}

// What is not plainly written is written afresh.
func TestUpdateRespellsDamage(t *testing.T) {
	long := "1." + strings.Repeat("0", 40)
	for _, c := range []string{"1e5", "--3", long, "<4G>", "(open", "/A#4", "/A#"} {
		d := openEdit(t, spelledFile("["+c+"]"))
		d.ed.dirty[3] = true // write it again, changed or not
		got, _, again := rewritten(t, d, 3)
		plain := plainValue(t, d, 3)
		if got != plain || plainValue(t, again, 3) != plain {
			t.Errorf("%q written as %q, the value is %q", c, got, plain)
		}
	}
	for _, c := range []struct {
		s  string
		ok bool
	}{{"(a)", true}, {"((a)", false}, {`(a\)`, false}, {"(a", false}, {"<41>", true}, {"<41", false}, {"<4G>", false}} {
		if got := wellFormedString([]byte(c.s)); got != c.ok {
			t.Errorf("wellFormedString(%q) = %v", c.s, got)
		}
	}
}

// A value the caller changes is never written in its old bytes.
func TestUpdateWritesEveryEdit(t *testing.T) {
	const dict = "<</I 007/R .50/S <4A>/N /A#42/P 004 0 R/B true/D <</X 01>>/L [.1 .2]>>"
	const kept = "<</I 007/R .50/S <4A>/N /A#42/P 004 0 R/B true/D <</X 01>>/L [.1 .2]>>"
	for _, c := range []struct {
		key      string
		value    Object
		old, new string
	}{
		{"I", Int(8), "/I 007", "/I 8"},
		{"I", Real(7), "/I 007", "/I 7.0"},
		{"R", Real(0.25), "/R .50", "/R 0.25"},
		{"R", Int(0), "/R .50", "/R 0"},
		{"S", String("K"), "/S <4A>", "/S (K)"},
		{"S", Name("J"), "/S <4A>", "/S /J"},
		{"N", Name("C"), "/N /A#42", "/N /C"},
		{"N", String("AB"), "/N /A#42", "/N (AB)"},
		{"P", Ref{Number: 2}, "/P 004 0 R", "/P 2 0 R"},
		{"B", Bool(false), "/B true", "/B false"},
		{"D", Int(1), "/D <</X 01>>", "/D 1"},
		{"L", NewArray(Real(0.2)), "/L [.1 .2]", "/L [.2]"},
		// Set to what it was: unchanged.
		{"I", Int(7), "/I 007", "/I 007"},
	} {
		want := strings.Replace(kept, c.old, c.new, 1)
		checkRewrite(t, dict, func(_ *Document, o Object) { o.(*Dict).Set(c.key, c.value) }, want)
	}
	checkRewrite(t, dict, func(_ *Document, o Object) { o.(*Dict).Delete("R") }, strings.Replace(kept, "/R .50", "", 1))
	checkRewrite(t, dict, func(_ *Document, o Object) { o.(*Dict).Set("Z", Real(.5)) }, strings.Replace(kept, "[.1 .2]>>", "[.1 .2]/Z 0.5>>", 1))

	const list = "[.1 2.0 (c) <</K 04>> [05]]"
	arr := func(o Object) *Array { return o.(*Array) }
	for _, c := range []struct {
		edit func(*Array) error
		want string
	}{
		{func(a *Array) error { return a.Append(Real(.1)) }, "[.1 2.0 (c) <</K 04>> [05] 0.1]"},
		{func(a *Array) error { return a.Insert(0, Int(9)) }, "[9 .1 2.0 (c) <</K 04>> [05]]"},
		{func(a *Array) error { return a.Insert(2, Int(9)) }, "[.1 2.0 9 (c) <</K 04>> [05]]"},
		{func(a *Array) error { return a.RemoveAt(0) }, "[2.0 (c) <</K 04>> [05]]"},
		{func(a *Array) error { return a.RemoveAt(2) }, "[.1 2.0 <</K 04>> [05]]"},
		{func(a *Array) error { return a.SetAt(0, Int(2)) }, "[2 2.0 (c) <</K 04>> [05]]"},
		{func(a *Array) error { return a.SetAt(1, Int(2)) }, "[.1 2 (c) <</K 04>> [05]]"},
		{func(a *Array) error { v := a.Raw(4); a.RemoveAt(4); return a.Insert(0, v) }, "[[05] .1 2.0 (c) <</K 04>>]"},
		{func(a *Array) error { a.RemoveAt(0); return a.Get(2).(*Dict).Set("M", Int(1)) }, "[2.0 (c) <</K 04/M 1>> [05]]"},
		{func(a *Array) error { a.RemoveAt(0); return a.Get(2).(*Dict).Set("K", Int(6)) }, "[2.0 (c) <</K 6>> [05]]"},
		{func(a *Array) error { return a.Get(4).(*Array).SetAt(0, Int(6)) }, "[.1 2.0 (c) <</K 04>> [6]]"},
	} {
		checkRewrite(t, list, func(_ *Document, o Object) {
			if err := c.edit(arr(o)); err != nil {
				t.Fatal(err)
			}
		}, c.want)
	}
}

// Whatever is done to an object, what is read back is what the document holds.
func TestUpdateRandomEdits(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	spellings := []string{"0", "-0", "00", "1", "+1", "1.", "1.0", ".5", "0.50", "(a)", "<61>", "(b)", "/a", "/#61", "null", "true", "false", "4 0 R", "004 0 R"}
	values := []Object{Int(0), Int(1), Real(0), Real(1), Real(.5), String("a"), String("b"), Name("a"), Bool(true), Ref{Number: 4}, nil}
	var container func(depth int) string
	container = func(depth int) string {
		var b strings.Builder
		dict := r.IntN(2) == 0
		b.WriteString(map[bool]string{true: "<<", false: "["}[dict])
		for range r.IntN(7) {
			if dict {
				fmt.Fprintf(&b, "/k%d", r.IntN(8))
			}
			b.WriteByte(' ')
			if depth < 3 && r.IntN(5) == 0 {
				b.WriteString(container(depth + 1))
			} else {
				b.WriteString(spellings[r.IntN(len(spellings))])
			}
		}
		b.WriteString(map[bool]string{true: ">>", false: "]"}[dict])
		return b.String()
	}
	var edit func(o Object)
	edit = func(o Object) {
		v := values[r.IntN(len(values))]
		switch x := o.(type) {
		case *Dict:
			key := fmt.Sprintf("k%d", r.IntN(8))
			switch sub := x.Raw(key); r.IntN(4) {
			case 0:
				x.Set(key, v)
			case 1:
				x.Delete(key)
			default:
				edit(sub)
			}
		case *Array:
			n := x.Len()
			switch r.IntN(6) {
			case 0:
				x.Append(v)
			case 1:
				x.Insert(r.IntN(n+1), v)
			case 2:
				if n > 0 {
					x.RemoveAt(r.IntN(n))
				}
			case 3:
				if n > 0 {
					x.SetAt(r.IntN(n), v)
				}
			default:
				if n > 0 {
					edit(x.Raw(r.IntN(n)))
				}
			}
		}
	}
	for range 3000 {
		body := container(0)
		d := openEdit(t, spelledFile(body))
		o, err := d.Object(3)
		if err != nil {
			t.Fatal(err)
		}
		for range r.IntN(5) {
			edit(o)
		}
		d.ed.dirty[3] = true // write it again, changed or not
		got, _, again := rewritten(t, d, 3)
		if x, y := plainValue(t, d, 3), plainValue(t, again, 3); x != y {
			t.Fatalf("%q written as %q: holds %q, reads %q", body, got, x, y)
		}
	}
}

func TestUpdateKeepsTrailerAndLength(t *testing.T) {
	d := openEdit(t, spelledFile("<<>>"))
	if err := d.SetObject(3, Int(1)); err != nil {
		t.Fatal(err)
	}
	_, out, _ := rewritten(t, d, 3)
	if tail := string(out[bytes.LastIndex(out, []byte("trailer")):]); !strings.Contains(tail, "[<aBcD> ") {
		t.Errorf("trailer: %q", tail)
	}

	b := newPDF("1.4")
	offs := map[int]int{0: 0}
	offs[1] = b.obj(1, 0, "<</Type/Catalog/Pages 2 0 R>>")
	offs[2] = b.obj(2, 0, "<</Type/Pages/Kids[]/Count 0>>")
	offs[3] = b.obj(3, 0, "<</Length 4 0 R/K .5>>\nstream\nabc\nendstream")
	offs[4] = b.obj(4, 0, "3")
	b.table(offs, "/Size 5/Root 1 0 R")
	d = openEdit(t, b.buf.Bytes())
	s, err := d.Object(3)
	if err != nil {
		t.Fatal(err)
	}
	s.(*Stream).Dict().Set("M", Int(1))
	got, _, again := rewritten(t, d, 3)
	if want := "<</Length 4 0 R/K .5/M 1>>\nstream\nabc\nendstream"; got != want {
		t.Errorf("stream written as %q, want %q", got, want)
	}
	if o, _ := again.Object(3); o == nil {
		t.Error("the stream does not read back")
	}
}

// Members of an object stream keep their spelling when an update writes them out.
func TestUpdateKeepsSpellingFromObjectStream(t *testing.T) {
	b := newPDF("1.5")
	offs := map[int]int{}
	offs[1] = b.obj(1, 0, "<</Type/Catalog/Pages 2 0 R>>")
	offs[2] = b.obj(2, 0, "<</Type/Pages/Kids[]/Count 0>>")
	members := []string{"<</A .5>>", "<</B +2/C null>>"}
	head := fmt.Sprintf("3 0 4 %d\n", len(members[0])+1)
	offs[5] = b.stream(5, fmt.Sprintf("/Type/ObjStm/N 2/First %d", len(head)), []byte(head+members[0]+" "+members[1]))
	at := b.buf.Len()
	rows := []byte{0, 0, 0, 0}
	for n := 1; n <= 6; n++ {
		switch n {
		case 3, 4:
			rows = append(rows, 2, 0, 5, byte(n-3))
		case 6:
			rows = append(rows, 1, byte(at>>8), byte(at), 0)
		default:
			rows = append(rows, 1, byte(offs[n]>>8), byte(offs[n]), 0)
		}
	}
	b.stream(6, "/Type/XRef/Size 7/Root 1 0 R/W[1 2 1]", rows)
	fmt.Fprintf(&b.buf, "startxref\n%d\n%%%%EOF\n", at)
	d := openEdit(t, b.buf.Bytes())
	for num, want := range map[int]string{3: "<</A .5>>", 4: "<</B +2/C null>>"} {
		o, err := d.Object(num)
		if err != nil || o == nil {
			t.Fatal(o, err)
		}
		d.ed.dirty[num] = true // write it again, changed or not
		if got, _, _ := rewritten(t, d, num); got != want {
			t.Errorf("object %d written as %q, want %q", num, got, want)
		}
	}
}
