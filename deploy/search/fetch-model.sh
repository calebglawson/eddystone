#!/usr/bin/env bash
# Downloads the embedding model (nomic-embed-text-v1.5, Apache 2.0, 140 MB) into a folder, once.
#   deploy/search/fetch-model.sh <folder>
set -euo pipefail
DIR=${1:?usage: fetch-model.sh <folder>}
FILE=nomic-embed-text-v1.5.Q8_0.gguf
SHA=3e24342164b3d94991ba9692fdc0dd08e3fd7362e0aacc396a9a5c54a544c3b7
URL=https://huggingface.co/nomic-ai/nomic-embed-text-v1.5-GGUF/resolve/0188c9bf409793f810680a5a431e7b899c46104c/$FILE

mkdir -p "$DIR"
if [[ -s $DIR/$FILE ]]; then echo "have $FILE"; exit 0; fi
curl -fL --progress-bar -o "$DIR/$FILE.part" "$URL"
echo "$SHA  $DIR/$FILE.part" | sha256sum -c --quiet || { rm -f "$DIR/$FILE.part"; echo "$FILE: checksum mismatch" >&2; exit 1; }
chmod 644 "$DIR/$FILE.part"
mv "$DIR/$FILE.part" "$DIR/$FILE"
