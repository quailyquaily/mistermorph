#!/bin/sh
# Pinned source downloads. Run from c/. No binary packages are installed.
set -eu
mkdir -p build
cd build
if [ "${1:-}" = yaml ]; then
    curl -fsSL https://pyyaml.org/download/libyaml/yaml-0.2.5.tar.gz -o yaml.tar.gz
    echo 'c642ae9b75fee120b2d96c712538bd2cf283228d2337df2cf2988e3c02678ef4  yaml.tar.gz' | sha256sum -c -
    tar -xzf yaml.tar.gz --skip-old-files
    exit 0
fi
if [ "${1:-}" = zlib ]; then
    curl -fsSL https://zlib.net/fossils/zlib-1.3.1.tar.gz -o zlib.tar.gz
    echo '9a93b2b7dfdac77ceba5a558a580e74667dd6fede4585b91eefb60f03b72df23  zlib.tar.gz' | sha256sum -c -
    tar -xzf zlib.tar.gz --skip-old-files
    exit 0
fi
if [ "${1:-}" != js ]; then
    curl -fsSL https://www.sqlite.org/2025/sqlite-amalgamation-3500400.zip -o sqlite.zip
sha256sum -c <<'SUMS'
1d3049dd0f830a025a53105fc79fd2ab9431aea99e137809d064d8ee8356b032  sqlite.zip
SUMS
    unzip -nq sqlite.zip
    if [ "${1:-}" = sqlite ]; then exit 0; fi
fi
curl -fsSL https://bellard.org/quickjs/quickjs-2025-09-13-2.tar.xz -o quickjs.tar.xz
sha256sum -c <<'SUMS'
996c6b5018fc955ad4d06426d0e9cb713685a00c825aa5c0418bd53f7df8b0b4  quickjs.tar.xz
SUMS
tar -xf quickjs.tar.xz --skip-old-files
