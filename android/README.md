# SipPhone for Android

The Android version of Simple Sip Phone: Kotlin, Jetpack Compose (Material 3) and the same SIP library as
the iPhone app, [linphone-sdk](https://gitlab.linphone.org/BC/public/linphone-sdk) 5.5. It follows the
iPhone app's rules and wording; each Kotlin file names the Swift file it mirrors, so the two stay in step.

**Status: 0.1.0-dev, a test build.** It isn't on Google Play yet.

| Works now | Still to come |
|---|---|
| Account, registration, "Failed: Forbidden" explained, no retries after a wrong password | Ringing while the app is closed (pushes through Firebase, with the module and relay) |
| Keypad, Redial, outgoing and incoming calls while the app is running | Recents and missed-call notifications |
| Android's call system: Bluetooth headsets, watches and cars can answer and hang up | Help with phones that stop apps in the background |
| Call notification: Answer and Decline, full screen on a locked phone, then Hang up | Google Play listing and a closed test |
| Mute, speaker or Bluetooth, hold, keypad tones (door codes) | Extensions, Recordings and Do Not Disturb (0.2) |
| Setup links from the MikoPBX module | Android Auto (planned later) |
| Share log (Account tab) | |

## Install a test build

Test builds are called **SipPhone Dev** (`com.royhoshen2023.sipphone.dev`), so they sit next to the Google Play
app later instead of replacing it. Each build is signed with the same debug key (`app/debug.keystore`), so a
newer one installs over an older one. It needs Android 9 or later.

1. Get `app-debug.apk`: from a push to `main` under **Actions → Android → the run → Artifacts** (a zip with
   the APK inside), or build it yourself (below).
2. Open it on the phone. Android asks to allow installing apps from that source (your browser or file manager):
   allow it, then install.
3. Open SipPhone Dev, allow the microphone and notifications, and enter your account on the Account tab, or open
   a setup link.

Until the app is on Google Play, a setup link opens the website's setup page first; its **Open in Simple Sip
Phone** button then opens the app. Opening such links straight in the app needs the website to vouch for the
app's signing key (`.well-known/assetlinks.json`), and that will be the Play key only: the debug key is public,
and a setup link carries the extension's SIP password.

## Build

You need JDK 21 and the Android SDK (Android Studio has both). From this folder:

```bash
./gradlew testDebugUnitTest assembleDebug
```

The APK is `app/build/outputs/apk/debug/app-debug.apk`. Android Studio opens this folder as a project, too.
The screens have previews with made-up details in `app/src/debug/.../ui/Previews.kt`, which Android Studio
shows, or the Android CLI renders without a phone (`android preview list` and `android preview render`, run
from `app/`).

## How it works

- **Calls in Android's call system.** Each call is added to it with Jetpack Core-Telecom (`telecom/CallController.kt`),
  as CallKit does on the iPhone. linphone plays the sound and picks the audio device; the call system learns
  the call's state, and its requests (answer from a watch, hold for a phone call, hang up from the car) go to
  linphone.
- **A foreground service during calls** (`telecom/CallService.kt`): Android keeps an app's network and
  microphone going only with one. Its notification is the call's: Answer and Decline, full screen on a locked
  phone, then Hang up. Answer opens the call screen and answers there, because Android lets an app use the
  microphone only while it's on screen or already in a call.
- **Ringing:** the phone's own ringtone through linphone, which leaves it out in silent and vibrate modes, and
  Android mutes it under Do Not Disturb. The service vibrates as the phone does for calls.
- **The password** is encrypted with a key kept in the phone's Android Keystore. Nothing is backed up.
- **Rejected password:** as on the iPhone (see the main README's Notes), with the same hash of the credentials.

## Files

All under `app/src/main/kotlin/com/royhoshen2023/sipphone/`:

- `sip/SipManager.kt`: linphone core, registration, dialing, mute, audio route, hold and DTMF (`SipManager.swift`)
- `sip/AccountSettings.kt`: the account, with the password encrypted (`AccountSettings.swift`)
- `sip/RegistrationProblem.kt`: refused network (403), rejected password (401) and its hash (`RegistrationProblem.swift`)
- `sip/SetupLink.kt`: setup links (`SetupLink.swift`)
- `sip/DialTarget.kt`: what a typed number or address calls
- `sip/AppLog.kt`: the log, and the lines kept for Share log
- `telecom/CallController.kt`: the calls in Android's call system (`CallKitManager.swift`)
- `telecom/CallService.kt`: the foreground service, the call notification and its buttons
- `MainActivity.kt`, `CallActivity.kt`: the tabs; the call screen over the lock screen
- `ui/`: the Keypad, Account and call screens, the setup link sheet, the theme, and the call screen's icons

Unit tests (`app/src/test/`) check setup links against the module's own encoding, the dialing rules and the
rejected-password hash.
