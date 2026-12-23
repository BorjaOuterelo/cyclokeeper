#!/bin/bash
# Installs each release of Cyclokeeper as soon as it is out, without a schedule.
#
#   UPDATE_FEED=https://ntfy.sh/a-long-random-name watch.sh FOLDER
#
# It listens to an ntfy topic, to which the release workflow posts. A message is
# only a hint to look: update.sh asks GitHub which version is the latest, so
# whoever posts here cannot choose what gets installed. It also looks each time
# it connects, for what it missed meanwhile.
#
# If an update goes wrong, it says so on the ntfy topic in UPDATE_ALERTS, if set.
# Use another topic than UPDATE_FEED, and subscribe to it on your phone.
set -uo pipefail

[ $# -eq 1 ] && [ -n "${UPDATE_FEED:-}" ] || { echo "usage: UPDATE_FEED=URL watch.sh FOLDER" >&2; exit 1; }
update=$(dirname "$0")/update.sh

# Tries again after errors that may pass, such as no network, but not after a
# version that did not work. Only the last line of the output leaves the machine.
run_update() {
	local out code
	for wait in 60 600 1800 0; do
		code=0
		out=$("$update" "$1" 2>&1 9>&- </dev/null) || code=$?
		[ -z "$out" ] || echo "$out"
		[ "$code" -ne 0 ] || return 0
		[ "$code" -ne 2 ] || break
		sleep "${WATCH_WAIT:-$wait}"
	done
	[ -n "${UPDATE_ALERTS:-}" ] || return 0
	curl -fsS --retry 5 --retry-all-errors --max-time 20 -o /dev/null -H "Title: Cyclokeeper update failed" \
		-H "Priority: high" --data-raw "$(tail -n 1 <<<"$out")" "$UPDATE_ALERTS" || echo "could not send the alert" >&2
}

while true; do
	# The feed sends a line at least every 45 seconds, so silence is a dead line.
	curl -fsSN --speed-limit 1 --speed-time 180 "$UPDATE_FEED/json" | while read -r line; do
		case $line in
		*'"event":"open"'* | *'"event":"message"'*) run_update "$1" </dev/null ;;
		esac
	done
	[ -z "${WATCH_ONCE:-}" ] || exit 0
	sleep 60
done
