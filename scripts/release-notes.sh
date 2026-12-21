#!/usr/bin/env bash
# Writes the changes part of a release's notes: the commits since the previous
# final release, grouped by Conventional Commit type.
#
# usage: scripts/release-notes.sh TAG [REF]
# REF defaults to TAG. A dry run passes the tag it would create and the commit,
# such as HEAD. Run it inside a clone with full history and tags.
set -euo pipefail

tag=${1:?usage: scripts/release-notes.sh TAG [REF]}
ref=${2:-$tag}
git rev-parse --verify --quiet "$ref^{commit}" >/dev/null ||
  { echo "release-notes: $ref is not a commit in this repository" >&2; exit 1; }

# Release candidates are skipped, so a final release also lists what its
# candidates shipped, and the tag itself is skipped so a rerun finds the same
# previous release.
if previous=$(git describe --tags --abbrev=0 --match 'v[0-9]*' --exclude '*-*' --exclude "$tag" "$ref" 2>/dev/null); then
  range="$previous..$ref"
  echo "## Changes since $previous"
else
  range=$ref
  echo "## Changes"
fi

breaking=() features=() fixes=() performance=() other=()
conventional='^([a-z]+)(\(([^)]+)\))?(!)?: (.+)$'
while IFS= read -r hash; do
  subject=$(git log -1 --format=%s "$hash")
  short=$(git rev-parse --short "$hash")
  if [[ ! $subject =~ $conventional ]]; then
    other+=("- $subject ($short)")
    continue
  fi
  type=${BASH_REMATCH[1]} scope=${BASH_REMATCH[3]} bang=${BASH_REMATCH[4]} summary=${BASH_REMATCH[5]}
  entry="- ${scope:+**$scope:** }$summary ($short)"
  if [ -n "$bang" ] || git log -1 --format=%b "$hash" | grep -qE '^BREAKING[ -]CHANGE:'; then
    breaking+=("$entry")
    continue
  fi
  case $type in
    feat) features+=("$entry") ;;
    fix) fixes+=("$entry") ;;
    perf) performance+=("$entry") ;;
    *) other+=("- $subject ($short)") ;;
  esac
done < <(git log --no-merges --format=%H "$range")

section() { # title [entry...]
  [ $# -gt 1 ] || return 0
  printf '\n### %s\n\n' "$1"
  shift
  printf '%s\n' "$@"
}
# The ${a[@]+...} form keeps empty arrays from tripping set -u on older bash.
section "Breaking changes" ${breaking[@]+"${breaking[@]}"}
section "Features" ${features[@]+"${features[@]}"}
section "Fixes" ${fixes[@]+"${fixes[@]}"}
section "Performance" ${performance[@]+"${performance[@]}"}
section "Other changes" ${other[@]+"${other[@]}"}
if [ ${#breaking[@]} -eq 0 ] && [ ${#features[@]} -eq 0 ] && [ ${#fixes[@]} -eq 0 ] &&
  [ ${#performance[@]} -eq 0 ] && [ ${#other[@]} -eq 0 ]; then
  printf '\nNo changes.\n'
fi
