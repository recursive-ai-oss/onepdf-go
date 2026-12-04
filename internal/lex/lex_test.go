package lex

import (
	"math"
	"testing"
)

type tok struct {
	k Kind
	s string
	i int64
	f float64
}

func scan(in string) []tok {
	l := New([]byte(in))
	var out []tok
	for {
		t := l.Next()
		if t.Kind == EOF {
			return out
		}
		out = append(out, tok{t.Kind, string(t.Bytes), t.Int, t.Real})
	}
}

func TestTokens(t *testing.T) {
	cases := []struct {
		in   string
		want []tok
	}{
		{"0 +17 -98 9223372036854775807 -9223372036854775808 99999999999999999999", []tok{{Int, "", 0, 0}, {Int, "", 17, 0}, {Int, "", -98, 0}, {Int, "", math.MaxInt64, 0}, {Int, "", math.MinInt64, 0}, {Real, "", 0, 1e20}}},
		{"34.5 -3.62 +123.6 4. -.002 0.0 .5", []tok{{Real, "", 0, 34.5}, {Real, "", 0, -3.62}, {Real, "", 0, 123.6}, {Real, "", 0, 4}, {Real, "", 0, -0.002}, {Real, "", 0, 0}, {Real, "", 0, 0.5}}},
		{"(a(b)c) (a\\)b) (\\101\\60\\7) (x\\\ny) (l1\r\nl2\rl3) ()", []tok{{String, "a(b)c", 0, 0}, {String, "a)b", 0, 0}, {String, "A0\a", 0, 0}, {String, "xy", 0, 0}, {String, "l1\nl2\nl3", 0, 0}, {String, "", 0, 0}}},
		{"<48656C6c6F> <4 8 6> <>", []tok{{String, "Hello", 0, 0}, {String, "H`", 0, 0}, {String, "", 0, 0}}},
		{"/Name1 /A#20B /#2F /A#4 /", []tok{{Name, "Name1", 0, 0}, {Name, "A B", 0, 0}, {Name, "/", 0, 0}, {Name, "A#4", 0, 0}, {Name, "", 0, 0}}},
		{"<</A 1>>[true]% comment\nR", []tok{{DictOpen, "", 0, 0}, {Name, "A", 0, 0}, {Int, "", 1, 0}, {DictClose, "", 0, 0}, {ArrayOpen, "", 0, 0}, {Keyword, "true", 0, 0}, {ArrayClose, "", 0, 0}, {Keyword, "R", 0, 0}}},
		// Damaged numbers read as far as their syntax goes; a sign with no digit is a keyword.
		{"1e5 12abc --5 ++5 5-3 1.2.3 16#FF - + -99999999999999999999", []tok{{Int, "", 1, 0}, {Int, "", 12, 0}, {Int, "", -5, 0}, {Int, "", 5, 0}, {Int, "", 5, 0}, {Real, "", 0, 1.2}, {Int, "", 16, 0}, {Keyword, "-", 0, 0}, {Keyword, "+", 0, 0}, {Real, "", 0, -1e20}}},
	}
	for _, c := range cases {
		got := scan(c.in)
		if len(got) != len(c.want) {
			t.Errorf("%q: %d tokens %v, want %d", c.in, len(got), got, len(c.want))
			continue
		}
		for i := range got {
			w := c.want[i]
			g := got[i]
			if g.k != w.k || g.s != w.s || g.i != w.i || math.Abs(g.f-w.f) > 1e-12 {
				t.Errorf("%q token %d: got %+v want %+v", c.in, i, g, w)
			}
		}
	}
}

func TestHugeRealIsFinite(t *testing.T) {
	big := make([]byte, 400)
	for i := range big {
		big[i] = '9'
	}
	big = append(big, ".5"...)
	tk := New(big).Next()
	if tk.Kind != Real || math.IsInf(tk.Real, 0) || math.IsNaN(tk.Real) {
		t.Fatalf("got %+v", tk)
	}
}

func TestRanOff(t *testing.T) {
	l := New([]byte("(abc"))
	l.Next()
	if !l.RanOff() {
		t.Error("an unterminated string must set RanOff")
	}
	l = New([]byte("(abc) "))
	l.Next()
	if l.RanOff() {
		t.Error("a complete token must not set RanOff")
	}
}

func FuzzLex(f *testing.F) {
	for _, s := range []string{"<</A 1/B[1 2.5 (x\\)y)]>>", "/N#41me <4G> (\\777\r\n) 1.2.3 --5 . + >> ) { }", ""} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, in []byte) {
		l := New(in)
		last := -1
		for n := 0; ; n++ {
			tk := l.Next()
			if tk.Kind == EOF {
				break
			}
			if tk.Start < 0 || tk.End > len(in) || tk.Start >= tk.End && tk.Kind != String {
				t.Fatalf("token %v has span [%d,%d) in %d bytes", tk.Kind, tk.Start, tk.End, len(in))
			}
			if l.Pos() <= last {
				t.Fatalf("no progress at %d", last)
			}
			last = l.Pos()
			if tk.Kind == Real && (math.IsInf(tk.Real, 0) || math.IsNaN(tk.Real)) {
				t.Fatal("non-finite real")
			}
		}
	})
}

func BenchmarkLex(b *testing.B) {
	doc := []byte("<</Type /Page/Parent 2 0 R/MediaBox [0 0 612.5 792]/Resources <</Font <</F1 5 0 R>>>>/Contents 4 0 R/Title (Hello \\(world\\))>>")
	b.ReportAllocs()
	b.SetBytes(int64(len(doc)))
	for b.Loop() {
		l := New(doc)
		for l.Next().Kind != EOF {
		}
	}
}

// The one-pass number reader must agree with the general one on every shape
// it accepts, and decline the rest.
func TestFastNumberMatchesGeneral(t *testing.T) {
	seed := uint64(7)
	next := func(n int) int {
		seed = seed*6364136223846793005 + 1442695040888963407
		return int(seed>>33) % n
	}
	alpha := "0123456789012345678901234567890123456789+-..e \n(/"
	for i := 0; i < 200000; i++ {
		n := 1 + next(24)
		b := make([]byte, n)
		for j := range b {
			b[j] = alpha[next(len(alpha))]
		}
		var fast Token
		end, ok := fastNumber(b, 0, &fast)
		if !ok {
			continue
		}
		l := New(b)
		l.pos = 0
		run := 0
		for run < len(b) && regularTable[b[run]] {
			run++
		}
		if run != end {
			t.Fatalf("%q: fast ends at %d, token at %d", b, end, run)
		}
		gen, gok := number(b[:run])
		if !gok || gen.Kind != fast.Kind || gen.Int != fast.Int || gen.Real != fast.Real {
			t.Fatalf("%q: fast %+v, general %+v (%v)", b, fast, gen, gok)
		}
	}
}
