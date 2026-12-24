#!/bin/zsh
# Turn on Tidepool's Home Assistant music on the server that runs it.
# Asks for a long-lived token (typing is hidden), writes it into that server's
# .env over SSH, sets the Home Assistant address and restarts Tidepool.
# The token goes over SSH's stdin: it is never echoed, put on a command line
# or written anywhere on this computer.
#
# Usage: scripts/set-ha-token.sh [ssh-host] [folder]
#   ssh-host  how you ssh to the server: an alias from ~/.ssh/config or user@ip
#   folder    the folder on it with Tidepool's docker-compose.yml and .env
# Both can also come from TIDEPOOL_SSH_HOST and TIDEPOOL_DIR, or are asked for.
# TIDEPOOL_HA_PLAYERS and other settings in .env are left as they are.
set -euo pipefail

HOST=${1:-${TIDEPOOL_SSH_HOST:-}}
DIR=${2:-${TIDEPOOL_DIR:-}}
[[ -n $HOST ]] || read -r "HOST?SSH host of the server running Tidepool (alias or user@ip): "
[[ -n $DIR ]] || read -r "DIR?Folder on it with Tidepool's docker-compose.yml: "
[[ -n $HOST && -n $DIR ]] || { echo "Need both a host and a folder; nothing changed."; exit 1; }

# The current address, if .env already has one (set or commented out).
current=$(ssh "$HOST" "cd $(printf '%q' "$DIR") && test -f .env && { grep -E '^(# ?)?TIDEPOOL_HA_URL=' .env | tail -1; true; }" 2>/dev/null) || {
  echo "No .env in $DIR on $HOST (copy .env.example to .env first); nothing changed."
  exit 1
}
url=""
if [[ $current == TIDEPOOL_HA_URL=?* ]]; then
  url=${current#TIDEPOOL_HA_URL=}
  echo "Home Assistant: $url (from .env)"
else
  suggest=${current#*TIDEPOOL_HA_URL=}
  suggest=${suggest:-http://homeassistant.local:8123}
  read -r "url?Home Assistant address [$suggest]: "
  url=${url:-$suggest}
fi
if [[ ! $url =~ '^https?://[^[:space:]]+$' ]]; then
  echo "\"$url\" doesn't look like an http(s) address; nothing changed."
  exit 1
fi

read -rs "T?Paste the Home Assistant token, then press Return: "
echo
# Drop terminal escape codes (an arrow key or focus event typed by accident)
# and any whitespace or line breaks that came along with the paste.
T=$(printf '%s' "$T" | LC_ALL=C sed -E $'s/\x1b\\[[0-9;?]*[A-Za-z~]//g; s/\x1b[A-Za-z]//g' | LC_ALL=C tr -d '[:space:]')
[[ -n $T ]] || { echo "No token entered; nothing changed."; exit 1; }
if [[ ! $T =~ '^[A-Za-z0-9._-]+$' ]]; then
  echo "That doesn't look like a Home Assistant token (unexpected characters); nothing changed."
  exit 1
fi

{
  printf 'T=%q\n' "$T"
  printf 'URL=%q\n' "$url"
  printf 'DIR=%q\n' "$DIR"
  cat <<'EOF'
set -euo pipefail
cd "$DIR"
cp -p .env .env.bak-before-music
export T URL
# Set (or uncomment) the address and token lines; add them if missing.
awk '
  /^(# ?)?TIDEPOOL_HA_URL=/   { if (!u) print "TIDEPOOL_HA_URL=" ENVIRON["URL"]; u = 1; next }
  /^(# ?)?TIDEPOOL_HA_TOKEN=/ { if (!t) print "TIDEPOOL_HA_TOKEN=" ENVIRON["T"]; t = 1; next }
  { print }
  END {
    if (!u) print "TIDEPOOL_HA_URL=" ENVIRON["URL"]
    if (!t) print "TIDEPOOL_HA_TOKEN=" ENVIRON["T"]
  }
' .env > .env.new
mv .env.new .env
chmod 600 .env .env.bak-before-music
echo "Music settings now on:"
grep -E '^TIDEPOOL_HA_(URL|PLAYERS)=' .env || true
grep -q '^TIDEPOOL_HA_PLAYERS=' .env || echo "(following every media player: set TIDEPOOL_HA_PLAYERS to narrow it)"
echo "TIDEPOOL_HA_TOKEN=(set)"
docker compose up -d 2>&1 | tail -2
sleep 8
docker logs --since 20s tidepool 2>&1 | grep -iE 'home assistant' | tail -3 || true
EOF
} | ssh "$HOST" bash -s

unset T
echo "Done. Open the aquarium: when one of your speakers plays music, a now-playing card appears."
