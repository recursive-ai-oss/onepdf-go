package der

import (
	"bytes"
	"errors"
	"math/big"
	"testing"
	"time"
)

func TestRoundTrip(t *testing.T) {
	seq := NewSequence(NewInt(0), NewInt(-129), NewInt(65536), NewOID("1.2.840.113549.1.7.2"), NewOctetString([]byte("abc")), NewNull(),
		NewContext(0, true, NewInt(7)), NewUTCTime(time.Date(2024, 6, 1, 12, 0, 0, 0, time.UTC)))
	e, rest, err := Parse(seq)
	if err != nil || len(rest) != 0 || !e.IsUniversal(TagSequence) {
		t.Fatalf("parse: %v %v", err, rest)
	}
	kids, err := Children(e, 16)
	if err != nil || len(kids) != 8 {
		t.Fatalf("children: %v %d", err, len(kids))
	}
	for i, want := range []int64{0, -129, 65536} {
		if got, err := Int(kids[i]); err != nil || got != want {
			t.Errorf("int %d: %d %v", i, got, err)
		}
	}
	if oid, _ := OID(kids[3]); oid != "1.2.840.113549.1.7.2" {
		t.Errorf("oid %q", oid)
	}
	if s, _ := OctetString(kids[4], 10); string(s) != "abc" {
		t.Errorf("octets %q", s)
	}
	if tm, err := Time(kids[7]); err != nil || !tm.Equal(time.Date(2024, 6, 1, 12, 0, 0, 0, time.UTC)) {
		t.Errorf("time %v %v", tm, err)
	}
	big1 := new(big.Int).Lsh(big.NewInt(1), 100)
	if v, _ := BigInt(mustParse(t, NewBigInt(big1))); v.Cmp(big1) != 0 {
		t.Errorf("big %v", v)
	}
}

func mustParse(t *testing.T, b []byte) Elem {
	t.Helper()
	e, _, err := Parse(b)
	if err != nil {
		t.Fatal(err)
	}
	return e
}

func TestIndefiniteAndConstructed(t *testing.T) {
	// SEQUENCE (indefinite) { OCTET STRING (indefinite) { "ab" "cd" } }
	in := []byte{0x30, 0x80, 0x24, 0x80, 0x04, 0x02, 'a', 'b', 0x04, 0x02, 'c', 'd', 0, 0, 0, 0, 0x05, 0x00}
	e, rest, err := Parse(in)
	if err != nil || !e.Indefinite || !bytes.Equal(rest, []byte{0x05, 0x00}) {
		t.Fatalf("parse: %v %v", err, rest)
	}
	kids, err := Children(e, 4)
	if err != nil || len(kids) != 1 {
		t.Fatalf("children %v %d", err, len(kids))
	}
	s, err := OctetString(kids[0], 16)
	if err != nil || string(s) != "abcd" {
		t.Errorf("joined octets %q %v", s, err)
	}
	if _, err := OctetString(kids[0], 3); !errors.Is(err, ErrTooMany) {
		t.Errorf("limit not enforced: %v", err)
	}
}

func TestBounds(t *testing.T) {
	// A length that claims more than the data holds.
	for _, in := range [][]byte{{0x30, 0x05, 0x01}, {0x30, 0x84, 0xff, 0xff, 0xff, 0xff}, {0x30, 0x85, 1, 2, 3, 4, 5}, {0x30}, {}, {0x1f}, {0x30, 0x80, 0x05, 0x00}} {
		if _, _, err := Parse(in); err == nil {
			t.Errorf("% x: no error", in)
		}
	}
	// Indefinite nesting beyond MaxDepth is refused without recursion.
	deep := bytes.Repeat([]byte{0x30, 0x80}, 5000)
	deep = append(deep, bytes.Repeat([]byte{0, 0}, 5000)...)
	if _, _, err := Parse(deep); !errors.Is(err, ErrDepth) {
		t.Errorf("deep nesting: %v", err)
	}
	// Too many children.
	many := NewSequence(bytes.Repeat(NewNull(), 100))
	e := mustParse(t, many)
	if _, err := Children(e, 10); !errors.Is(err, ErrTooMany) {
		t.Errorf("child limit: %v", err)
	}
}

func FuzzParse(f *testing.F) {
	f.Add(NewSequence(NewInt(1), NewOID("2.5.4.3"), NewOctetString([]byte("x"))))
	f.Add([]byte{0x30, 0x80, 0x24, 0x80, 0x04, 0x01, 'a', 0, 0, 0, 0})
	f.Add(bytes.Repeat([]byte{0x30, 0x80}, 40))
	f.Fuzz(func(t *testing.T, b []byte) {
		e, _, err := Parse(b)
		if err != nil {
			return
		}
		// Whatever parses must yield slices inside the input and be stable.
		if len(e.Full) > len(b) || !bytes.Equal(e.Full, b[:len(e.Full)]) {
			t.Fatal("element escapes its input")
		}
		if e.Constructed {
			kids, err := Children(e, 64)
			if err == nil {
				for _, k := range kids {
					Int(k)
					OID(k)
					Time(k)
					OctetString(k, 1<<10)
					Attributes(k.Content, 8)
				}
			}
		}
		e2, _, _ := Parse(b)
		if !bytes.Equal(e.Full, e2.Full) {
			t.Fatal("not deterministic")
		}
	})
}
