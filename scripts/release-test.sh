#!/usr/bin/env bash
# Checks the release scripts: release-version.sh (tag to version and Android
# versionCode), release-notes.sh (changes since the previous release, grouped by
# Conventional Commit type) and release-tag.sh (which tag to cut for VERSION).
#
# usage: scripts/release-test.sh
# Needs bash, git, sha256sum and keytool; keytool comes from $JAVA_HOME/bin when
# JAVA_HOME is set (the JDK 21 that docs/development.md asks for), otherwise from
# PATH. Nothing outside a temporary directory is touched.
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

# --- release-check-cert.sh ---------------------------------------------------

# The digests come from two real throwaway keystores, so the comparison sees
# the same hex form that release-apk.sh reads from apksigner.
CERTCHECK="$ROOT/scripts/release-check-cert.sh"
KEYTOOL=${JAVA_HOME:+$JAVA_HOME/bin/}keytool
command -v "$KEYTOOL" >/dev/null || { echo "release-test: keytool not found; install JDK 21 or set JAVA_HOME" >&2; exit 1; }
cert_of() { # keystore -> SHA-256 of its certificate, lowercase hex
  "$KEYTOOL" -exportcert -keystore "$1" -storepass test-only -alias k | sha256sum | cut -d' ' -f1
}
for name in a b; do
  "$KEYTOOL" -genkeypair -keystore "$WORK/$name.jks" -storetype PKCS12 -alias k \
    -keyalg RSA -keysize 2048 -validity 1 -dname "CN=Test $name" \
    -storepass test-only -keypass test-only >/dev/null 2>&1
done
cert_a=$(cert_of "$WORK/a.jks")
cert_b=$(cert_of "$WORK/b.jks")
if "$CERTCHECK" "$cert_a" "$cert_a" 2>/dev/null; then ok "release-check-cert accepts the expected certificate"; else fail "release-check-cert refused the expected certificate"; fi
if "$CERTCHECK" "$cert_a" "$cert_b" 2>/dev/null; then fail "release-check-cert accepted another certificate"; else ok "release-check-cert refuses another certificate"; fi
if "$CERTCHECK" "" "$cert_b" 2>/dev/null; then ok "release-check-cert skips the comparison on a dry run"; else fail "release-check-cert refused a dry run"; fi
if "$CERTCHECK" "not-a-digest" "$cert_b" 2>/dev/null; then fail "release-check-cert accepted a malformed expected digest"; else ok "release-check-cert refuses a malformed expected digest"; fi

# --- release-tag.sh ----------------------------------------------------------

TAG_SCRIPT="$ROOT/scripts/release-tag.sh"
# Runs in the notes repository, whose latest final release is v0.2.1 on a
# commit behind the current one.
tag_for() { (cd "$repo" && echo "$1" > VERSION && "$TAG_SCRIPT"); }
expect_same "a new version is released" "tag=v0.3.0" "$(tag_for 0.3.0)"
expect_same "a released version is left alone" "" "$(tag_for 0.2.0)"
git -C "$repo" tag v0.3.0
expect_same "a re-run on the tagged commit releases it again" "tag=v0.3.0" "$(tag_for 0.3.0)"
if out=$(tag_for 0.1.5 2>&1); then fail "release-tag accepted an older version: $out"; else ok "release-tag refuses an older version"; fi

if [ "$failures" -gt 0 ]; then
  echo "$failures release script check(s) failed" >&2
  exit 1
fi
echo "all release script checks passed"
