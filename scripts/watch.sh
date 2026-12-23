#!/bin/bash
# Installs each release of Cyclokeeper as soon as it is out, without a schedule.
#
#   UPDATE_FEED=https://ntfy.sh/a-long-random-name watch.sh FOLDER
#
# It listens to an ntfy topic, to which the release workflow posts. A message is
# only a hint to look: update.sh asks GitHub which version is the latest, so
# whoever posts here cannot choose what gets installed. It also looks each time
# it connects, for what it missed meanwhile.
set -uo pipefail

[ $# -eq 1 ] && [ -n "${UPDATE_FEED:-}" ] || { echo "usage: UPDATE_FEED=URL watch.sh FOLDER" >&2; exit 1; }
update=$(dirname "$0")/update.sh

while true; do
	# The feed sends a line at least every 45 seconds, so silence is a dead line.
	curl -fsSN --speed-limit 1 --speed-time 180 "$UPDATE_FEED/json" | while read -r line; do
		case $line in
		*'"event":"open"'* | *'"event":"message"'*) "$update" "$1" 9>&- </dev/null || true ;;
		esac
	done
	[ -z "${WATCH_ONCE:-}" ] || exit 0
	sleep 60
done
