#!/bin/sh
# Runs one test file (`nsh test`, with what else is given: `--target web`, ...) in a folder of its
# own, .nsh/test/slots/<name>.<pid>, which scripts/test.sh uses to run several at a time. `nsh test`
# bundles the apps a file opens into the app's .nsh/test/build under numbered names (1.nshc,
# 2.nshc, ...), the same for every file: runs side by side in one app overwrite each other's
# bundles, and a test then loads another file's app or a bundle half written ("checksum error").
# The slot is a copy of the app, its files hard links to the app's (made in a moment, no room
# taken; a plain copy where links cannot be made), whose .nsh is its own: nsh builds in the .nsh of
# the folder above the file's tests/, and refuses what an app imports from outside that folder. It
# goes when the run ends.
#
# Usage: scripts/test-file.sh tests/<name>.test.tsx [nsh test option ...]   (from the app's folder)
set -eu
app=$(cd "$(dirname "$0")/.." && pwd)
file=$1
shift
case $file in
  "$app"/*) file=${file#"$app"/} ;;
  ./*) file=${file#./} ;;
esac
slot="$app/.nsh/test/slots/$(basename "$file" .tsx).$$"
rm -rf "$slot"
mkdir -p "$slot/.nsh"
trap 'rm -rf "$slot"' EXIT
trap 'exit 130' INT TERM
# Built output stays the app's own (links): the slot only reads it.
for entry in "$app"/*; do
  case $(basename "$entry") in
    dist | target | node_modules) ln -s "$entry" "$slot/" ;;
    *)
      # Hard links (GNU cp), else clones (macOS cp on APFS), else copies.
      cp -al "$entry" "$slot/" 2>/dev/null || {
        rm -rf "$slot/$(basename "$entry")"
        cp -Rc "$entry" "$slot/" 2>/dev/null
      } || {
        rm -rf "$slot/$(basename "$entry")"
        cp -R "$entry" "$slot/"
      }
      ;;
  esac
done
# What nsh made of the app's settings, when it has (a fresh checkout has none: nsh makes its own).
[ ! -f "$app/.nsh/tsconfig.json" ] || cp "$app/.nsh/tsconfig.json" "$slot/.nsh/"
[ ! -d "$app/.nsh/types" ] || cp -R "$app/.nsh/types" "$slot/.nsh/"
cd "$slot"
status=0
nsh test "$@" "$file" || status=$?
exit "$status"
