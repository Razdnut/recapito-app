#!/usr/bin/env bash
# Runs the in-app QR scan against a disposable camera fixture and touches nothing shared: the
# emulator binary and its resources are copied into WORK (the rest of the SDK's emulator folder is
# linked, read-only use), the pairing QR becomes the scene poster there, and the virtual-scene camera
# is chosen on the command line instead of in the AVD's config.
#
#   SERIAL=emulator-5580 WORK=/tmp/qr-work OUT=/tmp/qr-out SERVER_BIN=server/bin/recapito \
#     APK=android/app/build/outputs/apk/debug/app-debug.apk android/e2e/qr-fixture.sh
#
# Needs ANDROID_HOME, the Python `qrcode` package, and the dedicated AVD (AVD_NAME, default
# recapito_core_test) not running. Starts and stops its own server and emulator.
set -u
HERE=$(cd "$(dirname "$0")" && pwd)
abs() { realpath -m -- "$1"; }
: "${SERIAL:?}"; : "${WORK:?}"; : "${OUT:?}"; : "${SERVER_BIN:?}"; : "${APK:?}"; : "${ANDROID_HOME:?}"
SERVER_BIN=$(abs "$SERVER_BIN"); APK=$(abs "$APK"); WORK=$(abs "$WORK"); OUT=$(abs "$OUT")
if [ -e "$WORK" ] && [ -n "$(ls -A "$WORK" 2>/dev/null)" ]; then echo "WORK must be empty: $WORK" >&2; exit 2; fi
mkdir -p "$WORK" "$OUT"
PORT=${PORT:-$(python3 -c 'import socket;s=socket.socket();s.bind(("127.0.0.1",0));print(s.getsockname()[1])')}
export SERVER_BIN APK WORK OUT PORT
AVD=${AVD_NAME:-recapito_core_test}
EMU_PID=
cleanup() { stop_server; [ -z "$EMU_PID" ] || kill "$EMU_PID" 2>/dev/null; }
. "$HERE/lib.sh"
trap cleanup EXIT
[ "$(adb devices | grep -c "^$SERIAL")" = 0 ] || { echo "$SERIAL is already running" >&2; exit 2; }

printf '%s\n' "$ADMIN_PW" | RECAPITO_DB="$WORK/r.db" "$SERVER_BIN" set-admin-password admin >/dev/null || exit 2
start_server || exit 1
admin_login || exit 1
QR=$(admin POST /api/v1/admin/devices/pairing-token | jget '["qr_payload"]')

FIX="$WORK/emulator"; mkdir -p "$FIX"
for f in "$ANDROID_HOME"/emulator/*; do
  case "$(basename "$f")" in emulator|resources) ;; *) ln -s "$f" "$FIX/$(basename "$f")";; esac
done
cp "$ANDROID_HOME/emulator/emulator" "$FIX/emulator"
cp -r "$ANDROID_HOME/emulator/resources" "$FIX/resources"
python3 -c 'import qrcode,sys;qrcode.make(sys.argv[1],box_size=20,border=4).save(sys.argv[2])' "$QR" "$FIX/resources/poster.png"
# Two posters straight in front of the camera's start pose, sized to fill the scanner frame.
cat >"$FIX/resources/Toren1BD.posters" <<'POSTERS'
poster front
size 0.6 0.6
position 0.3 -0.15 1.5
rotation 0 180 0
default poster.png

poster back
size 0.6 0.6
position 0.3 -0.15 -1.5
rotation 0 0 0
default poster.png
POSTERS

"$FIX/emulator" -avd "$AVD" -port "${SERIAL#emulator-}" -camera-back virtualscene -no-window -no-audio -no-snapshot -no-boot-anim \
  -gpu swiftshader_indirect >"$OUT/emulator.log" 2>&1 &
EMU_PID=$!
for _ in $(seq 1 90); do [ "$($ADB shell getprop sys.boot_completed 2>/dev/null | tr -d '\r')" = 1 ] && break; sleep 5; done
sleep 20
require_dedicated_emulator || exit 2
grep -q "virtual scene" "$OUT/emulator.log" || { echo "emulator did not use the virtual scene camera" >&2; exit 1; }
$ADB uninstall $PKG >/dev/null 2>&1; $ADB install -r "$APK" >/dev/null
SERIAL=$SERIAL bash "$HERE/qr-scan.sh"
rc=$?
$ADB emu kill >/dev/null 2>&1
exit $rc
