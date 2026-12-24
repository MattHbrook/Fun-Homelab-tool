#!/bin/zsh
# Turn on Tidepool's Home Assistant music on the NAS.
# Asks for a long-lived token (typing is hidden), writes it into the NAS .env
# over SSH, enables the music settings and restarts Tidepool.
# The token goes over SSH's stdin: it is never echoed, put on a command line
# or written anywhere on this Mac.
set -euo pipefail

HOST=${TIDEPOOL_SSH_HOST:-hbrook-nas-claude}
DIR=${TIDEPOOL_DIR:-/volume1/docker/fun-homelab-tool}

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
  printf 'DIR=%q\n' "$DIR"
  cat <<'EOF'
set -euo pipefail
cd "$DIR"
grep -q '^#\? *TIDEPOOL_HA_TOKEN=' .env || { echo "No TIDEPOOL_HA_TOKEN line in .env"; exit 1; }
cp .env .env.bak-before-music
export T
awk '
  /^# TIDEPOOL_HA_URL=/     { sub(/^# /, "") }
  /^# TIDEPOOL_HA_PLAYERS=/ { sub(/^# /, "") }
  /^#? ?TIDEPOOL_HA_TOKEN=/ { print "TIDEPOOL_HA_TOKEN=" ENVIRON["T"]; next }
  { print }
' .env > .env.new
mv .env.new .env
chmod 600 .env
echo "Music settings now on:"
grep -E '^TIDEPOOL_HA_(URL|PLAYERS)=' .env
grep -q '^TIDEPOOL_HA_TOKEN=.' .env && echo "TIDEPOOL_HA_TOKEN=(set)"
docker compose up -d 2>&1 | tail -2
sleep 8
docker logs --since 20s tidepool 2>&1 | grep -iE 'home assistant|music|ha ' | tail -5 || true
EOF
} | ssh "$HOST" bash -s

unset T
echo "Done. Open the aquarium: when the kitchen speaker plays music, a now-playing card appears."
