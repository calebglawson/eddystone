#!/usr/bin/env bash
# Installs the embedding server for search by meaning on a systemd server. Safe to re-run:
# an existing model, unit and config value are kept unless --force is given.
#   sudo deploy/search/install.sh [--config /etc/eddystone/eddystone_config.json] [--force]
set -euo pipefail

cd "$(dirname "$0")"
CONFIG=/etc/eddystone/eddystone_config.json
FORCE=0
while [[ $# -gt 0 ]]; do
  case $1 in
    --config) CONFIG=$2; shift ;;
    --force) FORCE=1 ;;
    -h|--help) sed -n 2,4p "$0"; exit 0 ;;
    *) echo "unknown option: $1" >&2; exit 2 ;;
  esac
  shift
done
[[ $EUID -eq 0 ]] || { echo "run as root (sudo)" >&2; exit 1; }
command -v docker >/dev/null || { echo "install Docker first" >&2; exit 1; }

UNIT=eddystone-embed.service
URL=http://127.0.0.1:8181
./fetch-model.sh /var/lib/eddystone-search
if [[ -f /etc/systemd/system/$UNIT && $FORCE == 0 ]] && ! cmp -s "$UNIT" "/etc/systemd/system/$UNIT"; then
  echo "keeping your changed /etc/systemd/system/$UNIT (use --force to replace)"
else
  install -m 644 "$UNIT" /etc/systemd/system/
fi
docker pull "$(grep -o 'ghcr.io/ggml-org/llama.cpp:[^ ]*' "/etc/systemd/system/$UNIT")"
systemctl daemon-reload
systemctl enable "$UNIT"
systemctl restart "$UNIT"

echo "waiting for the server"
for i in $(seq 1 60); do curl -fs -o /dev/null "$URL/health" && break; sleep 1; done
curl -fs "$URL/v1/embeddings" -H 'Content-Type: application/json' -d '{"input":["search_query: hello"]}' | grep -q '"embedding"' \
  || { echo "the embedding server isn't answering: journalctl -u $UNIT" >&2; exit 1; }
echo "embedding server works"

if [[ ! -f $CONFIG ]]; then
  echo "no config at $CONFIG; set embed_url to $URL yourself"
  exit 0
fi
current=$(python3 -c 'import json,sys;print(json.load(open(sys.argv[1])).get("embed_url",""))' "$CONFIG")
if [[ -n $current && $FORCE == 0 ]]; then
  echo "keeping embed_url=$current"
else
  python3 -c 'import json,sys;f,v=sys.argv[1:];c=json.load(open(f));c["embed_url"]=v;open(f,"w").write(json.dumps(c,indent=2)+"\n")' "$CONFIG" "$URL"
  echo "set embed_url=$URL"
fi
echo "Restart eddystone-api to pick up the change: systemctl restart eddystone-api"
