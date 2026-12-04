package onepdf

import (
	"strings"
	"testing"
)

// A dash pattern that is already current is not written again, and one that differs is, also after
// a Restore brings the earlier pattern back.
func TestContentDashIsNotRepeated(t *testing.T) {
	d := newCreateDoc(t, 1)
	pc, _ := d.BeginContent(0, PlaceOver)
	pc.SetDash(nil, 0)
	pc.SetDash(nil, 0)
	pc.Save()
	pc.SetDash([]float64{3, 3}, 0)
	pc.SetDash([]float64{3, 3}, 0)
	pc.Restore()
	pc.SetDash(nil, 0)
	pc.SetDash([]float64{2}, 1)
	pc.SetDash(nil, 0)
	if err := pc.Commit(); err != nil {
		t.Fatal(err)
	}
	pg, _ := d.Page(0)
	data, _ := pg.Contents()[0].Decode()
	got := strings.Join(strings.Fields(string(data)), " ")
	want := "[] 0 d q [3 3] 0 d [3 3] 0 d Q [2] 1 d [] 0 d"
	if !strings.Contains(got, want) {
		t.Fatalf("content %q does not contain %q", got, want)
	}
}
