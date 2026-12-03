package displaylist_test

import (
	"testing"

	"recursiveai.org/go/onepdf/device"
	"recursiveai.org/go/onepdf/device/displaylist"
)

var fuzzSeeds = []string{
	header + gsLine(ident, "rgb(1 0 0)", "gray(0)") + "fill nonzero M 0 0 L 10 0 L 10 10 L 0 10 Z\n",
	header + "page box=0 0 200 200 name=CropBox rotate=0 unit=1 scale=1 size=200 200 base=[1 0 0 -1 0 200]\n  end-page\n",
	header + "pattern-def #1 /P1 tiling paint=1 tile=1 bbox=0 0 10 10 step=10 10 matrix=[1 0 0 -1 0 200]\nend-pattern-def\n" +
		"gs fill=pattern(#1 /P1) stroke=pattern(#1 /P1 rgb 1 0 0)\nfill evenodd M 0 0 C 1 2 3 4 5 6\n",
	header + "begin-softmask id=1 type=luminosity bbox=0 0 100 100 bc=[0.25] tr=<</A [1 2]>> trtable=none\nend-softmask\ngs sm=1\nstroke M 0 0\n",
	header + "text font=/F1 size=10 mode=0 tc=0 tw=0 th=1 rise=0 tm=[1 0 0 1 10 180] vert=1 adv=12 0 codes=4142 glyphs=[65@0,0,0.6:g1:u41:v1,2,3 66@6,0,0.7]\n",
	header + "image /A bytes=4 fnv=165f3cde10b36de3 data=decoded:2x1:icc3:128:00ff:0a4f9bdf134d3892:alpha=2x1:0a4f9bdf134d3892 dict=<</A 1>>\n",
	header + "shading type=3 cs=rgb fn=1 bbox=0 0 1 1 bg=(1 0 0) aa=1 coords=(0 0 1 2 2 3) domain=(0 1) extend=10 at-start=(1 0 0) at-mid=(0 1 0) at-end=(0 0 1)\n",
	header + "shading type=6 cs=gray fn=0 bbox=none bg=none aa=0 vertices=81 triangles=128 patches=1 div=8 truncated\n",
	header + "begin-group bbox=0 0 1 1 isolated=1 knockout=0 cs=/DeviceRGB\nbegin-mc /A#20B props=<</K [1 0 R]>>\nend-mc\nend-group\n",
	header + "begin-glyph font=/F1 code=65 name=/sq adv=0.6 u=41\nend-glyph\nbegin-annot /Stamp rect=0 0 1 1 flags=4 generated=1\nend-annot\ntext-clip\npop-clip\n",
}

// FuzzParseText: the parser never panics, and what it accepts it can write
// and read again to the same text, and replay with culling.
func FuzzParseText(f *testing.F) {
	for _, s := range fuzzSeeds {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		l, err := displaylist.ParseText(data)
		if err != nil {
			return
		}
		text := l.Text()
		if again := l.Text(); again != text {
			t.Fatal("writing is not deterministic")
		}
		l2, err := displaylist.ParseText([]byte(text))
		if err != nil {
			t.Fatalf("own output does not parse: %v\n%s", err, text)
		}
		if got := l2.Text(); got != text {
			t.Fatalf("round trip changed the text\n first:\n%s\nsecond:\n%s", text, got)
		}
		var d logger
		l.Replay(&d, &device.Rect{X1: 10, Y1: 10})
	})
}
