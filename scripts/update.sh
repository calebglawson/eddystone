#!/usr/bin/env bash
# Moves this repo and ../eddystone-ui to a matching release, so the API and UI fit together.
#   scripts/update.sh           the latest release (highest vX.Y.Z tag)
#   scripts/update.sh v0.1.0    a given release
#   scripts/update.sh main      the latest development commits of both (no compatibility promise)
# It only checks out code: rebuild and restart afterwards (README: Updating).
set -euo pipefail

cd "$(dirname "$0")/.."
UI=../eddystone-ui
[[ -d $UI/.git ]] || { echo "no checkout at $UI; run scripts/setup.sh first" >&2; exit 1; }

for repo in . "$UI"; do
  if [[ -n $(git -C "$repo" status --porcelain --untracked-files=no) ]]; then
    echo "$(cd "$repo" && pwd) has uncommitted changes; commit or stash them first" >&2
    exit 1
  fi
  git -C "$repo" fetch --quiet --tags origin
done

target=${1:-$(git tag --list 'v*' --sort=-v:refname | head -n 1)}
[[ -n $target ]] || { echo "no release tags found" >&2; exit 1; }

if [[ $target == main ]]; then
  git checkout --quiet main && git merge --quiet --ff-only origin/main
  git -C "$UI" checkout --quiet main && git -C "$UI" merge --quiet --ff-only origin/main
  echo "eddystone and eddystone-ui at main"
  exit 0
fi

git rev-parse --verify --quiet "refs/tags/$target" >/dev/null || { echo "no tag $target here" >&2; exit 1; }
ui_target=$(git show "$target:UI_VERSION")
git -C "$UI" rev-parse --verify --quiet "refs/tags/$ui_target" >/dev/null || { echo "eddystone-ui has no tag $ui_target" >&2; exit 1; }

git checkout --quiet "$target"
git -C "$UI" checkout --quiet "$ui_target"
echo "eddystone at $target, eddystone-ui at $ui_target"
