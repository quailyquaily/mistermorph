#!/bin/sh
# Runs the console's tests, one `nsh test` per test file, several at a time: a test waits on real
# time far more than it computes, and each file's apps are its own, so the files do not disturb
# each other. One after another the suite takes about a quarter of an hour.
#
# Usage: scripts/test.sh [test file ...]   (default: every tests/*.test.tsx)
#   JOBS=8 scripts/test.sh                 files at a time (default: the machine's cores)
#   WEB_TESTS=0 scripts/test.sh            without the run in Chrome (`nsh test --target web`)
# A failed file's output is printed, and all of it is kept in the folder named at the end.
set -eu
app=$(cd "$(dirname "$0")/.." && pwd)
cd "$app"
jobs=${JOBS:-$(getconf _NPROCESSORS_ONLN 2>/dev/null || echo 4)}
logs=$(mktemp -d)
all=0
[ $# -gt 0 ] || { all=1; set -- tests/*.test.tsx; }
started=$(date +%s)
# Fixtures too large to commit (a 19 MiB pasted image): written once, kept for the next run.
node scripts/make-paste-fixtures.mjs
printf '%s\n' "$@" | LOGS="$logs" xargs -P "$jobs" -I {} sh -c '
  log="$LOGS/$(basename "$1").log"
  if nsh test --web-host tests/noHost.js "$1" >"$log" 2>&1; then
    echo "ok    $1  $(tail -n 1 "$log" | sed "s/^[^(]*//")"
  else
    echo "FAIL  $1"
    touch "$log.failed"
  fi
' sh {} || true
# A few tests look at a frame right after a change, and miss it when the machine is busy: a file
# that failed runs once more by itself, and fails only if it fails again.
failed=0
for mark in "$logs"/*.failed; do
  [ -e "$mark" ] || continue
  log=${mark%.failed}
  file="tests/$(basename "$log" .log)"
  if nsh test --web-host tests/noHost.js "$file" >"$log.again" 2>&1; then
    echo "ok    $file  on its own, after failing beside the others"
    continue
  fi
  failed=$((failed + 1))
  echo
  echo "---- $file"
  cat "$log.again"
done
# With the whole suite: the UI component gallery's inventory against the sources (a new component
# must be listed there, pages/ui-components/inventory.js).
if [ "$all" -eq 1 ]; then
  if node --test scripts/ui-components-inventory.test.mjs >"$logs/ui-components-inventory.log" 2>&1; then
    echo "ok    scripts/ui-components-inventory.test.mjs"
  else
    failed=$((failed + 1))
    echo
    echo "---- scripts/ui-components-inventory.test.mjs"
    cat "$logs/ui-components-inventory.log"
  fi
fi
# And the colours' tints against their steps (scripts/color-steps.test.mjs).
if [ "$all" -eq 1 ]; then
  if node --test scripts/color-steps.test.mjs >"$logs/color-steps.log" 2>&1; then
    echo "ok    scripts/color-steps.test.mjs"
  else
    failed=$((failed + 1))
    echo
    echo "---- scripts/color-steps.test.mjs"
    cat "$logs/color-steps.log"
  fi
fi
# And the text sizes, all of them tokens the font size setting scales (scripts/type-scale.test.mjs).
if [ "$all" -eq 1 ]; then
  if node --test scripts/type-scale.test.mjs >"$logs/type-scale.log" 2>&1; then
    echo "ok    scripts/type-scale.test.mjs"
  else
    failed=$((failed + 1))
    echo
    echo "---- scripts/type-scale.test.mjs"
    cat "$logs/type-scale.log"
  fi
fi
# And the TestFlight submission against a fake App Store Connect (scripts/testflight-submit.test.mjs).
if [ "$all" -eq 1 ]; then
  if node --test scripts/testflight-submit.test.mjs >"$logs/testflight-submit.log" 2>&1; then
    echo "ok    scripts/testflight-submit.test.mjs"
  else
    failed=$((failed + 1))
    echo
    echo "---- scripts/testflight-submit.test.mjs"
    cat "$logs/testflight-submit.log"
  fi
fi
# And every Image clipping its source (scripts/image-clip.test.mjs).
if [ "$all" -eq 1 ]; then
  if node --test scripts/image-clip.test.mjs >"$logs/image-clip.log" 2>&1; then
    echo "ok    scripts/image-clip.test.mjs"
  else
    failed=$((failed + 1))
    echo
    echo "---- scripts/image-clip.test.mjs"
    cat "$logs/image-clip.log"
  fi
fi
# And the QR scanner's page (lib/qrScannerPage.js), which runs in a web view no test here opens:
# against a browser made of fakes.
if [ "$all" -eq 1 ]; then
  if node --test lib/qrScannerPage.test.mjs >"$logs/qr-scanner-page.log" 2>&1; then
    echo "ok    lib/qrScannerPage.test.mjs"
  else
    failed=$((failed + 1))
    echo
    echo "---- lib/qrScannerPage.test.mjs"
    cat "$logs/qr-scanner-page.log"
  fi
fi
# And the provider and model marks against their artwork and the themes (scripts/logo-marks.test.mjs).
if [ "$all" -eq 1 ]; then
  if node --test scripts/logo-marks.test.mjs >"$logs/logo-marks.log" 2>&1; then
    echo "ok    scripts/logo-marks.test.mjs"
  else
    failed=$((failed + 1))
    echo
    echo "---- scripts/logo-marks.test.mjs"
    cat "$logs/logo-marks.log"
  fi
fi
# And the job calendar's rules (components/todo/calendar-runs.js): what folds, what is planned.
if [ "$all" -eq 1 ]; then
  if node --test components/todo/calendar-runs.test.mjs >"$logs/calendar-runs.log" 2>&1; then
    echo "ok    components/todo/calendar-runs.test.mjs"
  else
    failed=$((failed + 1))
    echo
    echo "---- components/todo/calendar-runs.test.mjs"
    cat "$logs/calendar-runs.log"
  fi
fi
# And what Solo's dashboard and its overviews list (lib/core/solo-overview.js).
if [ "$all" -eq 1 ]; then
  if node --test lib/core/solo-overview.test.mjs >"$logs/solo-overview.log" 2>&1; then
    echo "ok    lib/core/solo-overview.test.mjs"
  else
    failed=$((failed + 1))
    echo
    echo "---- lib/core/solo-overview.test.mjs"
    cat "$logs/solo-overview.log"
  fi
fi
# And the avatars' names, put together from their parts in each language (lib/core/avatar-identity.js).
if [ "$all" -eq 1 ]; then
  if node --test lib/core/avatar-identity.test.mjs >"$logs/avatar-identity.log" 2>&1; then
    echo "ok    lib/core/avatar-identity.test.mjs"
  else
    failed=$((failed + 1))
    echo
    echo "---- lib/core/avatar-identity.test.mjs"
    cat "$logs/avatar-identity.log"
  fi
fi
# And the Models page's arithmetic: what a request costs on each model (lib/core/models-library.js).
if [ "$all" -eq 1 ]; then
  if node --test lib/core/models-library.test.mjs >"$logs/models-library.log" 2>&1; then
    echo "ok    lib/core/models-library.test.mjs"
  else
    failed=$((failed + 1))
    echo
    echo "---- lib/core/models-library.test.mjs"
    cat "$logs/models-library.log"
  fi
fi
# And every Intl formatter made with `new`, which the apps' engine needs (scripts/intl-new.test.mjs).
if [ "$all" -eq 1 ]; then
  if node --test scripts/intl-new.test.mjs >"$logs/intl-new.log" 2>&1; then
    echo "ok    scripts/intl-new.test.mjs"
  else
    failed=$((failed + 1))
    echo
    echo "---- scripts/intl-new.test.mjs"
    cat "$logs/intl-new.log"
  fi
fi
# And in a real browser (`nsh test --target web`: the installed Chrome, Edge or Chromium, headless):
# the pasted images, where a paste is a ClipboardEvent the page's runtime reads, and the contacts'
# photos (tests/web/), which a headless run never loads. WEB_TESTS=0 skips them on a machine without
# one, and says so. A long TMPDIR (a factory run's own folder, for one) makes Chrome refuse to
# start: the sockets it makes there need a path of at most about 107 bytes, and its own folder and
# socket names take some 41 of them. Chrome then runs through a short link in /tmp to that folder,
# so what it writes still lands there; the link goes when the script ends.
if [ "$all" -eq 1 ]; then
  web_tmpdir=${TMPDIR:-/tmp}
  if [ "${#web_tmpdir}" -gt 48 ]; then
    web_link=$(mktemp -u /tmp/nsh.XXXXXX)
    ln -s "$web_tmpdir" "$web_link"
    trap 'rm -f "$web_link"' EXIT
    web_tmpdir=$web_link
  fi
  for file in tests/chat-image-paste-web.test.tsx tests/web/*.test.tsx; do
    log="$logs/web-$(basename "$file" .test.tsx).log"
    if [ "${WEB_TESTS:-1}" = 0 ]; then
      echo "skip  $file in Chrome (WEB_TESTS=0)"
    elif TMPDIR="$web_tmpdir" nsh test --target web "$file" >"$log" 2>&1; then
      echo "ok    $file in Chrome  $(tail -n 1 "$log" | sed "s/^[^(]*//")"
    else
      failed=$((failed + 1))
      echo
      echo "---- $file in Chrome"
      cat "$log"
    fi
  done
fi
echo
echo "$# files, $failed failed, $(($(date +%s) - started))s (output: $logs)"
[ "$failed" -eq 0 ]
