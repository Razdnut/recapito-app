#!/usr/bin/env bash
# Scans every commit the repository can reach for credentials, API keys and
# key files, and prints only where each finding is: rule, file, line and
# commit. The matched text never reaches the output or the report.
#
#   scripts/secret-scan.sh GITLEAKS [REPO]
#
# GITLEAKS is the path to a gitleaks binary (docs/security.md names the
# pinned release). REPO defaults to the current directory. Exits 1 when
# anything is found, 2 on a usage or scanner error.
set -euo pipefail

gitleaks=${1:?usage: secret-scan.sh GITLEAKS [REPO]}
repo=${2:-.}
here=$(cd "$(dirname "$0")/.." && pwd)
config=${SECRET_SCAN_CONFIG:-$here/.gitleaks.toml}
ignore=${SECRET_SCAN_IGNORE:-$here/.gitleaksignore}
# A shallow clone hides older commits, so a clean scan of it proves nothing.
[ "$(git -C "$repo" rev-parse --is-shallow-repository)" = false ] ||
  { echo "secret-scan: $repo is a shallow clone; run git fetch --unshallow --all --tags first" >&2; exit 2; }
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
summary=${GITHUB_STEP_SUMMARY:-/dev/null}
failed=0

# 1. Credentials and API keys in file contents, across all reachable history.
report=$work/gitleaks.json
set +e
"$gitleaks" git --config "$config" --gitleaks-ignore-path "$ignore" \
  --log-opts=--all --redact=100 --no-banner --log-level error \
  --exit-code 1 --report-format json --report-path "$report" "$repo"
status=$?
set -e
case $status in
  0) ;;
  1) failed=1 ;;
  *) echo "secret-scan: gitleaks stopped with status $status" >&2; exit 2 ;;
esac
if [ "$failed" = 1 ]; then
  {
    echo "### Possible secrets in history"
    echo
    echo "| Rule | File | Line | Commit |"
    echo "| --- | --- | --- | --- |"
    jq -r '.[] | "| \(.RuleID) | \(.File) | \(.StartLine) | \(.Commit[0:12]) |"' "$report"
    echo
    echo "Matched text is withheld. If a finding is a real credential, revoke it first; see docs/security.md."
  } | tee -a "$summary"
fi

# 2. Files that usually hold keys or private data, by name, in any reachable
#    commit. A key file can be binary, so its contents may match no rule.
names=$work/names
git -C "$repo" log --all --pretty=format: --name-only --diff-filter=A | sort -u > "$names"
flagged=$work/flagged
: > "$flagged"
while IFS= read -r path; do
  [ -n "$path" ] || continue
  base=${path##*/}
  case $base in
    .env.example|.env.sample|.env.template|*.pub) continue ;;
    *.jks|*.keystore|*.p12|*.pfx|*.p8|*.pem|*.key|*.ppk|*.gpg|*.asc) ;;
    id_rsa*|id_dsa*|id_ecdsa*|id_ed25519*) ;;
    .env|.env.*|.netrc|.npmrc|.pypirc|.git-credentials|credentials.json) ;;
    local.properties|keystore.properties|signing.properties) ;;
    google-services.json|GoogleService-Info.plist|*.tfstate|*.tfstate.*) ;;
    *.sqlite|*.sqlite3|*.db|*.db-wal|*.db-shm) ;;
    *) continue ;;
  esac
  echo "$path" >> "$flagged"
done < "$names"
if [ -s "$flagged" ]; then
  failed=1
  {
    echo "### Key or data files in history"
    echo
    sed 's/^/- /' "$flagged"
    echo
  } | tee -a "$summary"
fi

if [ "$failed" = 0 ]; then
  echo "secret-scan: no secrets or key files found in $(git -C "$repo" rev-list --all | wc -l | tr -d ' ') commits" | tee -a "$summary"
fi
exit "$failed"
