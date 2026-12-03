package onepdf

import (
	"encoding/hex"
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"recursiveai.org/go/onepdf/device"
)

// The font cases of the conformance kit's interpret suite: every shown glyph
// of each case's expected display list is compared with what loadTextFont
// gives: code, advance, Unicode, glyph index and outline. ONEPDF_KIT names
// the kit checkout.

var glyphRE = regexp.MustCompile(`(\d+)@(-?[\d.e+-]+),(-?[\d.e+-]+),(-?[\d.e+-]+)((?::[a-z][^:\] ]*)*)`)

type kitGlyph struct {
	code   uint32
	width  float64
	gid    int
	hasGID bool
	uni    string
	hasUni bool
	v      []float64
}

func parseKitGlyphs(line string) []kitGlyph {
	var out []kitGlyph
	i := strings.Index(line, "glyphs=[")
	if i < 0 {
		return nil
	}
	for _, m := range glyphRE.FindAllStringSubmatch(line[i:], -1) {
		c, _ := strconv.Atoi(m[1])
		w, _ := strconv.ParseFloat(m[4], 64)
		g := kitGlyph{code: uint32(c), width: w, gid: -1}
		for _, part := range strings.Split(m[5], ":")[1:] {
			switch part[0] {
			case 'g':
				g.gid, _ = strconv.Atoi(part[1:])
				g.hasGID = true
			case 'u':
				g.hasUni = true
				b, _ := hex.DecodeString(part[1:])
				g.uni = string(b)
			case 'v':
				for _, f := range strings.Split(part[1:], ",") {
					x, _ := strconv.ParseFloat(f, 64)
					g.v = append(g.v, x)
				}
			}
		}
		out = append(out, g)
	}
	return out
}

func pageFont(t *testing.T, d *Document, name string) *Dict {
	t.Helper()
	node := d.Catalog().Dict("Pages")
	for i := 0; i < 16 && node != nil; i++ {
		kids := node.Array("Kids")
		if kids == nil {
			break
		}
		node, _ = kids.Get(0).(*Dict)
	}
	if node == nil {
		t.Fatal("no page")
	}
	for p := node; p != nil; p = p.Dict("Parent") {
		if r := p.Dict("Resources"); r != nil {
			if f := r.Dict("Font"); f != nil {
				return f.Dict(name)
			}
		}
	}
	t.Fatal("no fonts")
	return nil
}

// contours flattens a path to the end points of its segments, as the kit's judge does.
func contours(p *device.Path) [][][2]float64 {
	var out [][][2]float64
	if p == nil {
		return nil
	}
	for v, pts := range p.Segments() {
		switch v {
		case device.VerbMove:
			out = append(out, [][2]float64{{pts[0].X, pts[0].Y}})
		case device.VerbLine:
			if n := len(out); n > 0 {
				out[n-1] = append(out[n-1], [2]float64{pts[0].X, pts[0].Y})
			}
		case device.VerbCubic:
			if n := len(out); n > 0 {
				out[n-1] = append(out[n-1], [2]float64{pts[2].X, pts[2].Y})
			}
		}
	}
	return out
}

func sameCycle(e, g [][2]float64) bool {
	if len(g) == len(e)+1 && g[len(g)-1] == g[0] {
		g = g[:len(g)-1]
	}
	if len(g) != len(e) {
		return false
	}
	for s := range g {
		ok := true
		for i := range e {
			a, b := g[(i+s)%len(g)], e[i]
			if math.Abs(a[0]-b[0]) >= 1e-4 || math.Abs(a[1]-b[1]) >= 1e-4 {
				ok = false
				break
			}
		}
		if ok {
			return true
		}
	}
	return len(e) == 0
}

func TestKitFontCases(t *testing.T) {
	kit := os.Getenv("ONEPDF_KIT")
	if kit == "" {
		t.Skip("ONEPDF_KIT is not set")
	}
	dirs, _ := filepath.Glob(filepath.Join(kit, "suites/interpret/own/font/*"))
	more, _ := filepath.Glob(filepath.Join(kit, "suites/interpret/own/tricky/*"))
	dirs = append(dirs, more...)
	for _, dir := range dirs {
		dir := dir
		t.Run(filepath.Base(filepath.Dir(dir))+"/"+filepath.Base(dir), func(t *testing.T) {
			var cs struct {
				Expect struct {
					Mask     []string `json:"mask"`
					Outlines []struct {
						Code     int             `json:"code"`
						Gid      *int            `json:"gid"`
						Contours *[][][2]float64 `json:"contours"`
					} `json:"outlines"`
				} `json:"expect"`
			}
			raw, err := os.ReadFile(filepath.Join(dir, "case.json"))
			if err != nil {
				t.Skip(err)
			}
			if err := json.Unmarshal(raw, &cs); err != nil {
				t.Fatal(err)
			}
			masked := map[string]bool{}
			for _, m := range cs.Expect.Mask {
				masked[m] = true
			}
			pdf, err := os.ReadFile(filepath.Join(dir, "input.pdf"))
			if err != nil {
				t.Skip(err)
			}
			d, err := OpenBytes(pdf)
			if err != nil {
				t.Fatal(err)
			}
			exp, _ := os.ReadFile(filepath.Join(dir, "expected.txt"))
			fonts := map[string]textFont{}
			var shown []struct {
				f textFont
				g kitGlyph
			}
			for _, line := range strings.Split(string(exp), "\n") {
				i := strings.Index(line, " text font=/")
				if i < 0 {
					continue
				}
				name := strings.Fields(line[i+len(" text font=/"):])[0]
				f := fonts[name]
				if f == nil {
					fd := pageFont(t, d, name)
					f, err = loadTextFont(d, fd)
					if err != nil {
						t.Fatal(err)
					}
					fonts[name] = f
				}
				for _, g := range parseKitGlyphs(line) {
					shown = append(shown, struct {
						f textFont
						g kitGlyph
					}{f, g})
				}
			}
			if len(shown) == 0 {
				t.Skip("no text")
			}
			for k, s := range shown {
				g := s.f.glyph(s.g.code)
				w0, _ := s.f.advance(s.g.code)
				if math.Abs(g.Width-s.g.width) > 1e-9 || math.Abs(w0-s.g.width) > 1e-9 {
					t.Errorf("glyph %d code %d: width %v/%v, want %v", k, s.g.code, g.Width, w0, s.g.width)
				}
				if s.g.hasUni && !masked["unicode"] && g.Unicode != s.g.uni {
					t.Errorf("glyph %d code %d: unicode %q, want %q", k, s.g.code, g.Unicode, s.g.uni)
				}
				if s.g.hasGID && !masked["glyph_ids"] && (!g.HasGID || int(g.GID) != s.g.gid) {
					t.Errorf("glyph %d code %d: gid %d (%v), want %d", k, s.g.code, g.GID, g.HasGID, s.g.gid)
				}
				if len(s.g.v) == 3 {
					vx, vy := s.f.verticalOrigin(s.g.code)
					_, w1 := s.f.advance(s.g.code)
					if math.Abs(vx-s.g.v[0]) > 1e-9 || math.Abs(vy-s.g.v[1]) > 1e-9 || math.Abs(w1-s.g.v[2]) > 1e-9 {
						t.Errorf("glyph %d: vertical metrics %v %v %v, want %v", k, vx, vy, w1, s.g.v)
					}
				}
			}
			for k, e := range cs.Expect.Outlines {
				if k >= len(shown) {
					break
				}
				g := shown[k].f.glyph(uint32(e.Code))
				got := contours(g.Outline)
				if e.Contours == nil { // the notdef outline is not judged
					continue
				}
				want := *e.Contours
				if len(got) != len(want) {
					t.Errorf("outline %d code %d: %d contours, want %d", k, e.Code, len(got), len(want))
					continue
				}
				for i := range got {
					if !sameCycle(want[i], got[i]) {
						t.Errorf("outline %d code %d contour %d: %v, want %v", k, e.Code, i, got[i], want[i])
					}
				}
				if e.Gid != nil && (!g.HasGID || int(g.GID) != *e.Gid) {
					t.Errorf("outline %d code %d: gid %d, want %d", k, e.Code, g.GID, *e.Gid)
				}
			}
		})
	}
}
