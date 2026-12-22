#!/usr/bin/env bash
# Builds the release APK, signs it with the upload key and checks the result:
# the APK must be signed, and its package, versionName and versionCode must be
# the ones asked for. The Release workflow runs it; it also runs locally with
# any keystore, such as a throwaway one made with keytool.
#
# usage: scripts/release-apk.sh VERSION CODE OUT_DIR
# VERSION and CODE come from scripts/release-version.sh. Needs JDK 21, the
# Android SDK in ANDROID_HOME and these variables, which Gradle reads:
#   RECAPITO_ANDROID_KEYSTORE           path to the keystore file
#   RECAPITO_ANDROID_KEYSTORE_PASSWORD  its password
#   RECAPITO_ANDROID_KEY_ALIAS          the key's alias in it
#   RECAPITO_ANDROID_KEY_PASSWORD       the key's password
# RECAPITO_EXPECTED_CERT_SHA256, when set, is the certificate digest the APK
# must be signed with; any other certificate fails the script before it writes
# OUT_DIR. The Release workflow sets it on tag pushes only.
# Writes OUT_DIR/recapito-VERSION.apk and OUT_DIR/SHA256SUMS, then prints
# key=value lines, ready for $GITHUB_OUTPUT: apk (the file name) and
# cert_sha256 (the signing certificate's SHA-256 digest).
set -euo pipefail

version=${1:?usage: scripts/release-apk.sh VERSION CODE OUT_DIR}
code=${2:?usage: scripts/release-apk.sh VERSION CODE OUT_DIR}
out=${3:?usage: scripts/release-apk.sh VERSION CODE OUT_DIR}
ROOT=$(cd "$(dirname "$0")/.." && pwd)
fail() { echo "release-apk: $*" >&2; exit 1; }

missing=()
for name in RECAPITO_ANDROID_KEYSTORE RECAPITO_ANDROID_KEYSTORE_PASSWORD \
  RECAPITO_ANDROID_KEY_ALIAS RECAPITO_ANDROID_KEY_PASSWORD; do
  [ -n "${!name:-}" ] || missing+=("$name")
done
[ ${#missing[@]} -eq 0 ] || fail "set ${missing[*]} to sign the APK"
[ -f "$RECAPITO_ANDROID_KEYSTORE" ] || fail "no keystore at $RECAPITO_ANDROID_KEYSTORE"
sdk=${ANDROID_HOME:-${ANDROID_SDK_ROOT:-}}
[ -d "$sdk/build-tools" ] || fail "set ANDROID_HOME to the Android SDK"
tools=$(find "$sdk/build-tools" -mindepth 1 -maxdepth 1 -type d | sort -V | tail -n 1)

# clean drops an APK left by an earlier build, so only this build's output is checked.
(cd "$ROOT/android" && ./gradlew clean testReleaseUnitTest assembleRelease \
  -Precapito.versionName="$version" -Precapito.versionCode="$code" >&2)

built="$ROOT/android/app/build/outputs/apk/release/app-release.apk"
[ -f "$built" ] || fail "Gradle wrote no signed APK at ${built#"$ROOT"/}"

# The first line is "package: name='dev.recapito.app' versionCode='20099' versionName='0.2.0' ...".
# It is cut here rather than with head, which would end aapt2 early with
# SIGPIPE and fail the pipeline under pipefail.
badging=$("$tools/aapt2" dump badging "$built")
badging=${badging%%$'\n'*}
for field in "name='dev.recapito.app'" "versionCode='$code'" "versionName='$version'"; do
  [[ $badging == *" $field"* ]] || fail "the APK does not have $field: $badging"
done

certs=$("$tools/apksigner" verify --print-certs "$built") || fail "apksigner rejected the APK"
# Build-tools releases label the line differently ("Signer #1 certificate ..."
# or "V2 Signer: certificate ..."), and may print one line per signing scheme.
cert=$(sed -n 's/^.*[Ss]igner.* certificate SHA-256 digest: \([0-9a-f]\{64\}\)$/\1/p' <<<"$certs" | sort -u)
[ -n "$cert" ] || fail "apksigner printed no signing certificate: $certs"
[[ $cert != *$'\n'* ]] || fail "the APK is signed by more than one certificate: $certs"
"$ROOT/scripts/release-check-cert.sh" "${RECAPITO_EXPECTED_CERT_SHA256:-}" "$cert" || exit 1

apk="recapito-$version.apk"
mkdir -p "$out"
cp "$built" "$out/$apk"
(cd "$out" && sha256sum "$apk" >SHA256SUMS)
echo "apk=$apk"
echo "cert_sha256=$cert"
