# Publish a clean copy

Use this when the private repository's history carries a personal address that should not become public. The old repository stays private and unchanged; a new public repository starts from a rewritten copy of `main`. Pull requests, other branches, tags and CI history stay in the private original.

## Prepare the copy (local, reversible)

1. Install `git-filter-repo` (`pip install git-filter-repo==2.47.0`).
2. Run `scripts/clean-copy.sh SOURCE DEST OLD_EMAIL NEW_EMAIL`. SOURCE is a clone of the private repository, DEST a new directory, OLD_EMAIL the address to remove and NEW_EMAIL the replacement, such as the GitHub `ID+name@users.noreply.github.com` address.
3. The script copies only `main`, rewrites author, committer and tagger addresses, removes the remote, and fails if the old address is still in any commit message, trailer or file.
4. Run `scripts/secret-scan.sh "$(command -v gitleaks)" DEST` on the copy and read the result.

GitHub's signatures on squash merges do not survive the rewrite, so commits in the copy show as unsigned. Every commit ID changes; links to old commits, the release tag and image labels no longer match.

## Publish the copy (outward; each step needs the owner's approval)

1. Create the new repository, push `main` from DEST, and check that it holds no other refs.
2. Turn on the GitHub setting that keeps the commit email private, and set the git identity for this project to the noreply address, so new commits do not bring the address back.
3. Re-create the release from the new repository: build and sign the APK, publish checksums, and run the image workflow so its labels point at the new commits.
4. Rename the old repository as an archive and keep it private. Do not rewrite or delete it in place: its pull request refs and overwritten commits keep the address on GitHub either way.
5. After publishing, enable secret scanning, push protection and a branch rule that requires the Secret scan check, then update links and project settings that name the old repository.

Whether the GHCR package becomes public is a separate, irreversible choice; decide it after checking the image.
