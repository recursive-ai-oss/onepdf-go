package onepdf

import (
	"fmt"
	"testing"
)

// pageopsOCPDF builds a one-page file whose content draws under groups A (object 5) and B (object 6);
// config is the body of the default configuration, catalogExtra of the catalog. The cross-reference table
// is left out: the reader rebuilds it.
func pageopsOCPDF(config string) []byte {
	return []byte(fmt.Sprintf("%%PDF-1.7\n"+
		"1 0 obj\n<</Type/Catalog/Pages 2 0 R/OCProperties<</OCGs[5 0 R 6 0 R]/D<<%s>>>>>>\nendobj\n"+
		"2 0 obj\n<</Type/Pages/Kids[3 0 R]/Count 1>>\nendobj\n"+
		"3 0 obj\n<</Type/Page/Parent 2 0 R/MediaBox[0 0 100 100]/Contents 4 0 R/Resources<</Properties<</A 5 0 R/B 6 0 R>>>>>>\nendobj\n"+
		"4 0 obj\n<</Length 53>>\nstream\n/OC /A BDC 0 0 10 10 re f EMC /OC /B BDC 20 0 10 10 re f EMC\nendstream\nendobj\n"+
		"5 0 obj\n<</Type/OCG/Name(Layer A)>>\nendobj\n6 0 obj\n<</Type/OCG/Name(Layer B)>>\nendobj\n"+
		"trailer\n<</Root 1 0 R/Size 7>>\n%%%%EOF\n", config))
}

// pageopsOCState reads the groups of the document: name -> visible by default, and how often each is listed.
func pageopsOCState(t *testing.T, d *Document) (map[string]bool, map[string]int) {
	t.Helper()
	props := d.Catalog().Dict("OCProperties")
	if props == nil {
		t.Fatal("no /OCProperties")
	}
	cfg := props.Dict("D")
	base := true
	if bs, _ := cfg.Name("BaseState"); bs == "OFF" {
		base = false
	}
	list := func(key string) map[int]bool {
		m := map[int]bool{}
		pageopsRefNumbers(cfg.Array(key), m)
		return m
	}
	on, off := list("ON"), list("OFF")
	vis, count := map[string]bool{}, map[string]int{}
	arr := props.Array("OCGs")
	for i := 0; i < arr.Len(); i++ {
		r := arr.Raw(i).(Ref)
		g, err := d.Object(r.Number)
		if err != nil {
			t.Fatal(err)
		}
		nm, _ := g.(*Dict).Text("Name")
		name := string(nm)
		v := base
		if off[r.Number] {
			v = false
		} else if on[r.Number] {
			v = true
		}
		vis[name], count[name] = v, count[name]+1
	}
	return vis, count
}

func TestPageopsImportOptionalContent(t *testing.T) {
	cases := []struct {
		name, srcCfg string
		dst          []byte
		want         map[string]bool
	}{
		{"off list", "/OFF[6 0 R]", pageopsRichPDF(1), map[string]bool{"Layer A": true, "Layer B": false}},
		{"base state off with on list", "/BaseState/OFF/ON[5 0 R]", pageopsRichPDF(1), map[string]bool{"Layer A": true, "Layer B": false}},
		{"target base state off", "/OFF[6 0 R]", pageopsOCPDF("/BaseState/OFF"), map[string]bool{"Layer A": true, "Layer B": false}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			src := pageopsOpen(t, pageopsOCPDF(c.srcCfg))
			dst := pageopsOpen(t, c.dst)
			if err := dst.ImportPages(src, nil); err != nil {
				t.Fatal(err)
			}
			vis, count := pageopsOCState(t, pageopsOpen(t, pageopsSave(t, dst)))
			for name, want := range c.want {
				if got, ok := vis[name]; !ok || got != want {
					t.Errorf("%s: visible %v (listed %v), want %v", name, got, ok, want)
				}
				if count[name] > 2 {
					t.Errorf("%s listed %d times", name, count[name])
				}
			}
		})
	}
}

func TestPageopsImportOptionalContentKeepsTargetGroups(t *testing.T) {
	dst := pageopsOpen(t, pageopsOCPDF("/BaseState/OFF/ON[6 0 R]"))
	src := pageopsOpen(t, pageopsOCPDF("/OFF[6 0 R]"))
	if err := dst.ImportPages(src, nil); err != nil {
		t.Fatal(err)
	}
	vis, count := pageopsOCState(t, pageopsOpen(t, pageopsSave(t, dst)))
	if len(count) != 2 || count["Layer A"] != 2 || count["Layer B"] != 2 {
		t.Fatalf("groups: %v", count)
	}
	_ = vis
}

func TestPageopsSelfImportReusesGroups(t *testing.T) {
	d := pageopsOpen(t, pageopsOCPDF("/OFF[6 0 R]"))
	if err := d.ImportPages(d, nil); err != nil {
		t.Fatal(err)
	}
	vis, count := pageopsOCState(t, pageopsOpen(t, pageopsSave(t, d)))
	if count["Layer A"] != 1 || count["Layer B"] != 1 || !vis["Layer A"] || vis["Layer B"] {
		t.Fatalf("visible %v, listed %v", vis, count)
	}
}
