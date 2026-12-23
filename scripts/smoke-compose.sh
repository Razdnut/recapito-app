#!/usr/bin/env bash
# End-to-end check of deploy/generate-compose.sh: generate a Compose folder for
# a chosen domain, HTTPS port and data folder, start it with no .env, and check
# that Recapito answers through Caddy on that port and keeps its database in
# that folder, even after `docker compose down -v`.
#
# usage: scripts/smoke-compose.sh IMAGE:TAG   (for example recapito:dev)
# Needs docker with Compose 2.24.4 or later, curl, jq and two free local ports
# (SMOKE_PORT, default 18444, and SMOKE_HTTP_PORT, default 18081).
set -euo pipefail

IMAGE=${1:?image with tag, such as recapito:dev}
case $IMAGE in
  *:*) REPO=${IMAGE%:*} TAG=${IMAGE##*:} ;;
  *) echo "usage: $0 IMAGE:TAG" >&2; exit 2 ;;
esac
case $TAG in */*) echo "usage: $0 IMAGE:TAG" >&2; exit 2 ;; esac
PORT=${SMOKE_PORT:-18444}
HTTP_PORT=${SMOKE_HTTP_PORT:-18081}
ROOT=$(cd "$(dirname "$0")/.." && pwd)
WORK=$(cd "$(mktemp -d)" && pwd -P)
OUT=$WORK/recapito
DATA=$WORK/data
PW='correct horse battery staple'
export COMPOSE_PROJECT_NAME=smokecompose$$

# The generated file must work without any RECAPITO_* value from the shell.
for v in $(compgen -e | grep '^RECAPITO_' || true); do unset "$v"; done

dc() { (cd "$OUT" && docker compose -f compose.yaml -f "$WORK/loopback.yaml" "$@"); }

cleanup() {
  [ -f "$OUT/compose.yaml" ] && dc down -v --remove-orphans >/dev/null 2>&1 || true
  # The data folder belongs to UID 10001, so only a container can empty it.
  [ -d "$DATA" ] && docker run --rm --network none --user 0:0 -v "$WORK:/work" \
    --entrypoint rm "$IMAGE" -rf /work/data >/dev/null 2>&1 || true
  rm -rf "$WORK"
}
trap cleanup EXIT

fail() { echo "FAIL: $*" >&2; exit 1; }
ok() { echo "ok: $*"; }
api() {
  curl -sk --resolve "localhost:$PORT:127.0.0.1" --resolve "localhost:$HTTP_PORT:127.0.0.1" "$@"
}
url() { echo "https://localhost:$PORT$1"; }

wait_ready() {
  local id
  id=$(dc ps -q recapito)
  for _ in $(seq 60); do
    [ "$(docker inspect -f '{{.State.Health.Status}}' "$id")" = healthy ] &&
      [ "$(api -o /dev/null -w '%{http_code}' "$(url /healthz)")" = 200 ] && return 0
    sleep 1
  done
  dc logs >&2
  fail "Recapito never answered /healthz through Caddy on port $PORT"
}

login() {
  rm -f "$WORK/cookies"
  local body
  body=$(api -c "$WORK/cookies" -H 'Content-Type: application/json' \
    -d "{\"username\":\"admin\",\"password\":\"$PW\"}" "$(url /api/v1/admin/login)")
  CSRF=$(jq -r '.csrf_token // empty' <<<"$body")
  [ -n "$CSRF" ] || fail "login failed: $body"
}

admin() { api -b "$WORK/cookies" -H "X-CSRF-Token: $CSRF" "$@"; }

# --- generate ----------------------------------------------------------------
"$ROOT/deploy/generate-compose.sh" --domain localhost --port "$PORT" --data "$DATA" \
  --image "$REPO" --version "$TAG" --out "$OUT" >"$WORK/generate.log" ||
  { cat "$WORK/generate.log" >&2; fail "generator"; }
[ -f "$OUT/compose.yaml" ] && [ -f "$OUT/Caddyfile" ] || fail "compose.yaml or Caddyfile missing"
[ ! -e "$OUT/.env" ] || fail "the generated folder should not need a .env"
[ "$(ls -nd "$DATA" | awk '{print $3 ":" $4}')" = 10001:10001 ] || fail "data folder is not owned by 10001:10001"
ok "generator wrote compose.yaml and Caddyfile; data folder belongs to 10001:10001"

CONFIG=$(cd "$OUT" && docker compose config --format json) || fail "generated compose.yaml does not load on its own"
q() { jq -r "$1" <<<"$CONFIG"; }
[ "$(q .services.recapito.image)" = "$IMAGE" ] || fail "image is $(q .services.recapito.image)"
[ "$(q .services.recapito.environment.RECAPITO_PUBLIC_URL)" = "https://localhost:$PORT" ] ||
  fail "public URL is $(q .services.recapito.environment.RECAPITO_PUBLIC_URL)"
[ "$(q '.services.recapito.volumes[] | select(.target == "/data") | "\(.type) \(.source)"')" = "bind $DATA" ] ||
  fail "/data is not the chosen folder"
[ "$(q '[.services.caddy.ports[] | "\(.published):\(.target)/\(.protocol)"] | join(" ")')" = \
  "80:80/tcp $PORT:$PORT/tcp $PORT:$PORT/udp" ] || fail "Caddy ports are $(q '.services.caddy.ports')"
[ "$(q .services.caddy.environment.RECAPITO_HTTPS_PORT)" = "$PORT" ] || fail "Caddy is not told its HTTPS port"
ok "compose.yaml loads with no .env: image $IMAGE, https://localhost:$PORT, /data bound to the chosen folder"

# Publish on loopback only and move port 80 to a free port, so the check exposes
# nothing to the network and runs beside a web server. Everything else is the
# generated file as written.
cat >"$WORK/loopback.yaml" <<EOF
services:
  caddy:
    ports: !override
      - "127.0.0.1:$HTTP_PORT:80"
      - "127.0.0.1:$PORT:$PORT"
EOF

# --- first run ---------------------------------------------------------------
printf '%s\n' "$PW" | dc run --rm -T --no-deps recapito set-admin-password admin >/dev/null 2>"$WORK/password.err" ||
  { cat "$WORK/password.err" >&2; fail "set-admin-password"; }
dc up -d --quiet-pull >/dev/null 2>&1 || { dc logs >&2; fail "docker compose up"; }
wait_ready
ok "docker compose up: Recapito answers https://localhost:$PORT/healthz through Caddy"

redirect=$(api -o /dev/null -w '%{http_code} %{redirect_url}' "http://localhost:$HTTP_PORT/healthz")
[ "$redirect" = "308 https://localhost:$PORT/healthz" ] || fail "plain HTTP answered: $redirect"
ok "plain HTTP redirects to https://localhost:$PORT/"

login
created=$(admin -H 'Content-Type: application/json' -d '{"name":"Smoke","protocol":"ntfy","topic":"alerts"}' \
  "$(url /api/v1/admin/integrations)")
CRED=$(jq -r '.credential // empty' <<<"$created")
[ -n "$CRED" ] || fail "no credential: $created"
[ "$(jq -r .ingest_url <<<"$created")" = "https://localhost:$PORT/api/v1/ingest" ] ||
  fail "admin is shown $(jq -r .ingest_url <<<"$created")"
code=$(api -o /dev/null -w '%{http_code}' -H "Authorization: Bearer $CRED" -H 'Content-Type: application/json' \
  -d '{"title":"kept-in-folder","text":"body"}' "$(url /api/v1/ingest)")
[ "$code" = 201 ] || fail "ingest answered $code"
ok "signed in, created an integration shown at https://localhost:$PORT, saved a message"

# --- the database lives in the chosen folder ---------------------------------
dc down -v >/dev/null 2>&1
[ -z "$(docker volume ls -q --filter "name=${COMPOSE_PROJECT_NAME}_recapito-data")" ] ||
  fail "a recapito-data volume was created"
docker run --rm --network none -v "$DATA:/data:ro" --entrypoint ls "$IMAGE" /data | grep -qx recapito.db ||
  fail "recapito.db is not in the chosen folder"
dc up -d >/dev/null 2>&1 || { dc logs >&2; fail "second docker compose up"; }
wait_ready
login
titles=$(admin "$(url '/api/v1/messages?limit=200')" | jq -r '[.messages[] | select(.source.protocol != "recapito") | .title] | join(",")')
[ "$titles" = kept-in-folder ] || fail "after down -v and up the messages are: $titles"
ok "after docker compose down -v and up, the password and the message are still there"
echo "ALL CHECKS PASSED"
