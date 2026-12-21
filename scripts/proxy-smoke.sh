#!/usr/bin/env bash
# End-to-end check of a Recapito image behind each supplied reverse proxy
# configuration (deploy/nginx, deploy/traefik, deploy/Caddyfile with
# deploy/compose.yaml, deploy/pangolin). For every proxy it checks:
#   - HTTPS health and the admin web app;
#   - per-client rate limits: two clients with public-looking addresses share
#     one proxy, one forges X-Forwarded-For, and each keeps its own login budget;
#   - an SSE event stream over HTTP/1.1 held open past 60 seconds still
#     delivers a new message;
#   - an ntfy JSON subscription with compression accepted gets a message at once;
#   - no webhook secret, query token, credential header or source credential in
#     the proxy's or the server's logs, also while Recapito is down.
#
# usage: scripts/proxy-smoke.sh IMAGE [nginx|traefik|caddy|pangolin ...]
# Needs docker with compose v2.24 or later and openssl. Pulls the proxy and
# curl images. Runs the named proxies (default: all) one after another, about
# two minutes each. Set PROXY_SMOKE_LOGS to a directory to keep each run's
# proxy and server logs there.
set -euo pipefail

IMAGE=${1:?usage: scripts/proxy-smoke.sh IMAGE [proxy ...]}
shift
PROXIES=("$@")
[ ${#PROXIES[@]} -gt 0 ] || PROXIES=(nginx traefik caddy pangolin)
ROOT=$(cd "$(dirname "$0")/.." && pwd)
CURL_IMAGE=curlimages/curl:8.24.0
NGINX_IMAGE=nginx:1.30-alpine
PW='correct horse battery staple'
# Longer than the 60-second limits of nginx (proxy_read_timeout) and Traefik
# (readTimeout) defaults, so a stream that survives this has outlived both.
HOLD_SECONDS=${PROXY_SMOKE_HOLD_SECONDS:-65}

fail() { echo "FAIL [$PROXY]: $*" >&2; exit 1; }
ok() { echo "ok [$PROXY]: $*"; }

# Clients sit on an "edge" network whose addresses are outside every private
# range, like senders on the internet; the proxy joins it at .2.
client() { # a|b curl-args...
  local who=$1
  shift
  docker exec "$RUN-$who" curl -sk --max-time 150 --resolve "$HOST:443:$EDGE_PREFIX.2" "$@"
}
url() { echo "https://$HOST$1"; }

cleanup_run() {
  [ -n "${WORK:-}" ] || return 0
  set +e
  [ -n "${SSE_PID:-}" ] && kill "$SSE_PID" 2>/dev/null
  [ -n "${NTFY_PID:-}" ] && kill "$NTFY_PID" 2>/dev/null
  SSE_PID= NTFY_PID=
  "stop_$PROXY" >/dev/null 2>&1
  docker rm -f "$RUN-a" "$RUN-b" >/dev/null 2>&1
  docker network rm "$RUN-edge" >/dev/null 2>&1
  rm -rf "$WORK"
  WORK=
  set -e
}
trap 'cleanup_run' EXIT

set_password() { # docker run options for the data volume...
  printf '%s\n' "$PW" | docker run --rm -i --read-only --cap-drop ALL "$@" "$IMAGE" set-admin-password admin >/dev/null
}

# --- nginx: deploy/nginx/recapito.conf with the edits the guide asks for ----
start_nginx() {
  HOST=localhost
  docker network create "$RUN-net" >/dev/null
  docker volume create "$RUN-data" >/dev/null
  set_password -v "$RUN-data:/data"
  docker run -d --name "$RUN-app" --network "$RUN-net" --network-alias recapito \
    --read-only --cap-drop ALL --security-opt no-new-privileges:true \
    -e RECAPITO_PUBLIC_URL="https://$HOST" -e RECAPITO_TRUSTED_PROXIES=private \
    -e RECAPITO_LOGIN_RATE_PER_MIN=1 -e RECAPITO_LOGIN_BURST=3 \
    -v "$RUN-data:/data" "$IMAGE" >/dev/null
  wait_healthy "$RUN-app"
  mkdir -p "$WORK/certs"
  openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:P-256 -nodes -days 1 -subj "/CN=$HOST" \
    -addext "subjectAltName=DNS:$HOST" -keyout "$WORK/certs/privkey.pem" -out "$WORK/certs/fullchain.pem" 2>/dev/null
  chmod 644 "$WORK/certs/privkey.pem"
  sed -e "s/push\.example\.com/$HOST/g" -e 's/server 127\.0\.0\.1:8080;/server recapito:8080;/' \
    "$ROOT/deploy/nginx/recapito.conf" >"$WORK/recapito.conf"
  docker run -d --name "$RUN-nginx" --network "$RUN-net" \
    -v "$WORK/recapito.conf:/etc/nginx/conf.d/default.conf:ro" \
    -v "$WORK/certs:/etc/letsencrypt/live/$HOST:ro" "$NGINX_IMAGE" >/dev/null
  PROXY_CTR=$RUN-nginx
  APP_CTR=$RUN-app
}
stop_app_nginx() { docker stop -t 20 "$RUN-app" >/dev/null; }
stop_nginx() {
  docker rm -f "$RUN-nginx" "$RUN-app"
  docker volume rm -f "$RUN-data"
  docker network rm "$RUN-net"
}
# The access log must show the masked webhook requests, so the absence of
# secrets is not just the absence of logging. A stopped upstream gives 502 when
# its address is gone at once, 504 when nginx waits on a kept-alive connection.
assert_logged_nginx() {
  grep -q '"POST /hooks/discord/REDACTED HTTP/[0-9.]*" 204 ' "$1" || fail "nginx logged no masked webhook delivery"
  grep -Eq '"POST /hooks/discord/REDACTED HTTP/[0-9.]*" 50[24] ' "$1" || fail "nginx logged no masked webhook request while Recapito was down"
}

# --- Compose stacks: the supplied file plus a test override ---------------
compose() {
  docker compose -p "$RUN" --project-directory "$COMPOSE_DIR" --env-file "$WORK/env" \
    -f "$COMPOSE_DIR/compose.yaml" -f "$WORK/override.yaml" "$@"
}
start_compose() { # proxy service name, then override lines for it
  local svc=$1
  shift
  {
    echo "RECAPITO_DOMAIN=$HOST"
    echo "ACME_EMAIL=smoke@example.com"
  } >"$WORK/env"
  {
    echo "services:"
    echo "  recapito:"
    echo "    image: $IMAGE"
    echo "    environment:"
    echo "      RECAPITO_LOGIN_RATE_PER_MIN: \"1\""
    echo "      RECAPITO_LOGIN_BURST: \"3\""
    echo "  $svc:"
    echo "    ports: !reset []"
  } >"$WORK/override.yaml"
  printf '%s\n' "$PW" | compose run --rm -T --no-deps recapito set-admin-password admin >/dev/null
  compose up -d --quiet-pull >/dev/null 2>&1 || { compose logs >&2; fail "compose up"; }
  APP_CTR=$(compose ps -q recapito)
  PROXY_CTR=$(compose ps -q "$svc")
  wait_healthy "$APP_CTR"
}
stop_compose() { compose down -v --remove-orphans; }

start_traefik() {
  HOST=localhost
  COMPOSE_DIR=$ROOT/deploy/traefik
  start_compose traefik
}
stop_app_traefik() { compose stop -t 20 recapito >/dev/null 2>&1; }
stop_traefik() { stop_compose; }
# Once the container stops, Traefik drops its route and answers 404 itself.
assert_logged_traefik() {
  grep -q '"DownstreamStatus":204' "$1" || fail "Traefik wrote no access line for the webhook delivery"
  grep -Eq '"DownstreamStatus":(404|502|504)' "$1" || fail "Traefik wrote no access line while Recapito was down"
}

start_caddy() {
  HOST=localhost
  COMPOSE_DIR=$ROOT/deploy
  start_compose caddy
}
stop_app_caddy() { compose stop -t 20 recapito >/dev/null 2>&1; }
stop_caddy() { stop_compose; }
assert_logged_caddy() {
  grep -q '"status":502' "$1" || fail "Caddy wrote no access line for the requests answered 502"
  grep -qi '"level":"error"' "$1" || fail "Caddy wrote no error line, so the masking check proves nothing"
}

# --- Pangolin: a Pangolin server set up as its manual install does, with the
# resource from deploy/pangolin/blueprint.yaml on a local site ---------------
PANGOLIN_IMAGE=fosrl/pangolin:1.28.3
PANGOLIN_TRAEFIK_IMAGE=traefik:v3.7
pangolin_api() { # method path [json]
  docker exec "$RUN-pangolin" curl -s -b /tmp/smoke-cookies -c /tmp/smoke-cookies -X "$1" \
    -H 'Content-Type: application/json' -H 'X-CSRF-Token: x-csrf-protection' ${3:+-d "$3"} "http://localhost:3000/api/v1$2"
}
pangolin_ok() { # what method path [json]
  local what=$1 r
  shift
  r=$(pangolin_api "$@")
  case $r in *'"success":true'*) ;; *) fail "Pangolin $what: $r" ;; esac
}
start_pangolin() {
  HOST=push.example.test
  local pg=$WORK/pangolin
  mkdir -p "$pg/config/db" "$pg/config/letsencrypt" "$pg/traefik"
  cat >"$pg/config/config.yml" <<EOF
gerbil:
  start_port: 51820
  base_endpoint: "pangolin.example.test"
app:
  dashboard_url: "https://pangolin.example.test"
  log_level: "info"
  telemetry:
    anonymous_usage: false
domains:
  domain1:
    base_domain: "example.test"
server:
  secret: "$(openssl rand -hex 32)"
flags:
  require_email_verification: false
  disable_signup_without_invite: true
  disable_user_create_org: false
EOF
  # Traefik as Pangolin's installer writes it, plus the access log with the
  # settings the guide gives for turning it on. The certificate request fails
  # offline, so Traefik serves its own default certificate.
  cat >"$pg/traefik/traefik_config.yml" <<'EOF'
providers:
  http:
    endpoint: "http://pangolin:3001/api/v1/traefik-config"
    pollInterval: "2s"
experimental:
  plugins:
    badger:
      moduleName: "github.com/fosrl/badger"
      version: "v1.8.0"
log:
  level: "INFO"
  format: "common"
accessLog:
  format: json
  fields:
    names:
      RequestPath: drop
    headers:
      defaultMode: drop
certificatesResolvers:
  letsencrypt:
    acme:
      httpChallenge:
        entryPoint: web
      email: "smoke@example.test"
      storage: "/letsencrypt/acme.json"
entryPoints:
  web:
    address: ":80"
  websecure:
    address: ":443"
    transport:
      respondingTimeouts:
        readTimeout: "30m"
    http:
      tls:
        certResolver: "letsencrypt"
      encodedCharacters:
        allowEncodedSlash: true
        allowEncodedQuestionMark: true
serversTransport:
  insecureSkipVerify: true
EOF
  docker network create "$RUN-net" >/dev/null
  docker run -d --name "$RUN-pangolin" --network "$RUN-net" --network-alias pangolin \
    --health-cmd 'curl -fs http://localhost:3001/api/v1/' --health-interval 2s \
    -v "$pg/config:/app/config" "$PANGOLIN_IMAGE" >/dev/null
  wait_healthy "$RUN-pangolin" Pangolin
  docker run -d --name "$RUN-traefik" --network "$RUN-net" \
    -v "$pg/traefik:/etc/traefik:ro" -v "$pg/config/letsencrypt:/letsencrypt" \
    "$PANGOLIN_TRAEFIK_IMAGE" --configFile=/etc/traefik/traefik_config.yml >/dev/null

  docker volume create "$RUN-data" >/dev/null
  set_password -v "$RUN-data:/data"
  docker run -d --name "$RUN-app" --network "$RUN-net" --network-alias recapito \
    --read-only --cap-drop ALL --security-opt no-new-privileges:true \
    -e RECAPITO_PUBLIC_URL="https://$HOST" -e RECAPITO_TRUSTED_PROXIES=private \
    -e RECAPITO_LOGIN_RATE_PER_MIN=1 -e RECAPITO_LOGIN_BURST=3 \
    -v "$RUN-data:/data" "$IMAGE" >/dev/null
  wait_healthy "$RUN-app"

  # The first-run steps of Pangolin's dashboard, through its API.
  local token pass blueprint
  token=$(docker logs "$RUN-pangolin" 2>&1 | sed -n 's/.*Token: \([A-Za-z0-9]*\).*/\1/p' | head -1)
  [ -n "$token" ] || fail "no Pangolin setup token in its log"
  pass="Smoke-$(openssl rand -hex 12)-Pw1!"
  pangolin_ok "admin setup" PUT /auth/set-server-admin "{\"email\":\"admin@example.test\",\"password\":\"$pass\",\"setupToken\":\"$token\"}"
  pangolin_ok login POST /auth/login "{\"email\":\"admin@example.test\",\"password\":\"$pass\"}"
  pangolin_ok org PUT /org '{"orgId":"smoke","name":"Smoke","subnet":"100.90.128.0/24","utilitySubnet":"100.96.128.0/24"}'
  # The guide's step: HTTP Request Log Retention set to Disabled, since that
  # log stores every request's full address.
  pangolin_ok "request log retention" POST /org/smoke '{"settingsLogRetentionDaysRequest":0}'
  pangolin_ok site PUT /org/smoke/site '{"name":"Local","niceId":"local","type":"local"}'
  # The edits the guide asks for: the host name and the site identifier.
  blueprint=$(sed -e "s/push\.example\.com/$HOST/" -e 's/site: my-site/site: local/' "$ROOT/deploy/pangolin/blueprint.yaml" |
    awk '{ gsub(/\\/, "\\\\"); gsub(/"/, "\\\""); printf "%s\\n", $0 }')
  pangolin_ok blueprint PUT /org/smoke/blueprint "{\"name\":\"recapito\",\"blueprint\":\"$blueprint\"}"
  PROXY_CTR=$RUN-traefik
  APP_CTR=$RUN-app
}
stop_app_pangolin() { docker stop -t 20 "$RUN-app" >/dev/null; }
stop_pangolin() {
  docker rm -f "$RUN-traefik" "$RUN-pangolin" "$RUN-app"
  docker volume rm -f "$RUN-data"
  docker network rm "$RUN-net"
  # Pangolin and Traefik write their files as root into the mounted folders.
  docker run --rm -v "$WORK:/work" "$PANGOLIN_TRAEFIK_IMAGE" rm -rf /work/pangolin
}
# Pangolin keeps its own request log in its database; secrets must not be
# there either.
proxy_logs_pangolin() {
  docker logs "$RUN-traefik" 2>&1
  docker logs "$RUN-pangolin" 2>&1
  docker exec "$RUN-pangolin" sh -c 'cat /app/config/db/db.sqlite*'
}
assert_logged_pangolin() {
  grep -q '"DownstreamStatus":204' "$1" || fail "Traefik wrote no access line for the webhook delivery"
  grep -Eq '"DownstreamStatus":(502|504)' "$1" || fail "Traefik wrote no access line while Recapito was down"
}

wait_healthy() { # container [name]
  for _ in $(seq 90); do
    [ "$(docker inspect -f '{{.State.Health.Status}}' "$1")" = healthy ] && return 0
    sleep 1
  done
  docker logs "$1" >&2
  fail "${2:-Recapito} never became healthy"
}

run_proxy() {
  PROXY=$1
  RUN=pxs$$-$PROXY
  WORK=$(mktemp -d)
  EDGE_PREFIX=198.18.$((RANDOM % 250 + 1))
  SECRET_PATH=SECRETPATHMARK$RANDOM$RANDOM
  SECRET_QUERY=SECRETQUERYMARK$RANDOM$RANDOM
  SECRET_BEARER=SECRETBEARERMARK$RANDOM$RANDOM
  SECRET_KEY=SECRETGOTIFYMARK$RANDOM$RANDOM

  docker network create --subnet "$EDGE_PREFIX.0/24" "$RUN-edge" >/dev/null
  docker run -d --name "$RUN-a" --network "$RUN-edge" --ip "$EDGE_PREFIX.10" --entrypoint sleep "$CURL_IMAGE" infinity >/dev/null
  docker run -d --name "$RUN-b" --network "$RUN-edge" --ip "$EDGE_PREFIX.11" --entrypoint sleep "$CURL_IMAGE" infinity >/dev/null
  "start_$PROXY"
  docker network connect --ip "$EDGE_PREFIX.2" "$RUN-edge" "$PROXY_CTR"

  for _ in $(seq 90); do
    [ "$(client a -o /dev/null -w '%{http_code}' "$(url /healthz)")" = 200 ] && break
    sleep 1
  done
  [ "$(client a -o /dev/null -w '%{http_code}' "$(url /healthz)")" = 200 ] || { docker logs "$PROXY_CTR" >&2; fail "no HTTPS health through the proxy"; }
  # curl runs inside the client container, so its output comes back on stdout.
  client a -i "$(url /)" >"$WORK/index"
  grep -qi '^strict-transport-security: max-age=31536000' "$WORK/index" || fail "no HSTS header"
  grep -q '<div id="root"' "$WORK/index" || fail "web app not served"
  ok "HTTPS health, HSTS and the web app answer through the proxy"

  # --- sign in from client b and create two integrations ---------------------
  client b -i -H 'Content-Type: application/json' \
    -d "{\"username\":\"admin\",\"password\":\"$PW\"}" "$(url /api/v1/admin/login)" >"$WORK/login"
  CSRF=$(sed -n 's/.*"csrf_token":"\([^"]*\)".*/\1/p' "$WORK/login")
  SESSION=$(sed -n 's/^[Ss]et-[Cc]ookie: recapito_session=\([^;]*\);.*/\1/p' "$WORK/login")
  [ -n "$CSRF" ] && [ -n "$SESSION" ] || fail "sign-in failed: $(head -1 "$WORK/login")"
  admin() { client b -H "Cookie: recapito_session=$SESSION" -H "X-CSRF-Token: $CSRF" "$@"; }
  CRED=$(admin -H 'Content-Type: application/json' -d '{"name":"Proxy smoke","protocol":"ntfy","topic":"alerts"}' \
    "$(url /api/v1/admin/integrations)" | sed -n 's/.*"credential":"\([^"]*\)".*/\1/p')
  HOOK=$(admin -H 'Content-Type: application/json' -d '{"name":"Proxy hook","protocol":"discord"}' \
    "$(url /api/v1/admin/integrations)" | sed -n 's/.*"credential":"\([^"]*\)".*/\1/p')
  [ -n "$CRED" ] && [ -n "$HOOK" ] || fail "integrations not created"
  ok "signed in through the proxy and created an ntfy and a Discord-format integration"

  # --- SSE stream over HTTP/1.1, held open while the other checks run --------
  local t0
  t0=$(date +%s)
  docker exec "$RUN-a" curl -sk --resolve "$HOST:443:$EDGE_PREFIX.2" --http1.1 -N --max-time $((HOLD_SECONDS + 60)) \
    -H "Cookie: recapito_session=$SESSION" "$(url /api/v1/events/stream)" >"$WORK/sse" 2>/dev/null &
  SSE_PID=$!
  for _ in $(seq 10); do grep -q '^event: ready' "$WORK/sse" && break; sleep 1; done
  grep -q '^event: ready' "$WORK/sse" || fail "event stream did not open"

  # --- ntfy subscription with compression accepted --------------------------
  docker exec "$RUN-a" curl -sk --resolve "$HOST:443:$EDGE_PREFIX.2" --compressed -N --max-time 30 \
    -H "Authorization: Bearer $CRED" "$(url /alerts/json)" >"$WORK/ntfy" 2>/dev/null &
  NTFY_PID=$!
  for _ in $(seq 10); do grep -q '"event":"open"' "$WORK/ntfy" && break; sleep 1; done
  grep -q '"event":"open"' "$WORK/ntfy" || fail "ntfy subscription did not open"
  [ "$(client b -o /dev/null -w '%{http_code}' -H "Authorization: Bearer $CRED" -d "ntfy-live-$RUN" "$(url /alerts)")" = 200 ] ||
    fail "ntfy publish through the proxy"
  for _ in $(seq 5); do grep -q "ntfy-live-$RUN" "$WORK/ntfy" && break; sleep 1; done
  grep -q "ntfy-live-$RUN" "$WORK/ntfy" || fail "ntfy subscription did not get the message within 5 seconds"
  kill "$NTFY_PID" 2>/dev/null || true
  NTFY_PID=
  ok "ntfy JSON subscription with compression accepted got a new message within seconds"

  # --- one login budget per real client --------------------------------------
  local codes="" i
  for i in 1 2 3 4; do
    codes="$codes $(client a -o /dev/null -w '%{http_code}' -H "X-Forwarded-For: 203.0.113.$i" \
      -H 'Content-Type: application/json' -d '{"username":"admin","password":"wrong password 1"}' "$(url /api/v1/admin/login)")"
  done
  [ "$codes" = " 401 401 401 429" ] || fail "client a with forged X-Forwarded-For got$codes, want 401 401 401 429"
  [ "$(client b -o /dev/null -w '%{http_code}' -H 'Content-Type: application/json' \
    -d "{\"username\":\"admin\",\"password\":\"$PW\"}" "$(url /api/v1/admin/login)")" = 200 ] ||
    fail "client b was limited by client a's attempts: the server sees the proxy, not the client"
  ok "forged X-Forwarded-For bought client a no extra attempts, and client b kept its own budget"

  # --- the stream outlives the proxies' default timeouts ----------------------
  local wait=$((t0 + HOLD_SECONDS - $(date +%s)))
  [ "$wait" -gt 0 ] && sleep "$wait"
  kill -0 "$SSE_PID" 2>/dev/null || fail "event stream closed before $HOLD_SECONDS seconds"
  [ "$(client b -o /dev/null -w '%{http_code}' -H "Authorization: Bearer $CRED" -H 'Content-Type: application/json' \
    -d "{\"title\":\"sse-late-$RUN\",\"text\":\"after the hold\"}" "$(url /api/v1/ingest)")" = 201 ] || fail "ingest after the hold"
  for _ in $(seq 10); do grep -q "sse-late-$RUN" "$WORK/sse" && break; sleep 1; done
  grep -q "sse-late-$RUN" "$WORK/sse" || fail "event stream open for $HOLD_SECONDS seconds did not deliver a new message"
  kill -0 "$SSE_PID" 2>/dev/null || fail "event stream closed"
  ok "HTTP/1.1 event stream open for $(($(date +%s) - t0)) seconds delivered a new message, $(grep -c '^event: heartbeat' "$WORK/sse") heartbeats received"
  kill "$SSE_PID" 2>/dev/null || true
  SSE_PID=

  # --- secrets stay out of the logs, also while Recapito is down --------------
  # In parallel: with Recapito down, a proxy may wait out its connect or read
  # timeout (60 to 90 seconds) before it answers each one.
  send_secrets() {
    client a -o /dev/null -H "Authorization: Bearer $SECRET_BEARER" -H "X-Gotify-Key: $SECRET_KEY" \
      -H 'Content-Type: application/json' -d '{"content":"x"}' "$(url "/hooks/discord/$SECRET_PATH?token=$SECRET_QUERY")" &
    client a -o /dev/null -H 'Content-Type: application/json' -d '{"content":"through the real hook"}' "$(url "/hooks/discord/$HOOK")" &
    client a -o /dev/null -H 'Content-Type: application/json' -d '{"message":"x"}' "$(url "/message?token=$SECRET_QUERY")" &
    wait $(jobs -p) || true
  }
  send_secrets
  "stop_app_$PROXY"
  send_secrets
  sleep 1
  if declare -F "proxy_logs_$PROXY" >/dev/null; then
    "proxy_logs_$PROXY" >"$WORK/proxy.log"
  else
    docker logs "$PROXY_CTR" >"$WORK/proxy.log" 2>&1
  fi
  docker logs "$APP_CTR" >"$WORK/app.log" 2>&1
  if [ -n "${PROXY_SMOKE_LOGS:-}" ]; then
    cp "$WORK/proxy.log" "$PROXY_SMOKE_LOGS/$PROXY-proxy.log"
    cp "$WORK/app.log" "$PROXY_SMOKE_LOGS/$PROXY-recapito.log"
  fi
  "assert_logged_$PROXY" "$WORK/proxy.log"
  local s
  for s in "$SECRET_PATH" "$SECRET_QUERY" "$SECRET_BEARER" "$SECRET_KEY" "$HOOK" "$CRED"; do
    if grep -aq "$s" "$WORK/proxy.log" "$WORK/app.log"; then fail "a secret appears in a log"; fi
  done
  ok "webhook secrets, query token, credential headers and source credentials are absent from proxy and server logs, also with Recapito down"

  cleanup_run
  echo "PASSED [$PROXY]"
}

for p in "${PROXIES[@]}"; do
  case $p in
  nginx | traefik | caddy | pangolin) run_proxy "$p" ;;
  *)
    echo "unknown proxy $p" >&2
    exit 2
    ;;
  esac
done
echo "ALL PROXIES PASSED: ${PROXIES[*]}"
