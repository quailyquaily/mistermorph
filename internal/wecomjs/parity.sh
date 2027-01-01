#!/usr/bin/env bash
# Holds the Go reference decoder (the test files of internal/wecom) to the cases of
# internal/wecomjs/testdata: the Go side of the comparison with transport.js of the built-in
# channel-wecom plugin. The test file is compiled into internal/wecom's tests for this run only.
#
#   internal/wecomjs/parity.sh            check that the files say what Go does
#   internal/wecomjs/parity.sh --update   write what Go does into the files
set -euo pipefail
here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
root="$(cd "$here/../.." && pwd)"
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT
cat > "$work/overlay.json" <<JSON
{"Replace": {"$root/internal/wecom/zz_wecomjs_parity_test.go": "$here/testdata/go_parity_test.go.txt"}}
JSON
update=0
if [ "${1:-}" = "--update" ]; then update=1; fi
cd "$root"
WECOMJS_TESTDATA="$here/testdata" WECOMJS_UPDATE="$update" \
  go test -count=1 -overlay "$work/overlay.json" -run 'TestWecomJSParity' ./internal/wecom
