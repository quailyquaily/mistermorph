#!/usr/bin/env bash
# Builds the iPhone app: the console as an iOS app signed for the App Store (Morph.ipa), a client of
# a `morph console serve` elsewhere like the Android app (scripts/build-android.sh). Needs macOS with
# Xcode 26 or later (App Store Connect takes only the iOS 26 SDK; the app's runner is built here
# against the selected Xcode's SDK), nsh 0.10.1 with its iOS runtime (`nsh component add ios`, added
# here when missing; it is not published for Linux), Rust (rustup; the iOS target is added here
# when missing: the app's runner links the nshm nsh-extra, the speech recognizer, which has Rust),
# Node, an Apple Distribution identity in the keychain and an App Store provisioning profile for
# nsh.json's id.
# `xcrun altool --upload-app` uploads it to TestFlight.
#
#   scripts/build-ios.sh --sign IDENTITY --profile FILE [--profile FILE]... [--out FILE]
#
# --profile is given once for the app. An app with app extensions (nsh.json's ios.extensions; it
# has none today) takes one more for each: nsh gives every bundle the profile for its identifier.
#
# The app is named Morph on the home screen, as on Android (nsh.json's name is the web console's).
# Its icon is ios/AppIcon-1024.png (design/brand/generator/platforms.py). VERSION (0.3.80) sets the
# version and the build number (3080), as for Android; App Store Connect takes each build once.
set -euo pipefail

app=$(cd "$(dirname "$0")/.." && pwd)
name=Morph
out="$app/dist-ios/$name.ipa"
icon="$app/ios/AppIcon-1024.png"
sign=""
profiles=()
args=()
while [[ $# -gt 0 ]]; do
  case "$1" in
    --out) out="${2:?--out needs a file}"; shift 2 ;;
    --sign) sign="${2:?--sign needs an identity}"; shift 2 ;;
    --profile) profiles+=("${2:?--profile needs a .mobileprovision file}"); shift 2 ;;
    -h|--help) sed -n '2,19p' "$0"; exit 0 ;;
    *) echo "unknown option: $1" >&2; exit 1 ;;
  esac
done
if [[ "$(uname -s)" != Darwin ]]; then
  echo "the iOS app builds on macOS only (nsh's iOS runtime and codesign); CI builds it on macos-15" >&2
  exit 1
fi
if [[ -z "$sign" || ${#profiles[@]} -eq 0 ]]; then
  echo "--sign (an \"Apple Distribution: …\" identity) and --profile (an App Store .mobileprovision) are required" >&2
  exit 1
fi
# nsh runs in the app's directory: each profile by its absolute path, as `--profile FILE` each.
profile_args=()
for profile in "${profiles[@]}"; do
  [[ -f "$profile" ]] || { echo "no provisioning profile at $profile" >&2; exit 1; }
  profile_args+=(--profile "$(cd "$(dirname "$profile")" && pwd)/$(basename "$profile")")
done
if [[ -n "${VERSION:-}" ]]; then
  version="${VERSION#v}"
  args+=(--app-version "$version")
  # The build number grows with the version: major * 1000000 + minor * 1000 + patch (0.3.80 is 3080).
  if [[ "$version" =~ ^([0-9]+)\.([0-9]+)\.([0-9]+) ]]; then
    args+=(--build "$((BASH_REMATCH[1] * 1000000 + BASH_REMATCH[2] * 1000 + BASH_REMATCH[3]))")
  fi
fi

# The App Store refuses an app icon with an alpha channel.
if [[ "$(sips -g hasAlpha "$icon" | awk '/hasAlpha/ {print $2}')" != no ]]; then
  echo "$icon has an alpha channel, which the App Store refuses" >&2
  exit 1
fi

# nsh 0.5 ships the platforms' runtimes as components, added on demand.
if ! nsh component list | grep -qE '^ios[[:space:]]+installed'; then
  nsh component add ios
fi
# nsh 0.8 builds the app's own runner with Cargo, nsh-extra's Rust in it (nsh.json dependencies).
if command -v rustup >/dev/null && ! rustup target list --installed | grep -qx aarch64-apple-ios; then
  rustup target add aarch64-apple-ios
fi

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
node "$app/scripts/generate.mjs"
"$app/scripts/nsh-types.sh"
(cd "$app" && nsh package App.tsx --target ios --name "$name" --icon "$icon" \
  --sign "$sign" "${profile_args[@]}" --out "$work/out" ${args[@]+"${args[@]}"})

ipas=()
while IFS= read -r file; do ipas+=("$file"); done < <(find "$work/out" -maxdepth 2 -name '*.ipa')
if [[ ${#ipas[@]} -ne 1 ]]; then
  echo "expected one .ipa from nsh package, found ${#ipas[@]} in $work/out" >&2
  exit 1
fi
built="${ipas[0]}"

# What the home screen and the App Store read, from the signed app itself.
mkdir -p "$work/ipa"
unzip -q "$built" -d "$work/ipa"
bundle=$(find "$work/ipa/Payload" -maxdepth 1 -name '*.app' | head -1)
plist="$bundle/Info.plist"
read_plist() { plutil -extract "$1" raw -o - "$plist" 2>/dev/null || true; }
id=$(node -e 'console.log(JSON.parse(require("fs").readFileSync(process.argv[1], "utf8")).id)' "$app/nsh.json")
label=$(read_plist CFBundleDisplayName)
[[ -n "$label" ]] || label=$(read_plist CFBundleName)
if [[ "$label" != "$name" ]]; then
  echo "the app is labelled '$label', not $name: did nsh stop taking --name?" >&2
  exit 1
fi
if [[ "$(read_plist CFBundleIdentifier)" != "$id" ]]; then
  echo "the app's bundle id is '$(read_plist CFBundleIdentifier)', not $id" >&2
  exit 1
fi
codesign --verify --strict "$bundle"
# App extensions (nsh.json's ios.extensions; none today, and then nothing is asked here): nsh
# copies each into PlugIns/ and signs it with the profile for its identifier before the app. One
# that is missing, unsigned or without its profile would only show at the upload, or on a device.
# This counts and verifies, no more: it does not show that an .appex is the expected extension or
# what it is entitled to. Inspect the IPA for that (docs/release/ios-share-extension-spike).
extensions=$(node -e 'const e = JSON.parse(require("fs").readFileSync(process.argv[1], "utf8")).ios?.extensions; console.log(Array.isArray(e) ? e.length : 0)' "$app/nsh.json")
if [[ "$extensions" -gt 0 ]]; then
  appexes=()
  while IFS= read -r dir; do appexes+=("$dir"); done < <(find "$bundle/PlugIns" -maxdepth 1 -name '*.appex' 2>/dev/null)
  if [[ ${#appexes[@]} -ne "$extensions" ]]; then
    echo "nsh.json lists $extensions app extension(s), the app's PlugIns/ holds ${#appexes[@]}" >&2
    exit 1
  fi
  for appex in "${appexes[@]}"; do
    codesign --verify --strict "$appex"
    [[ -f "$appex/embedded.mobileprovision" ]] || { echo "$(basename "$appex") has no embedded.mobileprovision: pass its profile with another --profile" >&2; exit 1; }
  done
fi
# Not checked before on a device: the console server is usually plain http:// on the local network,
# which App Transport Security blocks unless the app allows it, and voice input needs the
# microphone's usage text (App Store Connect rejects an upload without it).
if [[ "$(read_plist NSAppTransportSecurity.NSAllowsArbitraryLoads)" != true &&
  "$(read_plist NSAppTransportSecurity.NSAllowsLocalNetworking)" != true ]]; then
  echo "warning: Info.plist allows no plain http:// (NSAppTransportSecurity): the app reaches only https:// servers" >&2
fi
if [[ -z "$(read_plist NSMicrophoneUsageDescription)" ]]; then
  echo "warning: Info.plist has no NSMicrophoneUsageDescription" >&2
fi
# The app's only encryption is the system's HTTPS, which is exempt. Without the key App Store
# Connect holds every build at "Missing Compliance" until someone answers by hand, so no build
# can go to testers or to review on its own.
if [[ "$(read_plist ITSAppUsesNonExemptEncryption)" != false ]]; then
  echo "Info.plist does not set ITSAppUsesNonExemptEncryption to false (nsh.json's ios.infoPlist)" >&2
  exit 1
fi

mkdir -p "$(dirname "$out")"
cp "$built" "$out"
echo "iPhone app: $out ($(read_plist CFBundleShortVersionString) build $(read_plist CFBundleVersion))"

# FT351 probe only. Compare both signed bundles to the profiles used for this run.
python3 - "$bundle" "$IOS_PROFILE_PATH" "$IOS_SHARE_PROFILE_PATH" <<'PY'
import pathlib, plistlib, subprocess, sys

app = pathlib.Path(sys.argv[1])
extension = app / 'PlugIns/MorphShareProbe.appex'
group = 'group.com.mistermorph.console'
group_key = 'com.apple.security.application-groups'
versions = []
teams = set()
for path, suffix, source in [(app, '', sys.argv[2]), (extension, '.share', sys.argv[3])]:
    info = plistlib.loads((path / 'Info.plist').read_bytes())
    bundle_id = 'com.mistermorph.console' + suffix
    assert info['CFBundleIdentifier'] == bundle_id, bundle_id
    versions.append((info['CFBundleShortVersionString'], info['CFBundleVersion']))
    embedded = path / 'embedded.mobileprovision'
    assert embedded.read_bytes() == pathlib.Path(source).read_bytes(), 'wrong profile for ' + bundle_id
    profile = plistlib.loads(subprocess.check_output(['security', 'cms', '-D', '-i', embedded]))
    signed = plistlib.loads(subprocess.check_output(['codesign', '-d', '--entitlements', '-', '--xml', path]))
    team = profile['TeamIdentifier'][0]
    teams.add(team)
    for ent in [profile['Entitlements'], signed]:
        assert ent['com.apple.developer.team-identifier'] == team, bundle_id
        assert ent['application-identifier'] == profile['ApplicationIdentifierPrefix'][0] + '.' + bundle_id, bundle_id
        assert group in ent[group_key], 'missing group for ' + bundle_id
    print('Verified profile, signature and App Group:', bundle_id, group, versions[-1])
assert len(teams) == 1 and versions[0] == versions[1], 'team or version mismatch'
ext = info['NSExtension']
assert ext['NSExtensionPointIdentifier'] == 'com.apple.share-services'
rule = ext['NSExtensionAttributes']['NSExtensionActivationRule']
assert rule['NSExtensionActivationSupportsWebURLWithMaxCount'] == 1 and rule['NSExtensionActivationSupportsText']
PY
