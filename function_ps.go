package onepdf

import (
	"math"

	"recursiveai.org/go/onepdf/internal/lex"
)

// Type 4 functions are PostScript calculator programs (ISO 32000-2 7.10.5).
// The program is compiled once into a flat instruction list with jumps, and
// run on a fixed operand stack: no recursion follows the program's nesting.

const psStackSize = 100 // ISO 32000-2 Annex C: the operand stack holds 100 elements

type psOp uint8

const (
	psPush psOp = iota
	psJz        // pop a boolean; jump to target when false
	psJmp
	psAbs
	psAdd
	psAtan
	psCeiling
	psCos
	psCvi
	psCvr
	psDiv
	psExp
	psFloor
	psIdiv
	psLn
	psLog
	psMod
	psMul
	psNeg
	psRound
	psSin
	psSqrt
	psSub
	psTruncate
	psAnd
	psBitshift
	psEq
	psFalse
	psGe
	psGt
	psLe
	psLt
	psNe
	psNot
	psOr
	psTrue
	psXor
	psCopy
	psDup
	psExch
	psIndex
	psPop
	psRoll
)

var psNames = map[string]psOp{
	"abs": psAbs, "add": psAdd, "atan": psAtan, "ceiling": psCeiling, "cos": psCos, "cvi": psCvi, "cvr": psCvr,
	"div": psDiv, "exp": psExp, "floor": psFloor, "idiv": psIdiv, "ln": psLn, "log": psLog, "mod": psMod,
	"mul": psMul, "neg": psNeg, "round": psRound, "sin": psSin, "sqrt": psSqrt, "sub": psSub,
	"truncate": psTruncate, "and": psAnd, "bitshift": psBitshift, "eq": psEq, "false": psFalse, "ge": psGe,
	"gt": psGt, "le": psLe, "lt": psLt, "ne": psNe, "not": psNot, "or": psOr, "true": psTrue, "xor": psXor,
	"copy": psCopy, "dup": psDup, "exch": psExch, "index": psIndex, "pop": psPop, "roll": psRoll,
}

type psKind uint8

const (
	psReal psKind = iota
	psInt
	psBool
)

type psVal struct {
	f float64
	k psKind
}

type psInstr struct {
	op     psOp
	target int32
	v      psVal
}

type psFunc struct {
	m, n   int
	domain []float64
	rng    []float64
	code   []psInstr
	budget int
	// over is set when the longest path through the program is past budget:
	// the function may run out of operations, so its outputs cannot be relied on.
	over bool
}

func (d *Document) parsePostScript(s *Stream, domain, rng []float64) *psFunc {
	if len(rng) < 2 || len(rng)/2 > funcMaxOut {
		return nil
	}
	data, err := s.Decode()
	if err != nil && len(data) == 0 {
		return nil
	}
	f := &psFunc{m: len(domain) / 2, n: len(rng) / 2, domain: domain, rng: rng, budget: d.limits.MaxFunctionOps}
	if f.budget == 0 {
		f.budget = 100_000
	}
	if f.budget < 0 {
		f.budget = math.MaxInt32
	}
	if !f.compile(data) {
		return nil
	}
	f.over = f.longestPath() > int64(f.budget)
	return f
}

type psBlock struct {
	jz, jmp int
	isElse  bool
}

func (f *psFunc) compile(data []byte) bool {
	lx := lex.New(data)
	tok := lx.Next()
	if tok.Kind != lex.BraceOpen {
		return false
	}
	var stack []psBlock
	stack = append(stack, psBlock{jz: -1, jmp: -1})
	const maxCode = 1 << 20
	for len(stack) > 0 {
		tok = lx.Next()
		if len(f.code) > maxCode {
			return false
		}
		switch tok.Kind {
		case lex.EOF, lex.Error:
			return false
		case lex.Int:
			f.code = append(f.code, psInstr{op: psPush, v: psVal{float64(tok.Int), psInt}})
		case lex.Real:
			f.code = append(f.code, psInstr{op: psPush, v: psVal{tok.Real, psReal}})
		case lex.BraceOpen:
			if len(stack) > 256 {
				return false
			}
			f.code = append(f.code, psInstr{op: psJz})
			stack = append(stack, psBlock{jz: len(f.code) - 1, jmp: -1})
		case lex.BraceClose:
			top := stack[len(stack)-1]
			if top.jz < 0 && !top.isElse {
				stack = stack[:len(stack)-1]
				break
			}
			next := lx.Next()
			if top.isElse {
				if next.Kind != lex.Keyword || string(next.Bytes) != "ifelse" {
					return false
				}
				f.code[top.jmp].target = int32(len(f.code))
				stack = stack[:len(stack)-1]
				break
			}
			switch {
			case next.Kind == lex.Keyword && string(next.Bytes) == "if":
				f.code[top.jz].target = int32(len(f.code))
				stack = stack[:len(stack)-1]
			case next.Kind == lex.BraceOpen:
				f.code = append(f.code, psInstr{op: psJmp})
				jmp := len(f.code) - 1
				f.code[top.jz].target = int32(len(f.code))
				stack[len(stack)-1] = psBlock{jz: -1, jmp: jmp, isElse: true}
			default:
				return false
			}
		case lex.Keyword:
			op, ok := psNames[string(tok.Bytes)]
			if !ok {
				return false
			}
			f.code = append(f.code, psInstr{op: op})
		default:
			return false
		}
	}
	return true
}

// longestPath returns the most operations one evaluation can run. Jumps only
// go forward (a calculator function has no loops), so one backward pass over
// the code finds the longest path; the budget counts each instruction,
// branches included, as run does.
func (f *psFunc) longestPath() int64 {
	n := len(f.code)
	l := make([]int64, n+1)
	at := func(t int) int64 {
		if t < 0 || t > n {
			return 0
		}
		return l[t]
	}
	for pc := n - 1; pc >= 0; pc-- {
		in := &f.code[pc]
		switch in.op {
		case psJz:
			l[pc] = 1 + max(at(pc+1), at(int(in.target)))
		case psJmp:
			l[pc] = 1 + at(int(in.target))
		default:
			l[pc] = 1 + l[pc+1]
		}
	}
	return l[0]
}

func (f *psFunc) eval(in *[8]float64, out *[funcMaxOut]float64, budget int) {
	var st [psStackSize]psVal
	sp := 0
	for i := 0; i < f.m; i++ {
		st[sp] = psVal{clampF(in[i], f.domain[2*i], f.domain[2*i+1]), psReal}
		sp++
	}
	ok := f.run(&st, &sp, budget)
	if ok && sp >= f.n {
		for j := 0; j < f.n; j++ {
			v := st[sp-f.n+j]
			out[j] = v.f
		}
	} else {
		for j := 0; j < f.n; j++ {
			out[j] = 0
		}
	}
	for j := 0; j < f.n; j++ {
		lo, hi := f.rng[2*j], f.rng[2*j+1]
		out[j] = clampF(out[j], math.Min(lo, hi), math.Max(lo, hi))
	}
}

func psTruthy(v psVal) bool { return v.f != 0 }

func psInt32(v psVal) int64 {
	f := v.f
	if f != f {
		return 0
	}
	if f > math.MaxInt32 {
		return math.MaxInt32
	}
	if f < math.MinInt32 {
		return math.MinInt32
	}
	return int64(f)
}

func psNum(f float64, ints bool) psVal {
	if ints && f >= math.MinInt32 && f <= math.MaxInt32 {
		return psVal{f, psInt}
	}
	return psVal{f, psReal}
}

// run executes the program; false means it failed (stack error, a bad
// operand, or the operation budget).
func (f *psFunc) run(st *[psStackSize]psVal, spp *int, budget int) bool {
	sp := *spp
	defer func() { *spp = sp }()
	code := f.code
	pc, ops := 0, 0
	for pc < len(code) {
		if ops++; ops > budget {
			return false
		}
		in := &code[pc]
		pc++
		switch in.op {
		case psPush, psTrue, psFalse:
			if sp >= psStackSize {
				return false
			}
			switch in.op {
			case psPush:
				st[sp] = in.v
			case psTrue:
				st[sp] = psVal{1, psBool}
			default:
				st[sp] = psVal{0, psBool}
			}
			sp++
		case psJz:
			if sp < 1 {
				return false
			}
			sp--
			if !psTruthy(st[sp]) {
				pc = int(in.target)
			}
		case psJmp:
			pc = int(in.target)
		case psAbs, psNeg, psCeiling, psFloor, psRound, psTruncate, psSqrt, psSin, psCos, psLn, psLog, psCvi, psCvr, psNot:
			if sp < 1 {
				return false
			}
			a := st[sp-1]
			isInt := a.k == psInt
			switch in.op {
			case psAbs:
				st[sp-1] = psNum(math.Abs(a.f), isInt)
			case psNeg:
				st[sp-1] = psNum(-a.f, isInt)
			case psCeiling:
				st[sp-1] = psNum(math.Ceil(a.f), isInt)
			case psFloor:
				st[sp-1] = psNum(math.Floor(a.f), isInt)
			case psRound:
				st[sp-1] = psNum(math.Floor(a.f+0.5), isInt)
			case psTruncate:
				st[sp-1] = psNum(math.Trunc(a.f), isInt)
			case psSqrt:
				if a.f < 0 {
					return false
				}
				st[sp-1] = psVal{math.Sqrt(a.f), psReal}
			case psSin:
				st[sp-1] = psVal{math.Sin(a.f * math.Pi / 180), psReal}
			case psCos:
				st[sp-1] = psVal{math.Cos(a.f * math.Pi / 180), psReal}
			case psLn:
				if a.f <= 0 {
					return false
				}
				st[sp-1] = psVal{math.Log(a.f), psReal}
			case psLog:
				if a.f <= 0 {
					return false
				}
				st[sp-1] = psVal{math.Log10(a.f), psReal}
			case psCvi:
				st[sp-1] = psVal{math.Trunc(a.f), psInt}
			case psCvr:
				st[sp-1] = psVal{a.f, psReal}
			case psNot:
				if a.k == psBool {
					st[sp-1] = psVal{b2f(a.f == 0), psBool}
				} else {
					st[sp-1] = psVal{float64(^psInt32(a)), psInt}
				}
			}
		case psAdd, psSub, psMul, psDiv, psIdiv, psMod, psAtan, psExp, psAnd, psOr, psXor, psBitshift, psEq, psNe, psGt, psGe, psLt, psLe:
			if sp < 2 {
				return false
			}
			a, b := st[sp-2], st[sp-1]
			sp--
			ints := a.k == psInt && b.k == psInt
			var r psVal
			switch in.op {
			case psAdd:
				r = psNum(a.f+b.f, ints)
			case psSub:
				r = psNum(a.f-b.f, ints)
			case psMul:
				r = psNum(float64(a.f*b.f), ints)
			case psDiv:
				if b.f == 0 {
					return false
				}
				r = psVal{a.f / b.f, psReal}
			case psIdiv:
				x, y := psInt32(a), psInt32(b)
				if y == 0 {
					return false
				}
				r = psVal{float64(x / y), psInt}
			case psMod:
				x, y := psInt32(a), psInt32(b)
				if y == 0 {
					return false
				}
				r = psVal{float64(x % y), psInt}
			case psAtan:
				if a.f == 0 && b.f == 0 {
					return false
				}
				deg := math.Atan2(a.f, b.f) * 180 / math.Pi
				if deg < 0 {
					deg += 360
				}
				r = psVal{deg, psReal}
			case psExp:
				v := math.Pow(a.f, b.f)
				if v != v || math.IsInf(v, 0) {
					return false
				}
				r = psVal{v, psReal}
			case psAnd, psOr, psXor:
				if a.k == psBool && b.k == psBool {
					x, y := a.f != 0, b.f != 0
					var v bool
					switch in.op {
					case psAnd:
						v = x && y
					case psOr:
						v = x || y
					default:
						v = x != y
					}
					r = psVal{b2f(v), psBool}
				} else {
					x, y := psInt32(a), psInt32(b)
					var v int64
					switch in.op {
					case psAnd:
						v = x & y
					case psOr:
						v = x | y
					default:
						v = x ^ y
					}
					r = psVal{float64(v), psInt}
				}
			case psBitshift:
				x, s := int32(psInt32(a)), psInt32(b)
				switch {
				case s >= 32 || s <= -32:
					x = 0
				case s >= 0:
					x <<= uint(s)
				default:
					x = int32(uint32(x) >> uint(-s))
				}
				r = psVal{float64(x), psInt}
			case psEq:
				r = psVal{b2f(a.f == b.f), psBool}
			case psNe:
				r = psVal{b2f(a.f != b.f), psBool}
			case psGt:
				r = psVal{b2f(a.f > b.f), psBool}
			case psGe:
				r = psVal{b2f(a.f >= b.f), psBool}
			case psLt:
				r = psVal{b2f(a.f < b.f), psBool}
			case psLe:
				r = psVal{b2f(a.f <= b.f), psBool}
			}
			st[sp-1] = r
		case psDup:
			if sp < 1 || sp >= psStackSize {
				return false
			}
			st[sp] = st[sp-1]
			sp++
		case psPop:
			if sp < 1 {
				return false
			}
			sp--
		case psExch:
			if sp < 2 {
				return false
			}
			st[sp-1], st[sp-2] = st[sp-2], st[sp-1]
		case psCopy:
			if sp < 1 {
				return false
			}
			n := int(psInt32(st[sp-1]))
			sp--
			if n < 0 || n > sp || sp+n > psStackSize {
				return false
			}
			copy(st[sp:sp+n], st[sp-n:sp])
			sp += n
		case psIndex:
			if sp < 1 {
				return false
			}
			n := int(psInt32(st[sp-1]))
			sp--
			if n < 0 || n >= sp {
				return false
			}
			st[sp] = st[sp-1-n]
			sp++
		case psRoll:
			if sp < 2 {
				return false
			}
			n, j := int(psInt32(st[sp-2])), int(psInt32(st[sp-1]))
			sp -= 2
			if n < 0 || n > sp {
				return false
			}
			if n == 0 {
				break
			}
			j %= n
			if j < 0 {
				j += n
			}
			if j != 0 {
				seg := st[sp-n : sp]
				var tmp [psStackSize]psVal
				copy(tmp[:n], seg)
				for i := 0; i < n; i++ {
					seg[(i+j)%n] = tmp[i]
				}
			}
		}
	}
	return true
}

func b2f(b bool) float64 {
	if b {
		return 1
	}
	return 0
}
