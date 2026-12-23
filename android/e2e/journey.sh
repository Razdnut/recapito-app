#!/usr/bin/env bash
# End-to-end journey: the real Android app on a dedicated emulator against the real Go server.
#
#   SERIAL=emulator-5580 WORK=/tmp/recapito-e2e OUT=/tmp/recapito-e2e-out \
#     SERVER_BIN=server/bin/recapito APK=android/app/build/outputs/apk/debug/app-debug.apk android/e2e/journey.sh
#
# Paths may be relative to the directory you run it from. WORK must not exist yet or be empty;
# the server listens on a free local port chosen for this run. The emulator must be the AVD
# named by AVD_NAME (default recapito_core_test): the journey uninstalls the app and switches the
# emulator's wifi off for a while.
set -u
HERE=$(cd "$(dirname "$0")" && pwd)
abs() { realpath -m -- "$1"; }
: "${SERVER_BIN:?path to the recapito server binary}"; : "${APK:?path to the debug APK}"
: "${WORK:?}"; : "${OUT:?}"
SERVER_BIN=$(abs "$SERVER_BIN"); APK=$(abs "$APK"); WORK=$(abs "$WORK"); OUT=$(abs "$OUT")
export SERVER_BIN APK WORK OUT
[ -x "$SERVER_BIN" ] || { echo "server binary not executable: $SERVER_BIN" >&2; exit 2; }
[ -f "$APK" ] || { echo "APK not found: $APK" >&2; exit 2; }
if [ -e "$WORK" ] && [ -n "$(ls -A "$WORK" 2>/dev/null)" ]; then echo "WORK must be empty: $WORK" >&2; exit 2; fi
mkdir -p "$WORK" "$OUT"
PORT=${PORT:-$(python3 -c 'import socket;s=socket.socket();s.bind(("127.0.0.1",0));print(s.getsockname()[1])')}
export PORT
. "$HERE/lib.sh"
. "$HERE/assert.sh"
require_dedicated_emulator || exit 2
trap 'stop_server; [ -z "${PROXY_PID:-}" ] || kill "$PROXY_PID" 2>/dev/null; phone_online >/dev/null 2>&1; [ -z "${STRAGGLER_PID:-}" ] || kill "$STRAGGLER_PID" 2>/dev/null' EXIT

fail=0
not() { ! "$@"; }
check() { local n=$1; shift; if "$@"; then echo "PASS $n"; else echo "FAIL $n"; fail=1; fi; }
contains() { grep -q -- "$2" <<<"$1"; }
equals() { [ "$1" = "$2" ]; }

printf '%s\n' "$ADMIN_PW" | RECAPITO_DB="$WORK/r.db" "$SERVER_BIN" set-admin-password admin >/dev/null || exit 2
start_server || exit 1
admin_login || exit 1
SRC=$(admin POST /api/v1/admin/integrations -d '{"name":"Kuma","protocol":"ntfy","topic":"alerts"}' | jget '["credential"]')

# --- install, unpaired screen ---
phone_online >/dev/null 2>&1
$ADB uninstall $PKG >/dev/null 2>&1
$ADB install -r "$APK" >/dev/null && echo "installed"
# Start the log fresh so the front-of-app control only covers this run's pairing and unpair.
$ADB logcat -c
$ADB shell pm revoke $PKG android.permission.POST_NOTIFICATIONS 2>/dev/null
$ADB shell am start -n $PKG/.MainActivity >/dev/null; sleep 3
dismiss_anr
dump; shot 01-unpaired
check "unpaired screen shows pair button" test -n "$(node_attr pair_button bounds)"

# --- pairing with a wrong token: clear error, nothing stored ---
type_into server "http://10.0.2.2:$PORT"
type_into token "rcp_pair_wrong"
tap pair_button; sleep 2; dump; shot 02-bad-token
check "bad token shows error" contains "$(node_attr error text)" "wrong, expired or already used"
check "bad token stores nothing" bash -c "! $ADB shell run-as $PKG ls shared_prefs 2>/dev/null | grep -q credentials"

# --- pair manually with a fresh token ---
PT=$(admin POST /api/v1/admin/devices/pairing-token | jget '["pairing_token"]')
tap token; for _ in $(seq 1 20); do $ADB shell input keyevent KEYCODE_DEL; done
$ADB shell input text "$PT"; sleep 0.5
tap pair_button; sleep 3
allow_permission_if_asked && echo "permission dialog answered"
wait_text connection_state Connected 30; shot 03-connected
check "connected after manual pairing" equals "$(node_attr connection_state text)" Connected
check "device listed as connected by server" contains "$(admin GET /api/v1/admin/devices)" '"connected":true'
check "last contact visible" bash -c "! [ \"$(node_attr last_contact text)\" = 'Last contact: never' ]"

# --- keystore: no plaintext token in the app's preferences ---
$ADB shell run-as $PKG cat shared_prefs/credentials.xml >"$OUT/credentials-prefs.xml"
check "token not in plaintext" bash -c "! grep -q rcp_dev_ \"$OUT/credentials-prefs.xml\""
check "ciphertext stored" grep -q token_ct "$OUT/credentials-prefs.xml"

# --- channels and foreground service type ---
NOTIF=$($ADB shell dumpsys notification --noredact)
for c in connection messages_min messages_low messages_default messages_high messages_urgent; do
  check "channel $c exists" contains "$NOTIF" "mId='$c'"
done
$ADB shell dumpsys activity services $PKG >"$OUT/services.txt"
check "foreground service specialUse running" grep -q "types=0x40000000" "$OUT/services.txt"

# --- live delivery with the app in the background ---
$ADB shell input keyevent KEYCODE_HOME; sleep 1
$ADB logcat -b events -c
URGENT=$(ingest 'Disk full' 'Volume /data is at 98%' 5); echo "urgent id: $URGENT"
sleep 3
check "urgent message posted once" equals "$(post_count "$URGENT")" 1
check "urgent message is in the urgent channel" equals "$(active_channel "$URGENT")" messages_urgent

# --- outage with the UI closed: backoff, then catch-up of messages stored while the phone was offline ---
stop_server
for _ in $(seq 1 40); do contains "$(service_text)" Reconnecting && break; sleep 1; done
service_text >"$OUT/service-text-reconnecting.txt"
check "ongoing notice shows Reconnecting with the app in the background" contains "$(cat "$OUT/service-text-reconnecting.txt")" Reconnecting
# Wifi and mobile data are both off, and the phone's own connection attempt to the server fails,
# until all three inserts succeed, so these messages can only arrive by catch-up and never live.
phone_offline
start_server || exit 1
admin_login || exit 1
check "phone cannot reach the server while offline" bash -c "! $ADB shell \"echo | nc -w 3 10.0.2.2 $PORT >/dev/null 2>&1\""
check "server sees the phone as not connected" contains "$(admin GET /api/v1/admin/devices)" '"connected":false'
$ADB logcat -b events -c
MISSED=$(for i in 1 2 3; do ingest "Missed $i" "While away $i" 3 || { echo "ingest failed" >&2; exit 1; }; done)
check "three messages stored while offline" equals "$(wc -l <<<"$MISSED")" 3
check "server still sees the phone as not connected after the inserts" contains "$(admin GET /api/v1/admin/devices)" '"connected":false'
for id in $MISSED; do check "message $id not posted while offline" equals "$(post_count "$id")" 0; done
phone_online
for _ in $(seq 1 100); do contains "$(service_text)" Connected && ! contains "$(service_text)" Reconnecting && break; sleep 1; done
sleep 3
check "service reports Connected again without opening the app" contains "$(service_text)" "Connected"
for id in $MISSED; do check "message $id posted exactly once" equals "$(post_count "$id")" 1; done
$ADB shell am start -n $PKG/.MainActivity >/dev/null; sleep 2; dump; shot 05-recovered
check "stored 4 messages exactly once each" equals "$(node_attr stored_count text)" "Stored messages: 4"
check "showing the list cleared the message notifications, so the icon has no number" equals "$($ADB shell dumpsys notification --noredact | grep NotificationRecord | grep "pkg=$PKG" | grep -c 'channel=messages_')" 0

# --- revoke from admin: Revoked, credential dropped, service and its notice gone ---
$ADB shell input keyevent KEYCODE_HOME; sleep 1
DID=$(admin GET /api/v1/admin/devices | jget '["devices"][0]["id"]')
admin DELETE "/api/v1/admin/devices/$DID" >/dev/null
for _ in $(seq 1 60); do $ADB shell dumpsys activity services $PKG | grep -q 'isForeground=true' || break; sleep 1; done
check "no foreground service after revoke" bash -c "! $ADB shell dumpsys activity services $PKG | grep -q 'isForeground=true'"
$ADB shell dumpsys notification --noredact | grep "pkg=$PKG" | grep -c " id=1 " >"$OUT/ongoing-after-revoke.txt"
check "no ongoing notification record" equals "$(cat "$OUT/ongoing-after-revoke.txt")" 0
check "credential deleted from the phone" bash -c "! $ADB shell run-as $PKG cat shared_prefs/credentials.xml 2>/dev/null | grep -q token_ct"
$ADB shell am start -n $PKG/.MainActivity >/dev/null; sleep 2; dump; shot 06-revoked
check "pair screen explains the revocation" test -n "$(node_attr revoked_notice text)"

# --- malformed link on the pairing screen shows an error; the QR payload link pairs ---
$ADB shell am start -a android.intent.action.VIEW -d "'recapito://pair?server=x'" $PKG >/dev/null; sleep 2; dump; shot 07a-malformed-link
check "malformed link shows an error on the pairing screen" contains "$(node_attr error text)" "not valid"
# One proxy stands between the phone and the server from the link pairing on. It logs every request line,
# holds the answer to a pairing request for 8 s and the answer to the unregistration for 8 s, so the
# journey controls when those steps finish. The proxy must be a process this run started, announce that
# it listens, and be the owner of the listening socket, on loopback only.
PPORT=$(free_port)
PROXY_LOG="$OUT/proxy-requests.log"; : >"$PROXY_LOG"
python3 "$HERE/delay_proxy.py" "$PPORT" "$PORT" 8 8 "$PROXY_LOG" >"$OUT/proxy.out" 2>&1 &
PROXY_PID=$!
for _ in $(seq 1 25); do grep -q '^ready' "$OUT/proxy.out" && break; sleep 0.2; done
grep -q '^ready' "$OUT/proxy.out" && kill -0 "$PROXY_PID" 2>/dev/null || { echo "delay proxy did not start" >&2; exit 1; }
check "proxy is the listener on loopback only" bash -c "ss -ltnpH 'sport = :$PPORT' | grep -q '127.0.0.1:$PPORT .*pid=$PROXY_PID,'"
QR=$(admin POST /api/v1/admin/devices/pairing-token | jget '["qr_payload"]')
QR=${QR//%3A$PORT/%3A$PPORT}
$ADB shell am start -a android.intent.action.VIEW -d "'$QR'" $PKG >/dev/null; sleep 2; dump; shot 07-deeplink-filled
check "deep link fills server field" contains "$(node_attr server text)" "10.0.2.2:$PPORT"
tap pair_button; sleep 3
wait_text connection_state Connected 40; shot 08-paired-by-link
check "paired through QR payload" equals "$(node_attr connection_state text)" Connected
# The same signal must stay silent when the app is in front and the service start is allowed.
$ADB logcat -d >"$OUT/front-control.log" || : >"$OUT/front-control.log"
check "no foreground refusal logged while the app was in front" refusal_absent "$OUT/front-control.log"
check "revocation notice cleared by the new pairing" bash -c "! $ADB shell dumpsys notification --noredact | grep 'pkg=$PKG' | grep -q ' id=2 '"

# --- unpair, then pair again: nothing from the old connection reaches the new pairing ---
ingest "Old pairing" "before unpair" 3 >/dev/null; sleep 2
# The old stream stays open on the server while the app tears down; a loop keeps inserting through
# the whole teardown, so a late frame from the old connection would be stored before the next pairing.
( while true; do ingest "Straggler" "during unpair" 3 >/dev/null 2>&1; sleep 0.2; done ) &
STRAGGLER_PID=$!
tap phone_button; sleep 1
# Unpair sits at the bottom of the scrolling This phone screen.
$ADB shell input swipe 540 2000 540 400 300; $ADB shell input swipe 540 2000 540 400 300; sleep 1
tap unpair_button
# The proxy holds the answer to the unregistration, so teardown is parked after the old connection has
# been ended and before the credential is deleted. Wait until the request is seen, then reopen the app
# inside that gate: starting the old connection again would put a catch-up or stream request in the log.
for _ in $(seq 1 25); do grep -q '^[0-9.]* DELETE /api/v1/device/me' "$PROXY_LOG" && break; sleep 0.2; done
check "teardown reached the unregistration" grep -q '^[0-9.]* DELETE /api/v1/device/me' "$PROXY_LOG"
# Back sends the app to the background (Android 12+ does not always finish a root screen) and each launch
# brings it forward again, so the app's start-up path runs three times while teardown is parked.
for _ in 1 2 3; do $ADB shell input keyevent KEYCODE_BACK; sleep 0.5; $ADB shell am start -n $PKG/.MainActivity >/dev/null; sleep 0.5; done
sleep 8
dump; shot 08a-unpaired-again
check "unpair returns to the pair screen" test -n "$(node_attr pair_button bounds)"
check "a clean unpair leaves no cleanup warning" test -z "$(node_attr cleanup_pending text)"
check "old connection made no request after the unregistration" bash -c "! awk '/DELETE \\/api\\/v1\\/device\\/me/{f=1} f && / POST \\/api\\/v1\\/devices\\/pair/{f=0} f && / GET /{found=1} END{exit !found}' '$PROXY_LOG'"
# The loop is still inserting, with the phone unpaired and no pairing yet to reset the rows or move
# the cursor: any write from the old connection after the reset would show up here.
sleep 6
check "old connection wrote nothing after the unpair reset" equals "$(db_state)" "0 0 0"
kill "$STRAGGLER_PID" 2>/dev/null; wait "$STRAGGLER_PID" 2>/dev/null; STRAGGLER_PID=
check "unpair removed the old pairing's message notifications" equals "$($ADB shell dumpsys notification --noredact | grep NotificationRecord | grep "pkg=$PKG" | grep -vc ' id=1 ')" 0
# Pairing survives the screen: the server's answer to the pairing request is held for 8 s and the app
# is sent to the background meanwhile, so the answer arrives with no screen to receive it.
ACCEL=$($ADB shell settings get system accelerometer_rotation | tr -d '\r')
trap 'stop_server; [ -z "${PROXY_PID:-}" ] || kill "$PROXY_PID" 2>/dev/null; phone_online >/dev/null 2>&1; [ -z "${STRAGGLER_PID:-}" ] || kill "$STRAGGLER_PID" 2>/dev/null; $ADB shell settings put system user_rotation 0; $ADB shell settings put system accelerometer_rotation ${ACCEL:-1}' EXIT
PT=$(admin POST /api/v1/admin/devices/pairing-token | jget '["pairing_token"]')
retype_into server "http://10.0.2.2:$PPORT"; retype_into token "$PT"
$ADB logcat -c
tap pair_button; sleep 0.5
# Rotating recreates the activity while the exchange is pending; leaving then removes the screen entirely.
$ADB shell settings put system accelerometer_rotation 0; $ADB shell settings put system user_rotation 1; sleep 1
$ADB shell input keyevent KEYCODE_HOME
sleep 14
$ADB shell settings put system user_rotation 0
# The answer arrives about 6 s after the app went home, when Android no longer lets it start a foreground
# service: the refusal is logged by the app, and the connection runs in the process
# and be promoted to the foreground service once the app is visible again.
$ADB logcat -d >"$OUT/refusal-away.log" || : >"$OUT/refusal-away.log"
check "foreground service start was refused while the app was away" refusal_in "$OUT/refusal-away.log"
check "server registered the phone although the screen was gone" equals "$(admin GET /api/v1/admin/devices | python3 -c 'import sys,json;print(len(json.load(sys.stdin)["devices"]))')" 1
check "credential stored although the screen was gone" bash -c "$ADB shell run-as $PKG cat shared_prefs/credentials.xml 2>/dev/null | grep -q token_ct"
AFTER=$(ingest "After pairing" "sent while the app is in the background" 3)
sleep 4
# With the start refused, the connection only runs in the process while Android keeps it alive (observed:
# the stream is dropped within seconds), so no delivery is claimed while the app is away; the message
# must have been posted exactly once by the time the app is back; the journey does not tell an early post
# from a catch-up one.
$ADB shell am start -n $PKG/.MainActivity >/dev/null; sleep 2
wait_text connection_state Connected 30; dump; shot 08b-paired-while-away
sleep 3
check "message sent while away posted once by the time the app returned" equals "$(post_count "$AFTER")" 1
check "status screen shown on return" equals "$(node_attr connection_state text)" Connected
$ADB shell dumpsys activity services $PKG >"$OUT/services-after-pair.txt"
check "foreground service running once the app is visible again" grep -q 'isForeground=true' "$OUT/services-after-pair.txt"
check "new pairing holds only what arrived after it, not the straggler" equals "$(node_attr stored_count text)" "Stored messages: 1"

# --- notification permission denied: visible warning, connection still on ---
$ADB shell pm revoke $PKG android.permission.POST_NOTIFICATIONS
$ADB shell am force-stop $PKG; $ADB shell am start -n $PKG/.MainActivity >/dev/null; sleep 3
for _ in $(seq 1 15); do
  dump perm
  # Android labels the button "Don't allow" or "Don't allow again" depending on earlier answers.
  deny=$(grep -o 'com.android.permissioncontroller:id/permission_deny[a-z_]*button' "$OUT/perm.xml" | head -1)
  if [ -n "$deny" ]; then
    shot 09a-permission-dialog
    $ADB shell input tap $(center "$deny" perm); sleep 2; break
  fi
  sleep 1
done
wait_text connection_state Connected 40; dump; shot 09-permission-denied
check "warning shown without permission" test -n "$(node_attr permission_warning text)"
check "connection still up without permission" equals "$(node_attr connection_state text)" Connected

# --- permission granted in system settings while the app is away: the warning is re-read on return ---
$ADB shell input keyevent KEYCODE_HOME; sleep 1
$ADB shell pm grant $PKG android.permission.POST_NOTIFICATIONS
$ADB shell am start -n $PKG/.MainActivity >/dev/null; sleep 2; dump; shot 10-permission-granted
check "warning gone after permission granted without restarting the app" test -z "$(node_attr permission_warning text)"

# --- a quiet server: heartbeat longer than the old fixed 70 s limit ---
# The server restarts with a 100 s heartbeat; the phone reconnects, learns that interval from the ready
# frame, and must not drop a healthy quiet stream for 170 s (a stream closed early is logged by the server).
stop_server
HEARTBEAT=100 start_server || exit 1
admin_login || exit 1
for _ in $(seq 1 60); do contains "$(admin GET /api/v1/admin/devices)" '"connected":true' && break; sleep 1; done
check "phone reconnected to the quiet server" contains "$(admin GET /api/v1/admin/devices)" '"connected":true'
MARK=$(wc -l <"$WORK/server.log")
sleep 170
check "quiet stream never dropped by the phone" bash -c "! tail -n +$((MARK+1)) \"$WORK/server.log\" | grep -q 'GET /api/v1/events/stream'"
check "still connected after the quiet period" contains "$(admin GET /api/v1/admin/devices)" '"connected":true'

echo "journey done fail=$fail"
exit $fail
