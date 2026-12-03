package displaylist_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"recursiveai.org/go/onepdf/device/displaylist"
)

// TestRoundTripFiles parses every expected.txt below the directory named by
// ONEPDF_TEXT_DIR and requires that writing the parsed list gives the same
// bytes. It is how the writer's gs bookkeeping is checked against many
// independently produced texts; it is skipped when the variable is unset.
func TestRoundTripFiles(t *testing.T) {
	dir := os.Getenv("ONEPDF_TEXT_DIR")
	if dir == "" {
		t.Skip("ONEPDF_TEXT_DIR not set")
	}
	n, bad := 0, 0
	filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || d.Name() != "expected.txt" {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			t.Error(err)
			return nil
		}
		n++
		l, err := displaylist.ParseText(data)
		if err != nil {
			bad++
			t.Errorf("%s: %v", path, err)
			return nil
		}
		got := l.Text()
		// Indentation is informative only (the kit strips it), so compare
		// trimmed lines.
		if trimLines(got) != trimLines(string(data)) {
			bad++
			gl, wl := strings.Split(got, "\n"), strings.Split(string(data), "\n")
			for i := 0; i < len(gl) && i < len(wl); i++ {
				if gl[i] != wl[i] {
					t.Errorf("%s line %d:\n got %.200s\nwant %.200s", path, i+1, gl[i], wl[i])
					break
				}
			}
			if len(gl) != len(wl) {
				t.Errorf("%s: %d lines, want %d", path, len(gl), len(wl))
			}
		}
		return nil
	})
	t.Logf("%d files, %d differ", n, bad)
}

func trimLines(s string) string {
	lines := strings.Split(s, "\n")
	for i := range lines {
		lines[i] = strings.TrimLeft(lines[i], " ")
	}
	return strings.Join(lines, "\n")
}
