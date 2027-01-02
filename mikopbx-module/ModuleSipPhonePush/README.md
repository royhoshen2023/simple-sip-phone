# Simple Sip Phone module for MikoPBX (ModuleSipPhonePush)

Wakes the **SipPhone** iOS app with an Apple VoIP push when its extension is called, so calls ring on the
lock screen and Home Screen even when the app is closed. Since 1.13.0 it wakes the SipPhone Android app
(being tested) the same way, through Firebase Cloud Messaging.

## How it works

1. The app registers with MikoPBX and puts its push token in the REGISTER Contact (RFC 8599:
   `pn-provider`, `pn-prid`, `pn-param`). Asterisk keeps that Contact.
2. Every minute the module remembers those tokens, so they survive after a suspended app's
   registration expires.
3. When an extension is dialed (`[internal-users]`, just before MikoPBX's busy check and Dial), the
   module sends a VoIP push to each of its devices with a token, plays ringing to the caller and waits
   until the phone registers again (at most the configured number of seconds, default 20).
4. MikoPBX then dials the extension as usual, now reaching the woken app. The app has already shown
   the iOS call screen when the push arrived and attaches the call to it.

**Push relay (v1.5.0):** Apple only accepts pushes for the App Store app when they're signed with the
app developer's key, so by default the module sends them through the **SipPhone push relay**
(`https://push.hkb57.link`, source in `push-relay/` of the app's repository), and no Apple key is
needed on the PBX. Before a push leaves the PBX, the caller's number and name are encrypted
(AES-256-GCM) with a key derived from the extension's SIP password, which only this PBX and the phone
know. The relay and Cloudflare in front of it see only the phone's push token, the call id and the
time, and the app ignores pushes that don't decrypt. If you build the app yourself with your own Apple
account, choose **This PBX, with my own Apple APNs key** instead, and the PBX sends straight to Apple
as before. Modules upgraded from 1.4 that already have a key stored keep using it.

**Push relay account (v1.14.0):** the relay serves PBXs that register with it. Under **Push relay
account** on the module's page, enter an email address you read and choose **Register this PBX**. The
relay answers with a key, which the module keeps (it never shows it again) and sends with every push,
and emails a link: open it and choose **Confirm** within 14 days. The section then shows the account's
plan and how many phones the relay woke for this PBX in the last 30 days; the free plan covers 5.
- Until the relay's cut-off date, pushes also work without registering. The page and the log say when
  that ends, and from then on an unregistered PBX's phones ring only while the app is open.
- With more phones than the plan, all keep ringing for 14 days, with a warning on the page; after that,
  the ones beyond the plan ring only while the app is open.
- **Resend the link**, **Change email**, **New key** (the old key stops working) and **Remove
  registration** are in the same section. **Use a key** takes a key the relay's operator gave you.
- The key belongs to the relay address it was made for: with another **Relay address**, register there.
- The relay learns the email address, the PBX's name (from **General settings**) and, to count the
  phones, a hash of each phone's push token. It still can't read who's calling.
- The section always shows, also with your own Apple key, because Android phones always use the relay.

**Plans and billing (v1.15.0):** when the relay sells plans, the section shows the account's
subscription and a **Plans and billing** button, which opens the relay's plans page for this PBX in a
new tab (its link works for a day). There you buy a larger plan, change it or its phone count, and open
Paddle's customer page for the card, invoices and cancelling. Paddle, the relay's reseller, takes the
payment; the apps never show prices. An account with a running subscription can't be removed until it's
cancelled.

**Android (v1.13.0):** the SipPhone Android app registers with `pn-provider=fcm`, its Firebase Cloud
Messaging token in `pn-prid` and the app's Firebase project id in `pn-param`. The module wakes it the
same way, with an FCM data message carrying the same encrypted box. These always go through the relay,
whatever **Send pushes via** says, because only the relay holds the app's Firebase key, and they need a
relay from January 2027 or later (which `push.hkb57.link` is). Do Not Disturb and removing a deleted
app's registration work for Android phones as for iPhones. Staying online works only while Android keeps
the app running in the background: once Android closes the app (swiped away from the recent apps, or
ended to free memory), its connection to the PBX closes and Asterisk drops a TCP registration with it.
MikoPBX's web interface then shows the extension offline until the app is opened or a call wakes it.
Calls still wake the phone, with the push token the module stored, and BLF, presence and queues still
show the extension as free (see **Free while a push can wake it** below).

**Staying online in the background (v1.3.0, 7 days since v1.6.0):** iOS suspends the app shortly after
it leaves the screen, so it can't answer Asterisk's qualify OPTIONS or renew its registration. MikoPBX
would mark the extension offline and drop its contact, and the registration would run out after an hour
or two (the app asked for an hour, and Asterisk allows at most 2 hours by default). For extensions that
registered from the app, the module turns qualify off (`qualify_frequency = 0`,
`remove_unavailable = no`) and accepts registrations of up to 7 days (`maximum_expiration = 604800`; SipPhone 0.0.5 and later
ask for that). So the extension stays online (BLF idle) while the app sleeps, every incoming call and
every app launch renews it, and calls still wake the phone with a push. If the iPhone is switched off,
the extension shows online until the registration runs out, and calls to it end in no-answer handling
instead of "unavailable". The module checks every minute that Asterisk uses these settings and reloads
PJSIP if not (at most once an hour).

**When the app is deleted (v1.12.0):** iOS gives an app no chance to unregister when it's deleted, but
Apple then refuses pushes to it (HTTP 410). At the next call to the extension, the module forgets that
iPhone's push tokens and removes its registration, so the extension shows as unregistered (offline) in
MikoPBX, on BLF and in the app's Extensions tab, and the call goes straight to the extension's other
phones or its "unavailable" handling. The extension itself and its settings stay as they are, as do its
other phones' registrations. Apple can accept the first push after the app is deleted, so it can take
two calls. Asterisk has no command to remove one registration, so the module marks that contact as
expired in Asterisk's database (`registrar/contact/<id>`): Asterisk stops calling it at once and removes
it within 30 seconds, as when a registration runs out. Installing the app again and signing in registers
as usual.

Extensions without the app are not affected: no token, no push, no wait. Extensions already on a
call or ringing are not pushed.

**Free while a push can wake it (v1.8.0):** MikoPBX shows an extension as offline once its registration
runs out, although a push would still wake its iPhone. For each extension with a known push token, the
module sets the extension's `Custom:<ext>` device state, which MikoPBX puts in every extension's hint, to
`NOT_INUSE`. Presence (the app's Extensions tab), desk phones' BLF and queues then treat the iPhone as
free, and queues ring it instead of skipping it. A call on it still shows as ringing or in use, and
MikoPBX's own busy check before dialing is unchanged. If the phone doesn't register after a push, it is
shown as unavailable until it registers again. A `Custom:<ext>` state set by another module is left
alone, and turning this module off resets the states it set. MikoPBX's web interface still shows the
registration itself.

## Extension list for the app

The module also adds `GET /pbxcore/api/sipphone/extensions`, which the app's **Extensions** tab uses to list all
extensions. It needs no API key. The caller signs in with HTTP Basic auth using its **own extension number and SIP
password**, and disabled extensions are refused. Failed sign-ins are logged like web-interface failures, so
fail2ban blocks brute-force attempts. Each entry returns `number`, `name`, `status` (Available, Unavailable or Disabled)
and `dnd` (Do Not Disturb on, v1.9.2).

## Call recordings for the app (v1.7.0)

With **Let app users play recordings of their own calls** turned on (module settings, **off by default**), the app's
**Recordings** tab lists and plays the recordings of the calls the signed-in extension made or answered.

**Which extensions** (v1.10.0) chooses who gets them: **All extensions** (the default), **Only the extensions chosen
below**, or **All extensions except the ones chosen below**. Pick the extensions in the searchable list under it. An
extension without access sees "Recordings are turned off" in the app. `diagnose.php <extension>` shows whether an
extension can play them.

- `GET /pbxcore/api/sipphone/recordings?offset=0&limit=50`: newest first, signed in like the extension list. Each
  entry has `id`, `time` (Unix time), `direction` (`in`/`out`), `number` and `name` of the other party, and
  `duration` (seconds talked). For an extension without access it answers `enabled: false`, no recordings, and
  `reason`: `off` (the setting is off) or `extension` (not chosen under **Which extensions**).
- `GET /pbxcore/api/sipphone/recordings/play?id=<id>`: the recording. MP3 as it is; WebM/Opus (MikoPBX 2025 and
  later) and WAV are converted to mono MP3 with MikoPBX's own conversion cache, because iOS can't play WebM.
  Recordings moved to S3 storage are fetched as the web interface does. Without access it answers 403.
- An extension only gets calls it took part in: the called party (`dst_num`) of the recorded leg, or the caller
  (`src_num`) from its own SIP channel, so an outside caller showing the extension's number doesn't count. Any
  other id answers 404.

Call recording must be on in MikoPBX (**General settings → Call recording**).

## Do Not Disturb (v1.9.2)

The moon button on the app's **Keypad** (SipPhone 0.0.6 and later) turns Do Not Disturb on or off for the signed-in
extension. While it's on:

- A call to the extension sends no push, so the iPhone stays quiet, and MikoPBX handles the call as if the extension
  were busy: it applies the extension's **"on busy" call forwarding** (for example to voicemail or a mobile), or the
  caller hears busy. A queue passes the extension over.
- Desk phones' BLF and the app show the extension as busy ("Do not disturb" in the app's Extensions tab).
- It also works for an extension whose app isn't registered, and it applies to all calls to the extension, not only
  to the iPhone (a desk phone on the same extension doesn't ring either).

The app uses `GET /pbxcore/api/sipphone/dnd` (answers `dnd: true/false`) and `POST` to the same path with
`{"on": true}` or `{"on": false}`, signed in like the extension list. The state is kept in Asterisk's database
(`SipPhoneDND/<extension>`), so it survives restarts and module updates; while the module is turned off it has no
effect. `diagnose.php <extension>` shows it. To turn it off from the PBX: `asterisk -rx 'database del SipPhoneDND 201'`.

## Setup links (v1.11.0)

Under **Set up a phone with a link** on the module's page, choose an extension, check **Address phones use for SIP**
(a host name or IPv4 address, with `:port` if it isn't 5060) and the transport, and click **Make link**. Send the
message by Messages, WhatsApp or email, or let the user scan the QR code with the iPhone's Camera. On an iPhone with
SipPhone 0.0.7 or later, the link opens the app with the account filled in, and one tap on **Set up** registers it.
Without the app, it opens a page on the website with the App Store badge.

```
https://www.simplesipphone.app/setup/#v=1&s=<server>&u=<extension>&p=<SIP password>&t=udp|tcp&n=<name>
```

- Every value is percent-encoded. The part after `#` never reaches a web server: iOS hands the whole link to the app
  (a universal link: the website's `.well-known/apple-app-site-association` names the app), and without the app the
  setup page shows the account but not the password.
- **The link holds the SIP password.** Anyone who has the message, a forward of it or a chat backup can register as
  that extension. Changing the extension's SIP password is what makes an old link stop working.
- The address starts as a guess from MikoPBX's network settings (the internet interface's external host name or IP
  with the external SIP port, else its own IP), then the last one used. An extension that MikoPBX limits to UDP or TCP
  gets a link with that transport; one set to TLS gets none, as the app doesn't do TLS.
- The links are made only on the module's page, signed in as an admin: there is no API for them. The QR code is
  drawn in the browser by [qrcode-generator](https://github.com/kazuhikoarase/qrcode-generator) (MIT,
  `public/assets/js/qrcode.js`, unchanged).

## Requirements

- MikoPBX 2024.1 or later, reachable by the phone (Wi-Fi or internet).
- With the relay (default): MikoPBX must reach `push.hkb57.link` on port 443 (outgoing).
- With your own key: MikoPBX must reach `api.push.apple.com` and `api.sandbox.push.apple.com` on port
  443, and you need the **APNs auth key** of the Apple Developer team that built your copy of the app:
  in **Certificates, Identifiers & Profiles → Keys**, add a key with **Apple Push Notifications service
  (APNs)** enabled and download the `.p8` file (you can download it only once).

## Install

1. Download `ModuleSipPhonePush-<version>.zip` from the
   [latest release](https://github.com/royhoshen2023/simple-sip-phone/releases/latest). What changed in
   each version is in [CHANGELOG.md](../CHANGELOG.md). To build the zip from source instead:
   ```bash
   ./mikopbx-module/build.sh
   ```
2. In MikoPBX open **Modules → Install from file** and upload the zip, then enable it. An update keeps
   the module's settings.
3. Open the module's page. **Send pushes via** is already **SipPhone push relay**. (Only with your own
   build of the app: choose your own key, enter your **Team ID** and the key's **Key ID**, and paste the
   contents of the `.p8` file, then Save.) Under **Push relay account**, enter your email address,
   choose **Register this PBX**, and confirm the address with the link the relay emails you.
4. Open the SipPhone app on the iPhone and register. Within a minute the device appears under
   **Devices with push enabled**.

## Troubleshooting

The diagnostics script runs on the PBX over SSH. It shows what the module sees and can send a test push.
MikoPBX accepts SSH only with a key: add your computer's public key (e.g. `~/.ssh/id_ed25519.pub`)
under **System → General settings → SSH → Authorized SSH Keys**, connect with `ssh root@<PBX address>`,
and choose the shell (Console) in MikoPBX's menu. The module's folder differs between installs, so this
finds the script first:

```
d=$(dirname "$(find /storage /offload -path '*ModuleSipPhonePush/bin/diagnose.php' 2>/dev/null | head -1)")
php -f $d/diagnose.php 201          # overview + extension 201's registrations
php -f $d/diagnose.php 201 push     # test push: the iPhone rings for ~25 s, with no call behind it
php -f $d/diagnose.php 201 reload   # regenerate pjsip.conf and show 201's qualify settings
```

**HTTP/2:** APNs only accepts HTTP/2. If PHP's libcurl can't do it (common on MikoPBX), the module
uses the bundled `bin/apns-send-amd64` / `apns-send-arm64` helper (Go, static; source in
`mikopbx-module/apns-helper`, rebuild with its `build.sh`).


MikoPBX's system log (**System → System logs**, file `messages`) has lines tagged `ModuleSipPhonePush`:
- `Push relay refused push … push relay unreachable` (or a curl error): the PBX can't reach the relay
  over HTTPS. `diagnose.php` shows **Relay reachable**.
- `Push relay refused push … TooManyRequests`: the relay's limit per phone or per PBX was hit.
- `Push relay refused push … KeyRequired`, `BadKey`, `EmailNotConfirmed`, `PlanLimit` or `Suspended`: the
  relay's account rules; the line ends with what to do, and **Push relay account** on the module's page
  shows the account. `Push relay: …` lines are the relay's notes about the account (at most every 6 hours).
  `diagnose.php` shows it as **Relay account**.
- `… has no SIP password to encrypt the push with`: the extension has no SIP password set.
- `APNs refused push … BadDeviceToken` (or `Push relay refused push … BadDeviceToken`): the build type
  and APNs environment don't match. Xcode builds use the sandbox; TestFlight and App Store builds use
  production. The app tells the module which.
- `APNs key error`: the Team ID, Key ID or `.p8` contents are wrong.
- `libcurl has no HTTP/2 support`: the PBX's curl can't talk to APNs.
- `Asterisk command failed: … Asterisk Manager …`: the app's API (Do Not Disturb, the extension list's
  free status) can't reach Asterisk's Manager on 127.0.0.1 with MikoPBX's internal login. `diagnose.php
  <extension>` shows **app API** under Do Not Disturb.
- `Asterisk runs an older dialplan than this module version, regenerating the dialplan`: MikoPBX didn't
  regenerate the dialplan after a module update; the module did it (at most every 15 minutes).
  `diagnose.php` shows **Dialplan**.

**The app says "Failed: Forbidden"** (SIP 403, answered before any password challenge). Asterisk refuses
the address the phone's REGISTER comes from, so a new password won't help:
- **Find the address and the ACL** in Asterisk's log (**System → System logs**, file `asterisk/messages`,
  or `grep -h "pass ACL" /storage/usbdisk1/mikopbx/log/asterisk/messages | tail -5`). On mobile data the
  address is the carrier's public address, not the `10.x` one the app's own log shows.
- **ACL `acl_fail2ban`:** MikoPBX's intrusion protection banned the address. Unban it under **Network and
  Firewall → Intrusion protection** (or `fail2ban-client unban <address>`). Failed SIP sign-ins cause bans,
  and so do failed sign-ins to the app's API (a wrong SIP password in the app). While an address is banned,
  each refused attempt counts as another failure, so a phone that keeps retrying can stay banned. From
  version 0.0.8 the app stops trying after a rejected password, until the user taps Save & register.
  `grep -h "<address>" /storage/usbdisk1/mikopbx/log/asterisk/security_log | head` shows what started it.
- **Any other ACL:** the extension's network filter, or a **Network firewall** rule (in Docker, MikoPBX
  applies these as Asterisk ACLs too), doesn't allow that network.
- **Prevent it:** add the office network (e.g. `192.168.4.0/24`) to Intrusion protection's whitelist. Don't
  whitelist mobile carriers' addresses: they change, and many other customers share them.
