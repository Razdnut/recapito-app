#!/usr/bin/env bash
# In-app QR scan checks, run by qr-fixture.sh once its emulator (virtual-scene camera, the pairing QR
# as the scene's poster) is up with the app installed: the real camera screen reads the QR, the form
# is filled by the scan, and Pair connects. SERIAL, WORK, OUT, PORT as in journey.sh.
set -u
HERE=$(cd "$(dirname "$0")" && pwd)
. "$HERE/lib.sh"
require_dedicated_emulator || exit 2
fail=0
check() { local n=$1; shift; if "$@"; then echo "PASS $n"; else echo "FAIL $n"; fail=1; fi; }
$ADB shell pm grant $PKG android.permission.CAMERA
$ADB shell pm grant $PKG android.permission.POST_NOTIFICATIONS
$ADB shell am start -n $PKG/.MainActivity >/dev/null; sleep 4; dismiss_anr
tap scan_button; sleep 12; dump qr; shot qr-scanned
check "scan fills the server address" test "$(node_attr server text qr)" = "http://10.0.2.2:$PORT"
tap pair_button; sleep 3
wait_text connection_state Connected 30; shot qr-connected
check "paired through the scanned QR code" test "$(node_attr connection_state text)" = Connected
admin_login || exit 1
check "server lists the phone as connected" grep -q '"connected":true' <<<"$(admin GET /api/v1/admin/devices)"
exit $fail
