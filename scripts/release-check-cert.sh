#!/usr/bin/env bash
# Refuses an APK whose signing certificate is not the expected one. An APK
# signed with another key cannot update the installed app, and a published tag
# and versionCode cannot be reused, so the Release workflow runs this before it
# publishes anything.
#
# usage: scripts/release-check-cert.sh EXPECTED ACTUAL
# Both are SHA-256 digests as 64 lowercase hex characters. An empty EXPECTED
# means the run is a dry run signed with a throwaway key, and passes.
set -euo pipefail

expected=${1-}
actual=${2:?usage: scripts/release-check-cert.sh EXPECTED ACTUAL}

[ -z "$expected" ] && exit 0
[[ $expected =~ ^[0-9a-f]{64}$ ]] || { echo "release-check-cert: the expected digest is not 64 lowercase hex characters" >&2; exit 1; }
if [ "$expected" != "$actual" ]; then
  echo "release-check-cert: the APK is signed by certificate $actual, not the expected $expected; check the ANDROID_KEYSTORE_* secrets" >&2
  exit 1
fi
