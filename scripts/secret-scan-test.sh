#!/usr/bin/env bash
# Checks scripts/secret-scan.sh against throwaway repositories with planted
# fake secrets, made up at run time so none is ever committed here.
# Intent: the scan must catch credentials, API keys and key files anywhere in
# history and must never print what it matched.
#
#   scripts/secret-scan-test.sh GITLEAKS
set -euo pipefail

gitleaks=${1:?usage: secret-scan-test.sh GITLEAKS}
here=$(cd "$(dirname "$0")/.." && pwd)
scan=$here/scripts/secret-scan.sh
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
: > "$work/no-ignores"
export SECRET_SCAN_IGNORE=$work/no-ignores GITHUB_STEP_SUMMARY=$work/summary
export GIT_AUTHOR_NAME=test GIT_AUTHOR_EMAIL=test@example.invalid
export GIT_COMMITTER_NAME=test GIT_COMMITTER_EMAIL=test@example.invalid
fails=0

random() { # count charset
  local pool
  pool=$(head -c 4096 /dev/urandom | LC_ALL=C tr -dc "$2")
  printf '%s' "${pool:0:$1}"
}
new_repo() {
  rm -rf "$work/repo" && git init -q -b main "$work/repo"
  echo "# test" > "$work/repo/README.md"
  commit "start"
}
commit() {
  git -C "$work/repo" add -A && git -C "$work/repo" commit -q -m "$1"
}
expect() { # name wanted-status [text the output must hold]
  local name=$1 want=$2 hold=${3:-} got=0
  : > "$work/summary"
  "$scan" "$gitleaks" "$work/repo" > "$work/out" 2>&1 || got=$?
  if [ "$got" != "$want" ]; then
    echo "FAIL $name: exit $got, wanted $want"; sed 's/^/  /' "$work/out"; fails=$((fails + 1)); return
  fi
  if [ -n "$hold" ] && ! grep -qF -- "$hold" "$work/out"; then
    echo "FAIL $name: output lacks '$hold'"; fails=$((fails + 1)); return
  fi
  for planted in "${secrets[@]}"; do
    if grep -qF -- "$planted" "$work/out" "$work/summary"; then
      echo "FAIL $name: output holds the planted value"; fails=$((fails + 1)); return
    fi
  done
  echo "ok   $name"
}

github_token="ghp_$(random 36 A-Za-z0-9)"
recapito_token="rcp_src_$(random 43 A-Za-z0-9_-)"
secrets=("$github_token" "$recapito_token")

new_repo
expect "clean repository passes" 0

new_repo
printf 'token = "%s"\n' "$github_token" > "$work/repo/config.toml"; commit "add config"
expect "GitHub token in a file fails, redacted" 1 "github-pat"

new_repo
printf 'curl -H "Authorization: Bearer %s" http://push.example.com/alerts\n' "$recapito_token" > "$work/repo/send.sh"; commit "add sender"
expect "Recapito credential fails, redacted" 1 "recapito-credential"

new_repo
printf 'token = "%s"\n' "$github_token" > "$work/repo/config.toml"; commit "add config"
git -C "$work/repo" rm -q config.toml; commit "remove config"
expect "secret removed in a later commit still fails" 1 "github-pat"

new_repo
git -C "$work/repo" switch -q -c side
printf 'token = "%s"\n' "$github_token" > "$work/repo/config.toml"; commit "side config"
git -C "$work/repo" switch -q main
expect "secret on another branch fails" 1 "github-pat"

new_repo
mkdir -p "$work/repo/android"; head -c 2048 /dev/urandom > "$work/repo/android/upload.jks"; commit "add key"
expect "key file by name fails" 1 "android/upload.jks"

new_repo
mkdir -p "$work/repo/deploy/systemd"
echo "RECAPITO_DOMAIN=push.example.com" > "$work/repo/deploy/.env.example"
echo "RECAPITO_ADDR=127.0.0.1:8080" > "$work/repo/deploy/systemd/recapito.env"
echo 'HttpApi("http://127.0.0.1", "rcp_dev_x")' > "$work/repo/Fixture.kt"; commit "examples"
expect "example settings and short fixtures pass" 0

[ "$fails" = 0 ] && echo "secret-scan-test: all checks passed" || { echo "secret-scan-test: $fails failed"; exit 1; }
