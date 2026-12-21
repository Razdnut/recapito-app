# Android app

The Android project is a **starter app**, not a working notification client. The current build launches a Compose screen showing “Recapito”. It includes the launcher icon and a five-level priority model that is covered by unit tests. The app does not connect to a server, scan pairing codes, store a device credential, run a background stream, or show notifications.

## Build the starter APK

Install JDK 21, the Android SDK with Platform 35, and Android SDK Platform-Tools if you want to use `adb`. Configure the SDK location through Android Studio or `ANDROID_HOME`. The app targets API 35 and can be installed on Android 8.0 (API 26) or newer. From a checkout:

```bash
cd android
./gradlew testDebugUnitTest assembleDebug
adb install -r app/build/outputs/apk/debug/app-debug.apk
```

The `adb` step is optional; it needs a connected emulator or a device with USB debugging enabled. The result is a debug APK, not a signed release or a store installation. Opening it should show only the starter screen.

## Install a released APK

Each [GitHub release](https://github.com/Razdnut/Recapito/releases) has `recapito-<version>.apk`, signed with the project's upload key, and a `SHA256SUMS` file. Check the download with `sha256sum -c SHA256SUMS`, then install it with `adb install -r recapito-<version>.apk`, or open the file on the device and allow installs from that source when Android asks. Later releases install over it as updates. A debug build signed on your own machine cannot update a released APK, or the reverse, until the other one is uninstalled. [Releasing](releasing.md) explains how releases are versioned and signed.

## What the server already supports

The admin web app's **Phones** page can generate a pairing code and show or revoke devices registered through the [device API](private-api.md#5-device-api). A pairing code expires after ten minutes and can be used once. The server can issue a device token, return retained messages by cursor, and stream new ones via SSE. This works independently of the starter APK; generating a code does not connect or configure the Android app.

Neither the official ntfy nor Gotify mobile app is a replacement for the planned Recapito client. Recapito's ntfy JSON subscription is limited to one integration, and the Gotify receiver does not implement Gotify's client stream.
