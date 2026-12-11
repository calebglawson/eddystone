#!/usr/bin/env bash
# Downloads the extra Kokoro voices listed in kokoro-voices.txt into $1, checking each
# file's sha256. Files already there with the right hash are kept.
#   deploy/voice/fetch-voices.sh <dir>
set -euo pipefail
list="$(dirname "$0")/kokoro-voices.txt"
dir=$1
commit=$(sed -n 's/^# commit //p' "$list")
mkdir -p "$dir"
grep -v '^#' "$list" | while read -r file sum; do
  [[ -n $file ]] || continue
  if [[ -s $dir/$file ]] && echo "$sum  $dir/$file" | sha256sum -c --status; then echo "have $file"; continue; fi
  curl -fsSL -o "$dir/$file.part" "https://raw.githubusercontent.com/n33kos/kokoro-voices/$commit/voices/$file"
  if ! echo "$sum  $dir/$file.part" | sha256sum -c --status; then
    rm -f "$dir/$file.part"; echo "checksum mismatch for $file; not installed" >&2; exit 1
  fi
  mv "$dir/$file.part" "$dir/$file"; echo "got $file"
done
