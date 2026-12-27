# ModuleSipPhonePush changelog

Download a version from the [Releases page](https://github.com/royhoshen2023/sip-client-ios/releases/latest).
Install it in MikoPBX under **Modules → Install from file**, then enable it. An update keeps its settings.

## 1.6.0

- **Online while the app sleeps, for up to 7 days.** Extensions that use the SipPhone app may now
  register for up to 7 days instead of an hour or two, so they stay online (in MikoPBX and on other
  phones' BLF) while iOS keeps the app asleep. Every call and every time the app is opened renews it.
  Needs SipPhone 0.0.5 or later; older versions stay online for an hour as before. Other extensions are
  not affected.
- `diagnose.php` shows each app extension's `maximum_expiration`.

## 1.5.0

- **Push relay by default.** Pushes go through the SipPhone push relay (`https://push.hkb57.link`), so the
  PBX needs no Apple key, and the App Store app rings while it's closed. Nothing to enter.
- **Caller details encrypted.** The caller's number and name are encrypted with the extension's SIP
  password before they leave the PBX. The relay only sees the phone's push token and the call id.
  Needs SipPhone 0.0.3 or later; older versions show "Unknown" as the caller until the call connects.
- **"Send pushes via" setting:** the relay, or this PBX's own Apple key (only for your own build of the
  app). Modules upgraded with a key already stored keep using it.
- `diagnose.php` shows how pushes are sent and whether the relay is reachable.

## Earlier versions

- **1.4.2:** stop extra call screens from hanging up the answered call.
- **1.4.1:** wait up to 20 s for the woken app, and log each push wait.
- **1.4.0:** send pushes through a bundled HTTP/2 helper (for PBXs whose curl lacks HTTP/2); add diagnostics.
- **1.3.1:** apply the stay-online settings to extensions that already used the app.
- **1.3.0:** keep the app's extensions online while the app sleeps.
- **1.2.1:** fix the settings page crash (HTTP 500) on MikoPBX 2026.
- **1.2.0:** end calls on both sides when either side hangs up.
- **1.1.0:** the extension list for the app's Extensions tab.
- **1.0.0:** first version: VoIP pushes that wake the app for incoming calls.

Details are in the git history.
