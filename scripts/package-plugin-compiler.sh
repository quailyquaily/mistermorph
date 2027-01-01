#!/usr/bin/env bash
# Package the native compiler built on a Linux or macOS release runner.
set -euo pipefail
version="${GITHUB_REF_NAME:?expected a release tag}"
case "$(uname -s)-$(uname -m)" in
  Linux-x86_64) target=linux_amd64 ;;
  Linux-aarch64) target=linux_arm64 ;;
  Darwin-arm64) target=darwin_arm64 ;;
  *) echo "Unsupported compiler release host" >&2; exit 1 ;;
esac

compiler=morph-plugin-compiler
asset="${compiler}_${version#v}_${target}.tar.gz"
out=dist/release-upload
mkdir -p "$out"
dist/"$compiler" <plugins/showcase-v2/canvas/Page.tsx >dist/showcase-v2.js
test -s dist/showcase-v2.js
if [[ "$target" == darwin_arm64 ]]; then
  REQUIRE_MACOS_SIGNING=true ./scripts/macos-sign-cli.sh "dist/$compiler" "$target"
fi
tar -czf "$out/$asset" LICENSE -C dist "$compiler"
(cd "$out" && shasum -a 256 "$asset" >"$asset.sha256")
