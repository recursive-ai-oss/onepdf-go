package displaylist_test

import (
	"fmt"
	"os"

	"recursiveai.org/go/onepdf/device"
	"recursiveai.org/go/onepdf/device/displaylist"
)

// pathCounter counts filled paths.
type pathCounter struct {
	device.Base
	n int
}

func (c *pathCounter) FillPath(*device.Path, device.FillRule, *device.State) { c.n++ }

// Record a page once, then replay one tile of it: only the paths that touch
// the clip box are delivered.
func ExampleList_Replay() {
	rec := displaylist.NewRecorder()
	st := device.NewState()
	for i := 0; i < 4; i++ { // four squares in a row, 100 apart
		var p device.Path
		p.Rect(float64(i*100), 0, 50, 50)
		rec.FillPath(&p, device.NonZero, &st)
	}
	list := rec.List()

	var all, tile pathCounter
	list.Replay(&all, nil)
	list.Replay(&tile, &device.Rect{X0: 90, Y0: 0, X1: 260, Y1: 60}) // covers squares 1 and 2
	fmt.Println("whole page:", all.n, "tile:", tile.n)
	// Output: whole page: 4 tile: 2
}

// The text form is what implementations compare. Numbers have four decimals
// at most.
func ExampleList_WriteText() {
	rec := displaylist.NewRecorder()
	st := device.NewState()
	st.Fill = device.RGBColor(1, 0.5, 0)
	var p device.Path
	p.Rect(10, 20, 30.123456, 40)
	rec.FillPath(&p, device.NonZero, &st)
	if err := rec.List().WriteText(os.Stdout); err != nil {
		fmt.Println(err)
	}
	// Output:
	// onepdf-display-list 6
	// gs ctm=[1 0 0 1 0 0] fill=rgb(1 0.5 0) stroke=gray(0) lw=1 cap=0 join=0 miter=10 dash=[] phase=0 flat=1 ri=RelativeColorimetric fa=1 sa=1 bm=Normal sm=0 ais=0 op=000
	// fill nonzero M 10 20 L 40.1235 20 L 40.1235 60 L 10 60 Z
}

func ExampleParseText() {
	text := "onepdf-display-list 6\n" +
		"gs ctm=[1 0 0 1 0 0] fill=gray(0.5) stroke=gray(0) lw=1 cap=0 join=0 miter=10 dash=[] phase=0 flat=1 ri=RelativeColorimetric fa=1 sa=1 bm=Normal sm=0 ais=0 op=000\n" +
		"stroke M 0 0 L 5 5\n"
	list, err := displaylist.ParseText([]byte(text))
	if err != nil {
		fmt.Println(err)
		return
	}
	for it := range list.Items() {
		fmt.Println(it.Kind, it.Bounds.X1 > 5)
	}
	_, err = displaylist.ParseText([]byte("onepdf-display-list 99\n"))
	fmt.Println(err)
	// Output:
	// stroke true
	// displaylist: line 1: format version 99 is not supported (this reader reads 6)
}
