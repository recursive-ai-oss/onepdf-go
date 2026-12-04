// Command table turns the benchmark output and the C# reference's JSON into
// the comparison table: onepdf against the best Go competitor per row, and
// against the C# library where no Go competitor exists.
//
//	go run ./cmd/table -bench results/bench.txt -cs results/csharp.json > results/table.md
package main

import (
	"bufio"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

type sample struct{ ns, bytes []float64 }

func median(v []float64) float64 {
	if len(v) == 0 {
		return 0
	}
	s := append([]float64(nil), v...)
	sort.Float64s(s)
	return s[len(s)/2]
}

var procSuffix = regexp.MustCompile(`-\d+$`)

func main() {
	benchPath := flag.String("bench", "results/bench.txt", "go test -bench output")
	csPath := flag.String("cs", "", "C# reference JSON")
	flag.Parse()

	rows := map[string]map[string]*sample{} // row -> impl -> samples
	na := map[string]string{}
	var order []string

	f, err := os.Open(*benchPath)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	for sc.Scan() {
		line := sc.Text()
		if strings.HasPrefix(line, "NA\t") {
			p := strings.SplitN(line, "\t", 3)
			if len(p) == 3 {
				na[strings.TrimPrefix(p[1], "Benchmark")] = p[2]
			}
			continue
		}
		if !strings.HasPrefix(line, "Benchmark") || !strings.Contains(line, " ns/op") {
			continue
		}
		fs := strings.Fields(line)
		name := procSuffix.ReplaceAllString(strings.TrimPrefix(fs[0], "Benchmark"), "")
		parts := strings.Split(name, "/")
		impl := parts[len(parts)-1]
		row := strings.Join(parts[:len(parts)-1], "/")
		if len(parts) == 1 {
			continue
		}
		var ns, by float64
		for i := 1; i < len(fs); i++ {
			switch fs[i] {
			case "ns/op":
				ns, _ = strconv.ParseFloat(fs[i-1], 64)
			case "B/op":
				by, _ = strconv.ParseFloat(fs[i-1], 64)
			}
		}
		if rows[row] == nil {
			rows[row] = map[string]*sample{}
			order = append(order, row)
		}
		s := rows[row][impl]
		if s == nil {
			s = &sample{}
			rows[row][impl] = s
		}
		s.ns = append(s.ns, ns)
		s.bytes = append(s.bytes, by)
	}

	cs := map[string]float64{}
	if *csPath != "" {
		if data, err := os.ReadFile(*csPath); err == nil {
			var arr []struct {
				Row string  `json:"row"`
				Ns  float64 `json:"ns"`
			}
			if err := json.Unmarshal(data, &arr); err == nil {
				for _, a := range arr {
					cs[a.Row] = a.Ns
				}
			}
		}
	}

	fmt.Println("| Row | onepdf | best Go competitor | onepdf / competitor | C# 1.26.0 | onepdf / C# | verdict |")
	fmt.Println("|---|---:|---|---:|---:|---:|---|")
	var behind []string
	for _, row := range order {
		impls := rows[row]
		op := impls["onepdf"]
		if op == nil {
			continue
		}
		on := median(op.ns)
		bestName, best := "", 0.0
		for name, s := range impls {
			if name == "onepdf" || strings.HasPrefix(name, "onepdf-") {
				continue
			}
			if m := median(s.ns); best == 0 || m < best {
				bestName, best = name, m
			}
		}
		compCell, ratioCell := "n/a", ""
		verdict := ""
		if best > 0 {
			compCell = fmt.Sprintf("%s %s", bestName, human(best))
			ratioCell = fmt.Sprintf("%.2f", on/best)
			if on <= best {
				verdict = "ahead"
			} else {
				verdict = "BEHIND"
			}
		}
		csCell, csRatio := "", ""
		if c, ok := cs[row]; ok {
			csCell = human(c)
			csRatio = fmt.Sprintf("%.2f", on/c)
			if best == 0 {
				if on <= c {
					verdict = "ahead of C# floor"
				} else {
					verdict = "BEHIND C# floor"
				}
			}
		}
		if verdict == "" {
			verdict = "no reference"
		}
		if strings.HasPrefix(verdict, "BEHIND") || (best > 0 && on > best) {
			behind = append(behind, row)
		}
		fmt.Printf("| %s | %s | %s | %s | %s | %s | %s |\n", row, human(on), compCell, ratioCell, csCell, csRatio, verdict)
	}
	fmt.Println()
	var keys []string
	for k := range na {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	fmt.Println("n/a (competitor cannot do the row, or its output did not match onepdf's):")
	fmt.Println()
	for _, k := range keys {
		fmt.Printf("- %s: %s\n", k, na[k])
	}
	fmt.Println()
	fmt.Printf("Rows where onepdf is behind: %d\n", len(behind))
	for _, r := range behind {
		fmt.Println("- " + r)
	}
}

func human(ns float64) string {
	switch {
	case ns >= 1e9:
		return fmt.Sprintf("%.2f s", ns/1e9)
	case ns >= 1e6:
		return fmt.Sprintf("%.2f ms", ns/1e6)
	case ns >= 1e3:
		return fmt.Sprintf("%.1f µs", ns/1e3)
	}
	return fmt.Sprintf("%.0f ns", ns)
}
