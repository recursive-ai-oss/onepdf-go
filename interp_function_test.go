package onepdf

import (
	"math"
	"strings"
	"testing"
)

// evalFunction builds a document whose object 5 is the function (a stream
// when data is given), evaluates it at the inputs and returns the outputs.
func evalFunction(t *testing.T, body, data string, opts []Option, in ...float64) []float64 {
	t.Helper()
	f := interpFile{objs: []string{"<<" + body + ">>"}}
	if data != "" {
		f.objs = []string{"stream:" + body + "\n" + data}
	}
	d, err := OpenBytes(f.bytes(), opts...)
	if err != nil {
		t.Fatal(err)
	}
	fn := d.parseFunction(d.Resolve(Ref{Number: 5}), 0)
	if fn == nil {
		t.Fatalf("function %q did not parse", body)
	}
	var iv [8]float64
	copy(iv[:], in)
	var out [funcMaxOut]float64
	fn.eval(&iv, &out)
	return append([]float64(nil), out[:fn.numOut()]...)
}

func near(a, b []float64) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if math.Abs(a[i]-b[i]) > 1e-9 {
			return false
		}
	}
	return true
}

func TestFunctions(t *testing.T) {
	cases := []struct {
		name       string
		body, data string
		in, want   []float64
	}{
		{"type 0 interpolates between samples", "/FunctionType 0/Domain[0 1]/Range[0 1]/Size[2]/BitsPerSample 8", "\x00\xff", []float64{0.5}, []float64{0.5}},
		{"type 0 clips its input to the domain", "/FunctionType 0/Domain[0 1]/Range[0 1]/Size[2]/BitsPerSample 8", "\x00\xff", []float64{7}, []float64{1}},
		{"type 2 exponent", "/FunctionType 2/Domain[0 1]/C0[0]/C1[1]/N 2", "", []float64{0.5}, []float64{0.25}},
		{"type 3 picks the sub-function by bound", "/FunctionType 3/Domain[0 1]/Bounds[0.5]/Encode[0 1 0 1]/Functions[<</FunctionType 2/Domain[0 1]/C0[0]/C1[1]/N 1>> <</FunctionType 2/Domain[0 1]/C0[10]/C1[20]/N 1>>]", "", []float64{0.75}, []float64{15}},
		{"type 4 arithmetic and stack operators", "/FunctionType 4/Domain[0 1]/Range[0 10]", "{ dup 4 mul exch 2 add exch pop }", []float64{0.5}, []float64{2.5}},
		{"type 4 branches", "/FunctionType 4/Domain[0 1]/Range[0 10]", "{ 0.5 gt { 3 } { 7 } ifelse }", []float64{0.2}, []float64{7}},
		{"type 4 clips its result to the range", "/FunctionType 4/Domain[0 1]/Range[0 1]", "{ 100 mul }", []float64{0.5}, []float64{1}},
		{"type 4 stack overflow gives zero", "/FunctionType 4/Domain[0 1]/Range[0 1]", "{ " + strings.Repeat("1 ", 101) + "}", []float64{0.5}, []float64{0}},
	}
	for _, c := range cases {
		got := evalFunction(t, c.body, c.data, nil, c.in...)
		if !near(got, c.want) {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
}

func TestFunctionType4Budget(t *testing.T) {
	body, prog := "/FunctionType 4/Domain[0 1]/Range[0 100]", "{ pop 1 2 add 3 add 4 add 5 add 6 add }"
	if got := evalFunction(t, body, prog, nil, 0.5); !near(got, []float64{21}) {
		t.Fatalf("unbudgeted result %v, want 21", got)
	}
	got := evalFunction(t, body, prog, []Option{WithLimits(Limits{MaxFunctionOps: 5})}, 0.5)
	if !near(got, []float64{0}) {
		t.Errorf("a program over the operation budget must not produce its result, got %v", got)
	}
}

func TestFunctionBadObjects(t *testing.T) {
	for _, body := range []string{
		"<</FunctionType 2/Domain[0]/N 1>>",
		"<</FunctionType 9/Domain[0 1]>>",
		"<</FunctionType 3/Domain[0 1]/Bounds[]/Encode[0 1]/Functions[]>>",
		"42",
	} {
		d, err := OpenBytes(interpFile{objs: []string{body}}.bytes())
		if err != nil {
			t.Fatal(err)
		}
		if fn := d.parseFunction(d.Resolve(Ref{Number: 5}), 0); fn != nil {
			t.Errorf("%s parsed as a function", body)
		}
	}
}

func TestFunctionStitchingDepthIsBounded(t *testing.T) {
	// Function 5 stitches function 5: it must be refused, not followed.
	d, err := OpenBytes(interpFile{objs: []string{"<</FunctionType 3/Domain[0 1]/Bounds[]/Encode[0 1]/Functions[5 0 R]>>"}}.bytes())
	if err != nil {
		t.Fatal(err)
	}
	if fn := d.parseFunction(d.Resolve(Ref{Number: 5}), 0); fn != nil {
		t.Error("a self-referencing stitching function parsed")
	}
}
