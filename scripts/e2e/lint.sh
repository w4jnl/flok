#!/usr/bin/env bash
# A `sleep N` right before an `expect` is a guess about how fast the machine is: it fails on a slow
# runner and wastes time on a fast one. Use expect_soon / wait_for / wait_gone / wait_json. Where the
# pause is the point (a negative check: "nothing changed after a while"), say so on the line:
#   sleep 2   # dwell
# Usage: scripts/e2e/lint.sh [file…]   (default: every suite)
set -euo pipefail
[ $# -gt 0 ] || set -- "$(dirname "$0")"/m*.sh
awk '
  FNR == 1 { at = 0 }
  /^[ \t]*(#.*)?$/ { next }                      # blank lines and comments do not come between
  at && /^[ \t]*expect[ \t]/ { printf "%s:%d: sleep followed by expect: use expect_soon, or mark the sleep \"# dwell\"\n", FILENAME, at; bad = 1 }
  { code = $0; note = ""
    if (match($0, /[ \t]#.*$/)) { code = substr($0, 1, RSTART - 1); note = substr($0, RSTART) }
    at = (code ~ /(^|[ \t;&])sleep[ \t]+[0-9.]+[ \t]*$/ && note !~ /dwell/) ? FNR : 0 }
  END { exit bad }
' "$@"
