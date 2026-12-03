package onepdf

import (
	"strings"
	"testing"
)

// interpCase is one content stream and what its display list must contain.
type interpCase struct {
	name string
	file interpFile
	want []string // substrings, each present
	not  []string // substrings, each absent
}

func (c interpCase) check(t *testing.T, opts ...InterpretOption) {
	t.Helper()
	got := c.file.text(t, opts...)
	for _, w := range c.want {
		if !strings.Contains(got, w) {
			t.Errorf("%s: missing %q in\n%s", c.name, w, got)
		}
	}
	for _, w := range c.not {
		if strings.Contains(got, w) {
			t.Errorf("%s: unexpected %q in\n%s", c.name, w, got)
		}
	}
}

func fnStream(extra, body string) string { return "stream:" + extra + "\n" + body }

func TestInterpretGraphicsState(t *testing.T) {
	for _, c := range []interpCase{
		{name: "cm scales and Q restores",
			file: interpFile{content: "q 2 0 0 2 0 0 cm 1 0 0 rg 0 0 10 10 re f Q 0 0 5 5 re f"},
			want: []string{"ctm=[2 0 0 -2 0 100] fill=rgb(1 0 0)", "ctm=[1 0 0 -1 0 100] fill=gray(0)"}},
		{name: "line state operators",
			file: interpFile{content: "3 w 1 J 2 j 4 M [2 1] 0.5 d 10 10 m 20 20 l S"},
			want: []string{"lw=3 cap=1 join=2 miter=4 dash=[2 1] phase=0.5"}},
		{name: "ExtGState entries",
			file: interpFile{content: "/G gs 0 0 5 5 re f", resources: "/ExtGState<</G<</LW 5/LC 2/LJ 1/ML 3/D[[3] 1]/CA .5/ca .25/BM/Multiply/AIS true>>>>"},
			want: []string{"lw=5 cap=2 join=1 miter=3 dash=[3] phase=1", "fa=0.25 sa=0.5 bm=Multiply sm=0 ais=1"}},
		{name: "colour operators",
			file: interpFile{content: "0.5 g 1 0 0 rg 0 0 0 1 k 0.2 G 0 1 0 RG 1 0 0 0 K 0 0 1 1 re f"},
			want: []string{"fill=cmyk(0 0 0 1) stroke=cmyk(1 0 0 0)"}},
		{name: "unbalanced Q is ignored",
			file: interpFile{content: "Q Q 0 0 5 5 re f"},
			want: []string{"fill nonzero M 0 0"}},
		{name: "unknown operator skipped",
			file: interpFile{content: "1 2 3 frobnicate 0 0 5 5 re f"},
			want: []string{"fill nonzero M 0 0"}},
	} {
		c.check(t)
	}
}

func TestInterpretPathsAndClipping(t *testing.T) {
	for _, c := range []interpCase{
		{name: "clip brackets the painting that follows",
			file: interpFile{content: "10 10 30 30 re W n 0 0 100 100 re f"},
			want: []string{"clip nonzero M 10 10 L 40 10 L 40 40 L 10 40 Z", "pop-clip"}},
		{name: "even-odd clip",
			file: interpFile{content: "10 10 30 30 re W* n 0 0 100 100 re f"},
			want: []string{"clip evenodd"}},
		{name: "curves keep their control points",
			file: interpFile{content: "0 0 m 10 0 20 10 20 20 c 10 30 v 5 5 15 15 y S"},
			want: []string{"M 0 0 C 10 0 20 10 20 20 C"}},
		{name: "even-odd fill",
			file: interpFile{content: "0 0 10 10 re f*"},
			want: []string{"fill evenodd"}},
		{name: "path with no painting operator draws nothing",
			file: interpFile{content: "0 0 10 10 re 20 20 5 5 re"},
			not:  []string{"fill", "stroke"}},
		{name: "b closes then fills and strokes",
			file: interpFile{content: "0 0 m 10 0 l 10 10 l b"},
			want: []string{"fillstroke nonzero M 0 0 L 10 0 L 10 10 Z"}},
	} {
		c.check(t)
	}
}

func TestInterpretColourSpaces(t *testing.T) {
	sep := "/ColorSpace<</CS0[/Separation/Foo/DeviceRGB 5 0 R]>>"
	for _, c := range []interpCase{
		{name: "Separation tint transform through a type 2 function",
			file: interpFile{content: "/CS0 cs 0.5 scn 0 0 10 10 re f", resources: sep,
				objs: []string{fnStream("/FunctionType 2/Domain[0 1]/C0[1 1 1]/C1[1 0 0]/N 1", "")}},
			want: []string{"fill=rgb(1 0.5 0.5)"}},
		{name: "Indexed palette lookup",
			file: interpFile{content: "/CS0 cs 1 sc 0 0 10 10 re f", resources: "/ColorSpace<</CS0[/Indexed/DeviceRGB 1 <ff0000 0000ff>]>>"},
			want: []string{"fill=rgb(0 0 1)"}},
		{name: "Lab keeps its own space",
			file: interpFile{content: "/CS0 cs 50 20 -30 sc 0 0 10 10 re f", resources: "/ColorSpace<</CS0[/Lab<</WhitePoint[0.95 1 1.09]>>]>>"},
			want: []string{"fill=lab(50 20 -30)"}},
		{name: "DeviceN with a type 4 function",
			file: interpFile{content: "/CS0 cs 0.25 0.5 scn 0 0 10 10 re f",
				resources: "/ColorSpace<</CS0[/DeviceN[/A/B]/DeviceGray 5 0 R]>>",
				objs:      []string{fnStream("/FunctionType 4/Domain[0 1 0 1]/Range[0 1]", "{ add 2 div }")}},
			want: []string{"fill=gray(0.375)"}},
		{name: "default RGB space replaces a device space",
			file: interpFile{content: "1 0 0 rg 0 0 10 10 re f", resources: "/ColorSpace<</DefaultRGB[/CalRGB<</WhitePoint[1 1 1]>>]>>"},
			want: []string{"fill=calrgb(1 0 0)"}},
		{name: "missing space leaves the colour alone",
			file: interpFile{content: "/Nope cs 0 0 10 10 re f"},
			want: []string{"fill nonzero"}},
	} {
		c.check(t)
	}
}
