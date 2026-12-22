#!/usr/bin/env bash
# Reliability (plan section 7, item 4): crash during receive, a locked database,
# a full disk, and an event stream that is cut, resumed or replayed.
#
#   scripts/release-check/reliability.sh
#
# Needs Go, curl, jq, python3 and Docker (the full-disk check runs the container
# image: set IMAGE to use an existing one, otherwise it is built from this checkout).
# The pass criterion is the delivery promise: every message the server acknowledged
# is stored after the fault, nothing unacknowledged is reported as saved.
set -euo pipefail
. "$(dirname "$0")/lib.sh"
J=(-H 'Content-Type: application/json')
# health <base URL>: the /healthz body and status on one line.
health() { curl -s --max-time 15 -w ' %{http_code}' "$1/healthz" | tr -d '\n'; }

start_server RECAPITO_SOURCE_RATE_PER_MIN=600000 RECAPITO_SOURCE_BURST=100000 \
  RECAPITO_IP_RATE_PER_MIN=6000000 RECAPITO_IP_BURST=1000000 RECAPITO_MAX_STREAMS_PER_CLIENT=10
login
N=$(mk reliab ntfy rel); C=$(jq -r .credential <<<"$N"); ID=$(jq -r .integration.id <<<"$N")

# publishers <seconds> <tag>: four parallel loops post numbered messages and record
# the id of each message the server answered 200 for. A request the crash cut short
# is recorded as sent but not acknowledged.
publishers() {
  local secs=$1 tag=$2 w
  PUBPIDS=()
  for w in 1 2 3 4; do
    (
      end=$((SECONDS + secs)); i=0
      while [ $SECONDS -lt $end ]; do
        i=$((i + 1))
        out=$(curl -s --max-time 5 -w ' %{http_code}' -X POST -H "Authorization: Bearer $C" -d "$tag-$w-$i" "$BASE/rel" 2>/dev/null || echo ' 000')
        if [ "${out##* }" = 200 ]; then echo "$tag-$w-$i" >>"$WORK/acked.$tag.$w"; else echo "$tag-$w-$i" >>"$WORK/unacked.$tag.$w"; fi
      done
    ) &
    PUBPIDS+=($!)
  done
}

echo "== SIGKILL during receive, three rounds"
for round in 1 2 3; do
  publishers 4 "r$round"
  sleep 2
  kill -9 "$SERVER_PID" 2>/dev/null || true
  wait "$SERVER_PID" 2>/dev/null || true
  sleep 1.5
  restart_server RECAPITO_SOURCE_RATE_PER_MIN=600000 RECAPITO_SOURCE_BURST=100000 RECAPITO_IP_RATE_PER_MIN=6000000 RECAPITO_IP_BURST=1000000 RECAPITO_MAX_STREAMS_PER_CLIENT=10
  wait "${PUBPIDS[@]}" 2>/dev/null || true
  login
  ACKED=$(cat "$WORK"/acked.r$round.* 2>/dev/null | sort -u | wc -l)
  UNACKED=$(cat "$WORK"/unacked.r$round.* 2>/dev/null | sort -u | wc -l)
  curl -s -H "Authorization: Bearer $C" "$BASE/rel/json?poll=1&since=all" | jq -r 'select(.event=="message") | .message' | sort >"$WORK/stored.txt"
  cat "$WORK"/acked.r$round.* 2>/dev/null | sort -u >"$WORK/ack.txt"
  LOST=$(comm -23 "$WORK/ack.txt" "$WORK/stored.txt" | wc -l)
  expect "round $round: acknowledged messages missing after the crash (acknowledged $ACKED, unacknowledged $UNACKED)" 0 "$LOST"
  [ "$ACKED" -gt 20 ] && pass "round $round: enough traffic crossed the crash ($ACKED acknowledged)" || nope "round $round: only $ACKED acknowledged, the test proves little"
  curl -s -X POST -H "Authorization: Bearer $C" -d "after-$round" -o /dev/null -w '' "$BASE/rel"
  expect "round $round: server accepts messages after restart" 1 "$(curl -s -H "Authorization: Bearer $C" "$BASE/rel/json?poll=1&since=all" | jq -rs "[.[] | select(.message==\"after-$round\")] | length")"
done
STOREDUNACK=$(cat "$WORK"/unacked.* 2>/dev/null | sort -u | comm -12 - <(curl -s -H "Authorization: Bearer $C" "$BASE/rel/json?poll=1&since=all" | jq -r 'select(.event=="message") | .message' | sort) | wc -l)
echo "note: $STOREDUNACK message(s) the sender saw fail were stored anyway (a sender that retries them creates duplicates; delivery is at least once)"
RECAPITO_DB="$WORK/r.db" "$WORK/recapito" backup "$WORK/after-crash.db" >/dev/null 2>&1 && pass "the database passes the integrity-checked backup after three SIGKILLs" || nope "backup after crashes failed"

echo "== database locked by another process"
python3 - "$WORK/r.db" "$WORK/lock.ready" <<'EOF' &
import sqlite3, sys, time
c = sqlite3.connect(sys.argv[1], isolation_level=None, timeout=0)
c.execute("BEGIN EXCLUSIVE")
open(sys.argv[2], "w").write("1")
time.sleep(20)
c.execute("ROLLBACK")
EOF
LOCKER=$!
for _ in $(seq 50); do [ -e "$WORK/lock.ready" ] && break; sleep 0.1; done
START=$SECONDS
OUT=$(curl -s -D - -o /dev/null --max-time 30 -X POST -H "Authorization: Bearer $C" -d "while-locked" "$BASE/rel" | tr -d '\r')
HEAD=$(head -1 <<<"$OUT" | cut -d' ' -f2)
expect "publish while the database is locked" 503 "$HEAD"
grep -qi '^retry-after' <<<"$OUT" && pass "503 carries Retry-After" || nope "503 without Retry-After"
echo "note: the refusal took $((SECONDS - START)) s (SQLite busy timeout)"
expect "healthz while the database is locked" '{"status":"degraded"} 503' "$(health "$BASE")"
wait $LOCKER
expect "publish once the lock is gone" 200 "$(code -X POST -H "Authorization: Bearer $C" -d "after-lock" "$BASE/rel")"
expect "healthz once the lock is gone" '{"status":"ok"} 200' "$(health "$BASE")"
expect "message refused while locked was not stored" 0 "$(curl -s -H "Authorization: Bearer $C" "$BASE/rel/json?poll=1&since=all" | jq -rs '[.[] | select(.message=="while-locked")] | length')"

echo "== event stream: cut, resume, replay"
DEV_PAIR=$(admin -X POST "$BASE/api/v1/admin/devices/pairing-token" -d '{}' | jq -r .pairing_token)
DEV_T=$(curl -s "${J[@]}" -d "{\"pairing_token\":\"$DEV_PAIR\",\"device_name\":\"phone\",\"platform\":\"android\"}" "$BASE/api/v1/devices/pair" | jq -r .device_token)
pub() { curl -s -o /dev/null -X POST -H "Authorization: Bearer $C" -d "$1" "$BASE/rel"; }
LATEST=$(curl -s -H "Authorization: Bearer $DEV_T" "$BASE/api/v1/device/me" | jq .latest_cursor)
curl -s -N --max-time 60 -H "Authorization: Bearer $DEV_T" -H "Last-Event-ID: $LATEST" "$BASE/api/v1/events/stream" >"$WORK/s1" 2>/dev/null &
S1=$!; sleep 1
for i in 1 2 3; do pub "live-$i"; done
sleep 1
grep -c '^event: message' "$WORK/s1" | xargs -I{} bash -c 'echo ok: live stream delivered {} messages'
LAST=$(grep '^id: ' "$WORK/s1" | tail -1 | cut -d' ' -f2 | tr -d '\r')
kill $S1 2>/dev/null || true; wait $S1 2>/dev/null || true
for i in 4 5 6; do pub "offline-$i"; done
curl -s -N --max-time 4 -H "Authorization: Bearer $DEV_T" -H "Last-Event-ID: $LAST" "$BASE/api/v1/events/stream" >"$WORK/s2" 2>/dev/null || true
GOT=$(grep '^data: ' "$WORK/s2" | grep -o '"text":"offline-[0-9]"' | sort | tr '\n' ' ')
expect "reconnect with Last-Event-ID $LAST gets the three missed messages and no earlier one" '"text":"offline-4" "text":"offline-5" "text":"offline-6" ' "$GOT"
curl -s -N --max-time 4 -H "Authorization: Bearer $DEV_T" "$BASE/api/v1/events/stream?after_cursor=$((LAST - 2))" >"$WORK/s3" 2>/dev/null || true
IDS=$(grep '^data: ' "$WORK/s3" | grep -o '"id":"msg_[a-z0-9]*"' | sort | uniq -d | wc -l)
echo "note: a replay from an earlier cursor re-sends already known messages ($(grep -c '^event: message' "$WORK/s3") frames); the client's dedupe key is the message id, $IDS id(s) repeated inside one replay"
curl -s -N --max-time 60 -H "Authorization: Bearer $DEV_T" -H "Last-Event-ID: $(curl -s -H "Authorization: Bearer $DEV_T" "$BASE/api/v1/device/me" | jq .latest_cursor)" "$BASE/api/v1/events/stream" >"$WORK/s4" 2>/dev/null &
S4=$!; sleep 1
kill -9 "$SERVER_PID"; wait "$SERVER_PID" 2>/dev/null || true
for _ in $(seq 10); do kill -0 $S4 2>/dev/null || break; sleep 0.3; done
kill -0 $S4 2>/dev/null && { nope "open stream survived the server's death"; kill $S4; } || pass "open stream ends when the server dies, so a client can notice and reconnect"
restart_server RECAPITO_SOURCE_RATE_PER_MIN=600000 RECAPITO_SOURCE_BURST=100000 RECAPITO_IP_RATE_PER_MIN=6000000 RECAPITO_IP_BURST=1000000
pub "after-restart"
curl -s -N --max-time 3 -H "Authorization: Bearer $DEV_T" -H "Last-Event-ID: $LAST" "$BASE/api/v1/events/stream" >"$WORK/s5" 2>/dev/null || true
grep -q 'after-restart' "$WORK/s5" && pass "stream resumed after the restart delivers what arrived since" || nope "message after restart missing from resumed stream"
expect "device credential still valid after the restart" 200 "$(code -H "Authorization: Bearer $DEV_T" "$BASE/api/v1/messages")"

echo "== disk full (container image on a 3 MiB volume)"
IMG=${IMAGE:-}
if [ -z "$IMG" ]; then
  docker buildx version >/dev/null 2>&1 || die "no IMAGE given and Docker Buildx is missing, so the image cannot be built"
  IMG=recapito:release-check; docker buildx build --load -q --build-arg VERSION=release-check -t "$IMG" "$ROOT" >/dev/null
fi
CN=rc-full-$$; CONTAINERS+=("$CN")
docker run -d --name "$CN" --tmpfs /data:size=3m,uid=10001,gid=10001 -p 127.0.0.1:0:8080 -e RECAPITO_SECURE_COOKIES=false \
  -e RECAPITO_SOURCE_RATE_PER_MIN=600000 -e RECAPITO_SOURCE_BURST=100000 -e RECAPITO_IP_RATE_PER_MIN=6000000 -e RECAPITO_IP_BURST=1000000 -e RECAPITO_MAX_BODY_BYTES=262144 -e PW="$ADMIN_PW" --entrypoint sh "$IMG" \
  -c 'printf "%s\n" "$PW" | recapito set-admin-password admin >/dev/null && exec recapito serve' >/dev/null
FPORT=$(docker port "$CN" 8080/tcp | head -1 | sed 's/.*://')
FB=http://127.0.0.1:$FPORT
for _ in $(seq 50); do curl -fs "$FB/healthz" >/dev/null 2>&1 && break; sleep 0.3; done
# The volume is tmpfs, which a container restart empties, so the admin account is
# created by the container's own start command and the container is never restarted.
FCSRF=$(curl -s -c "$WORK/fjar" "${J[@]}" -d "{\"username\":\"admin\",\"password\":\"$ADMIN_PW\"}" "$FB/api/v1/admin/login" | jq -r .csrf_token)
FC=$(curl -s -b "$WORK/fjar" -H "X-CSRF-Token: $FCSRF" "${J[@]}" -d '{"name":"full","protocol":"ntfy","topic":"full"}' "$FB/api/v1/admin/integrations" | jq -r .credential)
# Storage limit above the volume size, so the volume, not the retention policy, runs out first.
curl -s -b "$WORK/fjar" -H "X-CSRF-Token: $FCSRF" -X PATCH "${J[@]}" -d '{"max_storage_bytes":1073741824}' "$FB/api/v1/admin/settings" >/dev/null
# A filler file stands for whatever else shares the disk; deleting it is the operator freeing space.
docker exec "$CN" dd if=/dev/zero of=/data/filler bs=1k count=900 >/dev/null 2>&1
head -c 30000 /dev/zero | tr '\0' b >"$WORK/blob"
FIRST503=""; ACK=0
for i in $(seq 600); do
  c=$(curl -s -o /dev/null -D "$WORK/fh" -w '%{http_code}' -X POST -H "Authorization: Bearer $FC" --data-binary @"$WORK/blob" "$FB/full")
  if [ "$c" = 200 ]; then ACK=$((ACK + 1)); echo "$i" >>"$WORK/fack"; elif [ -z "$FIRST503" ]; then FIRST503=$c; cp "$WORK/fh" "$WORK/first-refusal"; break; fi
done
expect "volume fills up: first refusal after $ACK acknowledged messages" 503 "$FIRST503"
grep -qi '^retry-after' "$WORK/first-refusal" 2>/dev/null && pass "refusal carries Retry-After" || nope "refusal without Retry-After"
expect "container is still running" true "$(docker inspect -f '{{.State.Running}}' "$CN")"
expect "healthz on the full volume" '{"status":"degraded"} 503' "$(health "$FB")"
GOTN=$(curl -s -H "Authorization: Bearer $FC" "$FB/full/json?poll=1&since=all" | jq -rs '[.[] | select(.event=="message")] | length')
expect "every acknowledged message is readable on the full volume" "$ACK" "$GOTN"
curl -s -b "$WORK/fjar" -H "X-CSRF-Token: $FCSRF" -X DELETE "$FB/api/v1/admin/messages" -o /dev/null
echo "note: after clearing the history alone, a small publish answers $(curl -s -o /dev/null -w '%{http_code}' -X POST -H "Authorization: Bearer $FC" -d small "$FB/full")"
docker exec "$CN" rm /data/filler
expect "a small message is accepted again once disk space is freed" 200 "$(curl -s -o /dev/null -w '%{http_code}' -X POST -H "Authorization: Bearer $FC" -d small "$FB/full")"
expect "healthz once disk space is freed" '{"status":"ok"} 200' "$(health "$FB")"
docker exec "$CN" sh -c 'recapito backup /tmp/full.db >/dev/null 2>&1' && pass "the database passes the integrity-checked backup after running out of space" || nope "backup after the full disk failed"
docker logs "$CN" 2>&1 | grep -q "$FC" && nope "the credential appears in the container log" || pass "the credential is absent from the container log of the full-disk run"
finish
