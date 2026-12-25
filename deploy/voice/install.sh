#!/usr/bin/env bash
# Installs the on-demand voice services on a systemd server (steps 1-4 of README.md here).
# Safe to re-run: existing models, units and config values are kept unless --force is given.
#   sudo deploy/voice/install.sh [--config /etc/eddystone/eddystone_config.json] [--force]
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

step() { printf '\n==> %s\n' "$*"; }
MODELS=/var/lib/eddystone-voice/whisper

step "1. Docker with GPU access"
command -v docker >/dev/null || { echo "install Docker first" >&2; exit 1; }
if ! docker run --rm --gpus all ubuntu nvidia-smi >/dev/null 2>&1; then
  echo "Docker can't reach a GPU. Install the NVIDIA Container Toolkit:" >&2
  echo "  https://docs.nvidia.com/datacenter/cloud-native/container-toolkit/install-guide.html" >&2
  exit 1
fi
echo "GPU OK"

step "2. Models and images"
mkdir -p "$MODELS"
fetch() {
  if [[ -s $MODELS/$1 && $FORCE == 0 ]]; then echo "have $1"; return; fi
  curl -fL --progress-bar -o "$MODELS/$1.part" "$2" && mv "$MODELS/$1.part" "$MODELS/$1"
}
fetch ggml-large-v3-turbo.bin https://huggingface.co/ggerganov/whisper.cpp/resolve/main/ggml-large-v3-turbo.bin
fetch ggml-silero-v6.2.0.bin https://huggingface.co/ggml-org/whisper-vad/resolve/main/ggml-silero-v6.2.0.bin
./fetch-voices.sh /var/lib/eddystone-voice/kokoro-voices
docker pull ghcr.io/ggml-org/whisper.cpp:main-cuda-868e55578ea5f69550c046da22aefe11dc6e04c0
docker pull ghcr.io/remsky/kokoro-fastapi-gpu:v0.10.0

step "3. systemd units"
for unit in eddystone-*.socket eddystone-*.service; do
  if [[ -f /etc/systemd/system/$unit && $FORCE == 0 ]] && ! cmp -s "$unit" "/etc/systemd/system/$unit"; then
    echo "keeping your changed /etc/systemd/system/$unit (use --force to replace)"
  else
    install -m 644 "$unit" /etc/systemd/system/
  fi
done
systemctl daemon-reload
systemctl enable --now eddystone-whisper.socket eddystone-tts.socket

step "4. Config ($CONFIG)"
if [[ -f $CONFIG ]]; then
  for kv in whisper_url=http://127.0.0.1:8178 tts_url=http://127.0.0.1:8880; do
    key=${kv%%=*} value=${kv#*=}
    current=$(python3 -c 'import json,sys;print(json.load(open(sys.argv[1])).get(sys.argv[2],""))' "$CONFIG" "$key")
    if [[ -n $current && $FORCE == 0 ]]; then
      echo "keeping $key=$current"
    else
      python3 -c 'import json,sys;f,k,v=sys.argv[1:];c=json.load(open(f));c[k]=v;open(f,"w").write(json.dumps(c,indent=2)+"\n")' "$CONFIG" "$key" "$value"
      echo "set $key=$value"
    fi
  done
  echo "Restart eddystone-api to pick up the change: systemctl restart eddystone-api"
else
  echo "no config at $CONFIG; set whisper_url and tts_url yourself"
fi

step "Check"
echo "Run the commands under \"Check\" in deploy/voice/README.md. The first call includes a cold start."
