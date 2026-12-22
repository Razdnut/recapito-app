# Android app

The Recapito Android app receives notifications from your Recapito server. It shows connection status, last contact, and a preview of messages stored on the phone.

## Build a debug APK

Install JDK 21, the Android SDK with Platform 35, and Android SDK Platform-Tools if you want to use `adb`. Configure the SDK location through Android Studio or `ANDROID_HOME`. The app targets API 35 and can be installed on Android 8.0 (API 26) or newer. From a checkout:

```bash
cd android
./gradlew testDebugUnitTest assembleDebug
adb install -r app/build/outputs/apk/debug/app-debug.apk
```

The `adb` step is optional; it needs a connected emulator or a device with USB debugging enabled. The result is a debug APK, not a release or a store installation. Open the app to see the pairing form.

## Install a released APK

Each [GitHub release](https://github.com/Razdnut/recapito-app/releases) has `recapito-<version>.apk`, signed with the project's upload key, and a `SHA256SUMS` file. Check the download with `sha256sum -c SHA256SUMS`, then install it with `adb install -r recapito-<version>.apk`, or open the file on the device and allow installs from that source when Android asks. Later releases install over it as updates. A debug build signed on your own machine cannot update a released APK, or the reverse, until the other one is uninstalled. [Releasing](releasing.md) explains how releases are versioned and signed.

## Pair with your server

1. In the admin web app, open **Phones** and select **Create pairing code**. The code works once and expires in ten minutes.
2. In the Android app, select **Scan QR code** or enter the server address and pairing code in **Server address** and **Pairing token**. Use an HTTPS address with a release APK.
3. Check the address and select **Pair**. Allow notifications when Android asks if you want message alerts.

After pairing, send a test message from an integration in the admin web app. The message list shows it at once; the This phone screen shows the connection and the stored-message count. If notifications are disabled, the app still receives messages but does not alert you. See [Android screens](android-screens.md) for what each screen shows and [Android core](android-core.md) for more about the background connection, reconnection, and the device credential protected by Android Keystore.

Use the Recapito app to receive messages across integrations. Recapito's ntfy JSON subscription is limited to one integration, and the Gotify receiver does not implement Gotify's client stream.
