#!/usr/bin/env bash
# Builds a local, rewritten copy of main with one email address replaced in
# every author, committer and tagger line, for publishing as a new repository.
# It never pushes and never touches SOURCE. See docs/publishing-clean-copy.md.
#
#   scripts/clean-copy.sh SOURCE DEST OLD_EMAIL NEW_EMAIL
#
# SOURCE is a clone or URL, DEST a new directory. The old address is an
# argument so it never has to be written into this repository.
# Needs git-filter-repo (pip install git-filter-repo==2.47.0).
set -euo pipefail

src=${1:?usage: clean-copy.sh SOURCE DEST OLD_EMAIL NEW_EMAIL}
dest=${2:?usage: clean-copy.sh SOURCE DEST OLD_EMAIL NEW_EMAIL}
old=${3:?usage: clean-copy.sh SOURCE DEST OLD_EMAIL NEW_EMAIL}
new=${4:?usage: clean-copy.sh SOURCE DEST OLD_EMAIL NEW_EMAIL}

command -v git-filter-repo >/dev/null || { echo "clean-copy: git-filter-repo not found" >&2; exit 2; }
[ ! -e "$dest" ] || { echo "clean-copy: $dest already exists" >&2; exit 2; }

# Only main: pull request refs, other branches and tags would carry the old
# commits. --no-local makes a real copy of the objects, not hard links.
git clone --no-local --single-branch --branch main --no-tags "$src" "$dest"
cd "$dest"

git filter-repo --force \
  --email-callback "return b'$new' if email.lower() == b'$old'.lower() else email"

# filter-repo drops origin; a copy with no remote cannot be pushed by mistake.
git remote | grep -q . && { echo "clean-copy: a remote is still configured" >&2; exit 1; }

# The old address must be gone from metadata and from message bodies
# (trailers such as Co-authored-by are not rewritten above).
if git log --all --format='%ae%n%ce%n%B' | grep -qiF -- "$old"; then
  echo "clean-copy: the old address is still in the history" >&2
  exit 1
fi
if git grep -qiF -- "$old" $(git rev-list --all); then
  echo "clean-copy: the old address is in file contents" >&2
  exit 1
fi
echo "clean-copy: $(git rev-list --all | wc -l | tr -d ' ') commits on main, old address absent, no remote"
