package redact_test

import (
	"bytes"
	"context"
	"errors"
	"testing"

	"recursiveai.org/go/onepdf"
	"recursiveai.org/go/onepdf/device"
	"recursiveai.org/go/onepdf/redact"
)

func editable(t *testing.T) *onepdf.Document {
	t.Helper()
	doc, err := onepdf.OpenBytes(secretPDF(), onepdf.WithEditing())
	if err != nil {
		t.Fatal(err)
	}
	return doc
}

var secret = device.Rect{X0: 59, Y0: 50, X1: 81, Y1: 75}

func TestArgumentErrorsPassThrough(t *testing.T) {
	doc := editable(t)
	for name, r := range map[string]redact.Region{
		"page":   {Page: 3, Rect: secret},
		"empty":  {Page: 0, Rect: device.Rect{X0: 5, Y0: 5, X1: 5, Y1: 9}},
		"colour": {Page: 0, Rect: secret, FillColor: []float64{1, 2}},
	} {
		if _, err := redact.Apply(doc, []redact.Region{r}); !errors.Is(err, onepdf.ErrArgument) {
			t.Errorf("%s: err = %v, want ErrArgument", name, err)
		}
	}
	if doc.IsRedacted() {
		t.Error("a refused call marked the document redacted")
	}
	ro, _ := onepdf.OpenBytes(secretPDF())
	if _, err := redact.Apply(ro, []redact.Region{{Page: 0, Rect: secret}}); !errors.Is(err, onepdf.ErrNotEditable) {
		t.Errorf("read-only document: err = %v, want ErrNotEditable", err)
	}
	if _, err := redact.Apply(nil, nil); !errors.Is(err, onepdf.ErrArgument) {
		t.Errorf("nil document: err = %v, want ErrArgument", err)
	}
}

func TestOptionsReachTheEngine(t *testing.T) {
	doc := editable(t)
	// FullyContainedOnly keeps the glyphs that stick out of the area: 59..81 only covers the middle two.
	res, err := redact.Apply(doc, []redact.Region{{Page: 0, Rect: secret, FillColor: []float64{1, 0, 0}, OverlayText: "X"}},
		redact.WithFullyContainedOnly(), redact.WithOverlay(redact.Overlay{Color: []float64{0}}),
		redact.WithMetadataTerms("x"), redact.WithRemoveJavaScript(), redact.WithRemoveThumbnails(),
		redact.WithRemoveEmbeddedFiles(), redact.WithKeepAnnotations(), redact.WithClipOut(), redact.WithDecoders(nil), nil)
	if err != nil {
		t.Fatal(err)
	}
	if res.GlyphsRemoved != 2 {
		t.Errorf("GlyphsRemoved = %d, want 2 with WithFullyContainedOnly", res.GlyphsRemoved)
	}
	var out bytes.Buffer
	if err := doc.Save(&out); err != nil {
		t.Fatal(err)
	}
	if err := doc.SaveIncremental(&out); !errors.Is(err, onepdf.ErrNotEditable) {
		t.Errorf("SaveIncremental after redaction: %v", err)
	}
}

func TestContextCancelChangesNothing(t *testing.T) {
	doc := editable(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := redact.ApplyContext(ctx, doc, []redact.Region{{Page: 0, Rect: secret}}); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	if _, err := redact.ApplyAnnotationsContext(ctx, doc); err != nil && !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v", err)
	}
	if doc.IsRedacted() {
		t.Error("a cancelled call changed the document")
	}
}

func TestReasonStrings(t *testing.T) {
	for r, want := range map[redact.Reason]string{redact.PageUnreadable: "PageUnreadable", redact.MetadataUnreadable: "MetadataUnreadable", 0: "Unknown"} {
		if r.String() != want {
			t.Errorf("%d = %q, want %q", r, r.String(), want)
		}
	}
}
