#!/bin/bash
# Saves the password for the update emails in updates.env, restarts the listener
# and asks for a test email. Run it again to change the password.
#
#   mail-password.sh
#
# It works in its own folder, next to watch.sh, compose.updates.yaml and an
# updates.env with the other settings. The password is not shown.
set -euo pipefail

cd "$(dirname "$0")"
PATH=$PATH:/usr/local/bin # where Synology has docker
umask 077

read -rsp "Password for sending mail (for Gmail, an app password): " password
echo
if ! grep -q '^MAIL_SERVER=.' updates.env; then
	password=${password// /} # Gmail shows it in groups of four
	[[ $password =~ ^[a-z]{16}$ ]] || { echo "Not a Gmail app password, which has 16 letters. Nothing changed." >&2; exit 1; }
fi
[[ -n $password && $password != *[\'\"\\]* ]] || { echo "Empty, or with quotes or backslashes. Nothing changed." >&2; exit 1; }

{ grep -v '^MAIL_PASSWORD=' updates.env; printf "MAIL_PASSWORD='%s'\n" "$password"; } >updates.env.new
chmod 600 updates.env.new
mv updates.env.new updates.env
chmod 600 updates.env # a Synology folder can hand down wider rights

docker compose --env-file updates.env -f compose.updates.yaml up -d --force-recreate
sleep "${MAIL_WAIT:-8}" # until it listens
curl -fsS -o /dev/null -d "test" "$(sed -n 's/^UPDATE_FEED=//p' updates.env)"
echo "Done. An email with the subject \"Cyclokeeper: nothing to install\" should arrive in a minute."
echo "If it doesn't, see: docker logs cyclokeeper-updates"
