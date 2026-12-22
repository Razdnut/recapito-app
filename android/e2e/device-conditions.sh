#!/usr/bin/env bash
# Device conditions of plan section 7, item 5, on the dedicated emulator against the
# real server: screen off, Doze, a network change, a reboot and a denied notification
# permission. Each delivery is timed from the server's 201 to the notification showing
# in the phone's active list (polled twice a second, plus adb overhead).
#
#   SERIAL=emulator-5580 WORK=/tmp/rc-dev OUT=/tmp/rc-dev-out \
#     SERVER_BIN=server/bin/recapito APK=android/app/build/outputs/apk/debug/app-debug.apk \
#     android/e2e/device-conditions.sh
#
# The same rules as journey.sh apply: WORK must be empty, only the AVD named by
# AVD_NAME (default recapito_core_test) is accepted, the app is uninstalled first.
# An emulator is not a phone: Doze here follows the stock rules with no maker's
# battery manager on top, and battery use is not measured at all.
set -u
HERE=$(cd "$(dirname "$0")" && pwd)
abs() { realpath -m -- "$1"; }
: "${SERVER_BIN:?}"; : "${APK:?}"; : "${WORK:?}"; : "${OUT:?}"
SERVER_BIN=$(abs "$SERVER_BIN"); APK=$(abs "$APK"); WORK=$(abs "$WORK"); OUT=$(abs "$OUT")
export SERVER_BIN APK WORK OUT
if [ -e "$WORK" ] && [ -n "$(ls -A "$WORK" 2>/dev/null)" ]; then echo "WORK must be empty: $WORK" >&2; exit 2; fi
mkdir -p "$WORK" "$OUT"
PORT=${PORT:-$(python3 -c 'import socket;s=socket.socket();s.bind(("127.0.0.1",0));print(s.getsockname()[1])')}
export PORT
. "$HERE/lib.sh"
require_dedicated_emulator || exit 2
cleanup() {
  stop_server
  $ADB shell dumpsys deviceidle unforce >/dev/null 2>&1; $ADB shell dumpsys battery reset >/dev/null 2>&1
  phone_online >/dev/null 2>&1
}
trap cleanup EXIT
fail=0
RESULTS="$OUT/results.tsv"; : >"$RESULTS"
check() { local n=$1; shift; if "$@"; then echo "PASS $n"; echo -e "PASS\t$n" >>"$RESULTS"; else echo "FAIL $n"; echo -e "FAIL\t$n" >>"$RESULTS"; fail=1; fi; }
note() { echo "NOTE $*"; echo -e "NOTE\t$*" >>"$RESULTS"; }
equals() { [ "$1" = "$2" ]; }
now_ms() { python3 -c 'import time;print(int(time.time()*1000))'; }
is_active() { $ADB shell dumpsys notification --noredact | grep "NotificationRecord" | grep -q "pkg=$PKG .* id=$(notif_id "$1") "; }
# deliver <title> <timeout s>: ingests a message and prints "<id> <ms until shown, or timeout>".
deliver() {
  local t0 id i
  t0=$(now_ms); id=$(ingest "$1" "body of $1" 3) || { echo "ingest-failed -1"; return; }
  for i in $(seq 1 $(($2 * 2))); do
    if is_active "$id"; then echo "$id $(($(now_ms) - t0))"; return; fi
    sleep 0.5
  done
  echo "$id timeout"
}
connected_on_server() { admin GET /api/v1/admin/devices | grep -q '"connected":true'; }
wait_connected() { for _ in $(seq 1 "${1:-60}"); do connected_on_server && return 0; sleep 1; done; return 1; }

printf '%s\n' "$ADMIN_PW" | RECAPITO_DB="$WORK/r.db" "$SERVER_BIN" set-admin-password admin >/dev/null || exit 2
start_server || exit 1
admin_login || exit 1
SRC=$(admin POST /api/v1/admin/integrations -d '{"name":"Kuma","protocol":"ntfy","topic":"alerts"}' | jget '["credential"]')
$ADB shell getprop ro.build.version.release >"$OUT/android-version.txt"; $ADB shell getprop ro.product.model >>"$OUT/android-version.txt"
note "device: $(tr '\n' ' ' <"$OUT/android-version.txt")(emulator)"

phone_online >/dev/null 2>&1
$ADB uninstall $PKG >/dev/null 2>&1
$ADB install -r "$APK" >/dev/null && echo installed
$ADB shell pm grant $PKG android.permission.POST_NOTIFICATIONS
QR=$(admin POST /api/v1/admin/devices/pairing-token | jget '["qr_payload"]')
$ADB shell am start -a android.intent.action.VIEW -d "'$QR'" $PKG >/dev/null; sleep 3; dismiss_anr
dump; tap pair_button; sleep 3
wait_text connection_state Connected 40
check "paired and connected" wait_connected 20
$ADB shell input keyevent KEYCODE_HOME; sleep 1

echo "== A. baseline, app in the background"
for i in 1 2 3; do read -r id ms <<<"$(deliver "baseline-$i" 20)"; note "baseline message $i: ${ms} ms"; check "baseline $i shown" bash -c "[[ '$ms' =~ ^[0-9]+$ ]]"; done

echo "== B. screen off"
# While the emulator counts as plugged in, "stay awake while charging" wakes the screen again.
$ADB shell dumpsys battery unplug >/dev/null; $ADB shell input keyevent KEYCODE_SLEEP; sleep 2
check "screen is off" bash -c "$ADB shell dumpsys power | grep -q 'mWakefulness=Asleep'"
for i in 1 2 3; do read -r id ms <<<"$(deliver "screenoff-$i" 30)"; note "screen-off message $i: ${ms} ms"; check "screen-off $i shown" bash -c "[[ '$ms' =~ ^[0-9]+$ ]]"; done
$ADB shell dumpsys battery reset >/dev/null; $ADB shell input keyevent KEYCODE_WAKEUP

echo "== C. Doze (deep idle forced, unplugged)"
$ADB shell dumpsys battery unplug >/dev/null; $ADB shell input keyevent KEYCODE_SLEEP; sleep 1
$ADB shell dumpsys deviceidle enable deep >/dev/null 2>&1
$ADB shell dumpsys deviceidle force-idle >"$OUT/force-idle.txt" 2>&1
for _ in $(seq 1 20); do [ "$($ADB shell dumpsys deviceidle get deep | tr -d '\r')" = IDLE ] && break; sleep 1; done
check "device is in deep Doze" equals "$($ADB shell dumpsys deviceidle get deep | tr -d '\r')" IDLE
read -r id ms <<<"$(deliver "doze-1" 90)"
note "stock Android 15 in forced deep Doze (state IDLE): the foreground service keeps its connection, the maker's battery managers are not on this image; message while in deep Doze: ${ms} ms (timeout means not shown within 90 s)"
if [[ "$ms" =~ ^[0-9]+$ ]]; then check "message shown during deep Doze" true; else check "message shown during deep Doze" false; fi
$ADB shell dumpsys deviceidle unforce >/dev/null; $ADB shell dumpsys battery reset >/dev/null; $ADB shell input keyevent KEYCODE_WAKEUP
sleep 3
check "message arrives once Doze ends" bash -c "for _ in \$(seq 1 40); do $ADB shell dumpsys notification --noredact | grep NotificationRecord | grep -q 'pkg=$PKG .* id=$(notif_id "$id") ' && exit 0; sleep 1; done; exit 1"
check "connection returns after Doze" wait_connected 60

echo "== D. network change: wifi off while mobile data stays on"
$ADB shell svc wifi disable; sleep 2
T0=$(now_ms)
check "device still connected over mobile data" wait_connected 60
note "reconnect after wifi loss: $(($(now_ms) - T0)) ms (0-ish means the stream never dropped)"
read -r id ms <<<"$(deliver "wifi-off-1" 30)"; note "message after wifi loss: ${ms} ms"; check "message shown after wifi loss" bash -c "[[ '$ms' =~ ^[0-9]+$ ]]"
$ADB shell svc wifi enable; sleep 5

echo "== E. reboot"
MISSING=$(ingest "before-reboot" "x" 3)
$ADB reboot; $ADB wait-for-device
for _ in $(seq 1 120); do [ "$($ADB shell getprop sys.boot_completed | tr -d '\r')" = 1 ] && break; sleep 2; done
sleep 10
T0=$(now_ms)
check "service reconnects after the reboot without opening the app" wait_connected 90
note "connected $(($(now_ms) - T0)) ms after boot completed (plus the 10 s settle)"
read -r id ms <<<"$(deliver "after-reboot-1" 40)"; note "message after reboot: ${ms} ms"; check "message shown after reboot" bash -c "[[ '$ms' =~ ^[0-9]+$ ]]"
$ADB shell dumpsys activity services $PKG >"$OUT/services-after-reboot.txt"
check "foreground service specialUse running after reboot" grep -q "types=0x40000000" "$OUT/services-after-reboot.txt"

echo "== F. notification permission denied"
$ADB shell pm revoke $PKG android.permission.POST_NOTIFICATIONS; sleep 3
$ADB logcat -b events -c
read -r id ms <<<"$(deliver "no-permission-1" 10)"
check "no notification is posted without the permission" equals "$ms" timeout
check "the connection stays up without the permission" wait_connected 20
$ADB shell am start -n $PKG/.MainActivity >/dev/null; sleep 3; dismiss_anr
# The app asks for the permission again when it is opened; answer no, as the scenario says.
for _ in 1 2 3; do
  dump no-perm
  grep -q 'permission_deny_button' "$OUT/no-perm.xml" || break
  $ADB shell input tap $(center com.android.permissioncontroller:id/permission_deny_button no-perm); sleep 1
done
dump no-perm; shot no-perm
check "the message is still stored and listed in the app" grep -q "no-permission-1" "$OUT/no-perm.xml"
check "the app still says notifications are off" grep -q "Notifications are off" "$OUT/no-perm.xml"
$ADB shell pm grant $PKG android.permission.POST_NOTIFICATIONS

echo "== battery"
note "battery use and latency on real phones are not measured here: an emulator has no radio or battery"
echo; if [ $fail = 0 ]; then echo "ALL DEVICE CONDITIONS AS EXPECTED"; else echo "SOME DEVICE CONDITIONS FAILED"; fi
exit $fail
