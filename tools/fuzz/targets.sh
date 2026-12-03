#!/usr/bin/env bash
# Prints every fuzz target of the module as "<package> <FuzzName>", sorted.
# The library tree is the repository root (two levels up from here).
set -euo pipefail
ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
cd "$ROOT"
grep -rEn --include='*_test.go' '^func Fuzz[A-Za-z0-9_]*\(f \*testing\.F\)' . \
  | grep -vE '^\./(bench|tools|fonts)/' \
  | sed -E 's#^(\.[^:]*)/[^/:]*_test\.go:[0-9]+:func (Fuzz[A-Za-z0-9_]*)\(.*#\1 \2#' \
  | sort -u
