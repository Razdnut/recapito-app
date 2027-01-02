#!/usr/bin/env bash
# Isolation, revocation, rotation and limits (plan section 7, item 3), run
# against a disposable Recapito built from this checkout.
#
#   scripts/release-check/isolation.sh
#
# Needs Go, curl and jq.
set -euo pipefail
. "$(dirname "$0")/lib.sh"

# Failed credential checks have a fixed limit per client address (20 a minute,
# burst 10). This script makes far more refusals than that, so it comes through a
# trusted proxy address and each request names its own client address, except in the
# limit checks, which pin one.
XFF=
code() { curl -s -o /dev/null -w '%{http_code}' --max-time 20 -H "X-Forwarded-For: ${XFF:-10.1.$((RANDOM % 250)).$((RANDOM % 250))}" "$@"; }
start_server RECAPITO_TRUSTED_PROXIES=127.0.0.1 RECAPITO_MAX_BODY_BYTES=2048 RECAPITO_SOURCE_RATE_PER_MIN=60 RECAPITO_SOURCE_BURST=5 \
  RECAPITO_MAX_STREAMS_PER_CLIENT=2 RECAPITO_IP_RATE_PER_MIN=60000 RECAPITO_IP_BURST=10000 \
  RECAPITO_LOGIN_RATE_PER_MIN=6 RECAPITO_LOGIN_BURST=3
login

echo "== setup"
NA=$(mk ntfy-a ntfy topica); NB=$(mk ntfy-b ntfy topicb); GA=$(mk gotify-a gotify); DA=$(mk discord-a discord); SA=$(mk slack-a slack)
NA_C=$(jq -r .credential <<<"$NA"); NB_C=$(jq -r .credential <<<"$NB"); GA_C=$(jq -r .credential <<<"$GA")
NA_ID=$(jq -r .integration.id <<<"$NA"); NB_ID=$(jq -r .integration.id <<<"$NB"); GA_ID=$(jq -r .integration.id <<<"$GA")
DA_URL=$(jq -r .webhook_url <<<"$DA" | sed -E 's#^https?://[^/]+##'); SA_URL=$(jq -r .webhook_url <<<"$SA" | sed -E 's#^https?://[^/]+##')
DA_ID=$(jq -r .integration.id <<<"$DA")
PAIR=$(admin -X POST "$BASE/api/v1/admin/devices/pairing-token" -d '{}' | jq -r .pairing_token)
DEV=$(curl -s -H 'Content-Type: application/json' -d "{\"pairing_token\":\"$PAIR\",\"device_name\":\"phone\",\"platform\":\"android\"}" "$BASE/api/v1/devices/pair")
DEV_T=$(jq -r .device_token <<<"$DEV"); DEV_ID=$(jq -r .device.id <<<"$DEV")
[ -n "$DEV_T" ] && [ "$DEV_T" != null ] || die "pairing failed: $DEV"
J=(-H 'Content-Type: application/json')

echo "== a source credential publishes only to its own integration"
expect "ntfy-a credential on its own topic" 200 "$(code -X POST -H "Authorization: Bearer $NA_C" -d x "$BASE/topica")"
expect "ntfy-a credential on topic b" 403 "$(code -X POST -H "Authorization: Bearer $NA_C" -d x "$BASE/topicb")"
expect "ntfy-b credential on topic a" 403 "$(code -X POST -H "Authorization: Bearer $NB_C" -d x "$BASE/topica")"
expect "gotify credential on an ntfy topic" 403 "$(code -X POST -H "Authorization: Bearer $GA_C" -d x "$BASE/topica")"
expect "ntfy credential on the Gotify endpoint" 401 "$(code -X POST -H "X-Gotify-Key: $NA_C" "${J[@]}" -d '{"message":"x"}' "$BASE/message")"
expect "gotify credential on its own endpoint" 200 "$(code -X POST -H "X-Gotify-Key: $GA_C" "${J[@]}" -d '{"message":"x"}' "$BASE/message")"
expect "ntfy credential on the shared ingest" 201 "$(code -X POST -H "Authorization: Bearer $NA_C" "${J[@]}" -d '{"title":"t","text":"x"}' "$BASE/api/v1/ingest")"
expect "webhook secret of discord-a on the Slack route" 403 "$(code -X POST "${J[@]}" -d '{"text":"x"}' "$BASE/hooks/slack/${DA_URL##*/}")"
expect "webhook secret of slack-a on the Discord route" 401 "$(code -X POST "${J[@]}" -d '{"content":"x"}' "$BASE/hooks/discord/${SA_URL##*/}")"
expect "guessed webhook secret" 401 "$(code -X POST "${J[@]}" -d '{"content":"x"}' "$BASE/hooks/discord/aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa")"
# A webhook secret is the integration's own source credential, so it also publishes to that integration.
expect "webhook secret of discord-a as a bearer on the ingest" 201 "$(code -X POST -H "Authorization: Bearer ${DA_URL##*/}" "${J[@]}" -d '{"title":"t","text":"x"}' "$BASE/api/v1/ingest")"
expect "messages of ntfy-a" 2 "$(stored "$NA_ID")"
expect "messages of ntfy-b stay empty" 0 "$(stored "$NB_ID")"
expect "messages of gotify-a" 1 "$(stored "$GA_ID")"

echo "== a source credential reads nothing it should not"
for path in /api/v1/messages /api/v1/events/stream /api/v1/admin/integrations /api/v1/admin/settings /api/v1/admin/devices /api/v1/device/me; do
  expect "ntfy-a credential on GET $path" 401 "$(code -H "Authorization: Bearer $NA_C" --max-time 3 "$BASE$path")"
done
expect "ntfy-a credential subscribes to its own topic" 200 "$(code -H "Authorization: Bearer $NA_C" "$BASE/topica/json?poll=1&since=all")"
expect "ntfy-a credential subscribes to topic b" 403 "$(code -H "Authorization: Bearer $NA_C" "$BASE/topicb/json?poll=1&since=all")"
SUB=$(curl -s -H "Authorization: Bearer $NA_C" "$BASE/topica/json?poll=1&since=all" | jq -rs '[.[] | select(.event=="message")] | length')
expect "topic subscription returns only topic a messages" 2 "$SUB"
expect "admin mutation with the source credential" 401 "$(code -X POST -H "Authorization: Bearer $NA_C" "${J[@]}" -d '{"name":"x","protocol":"ntfy","topic":"zz"}' "$BASE/api/v1/admin/integrations")"

echo "== a device credential reads and never publishes or administers"
expect "device reads messages" 200 "$(code -H "Authorization: Bearer $DEV_T" "$BASE/api/v1/messages")"
expect "device on ntfy publish" 403 "$(code -X POST -H "Authorization: Bearer $DEV_T" -d x "$BASE/topica")"
expect "device on the Gotify endpoint" 401 "$(code -X POST -H "X-Gotify-Key: $DEV_T" "${J[@]}" -d '{"message":"x"}' "$BASE/message")"
expect "device on the shared ingest" 401 "$(code -X POST -H "Authorization: Bearer $DEV_T" "${J[@]}" -d '{"title":"t","text":"x"}' "$BASE/api/v1/ingest")"
expect "device on admin integrations" 401 "$(code -H "Authorization: Bearer $DEV_T" "$BASE/api/v1/admin/integrations")"
expect "device creating an integration without permission" 403 "$(code -X POST -H "Authorization: Bearer $DEV_T" "${J[@]}" -d '{"name":"x","protocol":"gotify"}' "$BASE/api/v1/device/integrations")"
expect "device deleting an integration without permission" 403 "$(code -X DELETE -H "Authorization: Bearer $DEV_T" "$BASE/api/v1/device/integrations?id=$NA_ID")"
expect "device creating a pairing token" 401 "$(code -X POST -H "Authorization: Bearer $DEV_T" "${J[@]}" -d '{}' "$BASE/api/v1/admin/devices/pairing-token")"
expect "device revoking a device" 401 "$(code -X DELETE -H "Authorization: Bearer $DEV_T" "$BASE/api/v1/admin/devices/$DEV_ID")"
expect "pairing token used a second time (4xx)" 4 "$(code -X POST "${J[@]}" -d "{\"pairing_token\":\"$PAIR\",\"device_name\":\"again\",\"platform\":\"android\"}" "$BASE/api/v1/devices/pair" | cut -c1)"
expect "pairing token as a device credential" 401 "$(code -H "Authorization: Bearer $PAIR" "$BASE/api/v1/messages")"

echo "== admin session"
expect "admin mutation without the CSRF token" 403 "$(code -b "$WORK/jar" -X POST "${J[@]}" -d '{"name":"x","protocol":"ntfy","topic":"zzz"}' "$BASE/api/v1/admin/integrations")"
expect "admin mutation with a wrong CSRF token" 403 "$(code -b "$WORK/jar" -X POST -H 'X-CSRF-Token: wrong' "${J[@]}" -d '{"name":"x","protocol":"ntfy","topic":"zzz"}' "$BASE/api/v1/admin/integrations")"
expect "admin read without a session" 401 "$(code "$BASE/api/v1/admin/integrations")"

echo "== rotation, disabling, deletion and device revocation"
OLD=$NA_C
NEW=$(admin -X POST "$BASE/api/v1/admin/integrations/$NA_ID/rotate" | jq -r .credential)
expect "rotated: old credential" 403 "$(code -X POST -H "Authorization: Bearer $OLD" -d x "$BASE/topica")"
expect "rotated: new credential" 200 "$(code -X POST -H "Authorization: Bearer $NEW" -d x "$BASE/topica")"
admin -X PATCH -d '{"enabled":false}' "$BASE/api/v1/admin/integrations/$NA_ID" >/dev/null
expect "disabled integration" 403 "$(code -X POST -H "Authorization: Bearer $NEW" -d x "$BASE/topica")"
admin -X PATCH -d '{"enabled":true}' "$BASE/api/v1/admin/integrations/$NA_ID" >/dev/null
expect "enabled again" 200 "$(code -X POST -H "Authorization: Bearer $NEW" -d x "$BASE/topica")"
DA2=$(admin -X POST "$BASE/api/v1/admin/integrations/$DA_ID/rotate" | jq -r .webhook_url | sed -E 's#^https?://[^/]+##')
expect "rotated webhook: old address" 401 "$(code -X POST "${J[@]}" -d '{"content":"x"}' "$BASE$DA_URL")"
expect "rotated webhook: new address" 204 "$(code -X POST "${J[@]}" -d '{"content":"x"}' "$BASE$DA2")"
admin -X DELETE "$BASE/api/v1/admin/integrations/$GA_ID" >/dev/null
expect "deleted integration" 401 "$(code -X POST -H "X-Gotify-Key: $GA_C" "${J[@]}" -d '{"message":"x"}' "$BASE/message")"
curl -s -N --max-time 30 -H "Authorization: Bearer $DEV_T" "$BASE/api/v1/events/stream" >"$WORK/stream" 2>/dev/null &
STREAM=$!; sleep 1
grep -q 'event: ready' "$WORK/stream" && pass "device stream open" || nope "device stream did not open"
admin -X DELETE "$BASE/api/v1/admin/devices/$DEV_ID" >/dev/null
for _ in $(seq 20); do kill -0 $STREAM 2>/dev/null || break; sleep 0.5; done
if kill -0 $STREAM 2>/dev/null; then nope "revoked device's open stream was not closed"; kill $STREAM; else pass "revoked device's open stream closed within 10 s"; fi
expect "revoked device on messages" 401 "$(code -H "Authorization: Bearer $DEV_T" "$BASE/api/v1/messages")"

echo "== limits"
expect "request body over the limit (4096 > 2048)" 413 "$(code -X POST -H "Authorization: Bearer $NEW" --data-binary "$(head -c 4096 /dev/zero | tr '\0' a)" "$BASE/topica")"
NC=$(mk limit-int ntfy limitt | jq -r .credential)
XFF=10.9.9.9
GOT=""; for i in $(seq 12); do GOT+="$(code -X POST -H "Authorization: Bearer $NC" -d "n$i" "$BASE/limitt") "; done
if grep -q 429 <<<"$GOT"; then pass "publish rate limit answers 429 after the burst ($GOT)"; else nope "no 429 within 12 quick publishes: $GOT"; fi
RA=$(curl -s -D - -o /dev/null -X POST -H "Authorization: Bearer $NC" -d x "$BASE/limitt" | tr -d '\r' | grep -i '^retry-after' || true)
if [ -n "$RA" ]; then pass "429 carries Retry-After ($RA)"; else nope "429 without Retry-After"; fi
expect "another integration is not throttled by it" 200 "$(code -X POST -H "Authorization: Bearer $NEW" -d x "$BASE/topica")"
XFF=10.9.9.8
GOT=""; for i in $(seq 8); do GOT+="$(code -H 'Content-Type: application/json' -d '{"username":"admin","password":"wrong-password-xx"}' "$BASE/api/v1/admin/login") "; done
XFF=
if grep -q 429 <<<"$GOT"; then pass "login attempts are throttled ($GOT)"; else nope "login not throttled: $GOT"; fi
login 2>/dev/null || true
XFF=10.9.9.7
GOT=""; for i in $(seq 14); do GOT+="$(code -X POST -H "Authorization: Bearer rcp_src_wrong$i" -d x "$BASE/topica") "; done
XFF=
if grep -q 429 <<<"$GOT"; then pass "repeated wrong credentials from one address are throttled ($GOT)"; else nope "wrong credentials not throttled: $GOT"; fi
echo "== answers never echo a credential"
for c in "$NEW" "$NB_C"; do
  body=$(curl -s -X POST -H "Authorization: Bearer ${c}x" -d x "$BASE/topicb"; curl -s -X POST -H "X-Gotify-Key: ${c}x" "${J[@]}" -d '{"message":"x"}' "$BASE/message")
  if grep -q "$c" <<<"$body"; then nope "an error answer echoed a credential"; else pass "error answers do not echo the credential"; fi
done
finish
