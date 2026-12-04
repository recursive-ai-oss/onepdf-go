#!/usr/bin/env bash
# Runs each fuzz target of a list for a number of minutes.
#
#   tools/fuzz/campaign.sh <list-file> <minutes>
#
# The list has one "<package> <FuzzName>" per line (tools/fuzz/targets.sh writes
# it; blank lines and lines starting with # are ignored). Each target runs with
# -parallel=1 and -fuzzminimizetime=5s; up to JOBS targets run at once (default:
# the cores of the machine, or FUZZ_CORES). The Go build cache, which also holds
# the fuzz corpora, lives in the workspace (default <repo>/.fuzz, or FUZZ_WORK).
# Results: <work>/logs/<package>.<target>.log, <work>/summary.txt, and every
# failing input copied under <work>/crashers/. Exit status is 1 when any target
# failed. Paths resolve from this file; the tree needs no git.
set -euo pipefail
if [ $# -ne 2 ]; then echo "usage: $0 <list-file> <minutes>" >&2; exit 2; fi
LIST="$(cd "$(dirname "$1")" && pwd)/$(basename "$1")"
MIN="$2"
case "$MIN" in ''|*[!0-9]*) echo "minutes must be a whole number" >&2; exit 2;; esac
ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
WORK="${FUZZ_WORK:-$ROOT/.fuzz}"
JOBS="${JOBS:-${FUZZ_CORES:-$(nproc)}}"
REAL_HOME="$HOME"
mkdir -p "$WORK/logs" "$WORK/tmp" "$WORK/crashers"

export GOTOOLCHAIN=local
export TMPDIR="$WORK/tmp" GOTMPDIR="$WORK/tmp"
export GOCACHE="$WORK/gocache" GOMODCACHE="${FUZZ_GOMODCACHE:-$WORK/gomod}"
export PATH="$REAL_HOME/go-sdk/bin:/usr/local/go/bin:$PATH"

cd "$ROOT"
go build ./... >/dev/null

run_one() {
  pkg="$1"; target="$2"
  name="$(echo "$pkg" | sed 's#^\./##; s#^\.$#root#; s#/#_#g').$target"
  log="$WORK/logs/$name.log"
  start=$(date +%s)
  set +e
  go test -run '^$' -fuzz "^${target}\$" -fuzztime "${MIN}m" -parallel=1 -fuzzminimizetime=5s "$pkg" > "$log" 2>&1
  rc=$?
  set -e
  secs=$(( $(date +%s) - start ))
  execs=$(grep -oE 'execs: [0-9]+' "$log" | tail -1 | grep -oE '[0-9]+' || true)
  status=ok
  if [ $rc -ne 0 ]; then
    status=FAIL
    # go test writes a failing input to <package>/testdata/fuzz/<target>/; keep a copy.
    if [ -d "$pkg/testdata/fuzz/$target" ]; then
      mkdir -p "$WORK/crashers/$name"
      cp -n "$pkg/testdata/fuzz/$target"/* "$WORK/crashers/$name/" 2>/dev/null || true
    fi
  fi
  printf '%s\t%s %s\texecs=%s\t%ss\n' "$status" "$pkg" "$target" "${execs:-0}" "$secs" >> "$WORK/summary.tmp"
}
export -f run_one
export WORK MIN

: > "$WORK/summary.tmp"
grep -vE '^\s*(#|$)' "$LIST" | xargs --max-procs="$JOBS" --max-lines=1 bash -c 'run_one "$@"' _

{
  echo "fuzz campaign: $(grep -cvE '^\s*(#|$)' "$LIST") targets, ${MIN} min each, ${JOBS} at a time, go $(go version | awk '{print $3}')"
  sort -k2 "$WORK/summary.tmp"
  echo "crashes: $(grep -c '^FAIL' "$WORK/summary.tmp" || true)"
} | tee "$WORK/summary.txt"
rm -f "$WORK/summary.tmp"
! grep -q '^FAIL' "$WORK/summary.txt"
