package onepdf

import (
	"fmt"
	"sync"
)

// embeddedFont is a font program a content builder draws with: a Type 0 font
// with Identity-H whose two-byte codes are glyph indexes of the program. The
// program is cut down to the glyphs drawn when the document is saved (or the
// writer finishes), so the font dictionary's number is reserved when the font
// is added and the objects are written later.
type embeddedFont struct {
	owner any
	ref   Ref
	file  *FontFile

	mu    sync.Mutex
	emb   *FontEmbedder
	dirty bool
	codes []byte // two-byte code of every glyph, built on first use
	// advances caches each glyph's /W advance in thousandths, -1 until asked.
	advances []int32
	// knownSet and knownText mirror emb.text by glyph, so use need not look in the map.
	knownSet  []bool
	knownText []string
}

func newEmbeddedFont(owner any, file *FontFile, opts []EmbedOption) (*embeddedFont, error) {
	if file != nil && file.kind == FontCFF {
		// A bare CFF program has no character map to draw text through.
		return nil, fmt.Errorf("%w: a bare CFF program cannot be drawn with; use an OpenType font", ErrFormat)
	}
	emb, err := NewFontEmbedder(file, opts...)
	if err != nil {
		return nil, err
	}
	f := &embeddedFont{owner: owner, file: file, emb: emb, dirty: true}
	// .notdef is always in the program.
	emb.text[0] = ""
	return f, nil
}

// AddFont embeds a font program for drawing: the document keeps the program
// whole or, by default, only the glyphs the builders draw, cut down when the
// document is saved. Text is not shaped; characters map to glyphs through the
// program's Unicode cmap, and a glyph run (ContentBuilder.DrawGlyphRun) names
// glyphs directly. The font is written as a Type 0 font with Identity-H,
// /W and /ToUnicode.
//
// The options are those of NewFontEmbedder: WithSubsetting, WithBaseFontName
// and WithIgnoreEmbeddingRestrictions. A program whose fsType forbids
// embedding is refused with a FontEmbedError (reason
// EmbedProgramForbidsEmbedding) unless the last option is given. The document
// needs WithEditing. A bare CFF program has no character map and is ErrFormat.
func (d *Document) AddFont(file *FontFile, opts ...EmbedOption) (CreatedFont, error) {
	if err := d.editCheck(d.newest); err != nil {
		return nil, err
	}
	f, err := newEmbeddedFont(d, file, opts)
	if err != nil {
		return nil, err
	}
	if f.ref, err = d.AddObject(NewDict()); err != nil {
		return nil, err
	}
	d.createFinisher(func() error { return f.write(docEmbedHost{d}) })
	return f, nil
}

// AddFont embeds a font program for drawing; see Document.AddFont. The font
// is written when Finish is called, after the last page.
func (w *DocumentWriter) AddFont(file *FontFile, opts ...EmbedOption) (CreatedFont, error) {
	if err := w.check(); err != nil {
		return nil, err
	}
	f, err := newEmbeddedFont(w, file, opts)
	if err != nil {
		return nil, err
	}
	if f.ref, err = w.alloc(); err != nil {
		return nil, err
	}
	w.fontFinishers = append(w.fontFinishers, func() error { return f.write(writerEmbedHost{w}) })
	return f, nil
}

type writerEmbedHost struct{ w *DocumentWriter }

func (h writerEmbedHost) embedAdd(o Object) (Ref, error) { return h.w.emit(o) }
func (h writerEmbedHost) embedPut(r Ref, o Object) error { return h.w.writeObject(r, o) }

// write puts the font's objects into the host when the glyphs drawn since the
// last write changed.
func (f *embeddedFont) write(h embedHost) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.dirty {
		return nil
	}
	if _, err := f.emb.write(h, f.ref); err != nil {
		return err
	}
	f.dirty = false
	return nil
}

func (f *embeddedFont) BaseFontName() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.emb.fontBaseName(f.emb.fontGlyphList(), f.emb.cfg.subset && f.file.AllowsSubsetting())
}

func (f *embeddedFont) Ascent() float64  { return f.file.Ascent() }
func (f *embeddedFont) Descent() float64 { return f.file.Descent() }
func (f *embeddedFont) fontOwner() any   { return f.owner }
func (f *embeddedFont) fontRef() Ref     { return f.ref }

// glyphFor is the glyph that shows r, 0 (.notdef) when the program has none.
func (f *embeddedFont) glyphFor(r rune) int {
	return f.file.GlyphForUnicode(int(r))
}

func (f *embeddedFont) MeasureText(text string, size float64) float64 {
	f.mu.Lock()
	defer f.mu.Unlock()
	var sum float64
	for _, r := range text {
		if r < 32 || r == 0x7f {
			continue
		}
		sum += f.emb.Advance(f.glyphFor(r))
	}
	return sum / 1000 * size
}

func (f *embeddedFont) encodeRune(r rune, note func(string)) ([]byte, float64) {
	f.mu.Lock()
	defer f.mu.Unlock()
	g := f.glyphFor(r)
	if g == 0 && note != nil {
		note(fmt.Sprintf("character U+%04X has no glyph in %s; drawn as .notdef", r, f.file.PostScriptName()))
	}
	if g != 0 {
		f.use(g, string(r))
	} else {
		f.use(0, "")
	}
	return []byte{byte(g >> 8), byte(g)}, f.emb.Advance(g) / 1000
}

// use records a glyph shown; the font is rewritten at the next save if it is new.
func (f *embeddedFont) use(g int, text string) (mapped bool) {
	// Glyphs seen before are answered from a table indexed by glyph; the map is only
	// consulted, and written, when a glyph is new or first gets text.
	if g < len(f.knownSet) && f.knownSet[g] {
		old := f.knownText[g]
		if old != "" || text == "" {
			return text != "" && old == text
		}
	}
	old, seen := f.emb.text[g]
	if !seen || (old == "" && text != "") {
		f.emb.text[g] = text
		f.dirty = true
	}
	cur := f.emb.text[g]
	if f.knownSet == nil {
		n := f.file.GlyphCount()
		f.knownSet, f.knownText = make([]bool, n), make([]string, n)
	}
	if g < len(f.knownSet) {
		f.knownSet[g], f.knownText[g] = true, cur
	}
	return text != "" && cur == text
}

// codeLocked is the two-byte code of a glyph; f.mu is held and gid is in range.
func (f *embeddedFont) codeLocked(gid int) []byte {
	if f.codes == nil {
		// Every glyph's two-byte code in one table, so showing glyphs allocates nothing.
		n := f.file.GlyphCount()
		f.codes = make([]byte, 2*n)
		for g := 0; g < n; g++ {
			f.codes[2*g], f.codes[2*g+1] = byte(g>>8), byte(g)
		}
	}
	return f.codes[2*gid : 2*gid+2 : 2*gid+2]
}

func (f *embeddedFont) encodeGlyph(gid int, text string) ([]byte, bool, error) {
	if gid < 0 || gid >= f.file.GlyphCount() {
		return nil, false, argErr("glyph %d is not in the font (it has %d)", gid, f.file.GlyphCount())
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	mapped := f.use(gid, text)
	return f.codeLocked(gid), mapped, nil
}

// isSpace is false: word spacing applies to a single-byte code 32 only (ISO
// 32000-2 9.3.3), and these codes have two bytes.
func (f *embeddedFont) isSpace([]byte) bool { return false }
