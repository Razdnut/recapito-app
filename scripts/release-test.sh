#!/usr/bin/env bash
# Checks the two scripts the Release workflow runs: release-version.sh (tag to
# version and Android versionCode) and release-notes.sh (changes since the
# previous release, grouped by Conventional Commit type).
#
# usage: scripts/release-test.sh
# Needs bash and git; nothing outside a temporary directory is touched.
set -euo pipefail

ROOT=$(cd "$(dirname "$0")/.." && pwd)
VERSION="$ROOT/scripts/release-version.sh"
NOTES="$ROOT/scripts/release-notes.sh"
WORK=$(mktemp -d)
trap 'rm -rf "$WORK"' EXIT

failures=0
fail() { echo "FAIL: $*" >&2; failures=$((failures + 1)); }
ok() { echo "ok: $*"; }

expect_same() { # name expected actual
  if [ "$2" == "$3" ]; then
    ok "$1"
  else
    fail "$1"
    diff -u <(printf '%s\n' "$2") <(printf '%s\n' "$3") >&2 || true
  fi
}

# --- release-version.sh ------------------------------------------------------

# Android installs an update only when its versionCode is higher, so each
# expected code below is worked out by hand from the formula in the script and
# the list runs in release order: every code is higher than the one before.
accepted=(
  "v0.0.1-rc.1 0.0.1-rc.1 101 true"
  "v0.1.0 0.1.0 10099 false"
  "v0.2.0-rc.1 0.2.0-rc.1 20001 true"
  "v0.2.0-rc.2 0.2.0-rc.2 20002 true"
  "v0.2.0 0.2.0 20099 false"
  "v0.2.1 0.2.1 20199 false"
  "v0.10.0 0.10.0 100099 false"
  "v1.0.0 1.0.0 1000099 false"
  "v12.34.56-rc.7 12.34.56-rc.7 12345607 true"
  "v2099.99.99 2099.99.99 2099999999 false"
)
for row in "${accepted[@]}"; do
  read -r tag version code prerelease <<<"$row"
  expected=$(printf 'version=%s\ncode=%s\nprerelease=%s' "$version" "$code" "$prerelease")
  actual=$("$VERSION" "$tag" 2>&1) || { fail "$tag was refused: $actual"; continue; }
  expect_same "$tag gives versionCode $code" "$expected" "$actual"
done

# Each of these would either not be a release tag at all or break the
# versionCode ordering (a part too large to fit its digits, or above Android's
# limit of 2100000000).
refused=(
  0.2.0 v0.2 v0.2.0.1 v0.2.0-beta.1 v0.2.0-rc v0.2.0-rc.0 v0.2.0-rc.99
  v01.2.3 v0.100.0 v0.1.100 v2100.0.0 v0.2.0+build.5 "v0.2.0 "
)
for tag in "${refused[@]}"; do
  if out=$("$VERSION" "$tag" 2>&1); then
    fail "'$tag' was accepted: $out"
  elif [[ $out != *"release-version:"* ]]; then
    fail "'$tag' was refused without saying why: $out"
  else
    ok "'$tag' is refused"
  fi
done

# --- release-notes.sh --------------------------------------------------------

# A throwaway repository whose history mirrors how this project is developed:
# squash-merged Conventional Commit subjects, one release, a release candidate,
# then the final release. The user's own git configuration (signing, hooks) is
# kept out so the commits are made the same way everywhere.
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1
export GIT_AUTHOR_NAME=Recapito GIT_AUTHOR_EMAIL=release-test@example.invalid
export GIT_COMMITTER_NAME=Recapito GIT_COMMITTER_EMAIL=release-test@example.invalid
repo="$WORK/repo"
git init -q -b main "$repo"
commit() { # subject [body]
  git -C "$repo" commit -q --allow-empty -m "$1" ${2:+-m "$2"}
  git -C "$repo" rev-parse --short HEAD
}
c1=$(commit "Initial commit")
c2=$(commit "feat(foundation): add repository layout, specs, fixtures, and receive prototype")
git -C "$repo" tag v0.1.0
c3=$(commit "feat(server): add Discord- and Slack-format webhook receivers")
c4=$(commit "fix: keep the event stream open behind Caddy")
c5=$(commit "docs: redesign the README and add operator guides")
git -C "$repo" tag v0.2.0-rc.1
c6=$(commit "feat(api)!: rename the device token field")
c7=$(commit "refactor(store): split the schema migrations" "BREAKING CHANGE: restore backups taken before 0.2.0 with 0.1.0 first.")
c8=$(commit "perf(hub): batch stream writes")
git -C "$repo" tag v0.2.0
c9=$(commit "feat(web): add a dark theme")

notes() { (cd "$repo" && "$NOTES" "$@"); }

expect_same "first release lists every commit" "\
## Changes

### Features

- **foundation:** add repository layout, specs, fixtures, and receive prototype ($c2)

### Other changes

- Initial commit ($c1)" "$(notes v0.1.0)"

expect_same "release candidate lists changes since the last final release" "\
## Changes since v0.1.0

### Features

- **server:** add Discord- and Slack-format webhook receivers ($c3)

### Fixes

- keep the event stream open behind Caddy ($c4)

### Other changes

- docs: redesign the README and add operator guides ($c5)" "$(notes v0.2.0-rc.1)"

# The final release covers what its candidates already shipped, so readers of
# 0.2.0 see everything that changed since 0.1.0.
expect_same "final release skips its candidates and marks breaking changes" "\
## Changes since v0.1.0

### Breaking changes

- **store:** split the schema migrations ($c7)
- **api:** rename the device token field ($c6)

### Features

- **server:** add Discord- and Slack-format webhook receivers ($c3)

### Fixes

- keep the event stream open behind Caddy ($c4)

### Performance

- **hub:** batch stream writes ($c8)

### Other changes

- docs: redesign the README and add operator guides ($c5)" "$(notes v0.2.0)"

# A pull request's dry run has no tag yet: it names the release it would make
# and the commit it would make it from.
expect_same "dry run on an untagged commit lists changes since the last tag" "\
## Changes since v0.2.0

### Features

- **web:** add a dark theme ($c9)" "$(notes v0.3.0 HEAD)"

git -C "$repo" tag v0.2.1 v0.2.0
expect_same "a tag on the previous release's commit says nothing changed" "\
## Changes since v0.2.0

No changes." "$(notes v0.2.1)"

if out=$(notes v9.9.9 2>&1); then
  fail "notes for a tag that does not exist were written: $out"
else
  ok "notes for a missing tag are refused"
fi

if [ "$failures" -gt 0 ]; then
  echo "$failures release script check(s) failed" >&2
  exit 1
fi
echo "all release script checks passed"
