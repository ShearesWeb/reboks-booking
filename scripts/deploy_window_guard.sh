#!/usr/bin/env bash
# Stops a production deploy inside a booking window.
#
# The EventBridge schedules start the real `book` task at 08:55 and 11:55 SGT
# (fire times 09:00 and 12:00), and a run needs several minutes. A deploy in
# those minutes applies Terraform changes and registers a new ECS task-definition
# revision while a real booking runs, which can lose bookings.
#
# Usage: scripts/deploy_window_guard.sh [EPOCH_SECONDS]
#   EPOCH_SECONDS defaults to the current time. The argument makes the script
#   testable — see scripts/deploy_window_guard_test.sh.
#
# Exit 0: no window is open.
# Exit 1: a window is open.
# Exit 2: the argument is not a decimal integer.
set -euo pipefail

# Singapore is UTC+8 for every date and has no daylight saving time. A fixed
# offset keeps this script free of the `date -d` (GNU) and `date -r` (BSD)
# difference, so it behaves the same on a laptop and on a runner.
SGT_OFFSET_MINUTES=480

# Closed windows, as minutes after midnight SGT, both ends inclusive.
# 525-555 = 08:45-09:15. 705-735 = 11:45-12:15.
WINDOWS="525-555 705-735"

now_epoch="${1:-$(date -u +%s)}"

if ! printf '%s' "$now_epoch" | grep -Eq '^[0-9]+$'; then
  echo "usage: $0 [EPOCH_SECONDS]" >&2
  exit 2
fi

minutes=$(( (now_epoch / 60 + SGT_OFFSET_MINUTES) % 1440 ))
clock=$(printf '%02d:%02d' $(( minutes / 60 )) $(( minutes % 60 )))

for window in $WINDOWS; do
  start="${window%-*}"
  end="${window#*-}"
  if [ "$minutes" -ge "$start" ] && [ "$minutes" -le "$end" ]; then
    printf '::error::A booking window is open (%s SGT, window %02d:%02d-%02d:%02d SGT). The deploy stops. Re-run it after the window with: make deploy TAG=<tag>\n' \
      "$clock" $(( start / 60 )) $(( start % 60 )) $(( end / 60 )) $(( end % 60 ))
    exit 1
  fi
done

printf 'No booking window is open (%s SGT). The deploy continues.\n' "$clock"
