# Simple Sip Phone module (ModuleSipPhonePush) changelog

Download a version from the [Releases page](https://github.com/royhoshen2023/simple-sip-phone/releases/latest).
Install it in MikoPBX under **Modules → Install from file**, then enable it. An update keeps its settings.

## 1.15.0

- **Plans and billing.** When the SipPhone push relay sells plans, the **Push relay account** section
  shows the account's subscription (plan, monthly or yearly, when it renews or ends) and a **Plans and
  billing** button. It opens the relay's plans page for this PBX in a new tab, where you choose a larger
  plan, change it, update the card, download invoices or cancel. Payments go to Paddle, the relay's
  reseller; nothing is bought in the app. The page's link works for a day: choose the button again
  for a new one.
- **Remove registration** says so when the account still has a running subscription: cancel it under
  **Plans and billing** first.
- `diagnose.php` shows the subscription under **Relay account**.
- With a relay that sells no plans, the section and the diagnostics are as before.

## 1.14.0

- **Push relay account.** A new **Push relay account** section on the module's page registers this PBX
  with the SipPhone push relay: enter an email address and choose **Register this PBX**, then confirm the
  address with the link the relay emails you. The module keeps the relay's key and sends it with every
  push. The section shows the account's plan and how many phones the relay woke for this PBX (the free
  plan covers 5), with **Resend the link**, **Change email**, **New key**, **Remove registration** and
  **Use a key**. It's also there with your own Apple key, since Android phones always use the relay.
- Pushes keep working without registering until the relay's cut-off date, which the page and the log
  show once it's set. After that, the phones of a PBX that isn't registered ring only while the app is
  open.
- When the relay refuses a push for an account reason, the log says what to do, e.g. `KeyRequired (the
  relay needs this PBX registered: …)`. The relay's notes about the account go in the log at most every
  6 hours, and in a warning at the top of the module's page.
- `diagnose.php` shows the **Relay account**: plan, phones, confirmed, or the keyless date.

## 1.13.0

- **Android phones.** The module also wakes the SipPhone Android app (now being tested) for calls, the same
  way as the iPhone app: the app's registration carries a Firebase push token, and the module sends the
  encrypted call push through the SipPhone push relay, which passes it on to Google's Firebase Cloud Messaging.
  Android phones always go through the relay, also when this PBX sends iPhone pushes with its own Apple key.
  Staying online for 7 days, Do Not Disturb and removing a deleted app's registration work for them as well.
  iPhones are unaffected.
- The module's log and diagnostics say "phone" where they mean any phone, and the diagnostics hide the whole
  push token in the list of registrations.

## 1.12.0

- **A deleted app no longer looks registered.** When Apple refuses a push because the app is no longer
  on the iPhone (HTTP 410), the module removes that iPhone's registration and forgets its push tokens.
  The extension then shows as unregistered in MikoPBX, on BLF and in the app, instead of online for up
  to 7 days, and calls skip the deleted phone. The extension and its other phones are left as they are.
  This happens at the first call after the app is deleted (Apple may accept one more push first).

## 1.11.0

- **Setup links.** A new **Set up a phone with a link** section on the module's page makes a link that sets up the
  SipPhone app for an extension: choose the extension, check the address phones use for SIP and the transport, and
  click **Make link**. Copy the message into Messages, WhatsApp or an email, or let the user scan the QR code with the
  iPhone's Camera. Tapping it opens the app (0.0.7 or later) with the account filled in, and one tap on **Set up**
  registers it; without the app, it opens a page with the App Store badge. The link contains the extension's SIP
  password, so send it only to the person who uses that extension; changing the SIP password stops old links.
  An extension limited to UDP or TCP in MikoPBX gets a link with that transport.

## 1.10.0

- **Recordings for some extensions only.** Under **Let app users play recordings of their own calls**,
  a new **Which extensions** setting chooses who gets the app's Recordings tab: **All extensions** (as
  before, and what an update keeps), **Only the extensions chosen below**, or **All extensions except
  the ones chosen below**, with a searchable list of the PBX's extensions. An extension without access
  sees "Recordings are turned off" in the app, and the API answers `reason: "extension"` (or `"off"`
  when the setting is off for everyone).
- `diagnose.php` shows who gets recordings, and with `diagnose.php <extension>` whether that
  extension can play them.

## 1.9.2

- **Fixed: Do Not Disturb didn't stop calls after updating the module.** MikoPBX doesn't always
  regenerate the dialplan when a module is updated, so Asterisk kept running the old `[sipphone-push]`
  without the Do Not Disturb check. The module's cron job now checks every minute that Asterisk runs
  this version's dialplan (its first line carries a fingerprint, `dialplan 0cb95721`) and regenerates
  it if not, at most every 15 minutes.
- `diagnose.php` shows **Dialplan: current** or **OUTDATED**; `diagnose.php <extension> reload` also
  regenerates the dialplan.

## 1.9.1

- **Fixed: the app couldn't turn Do Not Disturb on** (the moon button didn't change). The app's API runs
  in MikoPBX's web PHP as the user `www`, which may not use `asterisk -rx`, so the change never reached
  Asterisk and the API answered "off". The API now talks to Asterisk through the Asterisk Manager on
  127.0.0.1 (MikoPBX's internal `phpagi` login); the cron job and the call script still use
  `asterisk -rx` as root. If Asterisk can't be reached, the app now gets an error instead of "off".
- The same fix makes the extension list's free status for sleeping iPhones (1.8.0) work from the API.
- `diagnose.php <extension>` shows whether the app's API reaches Asterisk.

## 1.9.0

- **Do Not Disturb.** SipPhone 0.0.6 has a moon button on the Keypad that turns Do Not Disturb on and off
  for the extension. While it's on, a call to the extension sends no push and is handled as if the
  extension were busy: MikoPBX applies its "on busy" call forwarding (for example to voicemail), or the
  caller hears busy, and queues pass it over. Desk phones' BLF and the app show it as busy ("Do not
  disturb" in the app). It's kept in Asterisk's database (`SipPhoneDND`), so it survives restarts and
  module updates. `diagnose.php <extension>` shows whether it's on.
- New API for the app: `GET` / `POST /pbxcore/api/sipphone/dnd`, with the extension's own SIP login. The
  extension list (`/extensions`) now says which extensions have Do Not Disturb on.

## 1.8.2

- **Free status survives a module update.** Updating the module could leave the iPhones shown as free
  without the module's note that it set this, so it stopped managing them: the app's Extensions tab could
  show them offline again once their registration ran out, and an unanswered push no longer showed them as
  unavailable. The module now takes such a state back within a minute, and turning the module off can no
  longer leave a state behind. `diagnose.php` shows "(set by this module: …)" again on the "shown as" line.

## 1.8.1

- **The 7-day registration from 1.6.0 now takes effect.** The module didn't recognise extensions with a
  number-only name (such as 201) as iPhone-app extensions when it wrote the PJSIP settings, so Asterisk
  kept its own limits: registrations capped at 2 hours and qualify every 60 seconds. It also reloaded PJSIP
  every hour trying to apply them. Within an hour of updating, `diagnose.php` shows
  `maximum_expiration=604800, qualify_frequency=0` for those extensions, and the hourly reloads stop.

## 1.8.0

- **iPhones show as free while the app sleeps, whatever the app version.** An extension whose SipPhone app
  can be woken by a push now shows as free in the app's Extensions tab, on desk phones' BLF and to queues,
  also once its registration has run out (App Store versions before 0.0.5 register for an hour). Before,
  it showed offline although a call would still ring it, and queues skipped it. A call still shows as
  ringing or on a call as usual.
- If an iPhone doesn't answer a push (switched off, no network), it shows as unavailable until it registers
  again.
- `diagnose.php` shows how each app extension is shown and why.

## 1.7.0

- **Call recordings in the app.** A new setting, **Let app users play recordings of their own calls** (off by
  default), lets the SipPhone app's new Recordings tab (SipPhone 0.0.5 and later) list and play the recordings of
  the calls an extension made or answered, signed in with its SIP password. Users never get other extensions'
  calls. WebM recordings are converted to MP3 for the iPhone.
- **New name:** the module shows as **Simple Sip Phone** in MikoPBX, like the app on the App Store. Its ID stays
  `ModuleSipPhonePush`, so an update keeps its settings and devices.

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
