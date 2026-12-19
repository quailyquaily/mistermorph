#!/usr/bin/env bash
# Builds the phone app: the console as an Android app (APK, or an App Bundle for Google Play).
# The app is a client of a `morph console serve` elsewhere, whose address the user enters on the
# login page (lib/mobileHost.ts). Needs nsh 0.10.1 with its Android runtime (`nsh component add
# android`, added here when missing) and that release's nsh.aar (embedding SDK, fetched and checked
# here when missing), Node, a JDK, curl, unzip and the Android SDK (build tools and
# `platforms;android-35`, found through ANDROID_HOME); no NDK, no Gradle. The app's own Java (android/src: voice input's
# recorder, the task notifications' background watcher, saving files, and nsh 0.10.1's InputBox with
# pasted images read within a bound, in place of the runtime's) goes into the runtime's classes.dex
# (scripts/android-host.sh). nsh-extra (nsh.json) is left out of Android: the app records with its
# native part, so the prebuilt runtime is all it needs.
#
#   scripts/build-android.sh [--out FILE] [--abi ABI]... [--format apk|aab] [--store play|none] [--run]
#                            [--keystore FILE --key-alias ALIAS]   (password: NSH_KEYSTORE_PASSWORD)
#
# `--store play` builds the Google Play compliant flavor (no in-app APK update checks or downloads;
# `--format aab` enables `--store play` by default). Standalone APK builds default to `--store none`
# so users who install the APK keep in-app APK updates.
# When `--keystore` also contains `<ALIAS>-hybrid-rsa4096` and `<ALIAS>-hybrid-mldsa65`, APK builds
# are re-signed with APK Signature Scheme v3.2 hybrid PQC (`RSA 4096 + ML-DSA-65`, chained from
# `<ALIAS>` via deterministic SigningCertificateLineage so existing installs upgrade in place), and
# AAB builds sign with `<ALIAS>-hybrid-rsa4096` as Play's 4096-bit upload key.
# Without --keystore the APK is signed with the debug key. VERSION (0.3.80) sets the version name
# and the version code (3080).
set -euo pipefail

app=$(cd "$(dirname "$0")/.." && pwd)
out="$app/dist-android/MrMorph.apk"
format=apk
store_flag=""
keystore=""
key_alias=""
args=()
while [[ $# -gt 0 ]]; do
  case "$1" in
    --out) out="${2:?--out needs a file}"; shift 2 ;;
    --abi) args+=(--abi "${2:?--abi needs a value}"); shift 2 ;;
    --format) format="${2:?--format needs apk or aab}"; args+=(--format "$format"); shift 2 ;;
    --store) store_flag="${2:?--store needs play or none}"; shift 2 ;;
    --run) args+=(--run); shift ;;
    --keystore) keystore="${2:?--keystore needs a file}"; shift 2 ;;
    --key-alias) key_alias="${2:?--key-alias needs a value}"; shift 2 ;;
    -h|--help) sed -n '2,23p' "$0"; exit 0 ;;
    *) echo "unknown option: $1" >&2; exit 1 ;;
  esac
done
if [[ -n "$keystore" && ! -f "$keystore" ]]; then
  echo "keystore not found: $keystore" >&2
  exit 1
fi
case "$store_flag" in
  "")
    if [[ "$format" == aab ]]; then
      store="play"
    else
      store=""
    fi
    ;;
  play) store="play" ;;
  none|standalone) store="" ;;
  *) echo "unknown --store '$store_flag': expected 'play' or 'none'" >&2; exit 1 ;;
esac
if [[ -n "${VERSION:-}" ]]; then
  version="${VERSION#v}"
  args+=(--app-version "$version")
  # Android installs an update only over a lower or equal version code: one from the version,
  # major * 1000000 + minor * 1000 + patch (0.3.80 is 3080).
  if [[ "$version" =~ ^([0-9]+)\.([0-9]+)\.([0-9]+) ]]; then
    args+=(--build "$((BASH_REMATCH[1] * 1000000 + BASH_REMATCH[2] * 1000 + BASH_REMATCH[3]))")
  fi
fi

sdk="${ANDROID_HOME:-${ANDROID_SDK_ROOT:-}}"
if [[ -z "$sdk" ]]; then
  for candidate in "$HOME/Android/Sdk" "$HOME/Library/Android/sdk"; do
    [[ -d "$candidate" ]] && sdk="$candidate" && break
  done
fi
if [[ -z "$sdk" || ! -d "$sdk/build-tools" ]]; then
  echo "Android SDK not found: set ANDROID_HOME" >&2
  exit 1
fi
build_tools=$(ls -d "$sdk"/build-tools/*/ | sort -V | tail -1)
build_tools=${build_tools%/}

# The prebuilt Android runtime nsh packages (classes.dex and lib/<abi>/libnsh.so), and nsh.aar, whose
# classes the app's Java compiles against.
nsh_bin=$(command -v nsh) || { echo "nsh not found" >&2; exit 1; }
nsh_root=$(cd "$(dirname "$(readlink -f "$nsh_bin")")/.." && pwd)
nsh_version=$(nsh --version | awk '{print $2}')
runtime="${NSH_RUNTIME:-$nsh_root/runtime}/android/release"
# nsh 0.5 ships the platforms' runtimes as components, added on demand.
if [[ ! -f "$runtime/classes.dex" && -z "${NSH_RUNTIME:-}" ]]; then
  nsh component add android
fi
# ...and the embedding SDKs apart from its archive: nsh.aar comes from the release's
# nsh-embed-android.zip, checked against its published SHA-256 and kept for the next build
# (NSH_ANDROID_AAR names one instead; nsh 0.4 had it at embed/android/nsh.aar).
aar="${NSH_ANDROID_AAR:-$nsh_root/embed/android/nsh.aar}"
if [[ ! -f "$aar" && -z "${NSH_ANDROID_AAR:-}" ]]; then
  cache="${XDG_CACHE_HOME:-$HOME/.cache}/mistermorph/nsh-embed-android/$nsh_version"
  aar="$cache/nsh.aar"
  if [[ ! -f "$aar" ]]; then
    fetch=$(mktemp -d)
    url="https://github.com/longbridge/nsh/releases/download/v$nsh_version/nsh-embed-android.zip"
    echo "fetching nsh.aar ($url)" >&2
    curl -fsSL "$url" -o "$fetch/nsh-embed-android.zip"
    curl -fsSL "$url.sha256" -o "$fetch/nsh-embed-android.zip.sha256"
    if ! (cd "$fetch" && sha256sum -c nsh-embed-android.zip.sha256 >/dev/null); then
      echo "the checksum of nsh-embed-android.zip does not match" >&2
      rm -rf "$fetch"
      exit 1
    fi
    mkdir -p "$cache"
    unzip -o -j -q "$fetch/nsh-embed-android.zip" "nsh-embed-android/nsh.aar" -d "$cache"
    rm -rf "$fetch"
  fi
fi
if [[ ! -f "$runtime/classes.dex" || ! -f "$aar" ]]; then
  echo "no Android runtime ($runtime) or nsh.aar ($aar) for nsh $nsh_version" >&2
  exit 1
fi

shim=$(mktemp -d)
trap 'rm -rf "$shim"' EXIT

# nsh packages the runtime's classes.dex as it is, so it runs with a copy of the runtime
# (NSH_RUNTIME) whose classes.dex also holds the app's Java; the native libraries are the runtime's.
android_jar="$sdk/platforms/android-36/android.jar"
if [[ ! -f "$android_jar" ]]; then
  android_jar="$sdk/platforms/android-35/android.jar"
fi
mkdir -p "$shim/nsh-runtime/android/release"
ln -s "$runtime/lib" "$shim/nsh-runtime/android/release/lib"
"$app/scripts/android-host.sh" dex "$runtime/classes.dex" "$aar" "$android_jar" \
  "$build_tools" "$shim/nsh-runtime/android/release" "$nsh_version" "$store"

# The manifest nsh links lacks what the app adds (scripts/android-manifest.mjs): cleartext HTTP (the
# console server is usually plain http:// on the local network, nsh's Android runtime fetches through
# HttpURLConnection, which enforces it, and `nsh package` declares it only for its development
# builds), voice input's permission, Application and permission activity, the task
# notifications' permissions, activities and job, and the save activity with the `<queries>` entry
# for the system's document picker; and it labels the app with nsh.json's name, which
# Android's launcher and app settings show as Morph instead. Nor has it a launcher icon that fits
# Android's launchers: nsh links one PNG (nsh.json's icon), which they shrink onto a plate. The app's
# android/res (from design/brand/generator/platforms.py) has the adaptive icon
# (mipmap-anydpi-v26/ic_launcher), which every device the app runs on (min SDK 26) takes instead,
# and the task notifications' icon (drawable-*/ic_stat_morph); since nsh 0.8 `nsh package` compiles
# and links android/res next to nsh.json itself (linking it here too defined every resource twice).
# So nsh runs with an SDK whose aapt2 patches the manifest before linking it; everything else is the
# real SDK.
tools="$shim/sdk/build-tools/$(basename "$build_tools")"
mkdir -p "$tools"
for entry in "$sdk"/*; do
  [[ "$(basename "$entry")" == build-tools ]] || ln -s "$entry" "$shim/sdk/$(basename "$entry")"
done
for entry in "$build_tools"/*; do
  [[ "$(basename "$entry")" == aapt2 ]] || ln -s "$entry" "$tools/$(basename "$entry")"
done
cat >"$tools/aapt2" <<EOF
#!/bin/sh
if [ "\$1" = link ]; then
  previous=""
  for arg in "\$@"; do
    if [ "\$previous" = "--manifest" ]; then
      node "$app/scripts/android-manifest.mjs" "\$arg" || exit 1
    fi
    previous="\$arg"
  done
fi
exec "$build_tools/aapt2" "\$@"
EOF
chmod +x "$tools/aapt2"

node "$app/scripts/generate.mjs"
"$app/scripts/nsh-types.sh"
name=$(node -e 'console.log(JSON.parse(require("fs").readFileSync(process.argv[1], "utf8")).name)' "$app/nsh.json")
built="$app/.nsh/out/$name.$format"
rm -f "$built"
# Since nsh 0.7 `nsh package` builds the app's own runtime library when Cargo is on the machine
# (which takes the NDK), and the prebuilt one only without Cargo or when that build fails. The app's
# Java is merged into the prebuilt runtime's classes.dex above, so nsh is shown no Cargo here: it
# packages the prebuilt runtime, as on a machine without Rust ("no cargo here").
# Pick a Java 24+ runtime for ML-DSA keystore operations when JAVA_HOME points to an older JDK (e.g.
# JDK 21 for javac alongside a system OpenJDK 25 JRE).
java_major() {
  "$1" -version 2>&1 | sed -n 's/.*version "\(1\.\)\?\([0-9][0-9]*\).*/\2/p' | head -n 1
}
pqc_java_home="${JAVA_HOME:-}"
active_java="${pqc_java_home:+$pqc_java_home/bin/}java"
if ! command -v "$active_java" >/dev/null 2>&1 || [[ "$(java_major "$active_java")" -lt 24 ]]; then
  if [[ -x /usr/bin/java && "$(java_major /usr/bin/java)" -ge 24 ]]; then
    pqc_java_home=$(dirname "$(dirname "$(readlink -f /usr/bin/java)")")
  fi
fi
pqc_keytool="${pqc_java_home:+$pqc_java_home/bin/}keytool"
command -v "$pqc_keytool" >/dev/null 2>&1 || pqc_keytool="keytool"

hybrid_classical="${key_alias:+$key_alias-hybrid-rsa4096}"
hybrid_pqc="${key_alias:+$key_alias-hybrid-mldsa65}"
has_hybrid_classical=0
has_hybrid_pqc=0
if [[ -n "$keystore" && -n "$key_alias" && -n "${NSH_KEYSTORE_PASSWORD:-}" ]]; then
  if "$pqc_keytool" -list -keystore "$keystore" -alias "$hybrid_classical" -storepass:env NSH_KEYSTORE_PASSWORD >/dev/null 2>&1; then
    has_hybrid_classical=1
  fi
  if "$pqc_keytool" -list -keystore "$keystore" -alias "$hybrid_pqc" -storepass:env NSH_KEYSTORE_PASSWORD >/dev/null 2>&1; then
    has_hybrid_pqc=1
  fi
fi

nsh_sign_args=()
if [[ -n "$keystore" ]]; then
  nsh_sign_args+=(--keystore "$keystore")
  if [[ "$format" == aab && "$has_hybrid_classical" -eq 1 ]]; then
    # Sign Play App Bundles with the 4096-bit RSA upload key when available.
    nsh_sign_args+=(--key-alias "$hybrid_classical")
  elif [[ -n "$key_alias" ]]; then
    nsh_sign_args+=(--key-alias "$key_alias")
  fi
elif [[ -n "$key_alias" ]]; then
  nsh_sign_args+=(--key-alias "$key_alias")
fi

mkdir -p "$shim/no-cargo"
printf '#!/bin/sh\necho "build-android.sh packages the prebuilt runtime: no cargo" >&2\nexit 1\n' >"$shim/no-cargo/cargo"
chmod +x "$shim/no-cargo/cargo"
(cd "$app" && PATH="$shim/no-cargo:$PATH" ANDROID_HOME="$shim/sdk" ANDROID_SDK_ROOT="$shim/sdk" \
  NSH_RUNTIME="$shim/nsh-runtime" nsh package App.tsx --target android \
  ${args[@]+"${args[@]}"} ${nsh_sign_args[@]+"${nsh_sign_args[@]}"})

if [[ "$format" == apk && "$has_hybrid_classical" -eq 1 && "$has_hybrid_pqc" -eq 1 ]]; then
  if ! "$build_tools/apksigner" sign --help 2>&1 | grep -q -- "--hybrid-signer-role"; then
    echo "hybrid PQC signing requires Android SDK build-tools 37.0.0 or newer (found $(basename "$build_tools"))" >&2
    exit 1
  fi
  active_pqc_java="${pqc_java_home:+$pqc_java_home/bin/}java"
  if ! command -v "$active_pqc_java" >/dev/null 2>&1 || [[ "$(java_major "$active_pqc_java")" -lt 24 ]]; then
    echo "hybrid PQC signing (ML-DSA-65) requires Java 24 or newer" >&2
    exit 1
  fi
  lin_classical="$shim/lineage-classical.bin"
  lin_pqc="$shim/lineage-pqc.bin"
  signed_apk="$shim/hybrid-signed.apk"
  JAVA_HOME="$pqc_java_home" PATH="${pqc_java_home:+$pqc_java_home/bin:}$PATH" \
    "$build_tools/apksigner" rotate --out "$lin_classical" \
    --old-signer --ks "$keystore" --ks-key-alias "$key_alias" --ks-pass env:NSH_KEYSTORE_PASSWORD --key-pass env:NSH_KEYSTORE_PASSWORD \
    --new-signer --ks "$keystore" --ks-key-alias "$hybrid_classical" --ks-pass env:NSH_KEYSTORE_PASSWORD --key-pass env:NSH_KEYSTORE_PASSWORD
  JAVA_HOME="$pqc_java_home" PATH="${pqc_java_home:+$pqc_java_home/bin:}$PATH" \
    "$build_tools/apksigner" rotate --out "$lin_pqc" \
    --old-signer --ks "$keystore" --ks-key-alias "$key_alias" --ks-pass env:NSH_KEYSTORE_PASSWORD --key-pass env:NSH_KEYSTORE_PASSWORD \
    --new-signer --ks "$keystore" --ks-key-alias "$hybrid_pqc" --ks-pass env:NSH_KEYSTORE_PASSWORD --key-pass env:NSH_KEYSTORE_PASSWORD
  JAVA_HOME="$pqc_java_home" PATH="${pqc_java_home:+$pqc_java_home/bin:}$PATH" \
    "$build_tools/apksigner" sign \
    --ks "$keystore" --ks-key-alias "$key_alias" --ks-pass env:NSH_KEYSTORE_PASSWORD --key-pass env:NSH_KEYSTORE_PASSWORD \
    --next-signer --hybrid-signer-role classical --signer-lineage "$lin_classical" \
      --ks "$keystore" --ks-key-alias "$hybrid_classical" --ks-pass env:NSH_KEYSTORE_PASSWORD --key-pass env:NSH_KEYSTORE_PASSWORD \
    --next-signer --hybrid-signer-role pqc --signer-lineage "$lin_pqc" \
      --ks "$keystore" --ks-key-alias "$hybrid_pqc" --ks-pass env:NSH_KEYSTORE_PASSWORD --key-pass env:NSH_KEYSTORE_PASSWORD \
    --in "$built" --out "$signed_apk"
  verify_out=$(JAVA_HOME="$pqc_java_home" PATH="${pqc_java_home:+$pqc_java_home/bin:}$PATH" \
    "$build_tools/apksigner" verify -v "$signed_apk")
  if ! grep -q "Verified using v3 scheme (APK Signature Scheme v3): true" <<<"$verify_out" ||
     ! grep -q "Verified using v3.2 scheme (APK Signature Scheme v3.2): true" <<<"$verify_out"; then
    echo "APK hybrid v3.2 signature verification failed:" >&2
    echo "$verify_out" >&2
    exit 1
  fi
  mv "$signed_apk" "$built"
fi

if [[ "$format" == apk ]]; then
  manifest=$("$build_tools/aapt2" dump xmltree --file AndroidManifest.xml "$built")
  for wanted in usesCleartextTraffic android.permission.RECORD_AUDIO android.permission.POST_NOTIFICATIONS \
    android.permission.ACCESS_NETWORK_STATE android.permission.CAMERA android.hardware.camera \
    com.mistermorph.console.MorphApplication com.mistermorph.console.VoicePermissionActivity \
    com.mistermorph.console.NotificationPermissionActivity com.mistermorph.console.NotificationOpenActivity \
    com.mistermorph.console.TaskNotifierJob com.mistermorph.console.SaveDocumentActivity \
    android.intent.action.CREATE_DOCUMENT; do
    if ! grep -q "$wanted" <<<"$manifest"; then
      echo "the APK's manifest lacks $wanted: did nsh stop linking its manifest with aapt2?" >&2
      exit 1
    fi
  done
  # The launcher and the app settings name the app Morph in every locale: each application label
  # aapt2 reports is Morph, and the launcher activity has it or none of its own (it inherits it).
  badging=$("$build_tools/aapt2" dump badging "$built")
  app_labels=$(grep "^application-label" <<<"$badging" || true)
  launcher=$(grep "^launchable-activity:" <<<"$badging" || true)
  if [[ "$app_labels" != *"application-label:'Morph'"* ]] || grep -qv ":'Morph'$" <<<"$app_labels" ||
    [[ -z "$launcher" ]] || grep -qvE " label='(Morph)?' " <<<"$launcher"; then
    echo "the APK is not labelled Morph ($app_labels; $launcher): did nsh stop linking its manifest with aapt2?" >&2
    exit 1
  fi
  resources=$("$build_tools/aapt2" dump resources "$built")
  for wanted in "anydpi-v26/ic_launcher.xml" "drawable-xxxhdpi-v4/ic_stat_morph.png"; do
    if ! grep -q "$wanted" <<<"$resources"; then
      echo "the APK lacks $wanted: did nsh stop linking android/res (nsh 0.8 does)?" >&2
      exit 1
    fi
  done
  classes=$("$build_tools/dexdump" "$built" 2>/dev/null | grep "Class descriptor")
  if ! grep -q "Lcom/mistermorph/console/MorphApplication;" <<<"$classes" ||
    ! grep -q "Lcom/mistermorph/console/BuildDistribution;" <<<"$classes"; then
    echo "the APK's classes.dex lacks the app's Java: did nsh stop packaging NSH_RUNTIME's classes.dex?" >&2
    exit 1
  fi
fi
mkdir -p "$(dirname "$out")"
cp "$built" "$out"
echo "phone app (${store:-standalone}): $out"
