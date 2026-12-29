#!/bin/sh
# Optional source downloads. Run from c/. No binary packages are installed.
set -eu
mkdir -p build
cd build
curl -fsSL https://www.sqlite.org/2025/sqlite-amalgamation-3500400.zip -o sqlite.zip
curl -fsSL https://bellard.org/quickjs/quickjs-2025-09-13-2.tar.xz -o quickjs.tar.xz
sha256sum -c <<'SUMS'
1d3049dd0f830a025a53105fc79fd2ab9431aea99e137809d064d8ee8356b032  sqlite.zip
996c6b5018fc955ad4d06426d0e9cb713685a00c825aa5c0418bd53f7df8b0b4  quickjs.tar.xz
SUMS
unzip -nq sqlite.zip
tar -xf quickjs.tar.xz --skip-old-files
