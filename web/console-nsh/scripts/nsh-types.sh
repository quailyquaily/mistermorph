#!/bin/sh
# Writes nsh's generated TypeScript settings and types (.nsh/tsconfig.json, .nsh/types) when a
# checkout has none yet. Usage: scripts/nsh-types.sh   (the build scripts run it before `nsh package`)
#
# The app's tsconfig.json extends .nsh/tsconfig.json, which is not in git. `nsh build`, `nsh check`
# and `nsh test` write it before they type check; nsh 0.10.1's `nsh package` type checks without
# writing it, so on a fresh checkout (CI) it printed thousands of errors ("Cannot find module 'nsh'",
# "'--jsx' is not set") as a warning and built anyway. `nsh check` writes the files; whether it
# finds type errors is not this script's to say: `nsh package` reports them next, as before.
set -eu
app=$(cd "$(dirname "$0")/.." && pwd)
if [ ! -f "$app/.nsh/tsconfig.json" ]; then
  (cd "$app" && nsh check >/dev/null 2>&1) || true
fi
