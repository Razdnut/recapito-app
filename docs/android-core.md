# Android core

The app in `android/` pairs with a Recapito server, keeps one event stream open in a foreground service, stores what it receives locally and raises a notification per message. The browsing screens are described in [Android screens](android-screens.md).

## Look

The app uses the same Registro di ricezione look as the admin web app: pine and paper colours, a dark top bar with the logo and a double rule, 2 dp corners, no shadows, monospace for times, addresses and counts. Light or dark follows the system setting; there is no switch in the app, and Android's dynamic colour is not used because the brand files forbid recolouring. The theme is in `android/app/src/main/java/dev/recapito/app/ui/theme/` and the shared pieces (top bar, connection line, notice block, message row) are in `ui/components/`.


## Pairing

Two ways, both ending in `POST /api/v1/devices/pair` with the one-time pairing token:

1. Type the server address and the pairing token shown by the admin API (`POST /api/v1/admin/devices/pairing-token`).
2. Scan the QR code, or open the link it carries: `recapito://pair?server=<url>&token=<token>`. The scanner stays upright, reads only QR codes inside its square frame, and keeps the camera focusing continuously where the phone supports it. A link only fills the form; the person taps Pair, so a link from elsewhere cannot connect the phone to a server without the address being on screen.

Release builds accept `https://` addresses only. Debug builds also accept `http://` (the debug manifest overlay permits cleartext) so the emulator can reach a local server at `10.0.2.2`.

The exchange runs in the app process, not in the screen: the server spends the token when it answers, so an answer that arrives after the screen was rotated, closed or sent to the background is still stored. The connection then starts as a foreground service when Android allows that from the current state; otherwise it runs in the process, and the service starts the next time the app is opened. A wrong, expired or reused token shows an error and stores nothing. On success the device credential is encrypted with an AES-GCM key held in the Android Keystore and stored in app-private preferences; the server address and device id are stored in clear. Ciphertext that fails authentication is discarded and the app asks to pair again.

## Connection

`ConnectionService` runs as a foreground service of type `specialUse` (not `dataSync`, which Android 15 limits to six hours in 24). It restarts after a reboot or an app update when the phone is paired.

`ConnectionLoop` repeats: catch up with `GET /api/v1/messages?after_cursor=<stored cursor>` page by page, then follow `GET /api/v1/events/stream?after_cursor=<stored cursor>`. On any failure it waits and starts again from the stored cursor. The wait doubles from 1 s up to a 60 s ceiling, shortened by up to 20 % jitter, and returns to 1 s once the server sends `ready`. A `401` or `403` means the device was revoked: the loop stops, the state shows Revoked, the stored credential is deleted (so launches and reboots do not retry it), the ongoing notice is removed and a one-time notification asks the user to pair again.

The connection runs in the app process and unpairing waits for it to end before the local store is reset, so an old connection cannot write into a later pairing. A Keystore error that may be temporary keeps the saved credential and is retried; only data that is certainly unusable (tampered, or its key gone) is discarded. If the credential is deleted but the local messages cannot be removed, the pair screen says so and offers to try the removal again; it never restores the credential.

The server states its heartbeat interval in the stream's `ready` frame (`heartbeat_seconds`), and the phone treats the stream as dead after two missed heartbeats plus 20 s, so any `RECAPITO_HEARTBEAT_SECONDS` works. A server that states nothing (an older version) gets a fixed limit of 70 s.

The server delivers at least once, so every message goes through the store, which keeps one row per message id and reports whether the id was new; only a new id raises a notification. A `gap_detected` answer is shown as a notice that older notifications expired before the phone could fetch them.

## Local store and notifications

Messages and the catch-up cursor live in a private SQLite database (at most 5000 rows). Notifications use one channel per mapped priority (`messages_min` ... `messages_urgent`, importance min, low, default, high, high) plus a low-importance `connection` channel for the foreground notification. On Android 13 and later the app asks for the notification permission once paired; without it the connection keeps running and the status screen shows a warning with a shortcut to settings.

## Checks

- `make check-android`: unit tests (stream parser, backoff, address and link parsing, connection loop with a scripted server and clock) and a debug build.
- `cd android && ./gradlew connectedDebugAndroidTest`: storage and Keystore tests on a running emulator.
- `android/e2e/journey.sh`: the real app on a dedicated emulator against the real server binary, covering pairing, delivery with the app in the background, an outage with catch-up, revocation, unpairing and the notification setting. The `recapito://` link path is covered here; the in-app camera scan is covered by `qr-fixture.sh` below. It refuses any emulator whose AVD name differs from `AVD_NAME` (default `recapito_core_test`), needs an empty `WORK` directory, picks a free port, and stops only the server it started. It uninstalls the app and turns the emulator's wifi and mobile data off for a short while, and it checks from the phone's own side that the server is unreachable then.

  From the repository root, run `make build` and `make check-android` to produce the server and APK used by both scripts. With the dedicated emulator running:

  ```bash
  SERIAL=emulator-5580 WORK=/tmp/recapito-e2e OUT=/tmp/recapito-e2e-out \
    SERVER_BIN=server/bin/recapito APK=android/app/build/outputs/apk/debug/app-debug.apk android/e2e/journey.sh
  ```

  Paths are resolved from the directory you run it in. Create the emulator with `avdmanager create avd -n recapito_core_test -k "system-images;android-35;google_apis;x86_64"`.

- `android/e2e/qr-fixture.sh`: the in-app QR scanner reads a pairing QR from the emulator's virtual-scene camera, fills the form and pairs, then `qr-scan.sh` checks it. Everything is disposable: the emulator binary and its resources are copied into `WORK` (the rest of the SDK's emulator folder is only linked), the pairing QR becomes the scene's poster in that copy, and the camera is chosen with `-camera-back virtualscene` on the command line, so neither the SDK nor any AVD is edited. Needs the Python `qrcode` package and the dedicated AVD not running; it starts and stops its own server and emulator.

## Validation scenarios

The journey and fixture scripts cover these against the real app and server on the dedicated emulator, except where a line says otherwise:

1. Manual pairing, wrong token, and pairing by `recapito://` link.
2. Pairing by scanning a QR in the app (`qr-fixture.sh`).
3. Pairing that survives its screen: the answer is held back 8 s while the device is rotated and sent home, so it arrives about 6 s after the app left the screen, when Android refuses a foreground service start. The app logs that refusal and the journey checks the log line; the credential is stored, a message sent meanwhile has been posted exactly once by the time the app is opened (the journey does not tell an early post from a catch-up one), and the foreground service is running from then on. While the app is away after a refused start, the connection is best effort and is not claimed to deliver.
4. Live delivery with the app in the background, once per message, in the priority's channel.
5. Outage with the phone's wifi and mobile data both off, checked from the phone: backoff, then catch-up exactly once, without opening the app.
6. Unpair: a proxy holds the server's answer to the unregistration for 8 s, which parks teardown after the old connection ended and before the credential is deleted. The app is closed and reopened three times inside that gap, and the proxy's request log must show no request from the old connection until the next pairing. Afterwards the store holds nothing (rows, cursor, contact time) while the server keeps inserting, and the old pairing's message notifications are gone.
7. Revocation, notification permission and channels, visible connection state.
8. A quiet server: a heartbeat of 100 s, longer than the old fixed limit, must not make the phone drop a healthy stream (170 s observed). The fallback for servers that announce no heartbeat is checked only in `HttpApiStreamTest` on the JVM (70 s), not on the emulator.
9. The two existing emulator devices are untouched.
