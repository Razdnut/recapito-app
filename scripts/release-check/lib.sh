# Shared helpers for the release checks; source it, do not run it.
# Provides a disposable Recapito (built from this checkout), an admin login,
# and small assertion helpers. Everything lives in $WORK and is removed on exit.

ROOT=$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)
WORK=$(mktemp -d)
PIDS=()
CONTAINERS=()
FAILS=0
PASSES=0
ADMIN_PW="release-check-pw-$$"
free_port() { python3 -c 'import socket; s=socket.socket(); s.bind(("",0)); print(s.getsockname()[1])'; }

cleanup() {
  for c in "${CONTAINERS[@]:-}"; do [ -n "$c" ] && docker rm -f "$c" >/dev/null 2>&1 || true; done
  for p in "${PIDS[@]:-}"; do [ -n "$p" ] && kill "$p" 2>/dev/null || true; done
  rm -rf "$WORK"
}
trap cleanup EXIT

die() { echo "FAIL: $*" >&2; exit 1; }
pass() { PASSES=$((PASSES + 1)); echo "ok: $*"; }
nope() { FAILS=$((FAILS + 1)); echo "FAIL: $*" >&2; }

# expect <what> <wanted> <got>
expect() { if [ "$2" = "$3" ]; then pass "$1 ($3)"; else nope "$1: wanted $2, got $3"; fi; }
finish() { echo "$PASSES passed, $FAILS failed"; [ "$FAILS" = 0 ]; }

build_server() {
  [ -x "$WORK/recapito" ] || (cd "$ROOT/server" && go build -o "$WORK/recapito" ./cmd/recapito)
}

# start_server [VAR=value ...]: a fresh database and server on a free port.
# Sets BASE and SERVER_PID; the log goes to $WORK/server.log.
start_server() {
  build_server
  rm -f "$WORK"/r.db*
  PORT=$(free_port); BASE=http://127.0.0.1:$PORT
  printf '%s\n' "$ADMIN_PW" | RECAPITO_DB="$WORK/r.db" "$WORK/recapito" set-admin-password admin >/dev/null
  env RECAPITO_DB="$WORK/r.db" RECAPITO_ADDR=127.0.0.1:$PORT RECAPITO_SECURE_COOKIES=false RECAPITO_SECURITY_ALERTS=false "$@" \
    "$WORK/recapito" serve >>"$WORK/server.log" 2>&1 &
  SERVER_PID=$!; PIDS+=($SERVER_PID)
  for _ in $(seq 60); do curl -fs "$BASE/healthz" >/dev/null 2>&1 && return 0; sleep 0.2; done
  cat "$WORK/server.log" >&2; die "server did not start"
}
# restart_server [VAR=value ...]: same database, same address, new process.
restart_server() {
  env RECAPITO_DB="$WORK/r.db" RECAPITO_ADDR=127.0.0.1:$PORT RECAPITO_SECURE_COOKIES=false RECAPITO_SECURITY_ALERTS=false "$@" \
    "$WORK/recapito" serve >>"$WORK/server.log" 2>&1 &
  SERVER_PID=$!; PIDS+=($SERVER_PID)
  for _ in $(seq 100); do curl -fs "$BASE/healthz" >/dev/null 2>&1 && return 0; sleep 0.2; done
  cat "$WORK/server.log" >&2; die "server did not restart"
}
stop_server() { kill "$SERVER_PID" 2>/dev/null || true; wait "$SERVER_PID" 2>/dev/null || true; }

login() {
  curl -fs -c "$WORK/jar" -H 'Content-Type: application/json' \
    -d "{\"username\":\"admin\",\"password\":\"$ADMIN_PW\"}" "$BASE/api/v1/admin/login" >"$WORK/login.json" || die "admin login"
  CSRF=$(jq -r .csrf_token "$WORK/login.json")
}
admin() { curl -s -b "$WORK/jar" -H "X-CSRF-Token: $CSRF" -H 'Content-Type: application/json' "$@"; }
# code <curl args...>: HTTP status only.
code() { curl -s -o /dev/null -w '%{http_code}' --max-time 20 "$@"; }
# mk <name> <protocol> [topic]: creates an integration; prints its JSON answer.
mk() {
  local body="{\"name\":\"$1\",\"protocol\":\"$2\""
  [ -n "${3:-}" ] && body+=",\"topic\":\"$3\""
  admin -d "$body}" "$BASE/api/v1/admin/integrations"
}
# stored <integration id>: number of stored messages.
stored() { admin "$BASE/api/v1/messages?limit=200&integration_id=$1" | jq '.messages | length'; }
total() { admin "$BASE/api/v1/messages?limit=200" | jq '.messages | length'; }
