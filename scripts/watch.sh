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
# With MAIL_TO set, it sends an email with the result of each announcement:
# updated, failed, or nothing to install. It needs MAIL_USER, MAIL_PASSWORD and,
# for another provider than Gmail, MAIL_SERVER.
set -uo pipefail

[ $# -eq 1 ] && [ -n "${UPDATE_FEED:-}" ] || { echo "usage: UPDATE_FEED=URL watch.sh FOLDER" >&2; exit 1; }
update=$(dirname "$0")/update.sh

mail() { # subject, text
	[ -n "${MAIL_TO:-}" ] || return 0
	# The password goes through a file descriptor, so that it is not in the process list.
	curl -sS --ssl-reqd --retry 5 --retry-all-errors --max-time 60 -o /dev/null \
		-K <(printf 'user = "%s:%s"\n' "$MAIL_USER" "$MAIL_PASSWORD") \
		--mail-from "$MAIL_USER" --mail-rcpt "$MAIL_TO" -T <(
			printf 'From: Cyclokeeper <%s>\nTo: <%s>\nSubject: %s\nDate: %s\n' "$MAIL_USER" "$MAIL_TO" "$1" "$(date -R)"
			printf 'Content-Type: text/plain; charset=utf-8\n\n%s\n' "$2"
		) --crlf "${MAIL_SERVER:-smtps://smtp.gmail.com:465}" || echo "could not send the email" >&2
}

# Tries again after errors that may pass, such as no network, but not after a
# version that did not work.
run_update() { # folder, whether to report that there was nothing to do
	local out code wait bad
	for wait in 60 600 1800 0; do
		code=0
		out=$("$update" "$1" 2>&1 9>&- </dev/null) || code=$?
		[ -z "$out" ] || echo "$out"
		if [ "$code" -eq 0 ] || [ "$code" -eq 2 ]; then break; fi
		sleep "${WATCH_WAIT:-$wait}"
	done
	if [ "$code" -ne 0 ]; then
		mail "Cyclokeeper update failed" "$out"
	elif [ -n "$out" ]; then
		mail "Cyclokeeper updated" "$out"
	elif [ -n "$2" ]; then
		bad=$(cat "$1/.update-failed" 2>/dev/null || true)
		mail "Cyclokeeper: nothing to install" "A release was announced, but there is nothing new to install.
Installed: $(sed -nE 's|^ *image: *[^ ]*/cyclokeeper:([^ ]+).*|\1|p' "$1/compose.yaml")${bad:+
Version $bad did not work before, so it is not tried again. Delete .update-failed to try it.}"
	fi
}

while true; do
	# The feed sends a line at least every 45 seconds, so silence is a dead line.
	curl -fsSN --speed-limit 1 --speed-time 180 "$UPDATE_FEED/json" | while read -r line; do
		case $line in
		*'"event":"open"'*) run_update "$1" "" </dev/null ;;
		*'"event":"message"'*) run_update "$1" report </dev/null ;;
		esac
	done
	[ -z "${WATCH_ONCE:-}" ] || exit 0
	sleep 60
done
