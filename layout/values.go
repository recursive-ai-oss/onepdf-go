package layout

import (
	"fmt"
	"math/big"
	"strconv"
	"strings"
)

// Amount is an exact decimal amount, the kind money is added in. The zero
// value is 0. Amounts keep at most 28 decimal places and stay within
// ±79228162514264337593543950335, the range of a 96-bit decimal; a sum beyond
// it is an error, never a rounded value.
type Amount struct {
	r     *big.Rat
	scale int
}

var amountMax, _ = new(big.Rat).SetString("79228162514264337593543950335")

// ParseAmount reads a decimal number such as "-12.50" or "1e3".
func ParseAmount(s string) (Amount, error) {
	s = strings.TrimSpace(s)
	r, ok := new(big.Rat).SetString(s)
	if !ok || strings.ContainsAny(s, "/") {
		return Amount{}, fmt.Errorf("%w: %q is not a decimal number", ErrInvalid, s)
	}
	scale := 0
	mant := s
	exp := 0
	if i := strings.IndexAny(mant, "eE"); i >= 0 {
		exp, _ = strconv.Atoi(mant[i+1:])
		mant = mant[:i]
	}
	if i := strings.IndexByte(mant, '.'); i >= 0 {
		scale = len(mant) - i - 1
	}
	scale = max(scale-exp, 0)
	if scale > 28 {
		scale = 28
		// Round half away from zero at the 28th place.
		p := new(big.Rat).SetInt(new(big.Int).Exp(big.NewInt(10), big.NewInt(28), nil))
		x := new(big.Rat).Mul(r, p)
		n := new(big.Int).Quo(new(big.Int).Add(new(big.Int).Mul(x.Num(), big.NewInt(2)), new(big.Int).Mul(big.NewInt(int64(x.Sign())), x.Denom())),
			new(big.Int).Mul(x.Denom(), big.NewInt(2)))
		r = new(big.Rat).SetFrac(n, p.Num())
	}
	if new(big.Rat).Abs(r).Cmp(amountMax) > 0 {
		return Amount{}, fmt.Errorf("%w: %q is beyond the decimal range", ErrLimit, s)
	}
	return Amount{r: r, scale: scale}, nil
}

// AmountFromFloat converts f through its shortest text that reads back as f,
// so 0.1 is the decimal 0.1 and sums of tenths are exact. NaN and infinities
// are an error.
func AmountFromFloat(f float64) (Amount, error) {
	if f != f || f > 1e300 || f < -1e300 {
		return Amount{}, fmt.Errorf("%w: amount %v is not finite", ErrInvalid, f)
	}
	return ParseAmount(strconv.FormatFloat(f, 'f', -1, 64))
}

func (d Amount) rat() *big.Rat {
	if d.r == nil {
		return new(big.Rat)
	}
	return d.r
}

// Add returns d + o, or an error wrapping [ErrLimit] when the sum is beyond
// the decimal range.
func (d Amount) Add(o Amount) (Amount, error) {
	s := new(big.Rat).Add(d.rat(), o.rat())
	if new(big.Rat).Abs(s).Cmp(amountMax) > 0 {
		return Amount{}, fmt.Errorf("%w: a sum is beyond the decimal range", ErrLimit)
	}
	return Amount{r: s, scale: max(d.scale, o.scale)}, nil
}

// Sign is -1, 0 or 1.
func (d Amount) Sign() int { return d.rat().Sign() }

// Float64 is the nearest float64.
func (d Amount) Float64() float64 {
	f, _ := d.rat().Float64()
	return f
}

// Fixed writes d with exactly places decimals, rounding half away from zero.
func (d Amount) Fixed(places int) string {
	places = max(places, 0)
	s := d.rat().FloatString(places)
	if strings.Trim(s, "-0.") == "" {
		s = strings.TrimPrefix(s, "-") // no negative zero
	}
	return s
}

// String writes d with as many decimals as its operands had: 0.1 + 0.2 is
// "0.3".
func (d Amount) String() string { return d.Fixed(d.scale) }

// PageValues is what a [DynamicText] can show about the page it is on: the
// page's own numbers and the sums and markers its content recorded with
// [Accumulate] and [Marker]. Content contributes while it is placed, so
// a row that a keep rule or a page break moves to the next page takes its
// amount and marker with it.
type PageValues struct {
	// PageInfo has the page's index, section, number and label.
	PageInfo
	pg *pageData
}

// pageData is what the content of one page recorded, with the running state
// before it.
type pageData struct {
	sum, before         map[string]Amount
	first, last         map[string]string
	current, entering   map[string]string
	hasFirst, hasLast   map[string]bool
	hasCur, hasEntering map[string]bool
}

// Sum is the amount recorded in account on this page.
func (v PageValues) Sum(account string) Amount {
	if v.pg == nil {
		return Amount{}
	}
	return v.pg.sum[account]
}

// BroughtForward is the account's total up to the end of the previous page:
// zero on the first page. Totals run across sections.
func (v PageValues) BroughtForward(account string) Amount {
	if v.pg == nil {
		return Amount{}
	}
	return v.pg.before[account]
}

// Total is the account's total up to the end of this page, what a footer
// carries forward.
func (v PageValues) Total(account string) Amount {
	t, _ := v.BroughtForward(account).Add(v.Sum(account))
	return t
}

// First is the first marker text recorded under key on this page, in reading
// order, and whether there is one.
func (v PageValues) First(key string) (string, bool) {
	if v.pg == nil {
		return "", false
	}
	return v.pg.first[key], v.pg.hasFirst[key]
}

// Last is the last marker text recorded under key on this page.
func (v PageValues) Last(key string) (string, bool) {
	if v.pg == nil {
		return "", false
	}
	return v.pg.last[key], v.pg.hasLast[key]
}

// Current is the last marker text recorded under key at or before the end of
// this page.
func (v PageValues) Current(key string) (string, bool) {
	if v.pg == nil {
		return "", false
	}
	return v.pg.current[key], v.pg.hasCur[key]
}

// Entering is the marker text under key in force when the page starts: the
// last one on an earlier page.
func (v PageValues) Entering(key string) (string, bool) {
	if v.pg == nil {
		return "", false
	}
	return v.pg.entering[key], v.pg.hasEntering[key]
}

// valueEntry is an amount or marker a node carries.
type valueEntry struct {
	key    string
	text   string
	amount Amount
	marker bool
}

// Accumulate adds Amount to the named account on the page where Child
// starts. It draws nothing and takes the size of its child. An empty Account
// adds nothing. A child that splits over pages counts where it starts.
type Accumulate struct {
	Account string
	Amount  Amount
	Child   Element
}

// Layout implements [Element].
func (a Accumulate) Layout(ctx *Context, c Constraint) Result {
	r := ctx.Layout("Accumulate", -1, a.Child, c)
	if r.Status == NoFit || r.skip || a.Account == "" {
		return r
	}
	r.Node = &Node{W: r.W, H: r.H, Children: nodeList(r.Node), Name: "Accumulate", values: []valueEntry{{key: a.Account, amount: a.Amount}}}
	return r
}

// MinMax implements [MinMaxer].
func (a Accumulate) MinMax(ctx *Context) (float64, float64) {
	return ctx.minMax("Accumulate", -1, a.Child)
}
func (a Accumulate) keepWithNext() bool { return isKeepWithNext(a.Child) }

// Marker records Text under Key on the page where Child starts, for
// [PageValues.First], Last, Current and Entering. It draws nothing and takes
// the size of its child. An empty Key records nothing.
type Marker struct {
	Key, Text string
	Child     Element
}

// Layout implements [Element].
func (m Marker) Layout(ctx *Context, c Constraint) Result {
	r := ctx.Layout("Marker", -1, m.Child, c)
	if r.Status == NoFit || r.skip || m.Key == "" {
		return r
	}
	r.Node = &Node{W: r.W, H: r.H, Children: nodeList(r.Node), Name: "Marker", values: []valueEntry{{key: m.Key, text: m.Text, marker: true}}}
	return r
}

// MinMax implements [MinMaxer].
func (m Marker) MinMax(ctx *Context) (float64, float64) { return ctx.minMax("Marker", -1, m.Child) }
func (m Marker) keepWithNext() bool                     { return isKeepWithNext(m.Child) }

// pageState is the running state across pages.
type pageState struct {
	totals  map[string]Amount
	markers map[string]string
}

// collect reads the amounts and markers of a placed page body, in reading
// order, and moves the running state to the end of the page.
func (s *pageState) collect(body *Node) (*pageData, error) {
	pd := &pageData{sum: map[string]Amount{}, before: map[string]Amount{}, first: map[string]string{}, last: map[string]string{},
		current: map[string]string{}, entering: map[string]string{}, hasFirst: map[string]bool{}, hasLast: map[string]bool{},
		hasCur: map[string]bool{}, hasEntering: map[string]bool{}}
	if s.totals == nil {
		s.totals, s.markers = map[string]Amount{}, map[string]string{}
	}
	for k, v := range s.totals {
		pd.before[k] = v
	}
	for k, v := range s.markers {
		pd.entering[k], pd.hasEntering[k] = v, true
		pd.current[k], pd.hasCur[k] = v, true
	}
	var firstErr error
	var stack []*Node
	if body != nil {
		stack = append(stack, body)
	}
	for len(stack) > 0 {
		n := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		for _, e := range n.values {
			if e.marker {
				if !pd.hasFirst[e.key] {
					pd.first[e.key], pd.hasFirst[e.key] = e.text, true
				}
				pd.last[e.key], pd.hasLast[e.key] = e.text, true
				pd.current[e.key], pd.hasCur[e.key] = e.text, true
				continue
			}
			t, err := pd.sum[e.key].Add(e.amount)
			if err != nil && firstErr == nil {
				firstErr = fmt.Errorf("%w: the sum of account %q is beyond the range of a decimal", ErrInvalid, e.key)
			}
			if err == nil {
				pd.sum[e.key] = t
			}
		}
		for i := len(n.Children) - 1; i >= 0; i-- {
			stack = append(stack, n.Children[i])
		}
	}
	for k, v := range pd.sum {
		t, err := pd.before[k].Add(v)
		if err != nil && firstErr == nil {
			firstErr = fmt.Errorf("%w: the total of account %q is beyond the range of a decimal", ErrInvalid, k)
		}
		s.totals[k] = t
	}
	for k, v := range pd.current {
		s.markers[k] = v
	}
	return pd, firstErr
}
