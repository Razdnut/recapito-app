#!/usr/bin/env bash
# Turns a release tag into the version a release ships under.
#
# usage: scripts/release-version.sh TAG
# TAG is vMAJOR.MINOR.PATCH, or vMAJOR.MINOR.PATCH-rc.N for a release candidate.
# Prints key=value lines, ready for $GITHUB_OUTPUT:
#   version     TAG without its v: the image tag and the Android versionName
#   code        the Android versionCode
#   prerelease  true for a release candidate
#
# Android installs an update only over a lower versionCode, so the code has to
# grow with every release, candidates included:
#   MAJOR*1000000 + MINOR*10000 + PATCH*100 + (N for rc.N, 99 for the final release)
# 0.2.0-rc.1 is 20001, 0.2.0 is 20099 and 0.2.1 is 20199. The order only holds
# while MINOR and PATCH stay below 100 and N below 99, and Android caps the code
# at 2100000000, so tags outside those bounds are refused.
set -euo pipefail

tag=${1:?usage: scripts/release-version.sh TAG}
refuse() { echo "release-version: $tag: $*" >&2; exit 1; }

re='^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)(-rc\.([1-9][0-9]*))?$'
[[ $tag =~ $re ]] || refuse "use vMAJOR.MINOR.PATCH or vMAJOR.MINOR.PATCH-rc.N, such as v0.2.0 or v0.2.0-rc.1"
major=${BASH_REMATCH[1]} minor=${BASH_REMATCH[2]} patch=${BASH_REMATCH[3]} rc=${BASH_REMATCH[5]}

# Length checks come first so the arithmetic below never overflows.
{ [ ${#major} -le 4 ] && [ "$major" -le 2099 ]; } || refuse "MAJOR must be 2099 or lower"
[ ${#minor} -le 2 ] || refuse "MINOR must be 99 or lower"
[ ${#patch} -le 2 ] || refuse "PATCH must be 99 or lower"
if [ -n "$rc" ]; then
  { [ ${#rc} -le 2 ] && [ "$rc" -le 98 ]; } || refuse "the release candidate number must be 98 or lower"
  suffix=$rc prerelease=true
else
  suffix=99 prerelease=false
fi

echo "version=${tag#v}"
echo "code=$((major * 1000000 + minor * 10000 + patch * 100 + suffix))"
echo "prerelease=$prerelease"
