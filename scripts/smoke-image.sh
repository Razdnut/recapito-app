#!/usr/bin/env bash
# End-to-end check of the container image behind the real deploy/Caddyfile:
# first run, HTTPS, a long-lived event stream through the proxy, log masking,
# consistent backup, update, rollback and a performed restore.
#
# usage: scripts/smoke-image.sh OLD_IMAGE NEW_IMAGE
# Needs docker, curl and a free local port (default 18443, set SMOKE_PORT).
set -euo pipefail

OLD=${1:?old image}
NEW=${2:?new image}
PORT=${SMOKE_PORT:-18443}
ROOT=$(cd "$(dirname "$0")/.." && pwd)
RUN=smoke$$
WORK=$(mktemp -d)
NET=$RUN-net
VOL=$RUN-data
PW='correct horse battery staple'
SECRET_PATH=SECRETPATHMARK$RANDOM$RANDOM
SECRET_QUERY=SECRETQUERYMARK$RANDOM$RANDOM
SECRET_BEARER=SECRETBEARERMARK$RANDOM$RANDOM

cleanup() {
  docker rm -f "$RUN-app" "$RUN-caddy" >/dev/null 2>&1 || true
  docker volume rm -f "$VOL" "$RUN-caddy" >/dev/null 2>&1 || true
  docker network rm "$NET" >/dev/null 2>&1 || true
  [ -n "${STREAM_PID:-}" ] && kill "$STREAM_PID" 2>/dev/null || true
  rm -rf "$WORK"
}
trap cleanup EXIT

fail() { echo "FAIL: $*" >&2; exit 1; }
ok() { echo "ok: $*"; }
api() { curl -sk --resolve "localhost:$PORT:127.0.0.1" "$@"; }
url() { echo "https://localhost:$PORT$1"; }

docker network create "$NET" >/dev/null
docker volume create "$VOL" >/dev/null

start_app() { # image
  docker rm -f "$RUN-app" >/dev/null 2>&1 || true
  docker run -d --name "$RUN-app" --network "$NET" --network-alias recapito \
    --read-only --cap-drop ALL --security-opt no-new-privileges:true \
    -e RECAPITO_PUBLIC_URL="https://localhost:$PORT" -e RECAPITO_TRUST_FORWARDED_FOR=true -e RECAPITO_SECURITY_ALERTS=false \
    -v "$VOL:/data" "$1" >/dev/null
  for _ in $(seq 60); do
    [ "$(docker inspect -f '{{.State.Health.Status}}' "$RUN-app")" = healthy ] && return 0
    sleep 1
  done
  docker logs "$RUN-app" >&2
  fail "container never became healthy"
}

login() {
  rm -f "$WORK/cookies"
  local body
  body=$(api -c "$WORK/cookies" -H 'Content-Type: application/json' \
    -d "{\"username\":\"admin\",\"password\":\"$PW\"}" "$(url /api/v1/admin/login)")
  CSRF=$(echo "$body" | sed -n 's/.*"csrf_token":"\([^"]*\)".*/\1/p')
  [ -n "$CSRF" ] || fail "login failed: $body"
}

admin() { api -b "$WORK/cookies" -H "X-CSRF-Token: $CSRF" "$@"; }

count_messages() {
  admin "$(url '/api/v1/messages?limit=200')" | grep -o '"title"' | wc -l
}

post() { # title
  local code
  code=$(api -o /dev/null -w '%{http_code}' -H "Authorization: Bearer $CRED" -H 'Content-Type: application/json' \
    -d "{\"title\":\"$1\",\"text\":\"body\"}" "$(url /api/v1/ingest)")
  [ "$code" = 201 ] || fail "ingest $1 answered $code"
}

# --- first run -------------------------------------------------------------
printf '%s\n' "$PW" | docker run --rm -i --read-only --cap-drop ALL -v "$VOL:/data" "$OLD" set-admin-password admin >/dev/null
ok "first run: admin password set through stdin"

start_app "$OLD"
ok "old image reports healthy through its own HEALTHCHECK ($(docker run --rm "$OLD" version))"

docker run -d --name "$RUN-caddy" --network "$NET" -p "127.0.0.1:$PORT:443" \
  -e RECAPITO_DOMAIN=localhost -v "$ROOT/deploy/Caddyfile:/etc/caddy/Caddyfile:ro" \
  -v "$RUN-caddy:/data" caddy:2-alpine >/dev/null
for _ in $(seq 60); do
  [ "$(api -o /dev/null -w '%{http_code}' "$(url /healthz)")" = 200 ] && break
  sleep 1
done
[ "$(api -o /dev/null -w '%{http_code}' "$(url /healthz)")" = 200 ] || { docker logs "$RUN-caddy" >&2; fail "HTTPS health through Caddy"; }
ok "HTTPS answers through Caddy"
[ "$(api "$(url /)" | grep -c '<div id="root"')" -ge 1 ] || fail "web app not served from the image"
ok "admin web app is served"

login
CRED=$(admin -H 'Content-Type: application/json' -d '{"name":"Smoke","protocol":"ntfy","topic":"alerts"}' \
  "$(url /api/v1/admin/integrations)" | sed -n 's/.*"credential":"\([^"]*\)".*/\1/p')
[ -n "$CRED" ] || fail "no credential"
for i in 1 2 3; do post "before-$i"; done
[ "$(count_messages)" = 3 ] || fail "expected 3 messages"
ok "three messages saved"

# --- long-lived stream through the proxy -----------------------------------
admin -N --max-time 40 "$(url /api/v1/events/stream)" >"$WORK/stream" 2>/dev/null &
STREAM_PID=$!
sleep 3
post "live-event"
for _ in $(seq 10); do grep -q 'live-event' "$WORK/stream" && break; sleep 1; done
grep -q 'live-event' "$WORK/stream" || fail "event did not reach the open stream through Caddy"
kill -0 "$STREAM_PID" 2>/dev/null || fail "stream closed early"
ok "open event stream got a new message through Caddy within seconds, connection still open"
kill "$STREAM_PID" 2>/dev/null || true; STREAM_PID=
BEFORE_COUNT=$(count_messages)

# --- consistent backup -----------------------------------------------------
docker exec "$RUN-app" recapito backup - >"$WORK/backup.db" 2>"$WORK/backup.err" || { cat "$WORK/backup.err" >&2; fail "backup"; }
[ "$(head -c 15 "$WORK/backup.db")" = "SQLite format 3" ] || fail "backup is not a SQLite file"
ok "backup taken from the running container ($(wc -c <"$WORK/backup.db") bytes)"
post "after-backup"

# --- update, then rollback -------------------------------------------------
docker stop -t 20 "$RUN-app" >/dev/null
start_app "$NEW"
login
[ "$(count_messages)" = $((BEFORE_COUNT + 1)) ] || fail "update lost messages"
ok "update to $(docker run --rm "$NEW" version): data and credentials kept"
post "on-new-version"
docker stop -t 20 "$RUN-app" >/dev/null
start_app "$OLD"
login
[ "$(count_messages)" = $((BEFORE_COUNT + 2)) ] || fail "rollback lost messages"
ok "rollback to $(docker run --rm "$OLD" version): data kept (same schema)"

# --- masking while traffic with secrets passes ------------------------------
api -o /dev/null -H "Authorization: Bearer $SECRET_BEARER" "$(url "/hooks/discord/$SECRET_PATH?token=$SECRET_QUERY")" || true
docker stop -t 20 "$RUN-app" >/dev/null
api -o /dev/null "$(url "/hooks/slack/$SECRET_PATH?token=$SECRET_QUERY")" || true # upstream down: Caddy logs an error
sleep 1
docker logs "$RUN-caddy" >"$WORK/caddy.log" 2>&1
docker logs "$RUN-app" >"$WORK/app.log" 2>&1
grep -q '"status":' "$WORK/caddy.log" || fail "Caddy wrote no access line, so the masking check proves nothing"
grep -qi 'error' "$WORK/caddy.log" || fail "Caddy wrote no error line, so the masking check proves nothing"
for s in "$SECRET_PATH" "$SECRET_QUERY" "$SECRET_BEARER" "$CRED"; do
  if grep -q "$s" "$WORK/caddy.log" "$WORK/app.log"; then fail "a secret appears in a log"; fi
done
ok "secret path, query token, bearer token and source credential are absent from Caddy and server logs"

# --- restore ---------------------------------------------------------------
docker run --rm -i --read-only --cap-drop ALL -v "$VOL:/data" "$OLD" restore - <"$WORK/backup.db"
start_app "$OLD"
login
[ "$(count_messages)" = "$BEFORE_COUNT" ] || fail "restore did not return to the backed-up state (got $(count_messages), want $BEFORE_COUNT)"
admin "$(url '/api/v1/messages?limit=200')" | grep -q 'after-backup' && fail "message written after the backup survived the restore"
post "post-restore"
ok "restore returned to the $BEFORE_COUNT backed-up messages; the integration credential still works"
echo "ALL CHECKS PASSED"
