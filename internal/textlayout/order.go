package textlayout

import (
	"strings"
	"unicode/utf8"
)

// directionalControls are the formatting characters RemoveBidiControls drops.
func isDirectionalControl(r rune) bool {
	return r >= 0x202A && r <= 0x202E || r >= 0x2066 && r <= 0x2069 || r == 0x200E || r == 0x200F || r == 0x061C
}

// strongEnds returns the first and last strong direction (1 left to right,
// 2 right to left, 0 none) in the visual words.
func strongEnds(ws []visWord) (first, last int) {
	for _, w := range ws {
		for _, r := range w.text {
			var k int
			switch bidiClassOf(r) {
			case bcL:
				k = 1
			case bcR, bcAL:
				k = 2
			default:
				continue
			}
			if first == 0 {
				first = k
			}
			last = k
		}
	}
	return
}

func wordKind(w *visWord) int {
	if w.rtl > w.ltr {
		return 2
	}
	if w.ltr > 0 {
		return 1
	}
	return 0
}

// blockDirections decides each line's base direction. A block with one kind
// of letter has that direction. In a mixed block of several lines the
// majority of its words decides (words, not letters: Arabic and Hebrew words
// run longer than English ones). A single line, or a block with as many words
// each way, is judged by its ends: the first and last strong letters on the
// page agree, else the letter majority; on a page of at least 85% right-to-left
// letters such a line follows the page.
func blockDirections(vb *visBlock, pageRTL bool) []bool {
	dirs := make([]bool, len(vb.lines))
	var wl, wr, ll, lr int
	for i := range vb.lines {
		for j := range vb.lines[i].words {
			w := &vb.lines[i].words[j]
			ll += w.ltr
			lr += w.rtl
			switch wordKind(w) {
			case 1:
				wl++
			case 2:
				wr++
			}
		}
	}
	if lr == 0 {
		return dirs
	}
	if ll == 0 {
		for i := range dirs {
			dirs[i] = true
		}
		return dirs
	}
	if len(vb.lines) > 1 && wl != wr {
		for i := range dirs {
			dirs[i] = wr > wl
		}
		return dirs
	}
	for i := range vb.lines {
		var l, r int
		for j := range vb.lines[i].words {
			l += vb.lines[i].words[j].ltr
			r += vb.lines[i].words[j].rtl
		}
		if r == 0 {
			continue
		}
		if l == 0 {
			dirs[i] = true
			continue
		}
		first, last := strongEnds(vb.lines[i].words)
		switch {
		case first == last && first == 2:
			dirs[i] = true
		case first == last:
			dirs[i] = pageRTL
		default:
			dirs[i] = r > l || pageRTL
		}
	}
	return dirs
}

// needsBidi reports whether text could be reordered at all in a left-to-right line.
func needsBidi(rs []rune) bool {
	for _, r := range rs {
		if r < 0x590 && !(r >= 0x202A && r <= 0x202E) {
			continue
		}
		switch bidiClassOf(r) {
		case bcR, bcAL, bcAN, bcLRE, bcLRO, bcRLE, bcRLO, bcLRI, bcRLI, bcFSI, bcPDI, bcPDF:
			return true
		}
	}
	return false
}

// lineNeedsBidi reports whether the text of a line could be reordered at all in
// a left-to-right line (see needsBidi); text that is not valid UTF-8 says yes,
// so that the general path decides.
func lineNeedsBidi(vl *visLine) bool {
	for wi := range vl.words {
		s := vl.words[wi].text
		ascii := true
		for i := 0; i < len(s); i++ {
			if s[i] >= 0x80 {
				ascii = false
				break
			}
		}
		if ascii {
			continue
		}
		if !utf8.ValidString(s) {
			return true
		}
		for _, r := range s {
			if r < 0x590 {
				continue
			}
			switch bidiClassOf(r) {
			case bcR, bcAL, bcAN, bcLRE, bcLRO, bcRLE, bcRLO, bcLRI, bcRLI, bcFSI, bcPDI, bcPDF:
				return true
			}
		}
	}
	return false
}

// orderLineLTR is orderLine for a line that needs no reordering: the words
// stay in visual order, a tab separates a word that starts a cell, and a word
// with no text is left out.
func orderLineLTR(vl *visLine, sc *Scratch) Line {
	line := Line{Vertical: vl.vertical, Bounds: emptyRect}
	line.Words = sc.takeWords(len(vl.words))
	pending := true // the next word starts a cell
	for wi := range vl.words {
		w := &vl.words[wi]
		if wi > 0 && w.newCell {
			pending = true
		}
		if w.text == "" {
			continue
		}
		if len(line.Words) == 0 || pending {
			if len(line.Words) == 0 || line.Cells[len(line.Cells)-1] != len(line.Words) {
				line.Cells = append(line.Cells, len(line.Words))
			}
		}
		pending = false
		line.Words = append(line.Words, Word{Text: w.text, Bounds: w.bounds, Visible: w.visible, Glyphs: w.gl})
		line.Bounds = unionRect(line.Bounds, w.bounds)
	}
	if len(line.Words) == 0 {
		line.Words = nil
	}
	return line
}

// orderLine puts a visual line into logical order with UAX #9 and returns the
// words in logical order, with the cell starts.
func orderLine(vl *visLine, rtl, removeCtl bool, gs []Glyph, sc *Scratch) Line {
	if !rtl && !removeCtl && !lineNeedsBidi(vl) {
		return orderLineLTR(vl, sc)
	}
	var rs []rune
	var own []int32
	for wi := range vl.words {
		w := &vl.words[wi]
		if wi > 0 {
			sep := ' '
			if w.newCell {
				sep = '\t'
			}
			rs = append(rs, sep)
			own = append(own, -1)
		}
		for _, r := range w.text {
			rs = append(rs, r)
			own = append(own, int32(wi))
		}
	}
	order := make([]int, len(rs))
	for i := range order {
		order[i] = i
	}
	if rtl || needsBidi(rs) {
		dir := bidiLTR
		if rtl {
			dir = bidiRTL
		}
		levels, _ := bidiResolve(rs, dir)
		order = bidiVisualOrder(levels)
	}
	texts := make([]strings.Builder, len(vl.words))
	rank := make([]int, 0, len(vl.words))
	seen := make([]bool, len(vl.words))
	cellStart := make([]bool, len(vl.words))
	pendingCell := true
	for _, ix := range order {
		o := own[ix]
		if o < 0 {
			if rs[ix] == '\t' {
				pendingCell = true
			}
			continue
		}
		if removeCtl && isDirectionalControl(rs[ix]) {
			// The control stays part of the ordering; only the output loses it.
			if !seen[o] {
				seen[o] = true
				rank = append(rank, int(o))
				cellStart[o] = pendingCell
				pendingCell = false
			}
			continue
		}
		if !seen[o] {
			seen[o] = true
			rank = append(rank, int(o))
			cellStart[o] = pendingCell
			pendingCell = false
		}
		texts[o].WriteRune(rs[ix])
	}
	line := Line{RTL: rtl, Vertical: vl.vertical, Bounds: emptyRect}
	for _, wi := range rank {
		w := &vl.words[wi]
		t := texts[wi].String()
		if t == "" && removeCtl {
			continue // held nothing but controls
		}
		if t == "" {
			continue
		}
		if len(line.Words) == 0 || cellStart[wi] {
			if len(line.Words) == 0 || line.Cells[len(line.Cells)-1] != len(line.Words) {
				line.Cells = append(line.Cells, len(line.Words))
			}
		}
		line.Words = append(line.Words, Word{Text: t, Bounds: w.bounds, Visible: w.visible, Glyphs: w.gl})
		line.Bounds = unionRect(line.Bounds, w.bounds)
	}
	return line
}

// finishBlocks decides directions, puts lines into logical order and builds
// the public blocks.
func finishBlocks(vbs []visBlock, gs []Glyph, pageRTL bool, o *Options, sc *Scratch) []Block {
	out := make([]Block, 0, len(vbs))
	for bi := range vbs {
		vb := &vbs[bi]
		dirs := blockDirections(vb, pageRTL)
		blk := Block{Table: vb.table, Bounds: emptyRect, Lines: make([]Line, 0, len(vb.lines))}
		for li := range vb.lines {
			ln := orderLine(&vb.lines[li], dirs[li], o.RemoveBidiControls, gs, sc)
			if len(ln.Words) == 0 {
				continue
			}
			blk.Lines = append(blk.Lines, ln)
			blk.Bounds = unionRect(blk.Bounds, ln.Bounds)
		}
		if len(blk.Lines) > 0 {
			out = append(out, blk)
		}
	}
	return out
}
