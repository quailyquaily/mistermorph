#!/bin/sh
# Runs the console's tests, one `nsh test` per test file, several at a time: a test waits on real
# time far more than it computes, and each file's apps are its own, so the files do not disturb
# each other. One after another the suite takes about a quarter of an hour. Each file runs in a
# folder of its own (scripts/test-file.sh), where nsh bundles its apps: in the app's own folder the
# files overwrite each other's bundles. The longest files start first: a file's time is kept in
# .nsh/test/durations for the next run, and a file without one counts as the longest.
#
# Usage: scripts/test.sh [test file ...]   (default: every tests/*.test.tsx)
#   JOBS=8 scripts/test.sh                 files at a time (default: the machine's cores)
#   WEB_TESTS=0 scripts/test.sh            without the run in Chrome (`nsh test --target web`)
#   AGAIN_JOBS=4 scripts/test.sh           second runs and Chrome runs at a time (default: 4)
# A failed file's output is printed, and all of it is kept in the folder named at the end.
set -eu
app=$(cd "$(dirname "$0")/.." && pwd)
cd "$app"
jobs=${JOBS:-$(getconf _NPROCESSORS_ONLN 2>/dev/null || echo 4)}
# The second runs of failed files and the runs in Chrome go fewer at a time: they are there to be
# undisturbed, and a Chrome each is heavier than a test app.
again_jobs=${AGAIN_JOBS:-4}
logs=$(mktemp -d)
all=0
web_files=""
if [ $# -eq 0 ]; then
  all=1
  set -- tests/*.test.tsx
  for file in tests/chat-image-paste-web.test.tsx tests/web/*.test.tsx; do
    [ ! -e "$file" ] || web_files="$web_files $file"
  done
  total_files=$#
else
  total_files=$#
  headless_files=""
  for file in "$@"; do
    case "$file" in
      tests/web/* | */tests/web/* | tests/chat-image-paste-web.test.tsx | */tests/chat-image-paste-web.test.tsx)
        web_files="$web_files $file"
        ;;
      *)
        headless_files="$headless_files
$file"
        ;;
    esac
  done
  OLD_IFS=$IFS
  IFS='
'
  # shellcheck disable=SC2086
  set -- $headless_files
  IFS=$OLD_IFS
fi
started=$(date +%s)
# Fixtures too large to commit (a 19 MiB pasted image): written once, kept for the next run.
node scripts/make-paste-fixtures.mjs
# With the whole suite, its plain checks (node --test) and its files in Chrome run beside the
# headless files, which leave most of the machine idle while they wait; their failures are told
# at the end.
#   scripts/ui-components-inventory: the UI component gallery's inventory against the sources (a
#     new component must be listed there, pages/ui-components/inventory.js);
#   scripts/color-steps: the colours' tints against their steps;
#   scripts/type-scale: the text sizes, all of them tokens the font size setting scales;
#   scripts/testflight-submit, scripts/play-upload: the TestFlight submission and the Google Play
#     upload against fakes of App Store Connect and the Android Publisher API;
#   scripts/image-clip: every Image clipping its source;
#   lib/qrScannerPage: the QR scanner's page, which runs in a web view no test here opens, against
#     a browser made of fakes;
#   scripts/logo-marks: the provider and model marks against their artwork and the themes;
#   lib/core/solo-overview: what Solo's dashboard and its overviews list;
#   lib/core/avatar-identity: the avatars' names, put together from their parts in each language;
#   lib/pluginCanvasGuard: the script a plugin canvas's web view runs before its page, against a
#     document made of fakes;
#   lib/core/models-library: the Models page's arithmetic, what a request costs on each model;
#   scripts/intl-new: every Intl formatter made with `new`, which the apps' engine needs;
#   scripts/elevation: every elevation drop shadow goes through components/elevation.ts (no stray shadowColor());
#   scripts/dev-proxy: the dev proxy's WebSocket forwarding, for hot reload and the task streams;
#   lib/core/stream-smoother: the stream pacer's Unicode and Markdown fence boundaries.
#   lib/core/request-error: a failed request's type, and where a failed login belongs by it.
checks="scripts/ui-components-inventory scripts/color-steps scripts/type-scale scripts/testflight-submit
  scripts/play-upload scripts/image-clip lib/qrScannerPage scripts/logo-marks lib/core/solo-overview
  lib/core/avatar-identity lib/core/models-library scripts/intl-new scripts/elevation scripts/dev-proxy
  lib/core/stream-smoother lib/core/request-error lib/core/session-activity lib/core/relayE2E lib/pluginCanvasGuard
  lib/core/chat-away-recaps"
background=""
if [ "$all" -eq 1 ]; then
  for check in $checks; do
    log="$logs/node-$(basename "$check").log"
    if node --test "$check.test.mjs" >"$log" 2>&1; then
      echo "ok    $check.test.mjs"
    else
      touch "$log.failed"
    fi
  done &
  background="$background $!"
fi
# In a real browser (`nsh test --target web`: the installed Chrome, Edge or Chromium, headless):
# the pasted images, where a paste is a ClipboardEvent the page's runtime reads, and the contacts'
# photos (tests/web/), which a headless run never loads. WEB_TESTS=0 skips them on a machine without
# one, and says so. A long TMPDIR (a factory run's own folder, for one) makes Chrome refuse to
# start: the sockets it makes there need a path of at most about 107 bytes, and its own folder and
# socket names take some 41 of them. Chrome then runs through a short link in /tmp to that folder,
# so what it writes still lands there; the link goes when the script ends.
if [ -n "$web_files" ]; then
  web_tmpdir=${TMPDIR:-/tmp}
  if [ "${#web_tmpdir}" -gt 48 ]; then
    web_link=$(mktemp -u /tmp/nsh.XXXXXX)
    ln -s "$web_tmpdir" "$web_link"
    trap 'rm -f "$web_link"' EXIT
    web_tmpdir=$web_link
  fi
  if [ "${WEB_TESTS:-1}" = 0 ]; then
    for file in $web_files; do
      echo "skip  $file in Chrome (WEB_TESTS=0)"
    done
    web_files=""
  else
    printf '%s\n' $web_files | LOGS="$logs" TMPDIR="$web_tmpdir" xargs -P "$again_jobs" -I {} sh -c '
      log="$LOGS/web-$(printf "%s" "$1" | tr "/ " "__").log"
      if scripts/test-file.sh "$1" --target web >"$log" 2>&1; then
        echo "ok    $1 in Chrome  $(tail -n 1 "$log" | sed "s/^[^(]*//")"
      else
        printf "%s\n" "$1" >"$log.failed"
      fi
    ' sh {} &
    background="$background $!"
  fi
fi
durations=.nsh/test/durations
mkdir -p .nsh/test
touch "$durations"
if [ "$#" -gt 0 ]; then
  printf '%s\n' "$@" | awk 'FILENAME == ARGV[1] { took[$2] = $1; next } { print ($0 in took ? took[$0] : 1000000), $0 }' "$durations" - |
    sort -k1,1nr -k2 | cut -d" " -f2- | LOGS="$logs" xargs -P "$jobs" -I {} sh -c '
    log="$LOGS/headless-$(printf "%s" "$1" | tr "/ " "__").log"
    started=$(date +%s)
    if scripts/test-file.sh "$1" --web-host tests/noHost.js >"$log" 2>&1; then
      echo "ok    $1  $(tail -n 1 "$log" | sed "s/^[^(]*//")"
    else
      echo "FAIL  $1"
      printf "%s\n" "$1" >"$log.failed"
    fi
    echo "$(($(date +%s) - started)) $1" >>"$LOGS/durations"
  ' sh {} || true
  # A file that did not run at all fails like one that did, and runs again below.
  for file in "$@"; do
    log="$logs/headless-$(printf "%s" "$file" | tr "/ " "__").log"
    [ -e "$log" ] || { echo "FAIL  $file  (it did not run)"; : >"$log"; printf "%s\n" "$file" >"$log.failed"; }
  done
fi
# This run's times in place of the last ones', and none of files that are gone.
if [ -s "$logs/durations" ]; then
  awk 'FILENAME == ARGV[1] { took[$2] = $1; next } !($2 in took) { print } END { for (file in took) print took[file], file }' \
    "$logs/durations" "$durations" | sort -k2 | while read -r took file; do
    [ ! -e "$file" ] || echo "$took $file"
  done >"$logs/durations.all"
  mv "$logs/durations.all" "$durations"
fi
# The checks and the first runs in Chrome are done before the second runs, which want the machine.
for pid in $background; do
  wait "$pid" || true
done
# A few tests look at a frame right after a change, and miss it when the machine is busy: the
# files that failed run once more, a few at a time, and those that fail again once more by
# themselves. A file fails only if it fails that last time.
ls "$logs"/headless-*.log.failed >/dev/null 2>&1 && cat "$logs"/headless-*.log.failed |
  LOGS="$logs" xargs -P "$again_jobs" -I {} sh -c '
  log="$LOGS/headless-$(printf "%s" "$1" | tr "/ " "__").log"
  if scripts/test-file.sh "$1" --web-host tests/noHost.js >"$log.again" 2>&1; then
    echo "ok    $1  on a second run, after failing beside the others"
    rm -f "$log.failed"
  fi
' sh {} || true
failed=0
for mark in "$logs"/headless-*.log.failed; do
  [ -e "$mark" ] || continue
  log=${mark%.failed}
  file=$(cat "$mark")
  if scripts/test-file.sh "$file" --web-host tests/noHost.js >"$log.alone" 2>&1; then
    echo "ok    $file  on its own, after failing twice beside the others"
    continue
  fi
  failed=$((failed + 1))
  echo
  echo "---- $file"
  cat "$log.alone"
done
# The plain checks that failed.
for mark in "$logs"/node-*.log.failed; do
  [ -e "$mark" ] || continue
  failed=$((failed + 1))
  echo
  echo "---- $(basename "${mark%.log.failed}" | sed "s/^node-//") (node --test)"
  cat "${mark%.failed}"
done
# A file that failed in Chrome beside the others runs once more by itself.
for mark in "$logs"/web-*.log.failed; do
  [ -e "$mark" ] || continue
  log=${mark%.failed}
  file=$(cat "$mark")
  if TMPDIR="$web_tmpdir" scripts/test-file.sh "$file" --target web >"$log.alone" 2>&1; then
    echo "ok    $file in Chrome  on its own, after failing beside the others"
    continue
  fi
  failed=$((failed + 1))
  echo
  echo "---- $file in Chrome"
  cat "$log.alone"
done
echo
echo "$total_files files, $failed failed, $(($(date +%s) - started))s (output: $logs)"
[ "$failed" -eq 0 ]
