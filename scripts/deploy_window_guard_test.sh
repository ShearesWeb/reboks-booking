#!/usr/bin/env bash
# Tests scripts/deploy_window_guard.sh against fixed clock times.
#
# `set -e` is absent on purpose: the guard exits 1 for a closed window, and that
# is an expected result here.
set -uo pipefail

GUARD="$(dirname "$0")/deploy_window_guard.sh"
failures=0

# epoch_at HOUR MINUTE -> epoch seconds for that clock time in Singapore.
# The base is 2026-01-01T00:00:00Z. The guard reduces the value modulo one day,
# so the date carries no meaning. Pass unpadded hours (8, not 08) — bash reads a
# leading zero as octal.
epoch_at() {
  echo $(( 1767225600 + ($1 * 60 + $2 - 480) * 60 ))
}

# expect WANTED_EXIT HOUR MINUTE
expect() {
  local want="$1" hour="$2" minute="$3" got
  "$GUARD" "$(epoch_at "$hour" "$minute")" >/dev/null 2>&1
  got=$?
  if [ "$got" -ne "$want" ]; then
    printf 'FAIL %02d:%02d SGT: wanted exit %s, got %s\n' "$hour" "$minute" "$want" "$got"
    failures=$(( failures + 1 ))
  else
    printf 'ok   %02d:%02d SGT -> exit %s\n' "$hour" "$minute" "$got"
  fi
}

# Outside every window.
expect 0 0 0
expect 0 8 44
expect 0 9 16
expect 0 11 44
expect 0 12 16
expect 0 23 59

# The morning window, 08:45-09:15 SGT, both ends inclusive.
expect 1 8 45
expect 1 8 55
expect 1 9 0
expect 1 9 15

# The afternoon window, 11:45-12:15 SGT, both ends inclusive.
expect 1 11 45
expect 1 12 0
expect 1 12 15

# A bad argument.
"$GUARD" "not-a-number" >/dev/null 2>&1
got=$?
if [ "$got" -ne 2 ]; then
  printf 'FAIL bad argument: wanted exit 2, got %s\n' "$got"
  failures=$(( failures + 1 ))
else
  printf 'ok   bad argument -> exit 2\n'
fi

# A leading-zero value must be read as base 10, not as octal. `08` is 8 seconds
# past the epoch, which is 08:00 SGT — outside every window.
"$GUARD" 08 >/dev/null 2>&1
got=$?
if [ "$got" -ne 0 ]; then
  printf 'FAIL leading-zero argument 08: wanted exit 0, got %s\n' "$got"
  failures=$(( failures + 1 ))
else
  printf 'ok   leading-zero argument 08 -> exit 0\n'
fi

# An explicitly empty argument is a caller bug, not a request for the real clock.
"$GUARD" "" >/dev/null 2>&1
got=$?
if [ "$got" -ne 2 ]; then
  printf 'FAIL empty argument: wanted exit 2, got %s\n' "$got"
  failures=$(( failures + 1 ))
else
  printf 'ok   empty argument -> exit 2\n'
fi

if [ "$failures" -ne 0 ]; then
  printf '%s test(s) failed\n' "$failures"
  exit 1
fi
echo "all tests passed"
