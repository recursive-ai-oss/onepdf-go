package onepdf

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"sync"
)

// Installed fonts are never read unless the caller asks: output must not
// depend on the machine it was made on. WithSystemFonts turns the lookup on
// for one document; SystemFontProvider gives it as a provider.

var (
	systemOnce     sync.Once
	systemProvider *systemFonts
)

// WithSystemFonts lets the document use installed fonts for every font it
// draws or embeds a stand-in for. It is off by default: without it the output
// does not depend on the machine it was made on.
//
// When on, the document asks installed fonts in three steps: a close match by
// name, then its own provider (Document.SetFontProvider) and the registered
// providers, then a generic installed family chosen by the descriptor flags
// (serif, fixed pitch, symbolic, CJK collection). The fonts are found in the
// platform's font directories and in those listed in the ONEPDF_FONT_DIRS
// environment variable (a path list); the library reads them and nothing
// else, never fetches, and lists them once per process. It affects Open and
// its variants; Save and NewDocumentWriter ignore it.
func WithSystemFonts() Option {
	return optionFunc(func(c *config) { c.systemFonts = true })
}

// SystemFonts reports whether the document was opened with WithSystemFonts.
func (d *Document) SystemFonts() bool { return d != nil && d.cfg.systemFonts }

// SystemFontProvider returns a provider over installed fonts, whatever
// the document says. With no directories it reads the platform's font
// directories and ONEPDF_FONT_DIRS; with directories, only those. The
// directories are listed on the first request, up to 8 levels deep and
// 50,000 files; only the name tables are read for the listing, and a program
// is read whole when it is chosen.
func SystemFontProvider(dirs ...string) FontProvider {
	if len(dirs) == 0 {
		systemOnce.Do(func() { systemProvider = &systemFonts{} })
		return systemProvider
	}
	return &systemFonts{dirs: append([]string(nil), dirs...)}
}

type sysFace struct {
	path                             string
	face                             int
	family, full, ps                 string // folded keys
	bold, italic, fixed, serif, sans bool
	size                             int64
}

type systemFonts struct {
	dirs []string

	once  sync.Once
	faces []sysFace

	mu    sync.Mutex
	data  map[string][]byte
	bytes int
}

const (
	sysMaxFiles = 50000
	sysMaxDepth = 8
	sysMaxCache = 128 << 20
)

func systemFontDirs() []string {
	var d []string
	switch runtime.GOOS {
	case "windows":
		root := os.Getenv("SystemRoot")
		if root == "" {
			root = os.Getenv("WINDIR")
		}
		if root != "" {
			d = append(d, filepath.Join(root, "Fonts"))
		}
		if l := os.Getenv("LOCALAPPDATA"); l != "" {
			d = append(d, filepath.Join(l, "Microsoft", "Windows", "Fonts"))
		}
	case "darwin":
		d = append(d, "/System/Library/Fonts", "/Library/Fonts")
		if h, err := os.UserHomeDir(); err == nil {
			d = append(d, filepath.Join(h, "Library", "Fonts"))
		}
	default:
		d = append(d, "/usr/share/fonts", "/usr/local/share/fonts")
		if h, err := os.UserHomeDir(); err == nil {
			d = append(d, filepath.Join(h, ".fonts"), filepath.Join(h, ".local", "share", "fonts"))
		}
	}
	for _, p := range filepath.SplitList(os.Getenv("ONEPDF_FONT_DIRS")) {
		if p != "" {
			d = append(d, p)
		}
	}
	return d
}

func (s *systemFonts) list() []sysFace {
	s.once.Do(func() {
		dirs := s.dirs
		if dirs == nil {
			dirs = systemFontDirs()
		}
		seen := map[string]bool{}
		type item struct {
			dir   string
			depth int
		}
		// Directories are visited depth first in name order, so the list is the
		// same on every run over the same files.
		stack := make([]item, 0, len(dirs))
		for i := len(dirs) - 1; i >= 0; i-- {
			stack = append(stack, item{dirs[i], 0})
		}
		files := 0
		for len(stack) > 0 && files < sysMaxFiles {
			it := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			ents, err := os.ReadDir(it.dir)
			if err != nil {
				continue
			}
			for i := len(ents) - 1; i >= 0; i-- {
				e := ents[i]
				p := filepath.Join(it.dir, e.Name())
				if e.IsDir() {
					if it.depth < sysMaxDepth {
						stack = append(stack, item{p, it.depth + 1})
					}
					continue
				}
			}
			for _, e := range ents {
				if e.IsDir() || !sysFontExt(e.Name()) || files >= sysMaxFiles {
					continue
				}
				p := filepath.Join(it.dir, e.Name())
				if seen[p] {
					continue
				}
				seen[p] = true
				files++
				s.faces = append(s.faces, sysReadFaces(p)...)
			}
		}
	})
	return s.faces
}

func sysFontExt(name string) bool {
	if len(name) < 5 {
		return false
	}
	switch asciiLower(name[len(name)-4:]) {
	case ".ttf", ".otf", ".ttc", ".otc":
		return true
	}
	return false
}

func sysBE16(b []byte, o int) int {
	if o < 0 || o+2 > len(b) {
		return 0
	}
	return int(b[o])<<8 | int(b[o+1])
}

func sysBE32(b []byte, o int) int {
	if o < 0 || o+4 > len(b) {
		return 0
	}
	return int(b[o])<<24 | int(b[o+1])<<16 | int(b[o+2])<<8 | int(b[o+3])
}

// sysReadFaces lists the fonts of one file from their name tables alone.
func sysReadFaces(path string) []sysFace {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || st.Size() > maxFontProgram || st.Size() < 12 {
		return nil
	}
	read := func(off, n int64) []byte {
		if off < 0 || n <= 0 || off+n > st.Size() {
			return nil
		}
		b := make([]byte, n)
		if _, err := f.ReadAt(b, off); err != nil && err != io.EOF {
			return nil
		}
		return b
	}
	head := read(0, 12)
	if head == nil {
		return nil
	}
	offsets := []int{0}
	if string(head[:4]) == "ttcf" {
		n := min(sysBE32(head, 8), 64)
		offsets = nil
		if t := read(12, int64(n)*4); t != nil {
			for i := 0; i < n; i++ {
				offsets = append(offsets, sysBE32(t, i*4))
			}
		}
	}
	var out []sysFace
	for i, off := range offsets {
		if fc, ok := sysReadFace(read, int64(off), st.Size()); ok {
			fc.path, fc.face, fc.size = path, i, st.Size()
			out = append(out, fc)
		}
	}
	return out
}

func sysReadFace(read func(off, n int64) []byte, off, size int64) (sysFace, bool) {
	h := read(off, 12)
	if h == nil {
		return sysFace{}, false
	}
	switch string(h[:4]) {
	case "\x00\x01\x00\x00", "OTTO", "true", "typ1":
	default:
		return sysFace{}, false
	}
	nt := min(sysBE16(h, 4), 256)
	dir := read(off+12, int64(nt)*16)
	tab := map[string][2]int64{}
	for i := 0; i < nt && dir != nil; i++ {
		tab[string(dir[i*16:i*16+4])] = [2]int64{int64(uint32(sysBE32(dir, i*16+8))), int64(uint32(sysBE32(dir, i*16+12)))}
	}
	nm, ok := tab["name"]
	if !ok || nm[1] > 1<<20 {
		return sysFace{}, false
	}
	nameTab := read(nm[0], nm[1])
	if len(nameTab) < 6 {
		return sysFace{}, false
	}
	names := map[int]string{}
	count, strOff := min(sysBE16(nameTab, 2), 2048), sysBE16(nameTab, 4)
	for i := 0; i < count; i++ {
		r := 6 + i*12
		if r+12 > len(nameTab) {
			break
		}
		plat, id, ln, so := sysBE16(nameTab, r), sysBE16(nameTab, r+6), sysBE16(nameTab, r+8), sysBE16(nameTab, r+10)
		if (plat != 3 && plat != 1) || (id != 1 && id != 2 && id != 4 && id != 6 && id != 16 && id != 17) {
			continue
		}
		if _, have := names[id]; have && plat != 3 {
			continue
		}
		b := nameTab[min(strOff+so, len(nameTab)):min(strOff+so+ln, len(nameTab))]
		var sb []byte
		if plat == 3 {
			for j := 0; j+1 < len(b); j += 2 {
				if b[j] == 0 {
					sb = append(sb, b[j+1])
				}
			}
		} else {
			sb = b
		}
		names[id] = string(sb)
	}
	fam := names[16]
	if fam == "" {
		fam = names[1]
	}
	if fam == "" && names[4] == "" {
		return sysFace{}, false
	}
	fc := sysFace{family: fontFoldKey(fam), full: fontFoldKey(names[4]), ps: fontFoldKey(names[6])}
	sub := asciiLower(names[17] + " " + names[2])
	fc.bold, fc.italic = containsFold(sub, "bold"), containsFold(sub, "italic") || containsFold(sub, "oblique")
	if t, ok := tab["head"]; ok && t[1] >= 46 {
		if hd := read(t[0]+44, 2); hd != nil {
			ms := sysBE16(hd, 0)
			fc.bold, fc.italic = fc.bold || ms&1 != 0, fc.italic || ms&2 != 0
		}
	}
	if t, ok := tab["post"]; ok && t[1] >= 16 {
		if p := read(t[0]+12, 4); p != nil {
			fc.fixed = sysBE32(p, 0) != 0
		}
	}
	// PANOSE serif style (OS/2 offset 32+1): 2-10 serifs, 11-14 none.
	if t, ok := tab["OS/2"]; ok && t[1] >= 36 {
		if p := read(t[0]+32, 3); p != nil && p[0] == 2 {
			fc.serif, fc.sans = p[1] >= 2 && p[1] <= 10, p[1] >= 11 && p[1] <= 14
		}
	}
	if !fc.serif && !fc.sans {
		fc.serif = containsFold(fam, "serif") && !containsFold(fam, "sans") || containsFold(fam, "times") || containsFold(fam, "georgia")
		fc.sans = !fc.serif
	}
	return fc, true
}

// fontFoldKey keeps ASCII letters and digits, lower case.
func fontFoldKey(s string) string {
	b := make([]byte, 0, len(s))
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= 'A' && c <= 'Z':
			b = append(b, c+32)
		case c >= 'a' && c <= 'z', c >= '0' && c <= '9':
			b = append(b, c)
		}
	}
	return string(b)
}

// sysStyleSuffixes are style words a font name carries after the family.
var sysStyleSuffixes = []string{"bolditalic", "boldoblique", "bold", "italic", "oblique", "regular", "roman", "mt", "ps", "normal"}

func sysFamilyKey(name string) string {
	k := fontFoldKey(stripSubsetTag(name))
	for changed := true; changed; {
		changed = false
		for _, s := range sysStyleSuffixes {
			if len(k) > len(s) && k[len(k)-len(s):] == s {
				k, changed = k[:len(k)-len(s)], true
			}
		}
	}
	return k
}

// sysAliases are the installed families that stand in for the standard
// faces, closest first.
var sysAliases = map[string][]string{
	"helvetica":     {"helvetica", "arial", "liberationsans", "nimbussans", "dejavusans"},
	"arial":         {"arial", "liberationsans", "helvetica", "nimbussans"},
	"times":         {"timesnewroman", "times", "liberationserif", "nimbusroman", "dejavuserif"},
	"timesnewroman": {"timesnewroman", "times", "liberationserif", "nimbusroman"},
	"courier":       {"couriernew", "courier", "liberationmono", "nimbusmono", "dejavusansmono"},
	"couriernew":    {"couriernew", "courier", "liberationmono", "nimbusmono"},
	"symbol":        {"symbol", "notosanssymbols2", "notosansmath", "applesymbols", "segoeuisymbol"},
	"zapfdingbats":  {"zapfdingbats", "dingbats", "notosanssymbols2", "applesymbols", "segoeuisymbol"},
}

var (
	sysGenericSans  = []string{"arial", "liberationsans", "dejavusans", "helvetica", "segoeui", "notosans"}
	sysGenericSerif = []string{"timesnewroman", "liberationserif", "dejavuserif", "georgia", "notoserif"}
	sysGenericMono  = []string{"couriernew", "liberationmono", "dejavusansmono", "menlo", "consolas", "notosansmono"}
	sysGenericSym   = []string{"symbol", "notosanssymbols2", "notosansmath", "applesymbols", "segoeuisymbol", "dejavusans"}
	sysCJK          = []string{"notosanscjk", "sourcehansans", "notoserifcjk", "msgothic", "simsun", "malgungothic", "pingfang", "hiragino", "wenquanyi", "droidsansfallback", "arplukai", "arplumingcn"}
)

// pick returns the installed face of the first family key with a face, the
// style closest to the wanted one.
func (s *systemFonts) pick(keys []string, bold, italic bool, prefix bool) (sysFace, bool) {
	faces := s.list()
	for _, k := range keys {
		best, bestScore := -1, -1
		for i := range faces {
			f := &faces[i]
			if !(f.family == k || prefix && len(f.family) >= len(k) && f.family[:len(k)] == k) {
				continue
			}
			score := 0
			if f.bold == bold {
				score += 2
			}
			if f.italic == italic {
				score += 2
			}
			if f.family == k {
				score++
			}
			if score > bestScore {
				best, bestScore = i, score
			}
		}
		if best >= 0 {
			return faces[best], true
		}
	}
	return sysFace{}, false
}

// closeMatch finds an installed face by the request's name.
func (s *systemFonts) closeMatch(req FontRequest) (sysFace, bool) {
	faces := s.list()
	key := fontFoldKey(stripSubsetTag(req.Name))
	if key != "" {
		for i := range faces {
			if faces[i].ps == key || faces[i].full == key {
				return faces[i], true
			}
		}
	}
	fam := sysFamilyKey(req.Name)
	bold, italic := req.Bold || containsFold(req.Name, "bold"), req.Italic || containsFold(req.Name, "italic") || containsFold(req.Name, "oblique")
	keys := []string{fam}
	if al, ok := sysAliases[fam]; ok {
		keys = al
	} else if req.Standard14 != "" {
		if al, ok := sysAliases[sysFamilyKey(req.Standard14[:min(len(req.Standard14), indexByteOr(req.Standard14, '-'))])]; ok {
			keys = append(keys, al...)
		}
	}
	return s.pick(keys, bold, italic, false)
}

func indexByteOr(s string, c byte) int {
	for i := 0; i < len(s); i++ {
		if s[i] == c {
			return i
		}
	}
	return len(s)
}

// generic finds an installed family by the descriptor flags.
func (s *systemFonts) generic(req FontRequest) (sysFace, bool) {
	switch {
	case req.Ordering != "":
		return s.pick(sysCJK, false, false, true)
	case req.Symbolic:
		return s.pick(sysGenericSym, req.Bold, req.Italic, false)
	case req.FixedPitch:
		if f, ok := s.pick(sysGenericMono, req.Bold, req.Italic, false); ok {
			return f, true
		}
		for _, f := range s.list() {
			if f.fixed && f.bold == req.Bold && f.italic == req.Italic {
				return f, true
			}
		}
	case req.Serif:
		if f, ok := s.pick(sysGenericSerif, req.Bold, req.Italic, false); ok {
			return f, true
		}
		for _, f := range s.list() {
			if f.serif && !f.fixed && f.bold == req.Bold && f.italic == req.Italic {
				return f, true
			}
		}
	default:
		if f, ok := s.pick(sysGenericSans, req.Bold, req.Italic, false); ok {
			return f, true
		}
	}
	return sysFace{}, false
}

// FindFont answers with a close match by name, else a generic family by the
// flags when the request is for drawing ([FontRequest.AnyFace]).
func (s *systemFonts) FindFont(req FontRequest) (*Substitute, bool) {
	if f, ok := s.closeMatch(req); ok {
		return s.substitute(f)
	}
	if req.AnyFace {
		if f, ok := s.generic(req); ok {
			return s.substitute(f)
		}
	}
	return nil, false
}

// findGeneric is the last step of the default chain.
func (s *systemFonts) findGeneric(req FontRequest) (*Substitute, bool) {
	if f, ok := s.generic(req); ok {
		return s.substitute(f)
	}
	return nil, false
}

// faceData reads the file of an installed face once and keeps it within the cache bound.
func (s *systemFonts) faceData(f sysFace) ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if data, ok := s.data[f.path]; ok {
		return data, nil
	}
	b, err := os.ReadFile(f.path)
	if err != nil {
		return nil, err
	}
	if int64(len(b)) != f.size {
		return nil, fmt.Errorf("onepdf: font file %s changed since it was listed", f.path)
	}
	if s.data == nil || s.bytes+len(b) > sysMaxCache {
		s.data, s.bytes = map[string][]byte{}, 0
	}
	s.data[f.path] = b
	s.bytes += len(b)
	return b, nil
}

// substitute offers an installed face. The file is read on first use, not when
// the face is found: a lookup that is only asking does not cost a read.
func (s *systemFonts) substitute(f sysFace) (*Substitute, bool) {
	name := f.ps
	if name == "" {
		name = f.full
	}
	return &Substitute{Name: name, CacheKey: "system:" + f.path + "#" + strconv.Itoa(f.face), FaceIndex: f.face,
		Load: func() ([]byte, error) { return s.faceData(f) }}, true
}
