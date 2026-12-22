#!/usr/bin/env bash
# Intent: the clean copy replaces the personal address everywhere and keeps
# the rest of the history; it must fail when the address survives in a message.
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd)
work=$(mktemp -d); trap 'rm -rf "$work"' EXIT
old=person@private.example new=1+user@users.noreply.example
export GIT_AUTHOR_NAME=A GIT_COMMITTER_NAME=A GIT_AUTHOR_EMAIL=$old GIT_COMMITTER_EMAIL=$old
git init -q -b main "$work/src"; git -C "$work/src" commit -q --allow-empty -m one
git -C "$work/src" commit -q --allow-empty -m two
git -C "$work/src" switch -q -c side; git -C "$work/src" commit -q --allow-empty -m side; git -C "$work/src" switch -q main
"$here/clean-copy.sh" "$work/src" "$work/out" "$old" "$new" >/dev/null
[ "$(git -C "$work/out" log --format='%ae %ce' | sort -u)" = "$new $new" ] || { echo "FAIL: address not replaced"; exit 1; }
[ "$(git -C "$work/out" rev-list --all | wc -l)" = 2 ] || { echo "FAIL: not just main"; exit 1; }
git -C "$work/src" commit -q --allow-empty -m "Co-authored-by: A <$old>"
if "$here/clean-copy.sh" "$work/src" "$work/out2" "$old" "$new" >/dev/null 2>&1; then echo "FAIL: leaked trailer accepted"; exit 1; fi
echo "clean-copy-test: all checks passed"
