#!/usr/bin/env bash
# Builds the benchmark module, generates the inputs, checks that every library
# did the same work, runs the benchmarks and writes results/*.txt.
#
#   bench/run.sh                  all rows, 3 runs of each
#   COUNT=6 bench/run.sh          benchstat-sized runs
#   ROWS='Open|Text' bench/run.sh only rows whose benchmark name matches
#
# Environment: BENCH_CORES (GOMAXPROCS and the C# processor count, default all
# cores), BENCH_PAR (parallel-extraction degree, default min(4, cores)),
# BENCHTIME (default 1s), COUNT (default 3). Paths resolve from this file's
# directory; nothing outside it is written. Numbers from a run are indicative
# unless the machine was otherwise idle (see results/machine.txt).
set -euo pipefail
HERE="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
cd "$HERE"
REAL_HOME="$HOME"
mkdir -p results inputs .cache/tmp .cache/home

export GOTOOLCHAIN=local
export GOFLAGS=-mod=mod
export TMPDIR="$HERE/.cache/tmp" GOTMPDIR="$HERE/.cache/tmp"
export GOCACHE="$HERE/.cache/gocache" GOMODCACHE="${BENCH_GOMODCACHE:-$HERE/.cache/gomod}" GOBIN="$HERE/.cache/bin"
export HOME="$HERE/.cache/home"   # keeps pdfcpu's configuration inside the workspace
export PATH="$REAL_HOME/go-sdk/bin:/usr/local/go/bin:$PATH"
CORES="${BENCH_CORES:-$(nproc)}"
export GOMAXPROCS="$CORES" DOTNET_PROCESSOR_COUNT="$CORES"
export BENCH_INPUTS="$HERE/inputs"
export BENCH_PAR="${BENCH_PAR:-$(( CORES < 4 ? CORES : 4 ))}"
COUNT="${COUNT:-3}"
BENCHTIME="${BENCHTIME:-1s}"
ROWS="${ROWS:-.}"

machine() {
  {
    echo "== $1 $(date -u +%FT%TZ)"
    uptime
    free -m | sed -n 2p
  } >> results/machine.txt
}
: > results/machine.txt
{
  echo "cpu: $(grep -m1 'model name' /proc/cpuinfo | cut -d: -f2- | sed 's/^ //')"
  echo "cores online: $(nproc); used: $CORES; parallel degree: $BENCH_PAR"
  echo "go: $(go version)"
  echo "kernel: $(uname -sr)"
} >> results/machine.txt
machine before
( while sleep 15; do machine during; done ) &
SAMPLER=$!
trap 'kill $SAMPLER 2>/dev/null || true' EXIT

echo "== build"
go vet ./... 

echo "== inputs"
go run ./cmd/gen -out inputs

echo "== correctness (every row runs once and checks its result before any timing)"
set +e
go test -run XXX -bench "$ROWS" -benchtime=1x -v -timeout 20m . > results/correctness.txt 2>&1
rc=$?
set -e
grep -E '^(NA|--- FAIL|FAIL|panic)|^ok|^PASS' results/correctness.txt | sed 's/^/  /' | head -80
if [ $rc -ne 0 ]; then echo "correctness FAILED (see results/correctness.txt)"; exit 1; fi
echo "correctness: every row passed its checks ($(grep -c '^NA' results/correctness.txt) combinations are n/a)"

echo "== benchmarks"
go test -run XXX -bench "$ROWS" -benchmem -benchtime="$BENCHTIME" -count="$COUNT" -v -timeout 55m . > results/bench.txt 2>&1 || { echo "benchmarks FAILED"; tail -20 results/bench.txt; exit 1; }
grep -E '^Benchmark.*ns/op' results/bench.txt | sed 's/-[0-9]* / /' > results/benchstat.txt

CS=""
DN="${DOTNET_DIR:-$REAL_HOME/dotnet10}"
if [ -x "$DN/dotnet" ] || command -v dotnet >/dev/null; then
  echo "== C# reference"
  [ -x "$DN/dotnet" ] && export DOTNET_ROOT="$DN" PATH="$DN:$PATH"
  export DOTNET_CLI_TELEMETRY_OPTOUT=1 DOTNET_NOLOGO=1 MSBUILDDISABLENODEREUSE=1 NUGET_PACKAGES="$HERE/.cache/nuget"
  if dotnet build reference -c Release --artifacts-path "$HERE/.cache/artifacts" -m:2 > results/csharp-build.txt 2>&1; then
    dotnet "$HERE/.cache/artifacts/bin/Reference/release/Reference.dll" inputs "$BENCH_PAR" results/csharp.json | tee results/csharp.txt
    CS="-cs results/csharp.json"
  else
    echo "C# reference did not build (results/csharp-build.txt); floor rows will have no C# number"
  fi
else
  echo "no dotnet found: skipping the C# reference"
fi

machine after
go run ./cmd/table -bench results/bench.txt $CS > results/table.md
echo "== table (indicative)"
cat results/table.md
