package layout

import (
	"strings"
	"testing"
)

func kpLines(t *testing.T, text string, width float64, p Paragraph) []string {
	t.Helper()
	e := NewEngine(monoFonts(t))
	p.Spans = []Span{{Text: text, Style: monoStyle(10)}}
	return lineTexts(shapeOK(t, e, p).Layout(width))
}

func TestKnuthPlassSqueezesInsteadOfLeavingALooseLine(t *testing.T) {
	// 19 characters: greedy fits "aaa bb cccccc" and leaves a loose last
	// line pair; the optimum squeezes three spaces of "aaa bb cccccc dddddd"
	// (20 characters) into the width and ends with two lines.
	text := "aaa bb cccccc dddddd ee fffffff gg hhhhhh"
	w := 19.0 * 6
	g := kpLines(t, text, w, Paragraph{Align: AlignJustify})
	e := NewEngine(monoFonts(t))
	p := Paragraph{Align: AlignJustify, Breaking: BreakKnuthPlass, Spans: []Span{{Text: text, Style: monoStyle(10)}}}
	pl := shapeOK(t, e, p).Layout(w)
	k := lineTexts(pl)
	if len(g) != 3 || strings.Join(k, "|") != "aaa bb cccccc dddddd|ee fffffff gg hhhhhh" {
		t.Fatalf("greedy %q kp %q", g, k)
	}
	if !approx(pl.Lines[0].Width, w) || pl.Lines[0].spaceExtra >= 0 {
		t.Errorf("squeezed line: width %v space change %v", pl.Lines[0].Width, pl.Lines[0].spaceExtra)
	}
}

func TestKnuthPlassOverfullAndRagged(t *testing.T) {
	// A piece wider than the line goes alone on an overfull line.
	k := kpLines(t, "aa bbbbbbbbbbbb cc", 30, Paragraph{Align: AlignJustify, Breaking: BreakKnuthPlass})
	if strings.Join(k, "|") != "aa|bbbbbbbbbbbb|cc" {
		t.Errorf("overfull: %q", k)
	}
	// Ragged text: nothing is lost and no line is too long.
	k = kpLines(t, "aa bb cc dd ee ff gg hh", 36, Paragraph{Breaking: BreakKnuthPlass})
	if strings.Join(k, " ") != "aa bb cc dd ee ff gg hh" {
		t.Errorf("ragged: %q", k)
	}
	// Hard line ends are solved on their own.
	k = kpLines(t, "aa bb\ncc dd", 100, Paragraph{Breaking: BreakKnuthPlass})
	if len(k) != 2 {
		t.Errorf("hard lines: %q", k)
	}
}

func TestKnuthPlassLooseness(t *testing.T) {
	text := "aaa bb cccccc dddddd ee fffffff gg hhhhhh iii jj"
	base := kpLines(t, text, 20*6, Paragraph{Align: AlignJustify, Breaking: BreakKnuthPlass})
	opt := DefaultKnuthPlass()
	opt.Looseness = 1
	more := kpLines(t, text, 20*6, Paragraph{Align: AlignJustify, Breaking: BreakKnuthPlass, KnuthPlass: &opt})
	if len(more) < len(base) {
		t.Errorf("looseness 1 gave %d lines, optimum %d", len(more), len(base))
	}
}
