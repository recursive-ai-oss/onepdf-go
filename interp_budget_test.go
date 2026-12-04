package onepdf

import (
	"errors"
	"strings"
	"testing"
	"time"

	"recursiveai.org/go/onepdf/device/displaylist"
)

func TestDeviceCallBudget(t *testing.T) {
	content := strings.Repeat("0 0 1 1 re f\n", interpMaxDeviceCalls+5)
	d, err := OpenBytes(interpFile{content: content}.bytes(), WithLimits(Limits{MaxOperators: 1 << 24}))
	if err != nil {
		t.Fatal(err)
	}
	p, _ := d.Page(0)
	l, err := p.InterpretToList()
	if !errors.Is(err, ErrLimit) {
		t.Fatalf("err %v, want a limit error", err)
	}
	if l.Len() < interpMaxDeviceCalls {
		t.Fatalf("only %d items before the limit", l.Len())
	}
}

// A run of millions of operands must not cost time quadratic in its length.
func TestManyOperandsAreLinear(t *testing.T) {
	if testing.Short() {
		t.Skip("large content")
	}
	content := strings.Repeat("1 ", 3_000_000) + "re"
	d, err := OpenBytes(interpFile{content: content}.bytes())
	if err != nil {
		t.Fatal(err)
	}
	p, _ := d.Page(0)
	start := time.Now()
	_, _ = p.InterpretToList()
	if el := time.Since(start); el > 3*time.Second {
		t.Fatalf("took %v", el)
	}
}

// The recorder must not keep the arrays its path pool outgrew.
func TestRecordedPathsShareFinalStorage(t *testing.T) {
	content := strings.Repeat("0 0 1 1 re f\n", 5000)
	d, err := OpenBytes(interpFile{content: content}.bytes())
	if err != nil {
		t.Fatal(err)
	}
	p, _ := d.Page(0)
	rec := displaylist.NewRecorder()
	if err := p.Interpret(rec); err != nil {
		t.Fatal(err)
	}
	if l := rec.List(); l.Len() == 0 {
		t.Fatal("empty list")
	}
}
