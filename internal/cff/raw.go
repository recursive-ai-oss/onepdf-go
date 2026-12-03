package cff

// Raw access for writers that copy parts of a font (a subsetter). Every
// returned slice aliases the font data and must not be modified.

// CharString returns the Type 2 charstring of glyph gid, nil if out of range.
func (f *Font) CharString(gid int) []byte {
	if gid < 0 || gid >= f.charStr.count() {
		return nil
	}
	return f.charStr.get(gid)
}

// GlobalSubrs returns the global subroutines in order.
func (f *Font) GlobalSubrs() [][]byte { return f.gsubrs.all() }

// NumFDs returns the number of font DICTs (1 for a font that is not CID-keyed).
func (f *Font) NumFDs() int { return len(f.fds) }

// FDOf returns the font DICT index of a glyph.
func (f *Font) FDOf(gid int) int {
	if f.fdSelect == nil || gid < 0 || gid >= len(f.fdSelect) {
		return 0
	}
	if fd := int(f.fdSelect[gid]); fd < len(f.fds) {
		return fd
	}
	return 0
}

// LocalSubrs returns the local subroutines of a font DICT in order.
func (f *Font) LocalSubrs(fd int) [][]byte {
	if fd < 0 || fd >= len(f.fds) {
		return nil
	}
	return f.fds[fd].subrs.all()
}

// Widths returns defaultWidthX and nominalWidthX of a font DICT's Private DICT.
func (f *Font) Widths(fd int) (def, nominal float64) {
	if fd < 0 || fd >= len(f.fds) {
		return 0, 0
	}
	return f.fds[fd].defaultWidth, f.fds[fd].nominalWidth
}

// FDMatrix returns the FontMatrix of a font DICT and whether it has one.
func (f *Font) FDMatrix(fd int) ([6]float64, bool) {
	if fd < 0 || fd >= len(f.fds) {
		return [6]float64{}, false
	}
	return f.fds[fd].matrix, f.fds[fd].hasMatrix
}

// HasTopMatrix reports whether the top DICT gives a FontMatrix.
func (f *Font) HasTopMatrix() bool { return f.hasMatrix }

// CIDOf returns the character identifier of a glyph of a CID-keyed font and
// the glyph itself otherwise.
func (f *Font) CIDOf(gid int) int {
	if f.IsCID && gid >= 0 && gid < len(f.charset) {
		return int(f.charset[gid])
	}
	return gid
}

func (x index) all() [][]byte {
	out := make([][]byte, x.count())
	for i := range out {
		out[i] = x.get(i)
	}
	return out
}
