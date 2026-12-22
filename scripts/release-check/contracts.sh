#!/usr/bin/env bash
# HTTP contract check: sends the same request to the pinned reference server
# (ntfy 2.38.4 or Gotify 3.2.0, in Docker) and to Recapito, then compares
# status code, content type and the set of JSON keys of the answer.
#
#   scripts/release-check/contracts.sh [ntfy|gotify|all]   (default: all)
#
# Each case states what the comparison must show: "same" or "differs". A
# "differs" case is a documented deviation (see docs/receivers-ntfy-gotify.md);
# the script fails when a case relates differently from what it states, so a
# deviation cannot appear or disappear unnoticed. Results go to
# $OUT (default: a temp folder) as results.tsv, one line per case.
#
# Needs Docker, Go, curl and jq. Containers and the temp folder are removed on exit.
set -euo pipefail

ROOT=$(cd "$(dirname "$0")/../.." && pwd)
NTFY_IMAGE=binwiederhier/ntfy:v2.38.4
GOTIFY_IMAGE=gotify/server:3.2.0
WHICH=${1:-all}
WORK=$(mktemp -d)
OUT=${OUT:-$WORK}
mkdir -p "$OUT"
PIDS=(); CONTAINERS=()
free_port() { python3 -c 'import socket; s=socket.socket(); s.bind(("",0)); print(s.getsockname()[1])'; }
cleanup() {
  for c in "${CONTAINERS[@]:-}"; do [ -n "$c" ] && docker rm -f "$c" >/dev/null 2>&1 || true; done
  for p in "${PIDS[@]:-}"; do [ -n "$p" ] && kill "$p" 2>/dev/null || true; done
  rm -rf "$WORK"
}
trap cleanup EXIT
fail() { echo "FAIL: $*" >&2; exit 1; }

REC_PORT=$(free_port); NTFY_PORT=$(free_port); GOTIFY_PORT=$(free_port)
REC=http://127.0.0.1:$REC_PORT
ADMIN_PW="contracts-admin-pw-$$"
: >"$OUT/results.tsv"
FAILED=0

stop_recapito() {
  [ -n "${REC_PID:-}" ] && kill "$REC_PID" 2>/dev/null && wait "$REC_PID" 2>/dev/null || true
  rm -f "$WORK/r.db"*
}
# Recapito limits failed credential checks per client address in memory; each
# protocol starts a fresh server so one protocol's refusals cannot throttle the next.
start_recapito() {
  [ -x "$WORK/recapito" ] || (cd "$ROOT/server" && go build -o "$WORK/recapito" ./cmd/recapito)
  printf '%s\n' "$ADMIN_PW" | RECAPITO_DB="$WORK/r.db" "$WORK/recapito" set-admin-password admin >/dev/null
  RECAPITO_DB="$WORK/r.db" RECAPITO_ADDR=127.0.0.1:$REC_PORT RECAPITO_SECURE_COOKIES=false \
    RECAPITO_SOURCE_RATE_PER_MIN=6000 RECAPITO_SOURCE_BURST=1000 RECAPITO_IP_RATE_PER_MIN=60000 RECAPITO_IP_BURST=10000 \
    "$WORK/recapito" serve >"$WORK/recapito.log" 2>&1 &
  REC_PID=$!; PIDS+=($REC_PID)
  for _ in $(seq 50); do curl -fs "$REC/healthz" >/dev/null && break; sleep 0.2; done
  curl -fs "$REC/healthz" >/dev/null || fail "Recapito did not start"
  curl -fs -c "$WORK/jar" -H 'Content-Type: application/json' \
    -d "{\"username\":\"admin\",\"password\":\"$ADMIN_PW\"}" "$REC/api/v1/admin/login" >"$WORK/login.json"
  CSRF=$(jq -r .csrf_token "$WORK/login.json")
}
new_integration() { # name protocol [topic]
  local body="{\"name\":\"$1\",\"protocol\":\"$2\""
  [ -n "${3:-}" ] && body+=",\"topic\":\"$3\""
  curl -fs -b "$WORK/jar" -H "X-CSRF-Token: $CSRF" -H 'Content-Type: application/json' -d "$body}" \
    "$REC/api/v1/admin/integrations" | jq -r .credential
}

# send <label> <base> <curl args...>: stores status, content type and body in R_<label>_*.
send() {
  local label=$1 base=$2; shift 2
  local args=() a
  for a in "$@"; do args+=("${a//@BASE/$base}"); done
  curl -s --max-time 20 -D "$WORK/h.$label" -o "$WORK/b.$label" -w '%{http_code}' "${args[@]}" >"$WORK/s.$label" || echo 000 >"$WORK/s.$label"
}
status() { cat "$WORK/s.$1"; }
ctype() { grep -i '^content-type:' "$WORK/h.$1" | tail -1 | sed 's/^[^:]*: *//; s/;.*//' | tr -d '\r' | tr 'A-Z' 'a-z'; }
# ntfy adds a documentation "link" to errors and Recapito deliberately does not (docs/receivers-ntfy-gotify.md).
keys() { jq -cS 'if type=="object" then del(.link) | keys else type end' "$WORK/b.$1" 2>/dev/null | head -1 || echo notjson; }

# case_ <protocol> <name> <same|differs> <ref-args...> -- <rec-args...>
# Arguments may use @BASE for the server's base URL and @TOKEN for its credential.
case_() {
  local proto=$1 name=$2 want=$3; shift 3
  local ref=() rec=() side=ref a
  for a in "$@"; do
    if [ "$a" = -- ]; then side=rec; continue; fi
    if [ $side = ref ]; then ref+=("${a//@TOKEN/$REF_TOKEN}"); else rec+=("${a//@TOKEN/$REC_TOKEN}"); fi
  done
  send ref "$REF_BASE" "${ref[@]}"; send rec "$REC" "${rec[@]}"
  local rs cs rk ck got
  rs=$(status ref); cs=$(status rec); rk=$(ctype ref)/$(keys ref); ck=$(ctype rec)/$(keys rec)
  if [ "$rs" = "$cs" ] && [ "$rk" = "$ck" ]; then got=same; else got=differs; fi
  N=$((${N:-0} + 1))
  {
    printf '# %s / %s\n## reference: %s\n' "$proto" "$name" "$rs"; grep -iv '^\(date\|content-length\):' "$WORK/h.ref" | tr -d '\r'; head -c 600 "$WORK/b.ref"
    printf '\n## recapito: %s\n' "$cs"; grep -iv '^\(date\|content-length\):' "$WORK/h.rec" | tr -d '\r'; head -c 600 "$WORK/b.rec"; printf '\n'
  } >"$OUT/case-$(printf %02d $N).txt"
  local verdict=ok
  [ "$got" = "$want" ] || { verdict=UNEXPECTED; FAILED=$((FAILED + 1)); }
  printf '%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\n' "$proto" "$name" "$want" "$got" "$verdict" "ref $rs $rk" "rec $cs $ck" "" >>"$OUT/results.tsv"
  printf '%-9s %-8s %-52s ref=%s rec=%s expected=%s got=%s\n' "$verdict" "$proto" "$name" "$rs" "$cs" "$want" "$got"
}

run_ntfy() {
  start_recapito
  echo "== ntfy ($NTFY_IMAGE)"
  local c=contracts-ntfy-$$; CONTAINERS+=("$c")
  docker run -d --name "$c" --tmpfs /var/lib/ntfy:uid=0 -p 127.0.0.1:$NTFY_PORT:80 -e NTFY_AUTH_DEFAULT_ACCESS=deny-all \
    -e NTFY_AUTH_FILE=/var/lib/ntfy/user.db -e NTFY_CACHE_FILE=/var/lib/ntfy/cache.db -e NTFY_BASE_URL=http://localhost "$NTFY_IMAGE" serve >/dev/null
  for _ in $(seq 60); do curl -fs "http://127.0.0.1:$NTFY_PORT/v1/health" >/dev/null && break; sleep 0.5; done
  docker exec -e NTFY_PASSWORD=contracts-ntfy-pass "$c" ntfy user add --role=admin contracts >/dev/null
  REF_TOKEN=$(docker exec "$c" ntfy token add contracts | sed -n 's/.*\(tk_[a-z0-9]*\).*/\1/p')
  [ -n "$REF_TOKEN" ] || fail "no ntfy token"
  REF_BASE=http://127.0.0.1:$NTFY_PORT
  REC_TOKEN=$(new_integration contracts-ntfy ntfy alerts)
  local A=(-H "Authorization: Bearer @TOKEN")
  local P=(-X POST) U=(@BASE/alerts)

  case_ ntfy "POST text, Bearer" same "${P[@]}" "${A[@]}" -d 'Nightly backup completed.' @BASE/alerts -- "${P[@]}" "${A[@]}" -d 'Nightly backup completed.' @BASE/alerts
  case_ ntfy "POST text, Basic with token as password" same -X POST -u ':@TOKEN' -d 'basic auth' @BASE/alerts -- -X POST -u ':@TOKEN' -d 'basic auth' @BASE/alerts
  case_ ntfy "PUT with Title, Priority, Tags, Click" same -X PUT "${A[@]}" -H 'Title: Disk' -H 'Priority: high' -H 'Tags: warning,disk' -H 'Click: https://example.com/x' -d 'Disk at 91%' @BASE/alerts -- -X PUT "${A[@]}" -H 'Title: Disk' -H 'Priority: high' -H 'Tags: warning,disk' -H 'Click: https://example.com/x' -d 'Disk at 91%' @BASE/alerts
  case_ ntfy "short aliases t, p, ta" same -X POST "${A[@]}" -H 't: Alias' -H 'p: urgent' -H 'ta: tag1' -d 'aliases' @BASE/alerts -- -X POST "${A[@]}" -H 't: Alias' -H 'p: urgent' -H 'ta: tag1' -d 'aliases' @BASE/alerts
  case_ ntfy "query parameters title and priority" same -X POST "${A[@]}" -d 'q' '@BASE/alerts?title=Q&priority=4' -- -X POST "${A[@]}" -d 'q' '@BASE/alerts?title=Q&priority=4'
  case_ ntfy "Unicode body and title" same -X POST "${A[@]}" -H 'Title: =?UTF-8?B?VGl0b2xvIOKCrCDwn5qA?=' --data-binary 'Perché è già così — 日本語 🚀' @BASE/alerts -- -X POST "${A[@]}" -H 'Title: =?UTF-8?B?VGl0b2xvIOKCrCDwn5qA?=' --data-binary 'Perché è già così — 日本語 🚀' @BASE/alerts
  case_ ntfy "no credential" same -X POST -d 'x' @BASE/alerts -- -X POST -d 'x' @BASE/alerts
  case_ ntfy "wrong token" differs -X POST -H 'Authorization: Bearer tk_wrongwrongwrongwrongwrongwrong1' -d 'x' @BASE/alerts -- -X POST -H 'Authorization: Bearer rcp_src_wrongwrongwrongwrongwrongwrong' -d 'x' @BASE/alerts
  case_ ntfy "malformed Authorization header" same -X POST -H 'Authorization: Bearer' -d 'x' @BASE/alerts -- -X POST -H 'Authorization: Bearer' -d 'x' @BASE/alerts
  case_ ntfy "invalid priority" same -X POST "${A[@]}" -H 'Priority: 9' -d 'x' @BASE/alerts -- -X POST "${A[@]}" -H 'Priority: 9' -d 'x' @BASE/alerts
  case_ ntfy "invalid click scheme" differs -X POST "${A[@]}" -H 'Click: javascript:alert(1)' -d 'x' @BASE/alerts -- -X POST "${A[@]}" -H 'Click: javascript:alert(1)' -d 'x' @BASE/alerts
  case_ ntfy "JSON publish on /" differs -X POST "${A[@]}" -d '{"topic":"alerts","message":"from json","title":"J","priority":3,"tags":["a"]}' @BASE/ -- -X POST "${A[@]}" -d '{"topic":"alerts","message":"from json","title":"J","priority":3,"tags":["a"]}' @BASE/
  case_ ntfy "malformed JSON publish on /" same -X POST "${A[@]}" -d '{"topic":' @BASE/ -- -X POST "${A[@]}" -d '{"topic":' @BASE/
  case_ ntfy "JSON publish, topic missing" differs -X POST "${A[@]}" -d '{"message":"no topic"}' @BASE/ -- -X POST "${A[@]}" -d '{"message":"no topic"}' @BASE/
  case_ ntfy "unsupported header Delay" differs -X POST "${A[@]}" -H 'Delay: 10m' -d 'x' @BASE/alerts -- -X POST "${A[@]}" -H 'Delay: 10m' -d 'x' @BASE/alerts
  case_ ntfy "unsupported header Actions" differs -X POST "${A[@]}" -H 'Actions: view, Open, https://example.com' -d 'x' @BASE/alerts -- -X POST "${A[@]}" -H 'Actions: view, Open, https://example.com' -d 'x' @BASE/alerts
  case_ ntfy "empty body, no title" differs -X POST "${A[@]}" @BASE/alerts -- -X POST "${A[@]}" @BASE/alerts
  case_ ntfy "oversized body (100 000 bytes)" differs -X POST "${A[@]}" --data-binary "$(head -c 100000 /dev/zero | tr '\0' a)" @BASE/alerts -- -X POST "${A[@]}" --data-binary "$(head -c 100000 /dev/zero | tr '\0' a)" @BASE/alerts
  case_ ntfy "topic with invalid characters" differs -X POST "${A[@]}" -d x '@BASE/bad%20topic' -- -X POST "${A[@]}" -d x '@BASE/bad%20topic'
  case_ ntfy "other topic than the credential's" differs -X POST "${A[@]}" -d x @BASE/other -- -X POST "${A[@]}" -d x @BASE/other
  case_ ntfy "DELETE on topic" differs -X DELETE "${A[@]}" @BASE/alerts -- -X DELETE "${A[@]}" @BASE/alerts
  case_ ntfy "poll since=all" same "${A[@]}" '@BASE/alerts/json?poll=1&since=all' -- "${A[@]}" '@BASE/alerts/json?poll=1&since=all'
  case_ ntfy "poll without credential" same '@BASE/alerts/json?poll=1&since=all' -- '@BASE/alerts/json?poll=1&since=all'
}

run_gotify() {
  stop_recapito; start_recapito
  echo "== Gotify ($GOTIFY_IMAGE)"
  local c=contracts-gotify-$$ pw; CONTAINERS+=("$c")
  pw=$(python3 -c 'import secrets; print(secrets.token_hex(16))')
  docker run -d --name "$c" -p 127.0.0.1:$GOTIFY_PORT:80 -e GOTIFY_DEFAULTUSER_PASS="$pw" "$GOTIFY_IMAGE" >/dev/null
  for _ in $(seq 60); do curl -fs "http://127.0.0.1:$GOTIFY_PORT/health" >/dev/null && break; sleep 0.5; done
  REF_BASE=http://127.0.0.1:$GOTIFY_PORT
  REF_TOKEN=$(curl -fs -u "admin:$pw" -H 'Content-Type: application/json' -d '{"name":"contracts"}' "$REF_BASE/application" | jq -r .token)
  [ -n "$REF_TOKEN" ] && [ "$REF_TOKEN" != null ] || fail "no Gotify token"
  REC_TOKEN=$(new_integration contracts-gotify gotify)
  local J=(-H 'Content-Type: application/json')
  local K=(-H 'X-Gotify-Key: @TOKEN')

  g() { # name want args...: same request to both
    local name=$1 want=$2; shift 2
    case_ gotify "$name" "$want" "$@" -- "$@"
  }
  g "JSON, X-Gotify-Key" same -X POST "${K[@]}" "${J[@]}" -d '{"title":"T","message":"hello","priority":5}' @BASE/message
  g "JSON, token query, priority omitted" same -X POST "${J[@]}" -d '{"message":"q"}' '@BASE/message?token=@TOKEN'
  g "form, Bearer" same -X POST -H 'Authorization: Bearer @TOKEN' --data-urlencode 'message=form body' --data-urlencode 'title=Form' -d 'priority=3' @BASE/message
  g "multipart form" same -X POST "${K[@]}" -F 'message=multi' -F 'title=M' -F 'priority=2' @BASE/message
  g "Unicode" same -X POST "${K[@]}" "${J[@]}" --data-binary '{"title":"Titolo €","message":"Perché è già così — 日本語 🚀"}' @BASE/message
  g "priority 0" same -X POST "${K[@]}" "${J[@]}" -d '{"message":"p0","priority":0}' @BASE/message
  g "priority 10" same -X POST "${K[@]}" "${J[@]}" -d '{"message":"p10","priority":10}' @BASE/message
  g "priority 11" differs -X POST "${K[@]}" "${J[@]}" -d '{"message":"p11","priority":11}' @BASE/message
  g "priority negative" differs -X POST "${K[@]}" "${J[@]}" -d '{"message":"pn","priority":-1}' @BASE/message
  g "priority as string in JSON" same -X POST "${K[@]}" "${J[@]}" -d '{"message":"ps","priority":"high"}' @BASE/message
  g "extras" differs -X POST "${K[@]}" "${J[@]}" -d '{"message":"x","extras":{"client::display":{"contentType":"text/markdown"}}}' @BASE/message
  g "no credential" same -X POST "${J[@]}" -d '{"message":"x"}' @BASE/message
  g "wrong credential" same -X POST -H 'X-Gotify-Key: AwrongwrongwrongX' "${J[@]}" -d '{"message":"x"}' @BASE/message
  g "bad header with good query token" differs -X POST -H 'X-Gotify-Key: AwrongwrongwrongX' "${J[@]}" -d '{"message":"x"}' '@BASE/message?token=@TOKEN'
  g "message missing" same -X POST "${K[@]}" "${J[@]}" -d '{"title":"only title"}' @BASE/message
  g "message empty string" same -X POST "${K[@]}" "${J[@]}" -d '{"message":""}' @BASE/message
  g "malformed JSON" same -X POST "${K[@]}" "${J[@]}" -d '{"message":' @BASE/message
  g "unsupported content type" differs -X POST "${K[@]}" -H 'Content-Type: text/plain' -d 'plain' @BASE/message
  g "oversized body (100 000 bytes)" differs -X POST "${K[@]}" "${J[@]}" -d "{\"message\":\"$(head -c 100000 /dev/zero | tr '\0' a)\"}" @BASE/message
  g "GET /message with application token" differs -X GET "${K[@]}" @BASE/message
  g "PUT /message" differs -X PUT "${K[@]}" "${J[@]}" -d '{"message":"x"}' @BASE/message
}

case $WHICH in
  ntfy) run_ntfy ;; gotify) run_gotify ;; all) run_ntfy; run_gotify ;; *) fail "unknown target $WHICH" ;;
esac
echo "results: $OUT/results.tsv"
[ "$FAILED" = 0 ] || fail "$FAILED case(s) related differently from what the script states"
echo "ALL CONTRACT CASES AS STATED"
