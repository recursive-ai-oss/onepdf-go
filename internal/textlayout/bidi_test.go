package textlayout

import (
	"bufio"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// TestBidiCharacterTest runs the Unicode conformance file when ONEPDF_UNICODE
// names the directory that holds BidiCharacterTest.txt.
func TestBidiCharacterTest(t *testing.T) {
	dir := os.Getenv("ONEPDF_UNICODE")
	if dir == "" {
		t.Skip("ONEPDF_UNICODE not set")
	}
	f, err := os.Open(filepath.Join(dir, "BidiCharacterTest.txt"))
	if err != nil {
		t.Skip(err)
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	n, bad := 0, 0
	for sc.Scan() {
		line := sc.Text()
		if line == "" || line[0] == '#' {
			continue
		}
		fs := strings.Split(line, ";")
		if len(fs) < 5 {
			continue
		}
		var rs []rune
		for _, h := range strings.Fields(fs[0]) {
			v, _ := strconv.ParseUint(h, 16, 32)
			rs = append(rs, rune(v))
		}
		dir, _ := strconv.Atoi(fs[1])
		wantPara, _ := strconv.Atoi(fs[2])
		levels, para := bidiResolve(rs, dir)
		n++
		ok := int(para) == wantPara
		wl := strings.Fields(fs[3])
		if len(wl) != len(levels) {
			ok = false
		} else {
			for i, w := range wl {
				if w == "x" {
					continue
				}
				v, _ := strconv.Atoi(w)
				if int(levels[i]) != v {
					ok = false
				}
			}
		}
		if ok {
			// The reordering, with removed characters left out.
			var want []int
			for _, w := range strings.Fields(fs[4]) {
				v, _ := strconv.Atoi(w)
				want = append(want, v)
			}
			order := bidiVisualOrder(levels)
			var got []int
			for _, ix := range order {
				if wl[ix] != "x" {
					got = append(got, ix)
				}
			}
			if len(got) != len(want) {
				ok = false
			} else {
				for i := range got {
					if got[i] != want[i] {
						ok = false
					}
				}
			}
		}
		if !ok {
			bad++
			if bad <= 5 {
				t.Errorf("line %q: levels %v para %d", line, levels, para)
			}
		}
	}
	t.Logf("%d cases, %d failed", n, bad)
	if bad > 0 {
		t.Fail()
	}
}
