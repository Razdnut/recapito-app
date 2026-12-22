#!/usr/bin/env bash
# Says which release tag the Tag workflow has to cut for the checked-out commit.
#
# usage: scripts/release-tag.sh
# Reads the VERSION file and prints "tag=vX.Y.Z" when that version is new, or
# when its tag is already on this commit (a re-run after a failed start).
# Prints nothing when there is nothing to release, and fails on a version that
# is not newer than the latest final release. Run it in a clone with all tags.
set -euo pipefail

version=$(tr -d '[:space:]' < VERSION)
tag=v$version
"$(dirname "$0")/release-version.sh" "$tag" >/dev/null

if existing=$(git rev-parse --verify --quiet "refs/tags/$tag^{commit}"); then
  if [ "$existing" = "$(git rev-parse HEAD)" ]; then
    echo "tag=$tag"
  fi
  exit 0
fi
latest=$(git tag --list 'v[0-9]*' | grep -v -- - | sort -V | tail -n 1)
if [ -n "$latest" ] && [ "$(printf '%s\n%s\n' "$latest" "$tag" | sort -V | tail -n 1)" != "$tag" ]; then
  echo "release-tag: VERSION $version is not newer than $latest" >&2
  exit 1
fi
echo "tag=$tag"
