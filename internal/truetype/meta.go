package truetype

// FsType returns the embedding-permission flags of the OS/2 table (OpenType
// OS/2, fsType), 0 when the font has no OS/2 table.
func (f *Font) FsType() int {
	t := f.tab("OS/2")
	if len(t) < 10 {
		return 0
	}
	return be16(t, 8)
}

// PostScriptName returns name ID 6 (the PostScript name), "" if absent.
func (f *Font) PostScriptName() string {
	for _, n := range f.names {
		if n.id == 6 && n.str != "" {
			return n.str
		}
	}
	return ""
}

// HasGlyphNames reports whether the post table names glyphs.
func (f *Font) HasGlyphNames() bool { f.loadGlyphNames(); return len(f.glyphNames) > 0 }

// GlyphName returns the post table name of a glyph, ".notdef" for glyph 0
// and "" when the font has no name for it.
func (f *Font) GlyphName(gid int) string {
	if gid == 0 {
		return ".notdef"
	}
	f.loadGlyphNames()
	if gid > 0 && gid < len(f.glyphNames) {
		return f.glyphNames[gid]
	}
	return ""
}

// AdvanceUnits returns the advance of a glyph in font units and whether the
// glyph exists.
func (f *Font) AdvanceUnits(gid int) (int, bool) {
	hm := f.tab("hmtx")
	if gid < 0 || gid >= f.NumGlyphs || f.numHMetrics == 0 || hm == nil {
		return 0, false
	}
	i := min(gid, f.numHMetrics-1)
	if i*4+2 > len(hm) {
		return 0, false
	}
	return be16(hm, i*4), true
}
