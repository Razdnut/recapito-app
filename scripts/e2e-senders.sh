#!/usr/bin/env bash
# Drives real senders from Docker against a local Recapito and records what
# each one posted as fixtures in server/testdata/fixtures/senders/.
#
#   scripts/e2e-senders.sh [curl|grafana|kuma|homeassistant|all]   (default: all)
#
# Needs: Docker, Go, curl, jq, and the images named below (pulled on first use).
# Everything is disposable: a temp directory, a temp SQLite file, containers
# named recapito-e2e-*, all removed on exit. Set FIXTURE_DIR to record elsewhere.
# The harness fails when a sender's message does not arrive stored exactly once
# with the expected title and text.
set -euo pipefail

ROOT=$(cd "$(dirname "$0")/.." && pwd)
FIXTURE_DIR=${FIXTURE_DIR:-$ROOT/server/testdata/fixtures/senders}
KUMA_IMAGE=louislam/uptime-kuma:2.5.13
GRAFANA_IMAGE=grafana/grafana:12.3.1
HA_IMAGE=ghcr.io/home-assistant/home-assistant:2026.12.0
CURL_IMAGE=curlimages/curl:8.11.1
free_port() { python3 -c 'import socket; s=socket.socket(); s.bind(("",0)); print(s.getsockname()[1])'; }
SERVER_PORT=${SERVER_PORT:-$(free_port)}
REC_PORT=${REC_PORT:-$(free_port)}
HOST_ALIAS=host.docker.internal
RECORDER_URL=http://$HOST_ALIAS:$REC_PORT
ADMIN_PW="e2e-admin-password-$$"

WORK=$(mktemp -d)
PIDS=()
CONTAINERS=()
cleanup() {
  for c in "${CONTAINERS[@]:-}"; do [ -n "$c" ] && docker rm -f "$c" >/dev/null 2>&1 || true; done
  for p in "${PIDS[@]:-}"; do [ -n "$p" ] && kill "$p" 2>/dev/null || true; done
  # Home Assistant writes its config directory as root.
  [ -d "$WORK/ha" ] && docker run --rm -v "$WORK:/w" --entrypoint sh "$HA_IMAGE" -c 'rm -rf /w/ha' >/dev/null 2>&1 || true
  rm -rf "$WORK"
}
trap cleanup EXIT

fail() { echo "FAIL: $*" >&2; exit 1; }
note() { echo "== $*"; }

start_stack() {
  note "building server and recorder"
  (cd "$ROOT/server" && go build -o "$WORK/recapito" ./cmd/recapito && go build -o "$WORK/hook-recorder" ./cmd/hook-recorder)
  printf '%s\n' "$ADMIN_PW" | RECAPITO_DB="$WORK/r.db" "$WORK/recapito" set-admin-password admin >/dev/null
  RECAPITO_DB="$WORK/r.db" RECAPITO_ADDR=0.0.0.0:$SERVER_PORT RECAPITO_SECURE_COOKIES=false \
    RECAPITO_SOURCE_RATE_PER_MIN=600 RECAPITO_SOURCE_BURST=100 \
    "$WORK/recapito" serve >"$WORK/server.log" 2>&1 &
  PIDS+=($!)
  for _ in $(seq 50); do curl -fs "http://127.0.0.1:$SERVER_PORT/healthz" >/dev/null && break; sleep 0.2; done
  curl -fs "http://127.0.0.1:$SERVER_PORT/healthz" >/dev/null || fail "server did not start"
  curl -fs -c "$WORK/jar" -H 'Content-Type: application/json' \
    -d "{\"username\":\"admin\",\"password\":\"$ADMIN_PW\"}" "http://127.0.0.1:$SERVER_PORT/api/v1/admin/login" >"$WORK/login.json"
  CSRF=$(jq -r .csrf_token "$WORK/login.json")
  mkdir -p "$FIXTURE_DIR"
}

# start_recorder <sender> <image> <label prefix>: one recorder per sender so fixtures
# carry their own meta; a run replaces that sender's fixtures and leaves the others.
start_recorder() {
  rm -f "$FIXTURE_DIR/$3"-*.json "$FIXTURE_DIR/flaky-$3"-*.json
  [ -n "${REC_PID:-}" ] && kill "$REC_PID" 2>/dev/null || true
  "$WORK/hook-recorder" -listen 0.0.0.0:$REC_PORT -upstream "http://127.0.0.1:$SERVER_PORT" \
    -out "$FIXTURE_DIR" -sender "$1" -image "$2" >"$WORK/recorder.log" 2>&1 &
  REC_PID=$!; PIDS+=($REC_PID)
  sleep 0.5
}

admin() { curl -fs -b "$WORK/jar" -H "X-CSRF-Token: $CSRF" -H 'Content-Type: application/json' "$@"; }

# integration <name> <protocol>: prints the webhook path "/hooks/<protocol>/<secret>".
integration() {
  admin -d "{\"name\":\"$1\",\"protocol\":\"$2\"}" "http://127.0.0.1:$SERVER_PORT/api/v1/admin/integrations" |
    jq -r '.webhook_url | sub("^https?://[^/]+"; "")'
}

messages() { admin "http://127.0.0.1:$SERVER_PORT/api/v1/messages?limit=200&integration_id=$1"; }
integration_id() { admin "http://127.0.0.1:$SERVER_PORT/api/v1/admin/integrations" | jq -r --arg n "$1" '.integrations[] | select(.name==$n) | .id'; }

# expect_message <integration name> <title> <text prefix>: exactly one stored message with this title
# and text beginning with the prefix. WAIT_TRIES (half seconds) bounds the wait for slow senders.
WAIT_TRIES=40
expect_message() {
  local id n
  id=$(integration_id "$1")
  for _ in $(seq "$WAIT_TRIES"); do
    n=$(messages "$id" | jq --arg t "$2" --arg x "$3" '[.messages[] | select((.title // "")==$t and (.text|startswith($x)))] | length')
    [ "$n" -ge 1 ] && break; sleep 0.5
  done
  [ "$n" = 1 ] || { messages "$id" | jq -c '.messages[] | {title,text}' >&2; fail "$1: expected one message titled '$2' with text '$3', found $n"; }
  echo "ok: $1 -> '$2' / '$3'"
}

# expect_total <integration name> <n>: the integration holds exactly n messages, so no retry stored twice.
expect_total() {
  local n; n=$(messages "$(integration_id "$1")" | jq '.messages | length')
  [ "$n" = "$2" ] || fail "$1: holds $n messages, expected $2"
  echo "ok: $1 holds exactly $2 messages"
}

run_curl() {
  note "curl scripts ($CURL_IMAGE)"
  start_recorder curl "$CURL_IMAGE" curl
  local d s dwait
  d=$(integration curl-discord discord); s=$(integration curl-slack slack)
  local c=(docker run --rm --add-host $HOST_ALIAS:host-gateway "$CURL_IMAGE" -sS -o /dev/null -w '%{http_code}\n')
  local out
  out=$("${c[@]}" -H 'Content-Type: application/json' -d '{"content":"backup finished","username":"nightly"}' "$RECORDER_URL/curl-discord-json$d")
  [ "$out" = 204 ] || fail "discord json answered $out"
  out=$(docker run --rm --add-host $HOST_ALIAS:host-gateway "$CURL_IMAGE" -sS -H 'Content-Type: application/json' \
    -d '{"content":"with wait"}' "$RECORDER_URL/curl-discord-wait$d?wait=true")
  echo "$out" | jq -e '.id and .content=="with wait"' >/dev/null || fail "wait=true answered $out"
  out=$("${c[@]}" -F 'payload_json={"content":"multipart","embeds":[{"title":"From curl","description":"payload_json"}]}' "$RECORDER_URL/curl-discord-multipart$d")
  [ "$out" = 204 ] || fail "multipart answered $out"
  out=$(docker run --rm --add-host $HOST_ALIAS:host-gateway "$CURL_IMAGE" -sS -o /dev/null -w '%{http_code}\n' \
    -F 'payload_json={"content":"x","components":[{"type":1}]}' -F 'files[0]=@/etc/hostname' "$RECORDER_URL/curl-discord-unsupported$d")
  [ "$out" = 204 ] || fail "unsupported features answered $out"
  out=$(docker run --rm --add-host $HOST_ALIAS:host-gateway "$CURL_IMAGE" -sS -H 'Content-Type: application/json' -d '{"text":"slack from curl"}' "$RECORDER_URL/curl-slack-text$s")
  [ "$out" = ok ] || fail "slack answered $out"
  out=$(docker run --rm --add-host $HOST_ALIAS:host-gateway "$CURL_IMAGE" -sS -w ' %{http_code}' -H 'Content-Type: application/json' -d '{"channel":"#x"}' "$RECORDER_URL/curl-slack-empty$s")
  [ "$out" = "no_text 400" ] || fail "slack empty answered $out"
  # curl's own retry: the recorder answers 503 twice, then forwards; one message must be stored.
  out=$(docker run --rm --add-host $HOST_ALIAS:host-gateway "$CURL_IMAGE" -sS -o /tmp/body -w '%{http_code}\n' --retry 4 --retry-delay 1 --retry-all-errors \
    -H 'Content-Type: application/json' -d '{"content":"after retries"}' "$RECORDER_URL/flaky-curl-discord$d" 2>"$WORK/curl.err" || echo "curl exit $?")
  out=$(echo "$out" | tail -1); cat "$WORK/curl.err" >&2
  [ "$out" = 204 ] || fail "retrying curl ended with [$out]"
  out=$(docker run --rm --add-host $HOST_ALIAS:host-gateway "$CURL_IMAGE" -sS -o /tmp/body -w '%{http_code}\n' --retry 4 --retry-delay 1 --retry-all-errors \
    -H 'Content-Type: application/json' -d '{"text":"slack after retries"}' "$RECORDER_URL/flaky-curl-slack$s")
  [ "$out" = 200 ] || fail "retrying slack curl ended with $out"
  expect_message curl-discord nightly "backup finished"
  expect_message curl-discord "From curl" "multipart"
  expect_message curl-discord "" "with wait"
  expect_message curl-discord "" "x"
  expect_message curl-discord "" "after retries"
  expect_message curl-slack "" "slack from curl"
  expect_message curl-slack "" "slack after retries"
  expect_total curl-discord 5
  expect_total curl-slack 2
}


# docker_run <name> <args...>: starts a disposable container removed on exit.
docker_run() {
  local name=$1; shift
  docker rm -f "$name" >/dev/null 2>&1 || true
  docker run -d --name "$name" --add-host $HOST_ALIAS:host-gateway "$@" >/dev/null
  CONTAINERS+=("$name")
}

run_grafana() {
  note "Grafana alerting ($GRAFANA_IMAGE)"
  start_recorder grafana "$GRAFANA_IMAGE" grafana
  local gport; gport=$(free_port)
  docker_run recapito-e2e-grafana -p 127.0.0.1:$gport:3000 -e GF_SECURITY_ADMIN_PASSWORD=e2e-grafana -e GF_LOG_LEVEL=warn "$GRAFANA_IMAGE"
  local g=(curl -fsS -u admin:e2e-grafana -H 'Content-Type: application/json' -H 'X-Disable-Provenance: true')
  local base=http://127.0.0.1:$gport
  for _ in $(seq 90); do curl -fs "$base/api/health" >/dev/null 2>&1 && break; sleep 1; done
  curl -fs "$base/api/health" >/dev/null || fail "grafana did not start"
  local d s fd fs
  d=$(integration grafana-discord discord); s=$(integration grafana-slack slack)
  fd=$(integration grafana-discord-flaky discord); fs=$(integration grafana-slack-flaky slack)
  local cp
  cp() { "${g[@]}" -d "$(jq -n --arg n "$1" --arg t "$2" --arg u "$3" '{name:$n,type:$t,settings:{url:$u}}')" "$base/api/v1/provisioning/contact-points" >/dev/null; }
  cp rc-discord discord "$RECORDER_URL/grafana-discord$d"
  cp rc-slack slack "$RECORDER_URL/grafana-slack$s"
  cp rc-discord-flaky discord "$RECORDER_URL/flaky-grafana-discord$fd"
  cp rc-slack-flaky slack "$RECORDER_URL/flaky-grafana-slack$fs"
  local root route
  root=$("${g[@]}" "$base/api/v1/provisioning/policies" | jq -r .receiver)
  route() { jq -n --arg r "$1" --arg v "$2" '{receiver:$r,object_matchers:[["notify","=",$v]],group_wait:"0s",group_interval:"1m",repeat_interval:"1h"}'; }
  "${g[@]}" -X PUT -d "$(jq -n --arg root "$root" --argjson a "$(route rc-discord discord)" --argjson b "$(route rc-slack slack)" \
    --argjson c "$(route rc-discord-flaky discord-flaky)" --argjson e "$(route rc-slack-flaky slack-flaky)" \
    '{receiver:$root,group_by:["alertname"],routes:[$a,$b,$c,$e]}')" "$base/api/v1/provisioning/policies" >/dev/null
  local folder; folder=$("${g[@]}" -d '{"title":"e2e"}' "$base/api/folders" | jq -r .uid)
  rule() { # <title> <notify value> <summary> <description>
    jq -n --arg t "$1" --arg n "$2" --arg f "$folder" --arg s "$3" --arg d "$4" '{
      title:$t, ruleGroup:("g-"+$n), folderUID:$f, orgID:1, condition:"B", for:"0s", noDataState:"OK", execErrState:"OK",
      labels:{notify:$n, severity:"critical"}, annotations:{summary:$s, description:$d},
      data:[
        {refId:"A", relativeTimeRange:{from:600,to:0}, datasourceUid:"__expr__", model:{type:"math", expression:"93", refId:"A", datasource:{type:"__expr__",uid:"__expr__"}}},
        {refId:"B", relativeTimeRange:{from:600,to:0}, datasourceUid:"__expr__", model:{type:"threshold", expression:"A", refId:"B", datasource:{type:"__expr__",uid:"__expr__"}, conditions:[{evaluator:{type:"gt",params:[90]}}]}}]}'
  }
  for v in discord slack discord-flaky slack-flaky; do
    "${g[@]}" -d "$("${g[@]:0:0}" rule "CPU high $v" "$v" "CPU is at 93 percent ($v)" "Host nas is over 90 percent")" "$base/api/v1/provisioning/alert-rules" >/dev/null || fail "grafana rule $v"
    "${g[@]}" -X PUT -d '{"title":"g-'$v'","interval":10,"rules":[]}' "$base/api/v1/provisioning/folder/$folder/rule-groups/g-$v" >/dev/null 2>&1 || true
  done
  note "waiting for Grafana to evaluate and notify (up to 3 minutes)"
  WAIT_TRIES=300
  expect_message grafana-discord "[FIRING:1] CPU high discord (e2e discord critical)" "**Firing**"
  expect_message grafana-slack "[FIRING:1] CPU high slack (e2e slack critical)" "**Firing**"
  # Grafana retried the injected 503s itself and the message was stored exactly once.
  expect_message grafana-discord-flaky "[FIRING:1] CPU high discord-flaky (e2e discord-flaky critical)" "**Firing**"
  expect_message grafana-slack-flaky "[FIRING:1] CPU high slack-flaky (e2e slack-flaky critical)" "**Firing**"
  WAIT_TRIES=40
  for n in grafana-discord grafana-slack grafana-discord-flaky grafana-slack-flaky; do expect_total $n 1; done
}

run_kuma() {
  note "Uptime Kuma ($KUMA_IMAGE)"
  start_recorder uptime-kuma "$KUMA_IMAGE" kuma
  local d s
  d=$(integration kuma-discord discord); s=$(integration kuma-slack slack)
  docker_run recapito-e2e-kuma -e UPTIME_KUMA_DB_TYPE=sqlite "$KUMA_IMAGE"
  # Kuma first serves a migration page on the same port; the log line marks the real server.
  for _ in $(seq 120); do docker logs recapito-e2e-kuma 2>&1 | grep -q "need setup" && break; sleep 1; done
  docker logs recapito-e2e-kuma 2>&1 | grep -q "need setup" || fail "uptime kuma did not start"
  docker cp "$ROOT/scripts/e2e/kuma-setup.js" recapito-e2e-kuma:/tmp/kuma-setup.js
  docker exec recapito-e2e-kuma node /tmp/kuma-setup.js "$RECORDER_URL/kuma-discord$d" "$RECORDER_URL/kuma-slack$s"
  WAIT_TRIES=120
  expect_message kuma-discord "❌ Your service Closed port went down. ❌" "Service Name: Closed port"
  expect_message kuma-slack "Closed port" "*Message*"$'\n'"[Closed port] [🔴 Down]"
  expect_total kuma-discord 1
  expect_total kuma-slack 1
  WAIT_TRIES=40
}

run_homeassistant() {
  note "Home Assistant rest_command ($HA_IMAGE)"
  start_recorder home-assistant "$HA_IMAGE" ha
  local d s hport; d=$(integration ha-discord discord); s=$(integration ha-slack slack); hport=$(free_port)
  mkdir -p "$WORK/ha"
  cat >"$WORK/ha/configuration.yaml" <<YAML
default_config:
rest_command:
  recapito_discord:
    url: "$RECORDER_URL/ha-discord$d"
    method: post
    content_type: "application/json"
    payload: '{"username": "Home Assistant", "content": {{ message | tojson }}}'
  recapito_slack:
    url: "$RECORDER_URL/ha-slack$s"
    method: post
    content_type: "application/json"
    payload: '{"text": {{ message | tojson }}}'
YAML
  docker_run recapito-e2e-ha -v "$WORK/ha:/config" -p 127.0.0.1:$hport:8123 "$HA_IMAGE"
  local base=http://127.0.0.1:$hport
  for _ in $(seq 180); do curl -fs "$base/api/onboarding" >/dev/null 2>&1 && break; sleep 1; done
  curl -fs "$base/api/onboarding" >/dev/null || fail "home assistant did not start"
  local code tok
  code=$(curl -fsS -H 'Content-Type: application/json' -d '{"client_id":"http://localhost/","name":"e2e","username":"e2e","password":"e2e-HA-pass-1","language":"en"}' "$base/api/onboarding/users" | jq -r .auth_code)
  tok=$(curl -fsS -d grant_type=authorization_code -d "code=$code" -d client_id=http://localhost/ "$base/auth/token" | jq -r .access_token)
  call() { curl -fsS -H "Authorization: Bearer $tok" -H 'Content-Type: application/json' -d "$2" "$base/api/services/rest_command/$1" >/dev/null; }
  for _ in $(seq 60); do
    curl -fs -H "Authorization: Bearer $tok" "$base/api/services" | jq -e '.[] | select(.domain=="rest_command")' >/dev/null && break; sleep 2
  done
  call recapito_discord '{"message":"Front door opened at 08:15 ✅"}'
  call recapito_slack '{"message":"Washer finished"}'
  expect_message ha-discord "Home Assistant" "Front door opened at 08:15 ✅"
  expect_message ha-slack "" "Washer finished"
  expect_total ha-discord 1
  expect_total ha-slack 1
}

SENDERS=${1:-all}
start_stack
case "$SENDERS" in
  curl|all) run_curl ;;&
  grafana|all) run_grafana ;;&
  kuma|all) run_kuma ;;&
  homeassistant|all) run_homeassistant ;;
esac
note "done; fixtures in $FIXTURE_DIR"
