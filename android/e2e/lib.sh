#!/usr/bin/env bash
# Helpers for the emulator journey. Requires: adb, curl, python3, a built recapito server binary,
# a debug APK, and exactly one emulator whose serial is in $SERIAL (never touches other devices).
set -u
: "${SERIAL:?set SERIAL to the dedicated test emulator, e.g. emulator-5580}"
: "${WORK:?set WORK to a new or empty scratch directory}"
: "${OUT:?set OUT to the directory for screenshots and dumps}"
PKG=dev.recapito.app
ADB="adb -s $SERIAL"
ADMIN_PW=correct-horse-battery
SERVER_PID=

# Refuse to run against anything but the dedicated test emulator: the journey uninstalls the app
# and changes the device's network and notification settings.
require_dedicated_emulator() {
  local want=${AVD_NAME:-recapito_core_test} got
  case "$SERIAL" in emulator-*) ;; *) echo "SERIAL must be an emulator, got $SERIAL" >&2; return 1;; esac
  got=$($ADB emu avd name 2>/dev/null | head -1 | tr -d '\r')
  [ "$got" = "$want" ] || { echo "emulator $SERIAL is AVD '$got', expected '$want'" >&2; return 1; }
}
free_port() { python3 -c 'import socket;s=socket.socket();s.bind(("127.0.0.1",0));print(s.getsockname()[1])'; }
port_in_use() { python3 -c 'import socket,sys;s=socket.socket();sys.exit(0 if s.connect_ex(("127.0.0.1",int(sys.argv[1]))) == 0 else 1)' "$1"; }

start_server() {
  port_in_use "$PORT" && { echo "port $PORT is already in use" >&2; return 1; }
  RECAPITO_HEARTBEAT_SECONDS="${HEARTBEAT:-25}" RECAPITO_DB="$WORK/r.db" RECAPITO_ADDR=127.0.0.1:$PORT RECAPITO_SECURE_COOKIES=false RECAPITO_SECURITY_ALERTS=false \
    RECAPITO_PUBLIC_URL="http://10.0.2.2:$PORT" "$SERVER_BIN" serve >>"$WORK/server.log" 2>&1 &
  SERVER_PID=$!
  for _ in $(seq 1 50); do
    kill -0 "$SERVER_PID" 2>/dev/null || { echo "server exited" >&2; return 1; }
    curl -sf "localhost:$PORT/healthz" >/dev/null && return 0
    sleep 0.2
  done
  echo "server did not start" >&2; return 1
}
# Stops only the server this invocation started.
stop_server() {
  [ -n "$SERVER_PID" ] || return 0
  kill "$SERVER_PID" 2>/dev/null; wait "$SERVER_PID" 2>/dev/null; SERVER_PID=
}

admin_login() {
  rm -f "$WORK/cj.txt"
  CSRF=$(curl -s -c "$WORK/cj.txt" -H 'Content-Type: application/json' \
    -d "{\"username\":\"admin\",\"password\":\"$ADMIN_PW\"}" "localhost:$PORT/api/v1/admin/login" |
    python3 -c 'import sys,json;print(json.load(sys.stdin)["csrf_token"])' 2>/dev/null)
  # An empty token means every later admin call would fail silently and the journey would prove nothing.
  [ -n "$CSRF" ] || { echo "admin login failed" >&2; return 1; }
}
# Can the phone open a TCP connection to the server right now? (the phone's own view, not the host's)
phone_reaches_server() { $ADB shell "echo | nc -w 3 10.0.2.2 $PORT >/dev/null 2>&1"; }
# Cuts every transport the emulator has; the server stays up on the host.
phone_offline() { $ADB shell svc wifi disable; $ADB shell svc data disable; sleep 3; }
phone_online() { $ADB shell svc wifi enable; $ADB shell svc data enable; }
admin() { # method path [json]
  local m=$1 p=$2; shift 2
  curl -s -b "$WORK/cj.txt" -X "$m" -H "X-CSRF-Token: $CSRF" -H 'Content-Type: application/json' "$@" "localhost:$PORT$p"
}
jget() { python3 -c "import sys,json;d=json.load(sys.stdin);print(eval('d'+sys.argv[1]))" "$1"; }
ingest() { # title text [priority]: prints the stored message id, fails unless the server answered 201
  local out
  out=$(curl -s -w '\n%{http_code}' -H "Authorization: Bearer $SRC" -H 'Content-Type: application/json' \
    -d "{\"title\":\"$1\",\"text\":\"$2\",\"priority\":${3:-3}}" "localhost:$PORT/api/v1/ingest")
  [ "$(tail -n1 <<<"$out")" = 201 ] || return 1
  head -n1 <<<"$out" | python3 -c 'import sys,json;print(json.load(sys.stdin)["id"])'
}
# Android notification id the app uses for a message id (Java String.hashCode, signed 32 bit).
notif_id() {
  python3 -c '
import sys
h=0
for ch in sys.argv[1]: h=(31*h+ord(ch)) & 0xFFFFFFFF
print(h-(1<<32) if h>=1<<31 else h)' "$1"
}
# Number of times the app posted a notification with this id since the event log was last cleared;
# unlike the list of active notifications, a repeated post of the same id is counted every time.
post_count() { $ADB logcat -b events -d 2>/dev/null | grep notification_enqueue | grep -c "dev.recapito.app,$(notif_id "$1"),"; }
active_channel() { # message id -> channel of its active notification
  $ADB shell dumpsys notification --noredact | grep "NotificationRecord" | grep "pkg=$PKG" | grep " id=$(notif_id "$1") " |
    grep -o 'channel=[a-z_]*' | head -1 | cut -d= -f2
}
service_text() { # text of the ongoing connection notification
  $ADB shell dumpsys notification --noredact | awk '/pkg=dev.recapito.app/ && /id=1 /{f=1} f && /android.text=/{print; exit}'
}


# uiautomator can hang when the window is busy; bound it and retry once.
dump() { timeout 25 $ADB shell uiautomator dump /sdcard/ui.xml >/dev/null 2>&1 || timeout 25 $ADB shell uiautomator dump /sdcard/ui.xml >/dev/null 2>&1; $ADB pull /sdcard/ui.xml "$OUT/${1:-ui}.xml" >/dev/null 2>&1; }
shot() { $ADB exec-out screencap -p >"$OUT/$1.png"; }
# node_attr <resource-id-or-text> <attr>: attribute of the first matching node in the last dump
node_attr() {
  python3 - "$OUT/${3:-ui}.xml" "$1" "$2" <<'PY'
import sys, xml.etree.ElementTree as ET
t = ET.parse(sys.argv[1])
for n in t.iter("node"):
    if n.get("resource-id") == sys.argv[2] or n.get("text") == sys.argv[2]:
        print(n.get(sys.argv[3])); break
PY
}
center() { # id -> "x y"
  local b; b=$(node_attr "$1" bounds "${2:-ui}") || return 1
  [ -n "$b" ] || return 1
  python3 -c "import re,sys;a=list(map(int,re.findall(r'\d+',sys.argv[1])));print((a[0]+a[2])//2,(a[1]+a[3])//2)" "$b"
}
tap() { dump; local c; c=$(center "$1") || return 1; [ -n "$c" ] || { echo "no node $1" >&2; return 1; }; $ADB shell input tap $c; sleep 1; }
type_into() { tap "$1" && $ADB shell input text "$2" && sleep 0.5; }
retype_into() { # id text: replaces whatever the field holds
  tap "$1" || return 1
  $ADB shell input keyevent KEYCODE_MOVE_END
  for _ in $(seq 1 90); do $ADB shell input keyevent KEYCODE_DEL; done
  $ADB shell input text "$2"; sleep 0.5
}
wait_text() { # id expected timeout
  for _ in $(seq 1 "${3:-30}"); do dump; [ "$(node_attr "$1" text)" = "$2" ] && return 0; sleep 1; done
  echo "timeout waiting for $1 = $2 (saw: $(node_attr "$1" text))" >&2; return 1
}
wait_text_prefix() { # id prefix timeout
  for _ in $(seq 1 "${3:-30}"); do dump; case "$(node_attr "$1" text)" in "$2"*) return 0;; esac; sleep 1; done
  echo "timeout waiting for $1 starting $2 (saw: $(node_attr "$1" text))" >&2; return 1
}
allow_permission_if_asked() {
  for _ in 1 2 3 4 5; do
    dump perm
    if grep -q 'permission_allow_button' "$OUT/perm.xml"; then
      tap_id=com.android.permissioncontroller:id/permission_allow_button
      local c; c=$(center "$tap_id" perm); $ADB shell input tap $c; sleep 1; return 0
    fi
    sleep 1
  done
  return 1
}

# A freshly booted emulator often shows "System UI isn't responding"; it covers the app and hides its nodes.
dismiss_anr() {
  for _ in 1 2 3; do
    dump anr
    grep -q "isn't responding" "$OUT/anr.xml" 2>/dev/null || return 0
    local c; c=$(center "Wait" anr) && $ADB shell input tap $c; sleep 2
  done
}

# "rows cursor last_contact" of the app's own database, read from the device (needs a debuggable build).
db_state() {
  local d; d=$(mktemp -d)
  for f in db db-wal db-shm; do $ADB exec-out run-as $PKG cat "databases/messages.$f" >"$d/m.$f" 2>/dev/null; done
  python3 - "$d/m.db" <<'PY'
import sqlite3, sys
c = sqlite3.connect(sys.argv[1])
rows = c.execute("select count(*) from messages").fetchone()[0]
meta = dict(c.execute("select k, v from meta").fetchall())
print(rows, meta.get("cursor", 0), meta.get("last_contact", 0))
PY
  rm -rf "$d"
}
