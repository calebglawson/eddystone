#!/usr/bin/env bash
# Sets up Eddystone for local use. Safe to re-run: it keeps an existing config, token and models.
#   scripts/setup.sh           config, Postgres, eddystone-ui checkout and npm install
#   scripts/setup.sh --voice   also local dictation (Whisper) and spoken replies (Kokoro)
#   scripts/setup.sh --search  also history search by meaning (a small CPU embedding server)
set -euo pipefail

cd "$(dirname "$0")/.."
ROOT=$PWD
UI="$ROOT/../eddystone-ui"
UI_REPO=${EDDYSTONE_UI_REPO:-https://github.com/calebglawson/eddystone-ui.git}
# The UI release that matches this checkout: UI_VERSION on a release tag, main otherwise.
# Override with EDDYSTONE_UI_REF.
if git describe --tags --exact-match >/dev/null 2>&1; then
  UI_REF=${EDDYSTONE_UI_REF:-$(cat UI_VERSION)}
else
  UI_REF=${EDDYSTONE_UI_REF:-main}
fi
CONFIG=.eddystone_config.json
VOICE=0
SEARCH=0
for arg in "$@"; do
  case $arg in
    --voice) VOICE=1 ;;
    --search) SEARCH=1 ;;
    -h|--help) sed -n 2,5p "$0"; exit 0 ;;
    *) echo "unknown option: $arg" >&2; exit 2 ;;
  esac
done

step() { printf '\n==> %s\n' "$*"; }
need() { command -v "$1" >/dev/null || { echo "missing: $1 ($2)" >&2; exit 1; }; }

# Reads or sets a top-level key of the JSON config with node, which the UI needs anyway.
cfg_get() { node -e 'const c=require(process.argv[1]);process.stdout.write(String(c[process.argv[2]]??""))' "$ROOT/$CONFIG" "$1"; }
cfg_set() {
  node -e 'const fs=require("fs"),[f,k,v]=process.argv.slice(1),c=JSON.parse(fs.readFileSync(f));c[k]=v;fs.writeFileSync(f,JSON.stringify(c,null,2)+"\n")' "$ROOT/$CONFIG" "$1" "$2"
}
# Sets KEY=value in a dotenv file, replacing an existing line.
env_set() {
  local file=$1 key=$2 value=$3
  touch "$file"
  grep -v "^$key=" "$file" > "$file.tmp" || true
  echo "$key=$value" >> "$file.tmp"
  mv "$file.tmp" "$file"
}

step "Checking tools"
need docker "https://docs.docker.com/get-docker/"
need go "https://go.dev/dl/ (1.27 or newer)"
need node "https://nodejs.org/ (20 or newer)"
need npm "comes with Node"
need git "https://git-scm.com/"
need curl "your package manager"
docker compose version >/dev/null || { echo "missing: docker compose v2" >&2; exit 1; }

step "Config ($CONFIG)"
if [[ -f $CONFIG ]]; then
  echo "keeping existing $CONFIG"
else
  cp config.example.json "$CONFIG"
  chmod 600 "$CONFIG"
  cfg_set api_token "$(node -e 'process.stdout.write(require("crypto").randomBytes(32).toString("hex"))')"
  cfg_set whisper_url ""
  cfg_set tts_url ""
  echo "wrote $CONFIG with a new api_token"
fi
TOKEN=$(cfg_get api_token)
[[ ${#TOKEN} -ge 32 ]] || { echo "api_token in $CONFIG is missing or too short; set it with: openssl rand -hex 32" >&2; exit 1; }
env_set .env EDDYSTONE_API_TOKEN "$TOKEN"   # for `docker compose --profile full`
chmod 600 .env

step "Postgres"
docker compose up -d --wait postgres

step "eddystone-ui"
if [[ -d $UI/.git ]]; then
  echo "found $UI"
else
  git clone "$UI_REPO" "$UI"
  git -C "$UI" checkout -q "$UI_REF"
  echo "eddystone-ui at $UI_REF"
fi
env_set "$UI/.env.local" EDDYSTONE_DEV_API_TOKEN "$TOKEN"
chmod 600 "$UI/.env.local"
(cd "$UI" && npm ci --no-audit --no-fund)

wait_for() { for _ in $(seq 1 360); do curl -fs -o /dev/null "$1" && return 0; sleep 1; done; echo "timed out waiting for $1" >&2; return 1; }

if [[ $VOICE == 1 ]]; then
  step "Voice: checking for an NVIDIA GPU in Docker"
  if command -v nvidia-smi >/dev/null && docker run --rm --gpus all ubuntu nvidia-smi >/dev/null 2>&1; then
    echo "GPU found: using CUDA images"
    env_set .env COMPOSE_FILE docker-compose.yml:docker-compose.gpu.yml
  else
    echo "no usable GPU: using CPU images (slower, still works)"
    grep -v '^COMPOSE_FILE=' .env > .env.tmp || true; mv .env.tmp .env
  fi

  step "Voice: models (downloaded once into data/voice)"
  mkdir -p data/voice/whisper
  for m in \
    "ggml-large-v3-turbo.bin https://huggingface.co/ggerganov/whisper.cpp/resolve/main/ggml-large-v3-turbo.bin" \
    "ggml-silero-v6.2.0.bin https://huggingface.co/ggml-org/whisper-vad/resolve/main/ggml-silero-v6.2.0.bin"; do
    set -- $m
    if [[ -s data/voice/whisper/$1 ]]; then echo "have $1"; else curl -fL --progress-bar -o "data/voice/whisper/$1.part" "$2" && mv "data/voice/whisper/$1.part" "data/voice/whisper/$1"; fi
  done

  deploy/voice/fetch-voices.sh data/voice/kokoro-voices

  step "Voice: starting containers"
  docker compose --profile voice up -d whisper tts
  cfg_set whisper_url "http://127.0.0.1:8178"
  cfg_set tts_url "http://127.0.0.1:8880"

  step "Voice: smoke test (the first start can take a few minutes)"
  wait_for http://127.0.0.1:8178/
  wait_for http://127.0.0.1:8880/v1/audio/voices
  sample=data/voice/jfk.wav
  [[ -s $sample ]] || curl -fsL -o "$sample" https://github.com/ggml-org/whisper.cpp/raw/refs/heads/master/samples/jfk.wav
  curl -fs 127.0.0.1:8178/inference -F file=@"$sample" -F response_format=json | grep -qi "country" && echo "dictation works"
  curl -fs 127.0.0.1:8880/v1/audio/speech -H 'Content-Type: application/json' \
    -d '{"model":"kokoro","input":"Hello from Eddy.","voice":"af_heart","response_format":"mp3"}' -o /dev/null && echo "spoken replies work"
fi

if [[ $SEARCH == 1 ]]; then
  step "Search by meaning: model (downloaded once into data/search)"
  deploy/search/fetch-model.sh data/search
  step "Search by meaning: starting the embedding server"
  docker compose --profile search up -d embed
  wait_for http://127.0.0.1:8181/health
  curl -fs 127.0.0.1:8181/v1/embeddings -H 'Content-Type: application/json' -d '{"input":["search_query: hello"]}' | grep -q '"embedding"' && echo "embeddings work"
  cfg_set embed_url "http://127.0.0.1:8181"
fi

step "Done"
if [[ -z $(cfg_get anthropic_api_key) && -z ${ANTHROPIC_API_KEY:-} ]]; then
  echo "Add your Anthropic API key: set \"anthropic_api_key\" in $CONFIG, or export ANTHROPIC_API_KEY."
fi
cat <<MSG
Start the API:   make dev
Start the UI:    cd ../eddystone-ui && npm run dev    (then open http://localhost:5173)
MSG
