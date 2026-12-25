#!/usr/bin/env bash
# End-to-end check of the browsing screens: list, source tabs, search, detail, This phone, privacy and
# battery diagnostics, on the dedicated emulator against the real server.
#
#   SERIAL=emulator-5590 AVD_NAME=recapito_screens_test WORK=/tmp/recapito-screens OUT=/tmp/recapito-screens-out \
#     SERVER_BIN=server/bin/recapito APK=android/app/build/outputs/apk/debug/app-debug.apk android/e2e/screens.sh
#
# WORK must not exist yet or be empty. Stops only the server it started; installs and then uninstalls the app.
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
trap 'stop_server' EXIT
export -f dump node_attr; export ADB OUT PKG

fail=0
check() { local n=$1; shift; if "$@"; then echo "PASS $n"; else echo "FAIL $n"; fail=1; fi; }
contains() { grep -q -- "$2" <<<"$1"; }
equals() { [ "$1" = "$2" ]; }
absent() { ! grep -q -- "$2" <<<"$1"; }
# Messages are rows whose merged description holds the title; tap the first row naming it.
tap_row() {
  dump
  local b; b=$(python3 - "$OUT/ui.xml" "$1" <<'PY'
import sys, xml.etree.ElementTree as ET
for n in ET.parse(sys.argv[1]).iter("node"):
    if sys.argv[2] in (n.get("content-desc") or ""): print(n.get("bounds")); break
PY
)
  [ -n "$b" ] || { echo "no row $1" >&2; return 1; }
  local c; c=$(python3 -c "import re,sys;a=list(map(int,re.findall(r'\d+',sys.argv[1])));print((a[0]+a[2])//2,(a[1]+a[3])//2)" "$b")
  $ADB shell input tap $c; sleep 1
}
rows_desc() { dump; python3 - "$OUT/ui.xml" <<'PY'
import sys, xml.etree.ElementTree as ET
for n in ET.parse(sys.argv[1]).iter("node"):
    d = n.get("content-desc") or ""
    if "priority" in d or d.count(",") >= 2: print(d)
PY
}
ntfy_send() { # token topic title text priority tags click
  curl -s -o /dev/null -w '%{http_code}' -H "Authorization: Bearer $1" -H "Title: $3" -H "Priority: $5" ${6:+-H "Tags: $6"} ${7:+-H "Click: $7"} -d "$4" "localhost:$PORT/$2"
}

printf '%s\n' "$ADMIN_PW" | RECAPITO_DB="$WORK/r.db" "$SERVER_BIN" set-admin-password admin >/dev/null || exit 2
start_server || exit 1
admin_login || exit 1
KUMA=$(admin POST /api/v1/admin/integrations -d '{"name":"Uptime Kuma","protocol":"ntfy","topic":"kuma"}' | jget '["credential"]')
BKP=$(admin POST /api/v1/admin/integrations -d '{"name":"Nightly backups","protocol":"ntfy","topic":"backups"}' | jget '["credential"]')

$ADB shell settings put global window_animation_scale 0 >/dev/null
$ADB uninstall $PKG >/dev/null 2>&1
$ADB install -r "$APK" >/dev/null && echo installed
$ADB shell pm grant $PKG android.permission.POST_NOTIFICATIONS 2>/dev/null
$ADB logcat -c
$ADB shell am start -n $PKG/.MainActivity >/dev/null; sleep 3
dismiss_anr
type_into server "http://10.0.2.2:$PORT"
PT=$(admin POST /api/v1/admin/devices/pairing-token | jget '["pairing_token"]')
type_into token "$PT"
tap pair_button
wait_text connection_state Connected 40

check "empty list says so" bash -c "dump; [ -n \"\$(node_attr 'Nothing received yet.' bounds)\" ]"
shot 01-empty

check "kuma down accepted" equals "$(ntfy_send "$KUMA" kuma 'Gitea is down' 'Connection refused after 3 retries' 5 rotating_light https://status.example.com/gitea)" 200
check "backup accepted" equals "$(ntfy_send "$BKP" backups 'Backup finished' 'restic: 2.31 GiB added, 100% done' 3)" 200
check "kuma up accepted" equals "$(ntfy_send "$KUMA" kuma 'Gitea is back up' 'after 18 s' 3 white_check_mark)" 200
check "backup prune accepted" equals "$(ntfy_send "$BKP" backups 'Prune skipped' 'The repository is locked by another process.' 2)" 200
sleep 4
dump; shot 02-list
check "four messages stored" equals "$(node_attr stored_count text)" "Stored messages: 4"

# --- source tabs ---
check "tabs exist for All and both sources" bash -c "dump; [ -n \"\$(node_attr source_tab_0 bounds)\" ] && [ -n \"\$(node_attr source_tab_2 bounds)\" ]"
tap source_tab_1; sleep 1
ROWS=$(rows_desc); shot 03-filtered
check "filter shows only the chosen source" bash -c "[ \"\$(grep -c 'Nightly backups' <<<'$ROWS')\" = 0 ] || [ \"\$(grep -c 'Uptime Kuma' <<<'$ROWS')\" = 0 ]"
check "filtered list holds two rows" equals "$(wc -l <<<"$ROWS" | tr -d ' ')" 2
tap source_tab_0; sleep 1
check "All restores four rows" equals "$(rows_desc | wc -l | tr -d ' ')" 4

# --- search ---
tap search_button; sleep 1
check "search hint before typing" bash -c "dump; [ -n \"\$(node_attr search_hint bounds)\" ]"
type_into search_field "gitea"; sleep 1; dump; shot 04-search
check "search counts matches" equals "$(node_attr search_count text)" "2 of 4 stored messages match"
type_into search_field "zzz"; sleep 1
retype_into search_field "100%"; sleep 1; dump
check "percent is literal and finds the backup" equals "$(node_attr search_count text)" "1 of 4 stored messages match"
retype_into search_field "nothing-like-this"; sleep 1; dump; shot 05-search-empty
check "no match is stated" bash -c "[ -n \"\$(node_attr search_empty bounds)\" ]"
retype_into search_field "gitea is down"; sleep 1

# --- detail ---
tap_row "Gitea is down"; sleep 1; dump; shot 06-detail; cp "$OUT/ui.xml" "$OUT/x-detail.xml"
check "detail shows the whole link" bash -c "[ -n \"\$(node_attr 'https://status.example.com/gitea' bounds)\" ]"
check "open link offered for a web address" bash -c "[ -n \"\$(node_attr open_link bounds)\" ]"
check "link not opened by showing the message" bash -c "! $ADB shell dumpsys activity activities | grep -q 'ResumedActivity.*chrome'"
# Back leaves the detail, then the search (the first press there may only close the keyboard).
for _ in 1 2 3; do $ADB shell input keyevent KEYCODE_BACK; sleep 1; dump; [ -n "$(node_attr phone_button bounds)" ] && break; done
check "back returns to the list" bash -c "[ -n \"\$(node_attr phone_button bounds)\" ]"

# --- unread ---
check "the opened message is read, the others are not" equals "$(node_attr unread_count text)" "Unread: 3"
tap mark_all_read; sleep 1; dump
check "mark all as read clears the count" equals "$(node_attr unread_count text)" ""

# --- This phone ---
tap phone_button; sleep 1; dump; shot 07-phone; cp "$OUT/ui.xml" "$OUT/x-phone.xml"
has_text() { dump; [ -n "$(node_attr "$1" bounds)" ]; }
check "server shown" has_text "http://10.0.2.2:$PORT"
check "device id shown" bash -c "dump; grep -q 'text=\"dev_' \"\$OUT/ui.xml\""
check "battery findings listed" bash -c "[ -n \"\$(node_attr battery_findings bounds)\" ]"
$ADB shell input swipe 540 1800 540 600 300; sleep 1
check "actions stay off" has_text "Off. Buttons a sender attaches are ignored."

# --- privacy: hide text in notifications ---
tap hide_text_switch; sleep 1; shot 08-privacy-on
ntfy_send "$KUMA" kuma 'Secret title' 'Secret body' 4 >/dev/null; sleep 3
$ADB shell dumpsys notification --noredact >"$OUT/notifications-raw.txt"
grep -E "pkg=$PKG|android\.(title|text)=" "$OUT/notifications-raw.txt" >"$OUT/notification-hidden.txt"
check "hidden notification names the source only" bash -c "grep -q 'android.title=.*Uptime Kuma' '$OUT/notification-hidden.txt' && ! grep -q 'Secret' '$OUT/notification-hidden.txt'"
tap hide_text_switch; sleep 1

# --- delete stored messages ---
$ADB shell input swipe 540 1800 540 600 300; dump
tap clear_messages; tap clear_confirm; sleep 1
$ADB shell input keyevent KEYCODE_BACK; sleep 1; dump; shot 09-cleared
check "list empty after delete" equals "$(node_attr stored_count text)" "Stored messages: 0"

echo; [ $fail = 0 ] && echo "ALL PASS" || echo "SOME FAILED"
$ADB uninstall $PKG >/dev/null 2>&1
exit $fail
