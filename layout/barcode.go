package layout

import (
	"errors"
	"fmt"
	"strings"
)

// Symbology is a barcode type.
type Symbology uint8

// Symbologies.
const (
	// QRCode is the two-dimensional QR Code (ISO/IEC 18004), versions 1 to 40
	// in numeric, alphanumeric or byte mode, chosen from the value.
	QRCode Symbology = iota
	// Code128 encodes ASCII 0 to 127 (ISO/IEC 15417), switching between its
	// code sets to keep the symbol short.
	Code128
	// GS1128 is Code 128 for GS1 application identifiers: the value is
	// written "(01)09501101530003(17)140704" and FNC1 separators are added
	// after variable-length fields.
	GS1128
	// EAN13 takes 12 digits (the check digit is added) or 13 (it is
	// checked).
	EAN13
	// EAN8 takes 7 or 8 digits.
	EAN8
	// UPCA takes 11 or 12 digits.
	UPCA
	// Code39 encodes digits, upper-case letters and "-. $/+%"; the start
	// and stop characters are added.
	Code39
)

// QRLevel is the error-correction level of a QR Code.
type QRLevel uint8

// Error-correction levels; the zero value is M.
const (
	QRMedium QRLevel = iota
	QRLow
	QRQuartile
	QRHigh
)

// Symbol is an encoded barcode: Rows of modules for a two-dimensional
// symbol, or Bars (one row) for a linear one, true for a dark module. The
// quiet zone is not included.
type Symbol struct {
	Symbology Symbology
	// Modules holds the rows of modules, top first; a linear symbol has
	// one row.
	Modules [][]bool
	// Text is the human-readable text of a linear symbol (the digits with
	// their check digit for EAN and UPC, the value for the others).
	Text string
}

// Width is the number of modules per row.
func (s *Symbol) Width() int {
	if len(s.Modules) == 0 {
		return 0
	}
	return len(s.Modules[0])
}

// ErrBarcode is wrapped by the errors of [EncodeBarcode]; they also wrap
// [ErrInvalid].
var ErrBarcode = errors.New("layout: cannot encode barcode")

func barcodeErr(format string, args ...any) error {
	return fmt.Errorf("%w: %w: %s", ErrInvalid, ErrBarcode, fmt.Sprintf(format, args...))
}

// maxBarcodeValue bounds the length of a value so hostile input cannot
// ask for a huge symbol.
const maxBarcodeValue = 8192

// EncodeBarcode encodes value as a symbol of the given type. level is used
// by QRCode only. The error wraps [ErrBarcode] and [ErrInvalid].
func EncodeBarcode(sym Symbology, value string, level QRLevel) (*Symbol, error) {
	if len(value) > maxBarcodeValue {
		return nil, barcodeErr("value of %d bytes", len(value))
	}
	switch sym {
	case QRCode:
		return encodeQR(value, level)
	case Code128:
		return encode128(value, false)
	case GS1128:
		return encode128(value, true)
	case EAN13, UPCA:
		return encodeEAN(sym, value)
	case EAN8:
		return encodeEAN8(value)
	case Code39:
		return encode39(value, false)
	}
	return nil, barcodeErr("unknown symbology %d", sym)
}

func bitsToRow(s string) []bool {
	r := make([]bool, len(s))
	for i := range s {
		r[i] = s[i] == '1'
	}
	return r
}

// widthsToRow turns alternating bar and space widths into modules, starting
// with a bar.
func widthsToRow(widths string) []bool {
	var r []bool
	dark := true
	for i := 0; i < len(widths); i++ {
		for n := int(widths[i] - '0'); n > 0; n-- {
			r = append(r, dark)
		}
		dark = !dark
	}
	return r
}

// ---- Code 128 (ISO/IEC 15417 table 1) ----

var code128Widths = [...]string{
	"212222", "222122", "222221", "121223", "121322", "131222", "122213", "122312", "132212", "221213",
	"221312", "231212", "112232", "122132", "122231", "113222", "123122", "123221", "223211", "221132",
	"221231", "213212", "223112", "312131", "311222", "321122", "321221", "312212", "322112", "322211",
	"212123", "212321", "232121", "111323", "131123", "131321", "112313", "132113", "132311", "211313",
	"231113", "231311", "112133", "112331", "132131", "113123", "113321", "133121", "313121", "211331",
	"231131", "213113", "213311", "213131", "311123", "311321", "331121", "312113", "312311", "332111",
	"314111", "221411", "431111", "111224", "111422", "121124", "121421", "141122", "141221", "112214",
	"112412", "122114", "122411", "142112", "142211", "241211", "221114", "413111", "241112", "134111",
	"111242", "121142", "121241", "114212", "124112", "124211", "411212", "421112", "421211", "212141",
	"214121", "412121", "111143", "111341", "131141", "114113", "114311", "411113", "411311", "113141",
	"114131", "311141", "411131", "211412", "211214", "211232", "2331112",
}

const (
	c128CodeC  = 99
	c128CodeB  = 100
	c128CodeA  = 101
	c128FNC1   = 102
	c128Shift  = 98
	c128StartA = 103
	c128StartB = 104
	c128StartC = 105
	c128Stop   = 106
)

// gs1FixedLength lists the application identifiers whose data has a fixed
// length, by prefix; every other identifier is variable length and is
// followed by FNC1 unless it is last.
func gs1FixedLength(ai string) int {
	switch {
	case ai == "00":
		return 18
	case ai == "01" || ai == "02":
		return 14
	case len(ai) >= 2 && (ai[:2] == "11" || ai[:2] == "12" || ai[:2] == "13" || ai[:2] == "15" || ai[:2] == "16" || ai[:2] == "17"):
		return 6
	case ai[:2] == "20":
		return 2
	case len(ai) == 4 && ai[0] == '3' && ai[1] >= '1' && ai[1] <= '6':
		return 6
	case len(ai) == 3 && ai[:2] == "41" && ai[2] <= '9':
		return 13
	}
	return 0
}

func encode128(value string, gs1 bool) (*Symbol, error) {
	// Items are code-set characters; -1 stands for FNC1.
	var chars []int
	text := value
	if gs1 {
		var b strings.Builder
		s := value
		for len(s) > 0 {
			if s[0] != '(' {
				return nil, barcodeErr("GS1-128 value %q must be written (AI)data", value)
			}
			j := strings.IndexByte(s, ')')
			if j < 3 || j > 5 {
				return nil, barcodeErr("GS1-128 value %q has a bad application identifier", value)
			}
			ai := s[1:j]
			for i := 0; i < len(ai); i++ {
				if ai[i] < '0' || ai[i] > '9' {
					return nil, barcodeErr("GS1-128 application identifier %q", ai)
				}
			}
			s = s[j+1:]
			k := strings.IndexByte(s, '(')
			data := s
			if k >= 0 {
				data, s = s[:k], s[k:]
			} else {
				s = ""
			}
			if data == "" {
				return nil, barcodeErr("GS1-128 identifier %q has no data", ai)
			}
			fixed := gs1FixedLength(ai)
			if fixed > 0 && len(data) != fixed {
				return nil, barcodeErr("GS1-128 identifier %q needs %d characters", ai, fixed)
			}
			b.WriteString(ai)
			b.WriteString(data)
			for _, r := range ai + data {
				if r > 126 || r < 32 {
					return nil, barcodeErr("GS1-128 data must be printable ASCII")
				}
				chars = append(chars, int(r))
			}
			if fixed == 0 && s != "" {
				chars = append(chars, -1)
			}
		}
		text = value
	} else {
		for i := 0; i < len(value); i++ {
			if value[i] > 127 {
				return nil, barcodeErr("Code 128 encodes ASCII only")
			}
			chars = append(chars, int(value[i]))
		}
	}
	if len(chars) == 0 {
		return nil, barcodeErr("empty value")
	}
	codes := code128Optimal(chars, gs1)
	sum := codes[0]
	for k := 1; k < len(codes); k++ {
		sum += k * codes[k]
	}
	codes = append(codes, sum%103, c128Stop)
	var row []bool
	for _, c := range codes {
		row = append(row, widthsToRow(code128Widths[c])...)
	}
	return &Symbol{Symbology: Code128, Modules: [][]bool{row}, Text: strings.NewReplacer("(", "(", ")", ")").Replace(text)}, nil
}

// ---- EAN and UPC ----

var eanL = [10]string{"0001101", "0011001", "0010011", "0111101", "0100011", "0110001", "0101111", "0111011", "0110111", "0001011"}
var eanFirst = [10]string{"LLLLLL", "LLGLGG", "LLGGLG", "LLGGGL", "LGLLGG", "LGGLLG", "LGGGLL", "LGLGLG", "LGLGGL", "LGGLGL"}

func eanCode(d byte, set byte) string {
	l := eanL[d-'0']
	switch set {
	case 'R':
		b := []byte(l)
		for i := range b {
			b[i] ^= 1
		}
		return string(b)
	case 'G':
		b := []byte(l)
		for i := range b {
			b[i] ^= 1
		}
		for i, j := 0, len(b)-1; i < j; i, j = i+1, j-1 {
			b[i], b[j] = b[j], b[i]
		}
		return string(b)
	}
	return l
}

// gtinCheck returns the check digit of the digits d (without it), weights 3
// and 1 from the right.
func gtinCheck(d string) byte {
	sum := 0
	for i := 0; i < len(d); i++ {
		w := 1
		if (len(d)-i)%2 == 1 {
			w = 3
		}
		sum += int(d[i]-'0') * w
	}
	return byte('0' + (10-sum%10)%10)
}

func eanDigits(sym string, value string, bodyLen int) (string, error) {
	for i := 0; i < len(value); i++ {
		if value[i] < '0' || value[i] > '9' {
			return "", barcodeErr("%s takes digits only", sym)
		}
	}
	switch len(value) {
	case bodyLen:
		return value + string(gtinCheck(value)), nil
	case bodyLen + 1:
		if value[bodyLen] != gtinCheck(value[:bodyLen]) {
			return "", barcodeErr("%s check digit of %q is wrong", sym, value)
		}
		return value, nil
	}
	return "", barcodeErr("%s takes %d or %d digits, got %d", sym, bodyLen, bodyLen+1, len(value))
}

func encodeEAN(sym Symbology, value string) (*Symbol, error) {
	name, body := "EAN-13", 12
	if sym == UPCA {
		name, body = "UPC-A", 11
	}
	d, err := eanDigits(name, value, body)
	if err != nil {
		return nil, err
	}
	if sym == UPCA {
		d = "0" + d
	}
	var b strings.Builder
	b.WriteString("101")
	par := eanFirst[d[0]-'0']
	for i := 1; i <= 6; i++ {
		b.WriteString(eanCode(d[i], par[i-1]))
	}
	b.WriteString("01010")
	for i := 7; i <= 12; i++ {
		b.WriteString(eanCode(d[i], 'R'))
	}
	b.WriteString("101")
	text := d
	if sym == UPCA {
		text = d[1:]
	}
	return &Symbol{Symbology: sym, Modules: [][]bool{bitsToRow(b.String())}, Text: text}, nil
}

func encodeEAN8(value string) (*Symbol, error) {
	d, err := eanDigits("EAN-8", value, 7)
	if err != nil {
		return nil, err
	}
	var b strings.Builder
	b.WriteString("101")
	for i := 0; i < 4; i++ {
		b.WriteString(eanCode(d[i], 'L'))
	}
	b.WriteString("01010")
	for i := 4; i < 8; i++ {
		b.WriteString(eanCode(d[i], 'R'))
	}
	b.WriteString("101")
	return &Symbol{Symbology: EAN8, Modules: [][]bool{bitsToRow(b.String())}, Text: d}, nil
}

// ---- Code 39 ----

const code39Chars = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZ-. $/+%*"

// code39Pat lists, for each character of code39Chars, the nine elements bar,
// space, bar, ... as n (narrow) or w (wide).
var code39Pat = [...]string{
	"nnnwwnwnn", "wnnwnnnnw", "nnwwnnnnw", "wnwwnnnnn", "nnnwwnnnw", "wnnwwnnnn", "nnwwwnnnn", "nnnwnnwnw", "wnnwnnwnn", "nnwwnnwnn",
	"wnnnnwnnw", "nnwnnwnnw", "wnwnnwnnn", "nnnnwwnnw", "wnnnwwnnn", "nnwnwwnnn", "nnnnnwwnw", "wnnnnwwnn", "nnwnnwwnn", "nnnnwwwnn",
	"wnnnnnnww", "nnwnnnnww", "wnwnnnnwn", "nnnnwnnww", "wnnnwnnwn", "nnwnwnnwn", "nnnnnnwww", "wnnnnnwwn", "nnwnnnwwn", "nnnnwnwwn",
	"wwnnnnnnw", "nwwnnnnnw", "wwwnnnnnn", "nwnnwnnnw", "wwnnwnnnn", "nwwnwnnnn",
	"nwnnnnwnw", "wwnnnnwnn", "nwwnnnwnn", "nwnwnwnnn", "nwnwnnnwn", "nwnnnwnwn", "nnnwnwnwn", "nwnnwnwnn",
}

func encode39(value string, check bool) (*Symbol, error) {
	if value == "" {
		return nil, barcodeErr("empty value")
	}
	var row []bool
	add := func(c byte) error {
		k := strings.IndexByte(code39Chars, c)
		if k < 0 {
			return barcodeErr("Code 39 cannot encode %q", string(c))
		}
		dark := true
		for _, e := range code39Pat[k] {
			n := 1
			if e == 'w' {
				n = 3
			}
			for ; n > 0; n-- {
				row = append(row, dark)
			}
			dark = !dark
		}
		row = append(row, false) // inter-character gap
		return nil
	}
	_ = add("*"[0])
	for i := 0; i < len(value); i++ {
		if value[i] == '*' {
			return nil, barcodeErr("Code 39 cannot encode %q", "*")
		}
		if err := add(value[i]); err != nil {
			return nil, err
		}
	}
	text := value
	if check {
		// The check character is the sum of the character values modulo 43.
		sum := 0
		for i := 0; i < len(value); i++ {
			sum += strings.IndexByte(code39Chars, value[i])
		}
		c := code39Chars[sum%43]
		_ = add(c)
		text += string(c)
	}
	_ = add("*"[0])
	row = row[:len(row)-1]
	return &Symbol{Symbology: Code39, Modules: [][]bool{row}, Text: text}, nil
}

// code128Optimal picks the code sets, latches and shifts that give the
// fewest symbol characters (a dynamic program over position and set; ties go
// to the earlier set). chars holds characters 0 to 127 and -1 for FNC1. A
// GS1-128 symbol starts with FNC1.
func code128Optimal(chars []int, gs1 bool) []int {
	if gs1 {
		chars = append([]int{-1}, chars...)
	}
	const inf = 1 << 30
	type cell struct {
		cost   int
		pi, ps int
		codes  [2]int
		n      int
	}
	n := len(chars)
	dp := make([][3]cell, n+1)
	for i := range dp {
		for s := range dp[i] {
			dp[i][s].cost = inf
		}
	}
	starts := [3]int{c128StartA, c128StartB, c128StartC}
	latch := [3]int{c128CodeA, c128CodeB, c128CodeC}
	for s := 0; s < 3; s++ {
		dp[0][s] = cell{cost: 1, pi: -1, codes: [2]int{starts[s]}, n: 1}
	}
	relax := func(i, s int, c cell) {
		if c.cost < dp[i][s].cost {
			dp[i][s] = c
		}
	}
	for i := 0; i <= n; i++ {
		// Latches between sets at this position, twice so a chain settles.
		for pass := 0; pass < 2; pass++ {
			for s := 0; s < 3; s++ {
				if dp[i][s].cost >= inf {
					continue
				}
				for t := 0; t < 3; t++ {
					if t != s && dp[i][s].pi != -2 {
						relax(i, t, cell{cost: dp[i][s].cost + 1, pi: i, ps: s, codes: [2]int{latch[t]}, n: 1})
					}
				}
			}
		}
		if i == n {
			break
		}
		ch := chars[i]
		for s := 0; s < 3; s++ {
			c := dp[i][s].cost
			if c >= inf {
				continue
			}
			switch {
			case ch == -1:
				relax(i+1, s, cell{cost: c + 1, pi: i, ps: s, codes: [2]int{c128FNC1}, n: 1})
			case s == 2:
				if ch >= '0' && ch <= '9' && i+1 < n && chars[i+1] >= '0' && chars[i+1] <= '9' {
					relax(i+2, s, cell{cost: c + 1, pi: i, ps: s, codes: [2]int{(ch-'0')*10 + chars[i+1] - '0'}, n: 1})
				}
			case s == 0:
				if ch < 32 {
					relax(i+1, s, cell{cost: c + 1, pi: i, ps: s, codes: [2]int{ch + 64}, n: 1})
				} else if ch < 96 {
					relax(i+1, s, cell{cost: c + 1, pi: i, ps: s, codes: [2]int{ch - 32}, n: 1})
				} else {
					relax(i+1, s, cell{cost: c + 2, pi: i, ps: s, codes: [2]int{c128Shift, ch - 32}, n: 2})
				}
			default:
				if ch >= 32 {
					relax(i+1, s, cell{cost: c + 1, pi: i, ps: s, codes: [2]int{ch - 32}, n: 1})
				} else {
					relax(i+1, s, cell{cost: c + 2, pi: i, ps: s, codes: [2]int{c128Shift, ch + 64}, n: 2})
				}
			}
		}
	}
	bs := 0
	for s := 1; s < 3; s++ {
		if dp[n][s].cost < dp[n][bs].cost {
			bs = s
		}
	}
	var rev [][2]int
	var revN []int
	i, s := n, bs
	for {
		c := dp[i][s]
		rev = append(rev, c.codes)
		revN = append(revN, c.n)
		if c.pi == -1 {
			break
		}
		i, s = c.pi, c.ps
	}
	var out []int
	for k := len(rev) - 1; k >= 0; k-- {
		out = append(out, rev[k][:revN[k]]...)
	}
	return out
}
