#!/usr/bin/env bash
set -euo pipefail

# Usage: scripts/stage-console-assets.sh [SOURCE_DIR]
# Copies the built Console (default: web/console-nsh/dist, from
# web/console-nsh/scripts/build-web.sh) into the folder the backend embeds.

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
SOURCE_DIR="${1:-${ROOT_DIR}/web/console-nsh/dist}"
TARGET_DIR="${ROOT_DIR}/cmd/mistermorph/consolecmd/static"

if [[ ! -f "${SOURCE_DIR}/index.html" ]]; then
  echo "missing ${SOURCE_DIR}/index.html; build the console first (web/console-nsh/scripts/build-web.sh)" >&2
  exit 1
fi

mkdir -p "${TARGET_DIR}"
find "${TARGET_DIR}" -mindepth 1 -maxdepth 1 ! -name '.gitkeep' -exec rm -rf {} +
cp -R "${SOURCE_DIR}/." "${TARGET_DIR}/"

if [[ ! -f "${TARGET_DIR}/index.html" ]]; then
  echo "failed to stage console assets into ${TARGET_DIR}" >&2
  exit 1
fi

# Keep index.html editable for base-path substitution. For other assets
# with a gzip representation, embed only that representation.
find "${TARGET_DIR}" -type f -name '*.br' -delete
rm -f "${TARGET_DIR}/index.html.gz"
while IFS= read -r -d '' file; do
  if [[ ! -f "${file}.gz" ]]; then
    gzip -9 -n -k "${file}"
  fi
done < <(find "${TARGET_DIR}" -type f -size +1023c \
  \( -name '*.js' -o -name '*.mjs' -o -name '*.css' -o -name '*.svg' \
  -o -name '*.json' -o -name '*.webmanifest' -o -name '*.wasm' -o -name '*.txt' -o -name '*.ttf' \) -print0)

compressed=0
while IFS= read -r -d '' file; do
  raw="${file%.gz}"
  if [[ -f "${raw}" ]]; then
    rm -- "${raw}"
    compressed=$((compressed + 1))
  fi
done < <(find "${TARGET_DIR}" -type f -name '*.gz' -print0)

echo "Staged console assets:"
echo "  source: ${SOURCE_DIR}"
echo "  target: ${TARGET_DIR}"
echo "  gzipped: ${compressed} files"
