package onepdf

import (
	"bytes"
	"errors"
	"math"
	"testing"
	"time"
)

func markupPage(t *testing.T) (*Document, *Page) {
	t.Helper()
	d := redOpen(t, redTestFile(redTextContent).bytes())
	p, err := d.Page(0)
	if err != nil {
		t.Fatal(err)
	}
	return d, p
}

func TestAddMarkupKinds(t *testing.T) {
	q := QuadFromRect(NewRect(10, 78, 52, 90))
	for _, k := range []MarkupKind{MarkupHighlight, MarkupStrikeOut, MarkupUnderline, MarkupSquiggly} {
		d, p := markupPage(t)
		a, err := p.AddMarkup(k, []Quad{q}, WithMarkupColor(1, 1, 0), WithMarkupContents("note"), WithMarkupTitle("me"))
		if err != nil {
			t.Fatalf("%v: %v", k, err)
		}
		if a.Subtype != k.String() || a.Contents != "note" || len(a.QuadPoints) != 8 {
			t.Errorf("%v: %+v", k, a)
		}
		_, out := redSave(t, d)
		p2, _ := out.Page(0)
		anns := p2.Annotations()
		if len(anns) != 1 || anns[0].Subtype != k.String() || !anns[0].HasAppearance() || anns[0].AppearanceStream(AppearanceNormal) == nil {
			t.Errorf("%v: reread %d annotations", k, len(anns))
		}
	}
	d, p := markupPage(t)
	a, err := p.AddMarkup(MarkupCaret, nil, WithMarkupRect(NewRect(20, 20, 30, 30)), WithMarkupCaretSymbol(true))
	if err != nil || a.Subtype != "Caret" || !nameIs(a.Dict, "Sy", "P") {
		t.Fatalf("caret: %v %+v", err, a)
	}
	_, out := redSave(t, d)
	p2, _ := out.Page(0)
	if a := p2.Annotations(); len(a) != 1 || !a[0].HasAppearance() {
		t.Error("caret not reread")
	}
}

func TestAddMarkupErrors(t *testing.T) {
	q := QuadFromRect(NewRect(10, 78, 52, 90))
	nan := q
	nan[3] = math.NaN()
	cases := []struct {
		name  string
		kind  MarkupKind
		quads []Quad
		opts  []MarkupOption
	}{
		{"no quads", MarkupHighlight, nil, nil},
		{"caret with quads", MarkupCaret, []Quad{q}, []MarkupOption{WithMarkupRect(NewRect(1, 1, 5, 5))}},
		{"caret without rect", MarkupCaret, nil, nil},
		{"NaN", MarkupUnderline, []Quad{nan}, nil},
		{"huge", MarkupUnderline, []Quad{{1e9, 0, 0, 0, 0, 0, 0, 0}}, nil},
		{"two colour components", MarkupHighlight, []Quad{q}, []MarkupOption{WithMarkupColor(1, 0)}},
		{"colour out of range", MarkupHighlight, []Quad{q}, []MarkupOption{WithMarkupColor(2, 0, 0)}},
		{"opacity zero", MarkupHighlight, []Quad{q}, []MarkupOption{WithMarkupOpacity(0)}},
		{"opacity above one", MarkupHighlight, []Quad{q}, []MarkupOption{WithMarkupOpacity(1.5)}},
		{"empty popup", MarkupHighlight, []Quad{q}, []MarkupOption{WithMarkupPopup(NewRect(5, 5, 5, 5), true)}},
		{"unknown kind", MarkupKind(99), []Quad{q}, nil},
	}
	for _, c := range cases {
		d, p := markupPage(t)
		before := len(p.Annotations())
		if _, err := p.AddMarkup(c.kind, c.quads, c.opts...); !errors.Is(err, ErrArgument) {
			t.Errorf("%s: %v", c.name, err)
		}
		if len(p.Annotations()) != before {
			t.Errorf("%s: an annotation was added", c.name)
		}
		_ = d
	}
	// A document opened read-only refuses.
	ro, err := OpenBytes(redTestFile(redTextContent).bytes())
	if err != nil {
		t.Fatal(err)
	}
	p, _ := ro.Page(0)
	if _, err := p.AddMarkup(MarkupHighlight, []Quad{q}); !errors.Is(err, ErrNotEditable) {
		t.Errorf("read-only: %v", err)
	}
}

func TestAddMarkupNumberingAndPopup(t *testing.T) {
	d, p := markupPage(t)
	q := QuadFromRect(NewRect(10, 78, 52, 90))
	first, err := p.AddMarkup(MarkupHighlight, []Quad{q})
	if err != nil {
		t.Fatal(err)
	}
	second, err := p.AddMarkup(MarkupUnderline, []Quad{q}, WithMarkupPopup(NewRect(60, 60, 95, 95), true))
	if err != nil {
		t.Fatal(err)
	}
	if second.Popup == nil || !nameIs(second.Popup, "Subtype", "Popup") {
		t.Fatalf("no popup: %+v", second.Popup)
	}
	if !second.Popup.Bool("Open", false) {
		t.Error("popup not open")
	}
	if first.Popup != nil {
		t.Error("first has a popup")
	}
	// Object numbers follow call order: annotation, appearance, then the popup.
	r1, r2 := first.Dict.Ref(), second.Dict.Ref()
	if r1.IsZero() || r2.IsZero() || r2.Number <= r1.Number+1 {
		t.Errorf("numbers %v %v", r1, r2)
	}
	if pr := second.Popup.Ref(); pr.Number <= r2.Number {
		t.Errorf("popup %v before annotation %v", pr, r2)
	}
	_, out := redSave(t, d)
	p2, _ := out.Page(0)
	if n := len(p2.Annotations()); n != 3 {
		t.Errorf("%d annotations, want 3 (two markups and a popup)", n)
	}
}

func TestAddMarkupIsDeterministic(t *testing.T) {
	q := QuadFromRect(NewRect(10, 78, 52, 90))
	var first []byte
	for i := 0; i < 3; i++ {
		d, p := markupPage(t)
		if _, err := p.AddMarkup(MarkupSquiggly, []Quad{q}, WithMarkupModified(time.Date(2024, 1, 2, 3, 4, 5, 0, time.UTC)), WithMarkupPopup(NewRect(60, 60, 95, 95), false)); err != nil {
			t.Fatal(err)
		}
		raw, _ := redSave(t, d)
		if first == nil {
			first = raw
		} else if !bytes.Equal(first, raw) {
			t.Fatal("two runs gave different bytes")
		}
	}
}

// An incremental save appends: the original bytes stay as they were, so earlier signatures stay valid.
func TestAddMarkupIncrementalKeepsPrefix(t *testing.T) {
	data := redTestFile(redTextContent).bytes()
	d := redOpen(t, data)
	p, _ := d.Page(0)
	if _, err := p.AddMarkup(MarkupHighlight, []Quad{QuadFromRect(NewRect(10, 78, 52, 90))}, WithMarkupContents("x")); err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	if err := d.SaveIncremental(&buf, WithDocumentID([]byte("0123456789abcdef"))); err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(buf.Bytes(), data) || buf.Len() <= len(data) {
		t.Fatal("the update does not extend the original bytes")
	}
	out, err := OpenBytes(buf.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	p2, _ := out.Page(0)
	if a := p2.Annotations(); len(a) != 1 || a[0].Contents != "x" {
		t.Errorf("reread %+v", a)
	}
}

func nameIs(d *Dict, key, want string) bool {
	n, ok := d.Name(key)
	return ok && string(n) == want
}
