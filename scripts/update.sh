#!/bin/bash
# Updates Cyclokeeper to the latest release, for a daily scheduled task.
#
#   update.sh [--check] FOLDER
#
# FOLDER holds compose.yaml, and the database in FOLDER/data (a bind mount).
# Prints nothing if there is nothing to do. If the new version does not start,
# it puts back the old one with its data, exits with status 2, and leaves that
# version alone from then on. Other errors have status 1 and change nothing. Delete FOLDER/.update-failed to try it again.
set -euo pipefail

image=ghcr.io/borjaouterelo/cyclokeeper
latest_url=https://api.github.com/repos/BorjaOuterelo/cyclokeeper/releases/latest
PATH=$PATH:/usr/local/bin # where Synology has docker

status=1
fail() { echo "Cyclokeeper: $*" >&2; exit "$status"; }

check=
if [ "${1:-}" = --check ]; then check=1; shift; fi
[ $# -eq 1 ] || fail "usage: update.sh [--check] FOLDER"
cd "$1"
[ -f data/cyclokeeper.db ] || fail "no database at $PWD/data/cyclokeeper.db"

exec 9>.update-lock
flock -n 9 || fail "another update is running"

old=$(sed -nE "s|^ *image: *$image:([0-9]+\.[0-9]+\.[0-9]+)( .*)?$|\1|p" compose.yaml)
[ -n "$old" ] || fail "no version like 1.2.3 for $image in compose.yaml"
new=$(curl -fsS --max-time 30 "$latest_url" | sed -nE 's/.*"tag_name": *"v([^"]*)".*/\1/p' | head -n 1) ||
	fail "could not ask GitHub for the latest release"
[[ $new =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]] || fail "unexpected latest release \"$new\""

[ "$new" != "$old" ] || exit 0
[ "$(printf '%s\n%s\n' "$old" "$new" | sort -V | tail -n 1)" = "$new" ] || exit 0
if [ "$(cat .update-failed 2>/dev/null || true)" = "$new" ]; then exit 0; fi
if [ -n "$check" ]; then echo "Cyclokeeper $new is available, $old is installed."; exit 0; fi

# The image is built a few minutes after the release, so this can fail once.
docker pull -q "$image:$new" >/dev/null || fail "could not download $new; $old keeps running"

healthy() {
	for _ in $(seq "${UPDATE_TRIES:-60}"); do
		if docker compose exec -T cyclokeeper /cyclokeeper healthcheck >/dev/null 2>&1; then return 0; fi
		sleep 1
	done
	return 1
}

saved=data/before-$new
restore() {
	trap - ERR INT TERM
	status=2
	docker compose logs --tail 20 cyclokeeper >&2 || true
	docker compose stop cyclokeeper >&2 || true
	if [ -f "$saved/complete" ]; then
		rm -f data/cyclokeeper.db data/cyclokeeper.db-wal data/cyclokeeper.db-shm
		cp -p "$saved"/cyclokeeper.db* data/
		cp "$saved/compose.yaml" compose.yaml
	fi
	echo "$new" >.update-failed
	docker compose up -d cyclokeeper >&2 || fail "$new failed and $old did not start again; the data from before is in $PWD/$saved"
	healthy || fail "$new failed and $old is not healthy; the data from before is in $PWD/$saved"
	fail "$new did not work, so $old is running again with its data"
}
trap restore ERR INT TERM

# Copy with the container stopped, so that the copy is whole.
docker compose stop cyclokeeper >/dev/null 2>&1
rm -rf "$saved"
mkdir -m 700 "$saved"
cp -p data/cyclokeeper.db* "$saved/"
cp compose.yaml "$saved/"
touch "$saved/complete"

sed -i -E "s|^( *image: *$image:)$old|\1$new|" compose.yaml
docker compose up -d cyclokeeper >/dev/null 2>&1
healthy || restore
trap - ERR INT TERM
rm -f .update-failed
echo "Cyclokeeper updated from $old to $new. The data from before is in $PWD/$saved."
