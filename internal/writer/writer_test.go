package writer

import (
	"bytes"
	"testing"
)

func TestTokens(t *testing.T) {
	for _, c := range []struct{ got, want string }{
		{string(AppendReal(nil, 1)), "1.0"},
		{string(AppendReal(nil, -0.25)), "-0.25"},
		{string(AppendReal(nil, 1e-15)), "0.0"},
		{string(AppendReal(nil, 123456789.5)), "123456789.5"},
		{string(AppendName(nil, "A B#(é")), "/A#20B#23#28#C3#A9"},
		{string(AppendString(nil, "a(b)\\")), `(a\(b\)\\)`},
		{string(AppendString(nil, "\x00\xff")), "<00FF>"},
	} {
		if c.got != c.want {
			t.Errorf("got %q, want %q", c.got, c.want)
		}
	}
}

func TestTableRowsAreTwentyBytes(t *testing.T) {
	b := AppendTable(nil, []TableEntry{{Number: 0, Free: true, Generation: 65535}, {Number: 1, Value: 15}, {Number: 5, Value: 99999}})
	want := "xref\n0 2\n0000000000 65535 f \n0000000015 00000 n \n5 1\n0000099999 00000 n \n"
	if string(b) != want {
		t.Errorf("got %q", b)
	}
}

func TestStreamRowsUsesUpPrediction(t *testing.T) {
	rows, w, index := StreamRows([]StreamEntry{{Number: 0, A: 0, B: 65535}, {Number: 1, Type: 1, A: 300, B: 0}, {Number: 4, Type: 2, A: 2, B: 7}})
	if w != [3]int{1, 2, 2} || len(index) != 2 || index[0] != [2]int{0, 2} || index[1] != [2]int{4, 1} {
		t.Fatalf("w %v index %v", w, index)
	}
	// Undo the "Up" predictor by hand and compare with the plain rows.
	rowLen := 5
	var plain []byte
	prev := make([]byte, rowLen)
	for i := 0; i < len(rows); i += rowLen + 1 {
		if rows[i] != 2 {
			t.Fatalf("row tag %d", rows[i])
		}
		cur := make([]byte, rowLen)
		for k := range cur {
			cur[k] = rows[i+1+k] + prev[k]
		}
		plain = append(plain, cur...)
		prev = cur
	}
	want := []byte{0, 0, 0, 0xff, 0xff, 1, 1, 44, 0, 0, 2, 0, 2, 0, 7}
	if !bytes.Equal(plain, want) {
		t.Errorf("plain %v, want %v", plain, want)
	}
}

// StreamRowsOffsets builds what StreamRows builds from the entries of a file written in one pass.
func TestStreamRowsOffsetsMatchesStreamRows(t *testing.T) {
	for _, offs := range [][]int64{nil, {0}, {15}, {15, 0, 300, 70000, 0, 70010}, {1 << 33, 5}} {
		entries := []StreamEntry{{Number: 0, Type: 0, A: 0, B: 65535}}
		for i, o := range offs {
			if o > 0 {
				entries = append(entries, StreamEntry{Number: i + 1, Type: 1, A: o})
			} else {
				entries = append(entries, StreamEntry{Number: i + 1})
			}
		}
		wantData, wantW, wantIdx := StreamRows(entries)
		data, w, idx := StreamRowsOffsets(offs)
		if !bytes.Equal(data, wantData) || w != wantW || len(idx) != len(wantIdx) || idx[0] != wantIdx[0] {
			t.Errorf("offsets %v: got %v %v %v, want %v %v %v", offs, data, w, idx, wantData, wantW, wantIdx)
		}
	}
}
