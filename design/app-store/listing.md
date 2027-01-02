# App Store listing

## Name (30 max)
Simple Sip Phone

## Subtitle (30 max)
PBX extension on your iPhone

## Category
Primary: Business

## Support URL
https://www.simplesipphone.app/support/

## Privacy Policy URL
https://www.simplesipphone.app/privacy/

## App Privacy (the "nutrition label")
Answer **"No, we do not collect data from this app."** The app only talks to the user's own PBX and
to Apple's push service. The push relay (which the PBX, not the app, sends to) gets the caller details
encrypted and can't read them (see PRIVACY.md).

**Once PBXs register with the relay (module 1.14, relay accounts):** the relay keeps a SHA-256 hash of
each phone's push token for up to 90 days after its last push, to count a PBX's phones toward its plan.
The token reaches the relay from the PBX, not from the app, and the hash is tied to the PBX's account,
not to the app's user. My reading is that "No" still holds, but a cautious answer is **Identifiers →
Device ID**, used for **App Functionality**, **not linked** to the user, **not used for tracking**.
Check Apple's definitions in App Store Connect and choose before relay accounts go live.

## Marketing URL (optional)
https://www.simplesipphone.app/

## Promotional text (170 max)
Your office extension in your pocket. Answer PBX calls from the Lock Screen or in CarPlay, see who's free, and never miss a call, even when the app is closed.

## Description (4000 max)
Simple Sip Phone turns your iPhone into a desk phone for your office PBX. Sign in with your extension and SIP password, and calls to your extension ring on your iPhone just like regular phone calls.

RINGS LIKE A REAL PHONE
• Incoming calls use the iPhone's own call screen: answer from the Lock Screen, with AirPods or other Bluetooth headsets, or in CarPlay
• Calls appear in the Phone app's Recents
• With the free Simple Sip Phone module for MikoPBX installed on your PBX, your iPhone rings even when the app is closed, and your extension shows as available while the app sleeps

IN THE CAR AND HANDS-FREE
• In CarPlay, SipPhone shows your recent calls and every extension with its live status. Tap one to call
• Calls run on your car's own call screen, incoming and outgoing
• Tap a call in the Phone app's Recents to call back through SipPhone

SEE WHO'S AVAILABLE
• The Extensions tab lists every extension on your PBX automatically
• Live status for each one: free, ringing, on a call, on hold, do not disturb or offline
• Search by number or name, and tap to call

A FAMILIAR KEYPAD
• Dial extensions, outside numbers, SIP addresses or IP phones directly
• Type an extension's number to see its name and live status before you call
• Send tones during a call, for example to open a door station or use voice menus
• Mute, speaker and hold controls. Hold also works from the Lock Screen and in CarPlay, and lets you answer a regular phone call without losing the SipPhone call
• Do Not Disturb: tap the moon at the top of the keypad, and calls go to your voicemail or call forwarding instead, until you turn it off (needs the free Simple Sip Phone module 1.9.2 or later)

LISTEN TO YOUR CALLS
• The Recordings tab plays your PBX's recordings of the calls you made or answered
• Tap a call to listen, and drag to skip ahead
• You only ever see your own calls, and your PBX administrator decides whether recordings are available

NEVER MISS A CALL
• Recents shows every call with its direction, length and outcome
• Missed calls show a notification and a badge on the app icon, with a Call back button
• Filter to missed calls, tap to call back, swipe to delete

SIMPLE SETUP
• Enter your extension, password and PBX address, and you're registered
• UDP and TCP transports
• Built for MikoPBX, and works with other standard SIP PBXs for calling

PRIVATE BY DESIGN
• The app only talks to your own PBX
• No account, no ads, no tracking
• Your password is stored in the iPhone's Keychain

Requirements: a SIP extension on a PBX you can reach from your iPhone (on your network, or from the internet if your PBX allows it). The extension list, call recordings and ringing while the app is closed need the free Simple Sip Phone module on MikoPBX.

Setup guide, the MikoPBX module and help: www.simplesipphone.app

OPEN SOURCE
Simple Sip Phone is free software under the GNU GPL v3. The full source code, the MikoPBX module and build instructions are at github.com/royhoshen2023/simple-sip-phone

## Keywords (100 max, comma-separated, no spaces needed)
sip,voip,pbx,softphone,extension,office phone,desk phone,business calls,intercom,blf,sip phone

## What's New

**0.0.6** (build 55):
```
Do Not Disturb, and hold your calls.

• Do Not Disturb: tap the moon at the top of the Keypad, and calls to your extension go to your voicemail or call forwarding instead of ringing, until you tap it again. Colleagues see you as "Do not disturb". Needs the free Simple Sip Phone module 1.9.2 or later on your MikoPBX.
• Hold: a new Hold button on the call screen, also on the Lock Screen and in CarPlay. You can now answer a regular phone call during a SipPhone call and keep the SipPhone call on hold.
• The TLS transport option is gone, as it didn't work reliably. Accounts that used it now use UDP.
```

**0.0.5** (build 52):
```
Listen back to your calls, and stay reachable while the app is closed.

• Recordings: a new tab plays your PBX's recordings of the calls you made or answered. Tap one to listen and drag to skip ahead. You only ever see your own calls. Needs the free Simple Sip Phone module 1.7 or later on your MikoPBX, with recordings turned on by your administrator.
• Available while the app is closed: your extension now stays online on the PBX and on colleagues' phones for up to 7 days without opening the app (module 1.6 or later). Opening the app or getting a call renews it.
```

**0.0.4** (build 50):
```
See who you're calling before you dial.

• Names on the keypad: type an extension's number and its name and live status appear under it, such as "Reception · Free", so you know who you're calling and whether they can answer.
• New launch screen: SipPhone opens with its icon instead of a blank screen.
• Fixed a rare case where a call answered the moment the phone woke up could connect after its call screen had already closed.
```

**0.0.3** (build 46):
```
Your iPhone now rings even when the app is closed, on any MikoPBX, with no Apple developer account needed.

• Free push relay: install the free SipPhone module (version 1.5 or later) on your MikoPBX, and incoming calls wake the app and ring on the Lock Screen, in CarPlay and on your headphones.
• Private by design: your PBX encrypts the caller's name and number, and only your iPhone can read them.
• Calls that don't come from your own PBX are ignored, so nobody else can make your phone ring.
```

**0.0.2:** first version, so App Store Connect had no What's New field.

## App Review Information

**Sign-in required:** Yes

- **User name:** `[TEST EXTENSION, e.g. 290]`
- **Password:** `[SIP PASSWORD OF THAT EXTENSION]`

**Notes** (paste into the Notes box; replace everything in [brackets]):

```
Simple Sip Phone is a SIP softphone for a company's own phone system (PBX). It has no account with us: users sign in with the extension and SIP password their PBX administrator gives them. We have set up a test PBX reachable from the internet for review.

HOW TO SIGN IN
1. Open the app and allow Microphone and Notifications when asked.
2. Go to the Account tab and enter:
   - Username / extension: [290]
   - Password: [SIP PASSWORD]
   - Server: [pbx.example.com or public IP]
   - Transport: UDP
3. Tap "Save & register". The status changes to "Registered".

THINGS TO TRY
- Extensions tab: lists every extension on the test PBX with live status (free, ringing, on a call, offline).
- Outgoing call: on the Keypad, dial [ECHO EXTENSION] (echo test: you hear your own voice) or [IVR EXTENSION] (a voice menu; press digits to test in-call tones). Hang up with the red button.
- Incoming call: please contact us at [PHONE/EMAIL] during review and we will call your test extension so you can see it ring on the iOS call screen (also with the app closed or the iPhone locked).
- Recents tab: shows the calls you made and received. If you leave our call unanswered, you also see a missed-call notification and a badge on the app icon.
- Do Not Disturb: tap the moon button at the top of the Keypad. The status turns purple and reads "Do Not Disturb", and the test PBX sends calls to the test extension straight to voicemail instead of ringing the iPhone. Tap the moon again to turn it off.
- Hold: during a call, tap Hold on the call screen (or on the iOS call screen). The other side hears the PBX's music on hold; tap Hold again to resume.
- Recordings tab: lists the PBX's recordings of the calls the test extension made or answered (we made a few test calls before submitting). Tap one to play it; drag the slider to skip. Recordings come only from the user's own PBX, and only for the signed-in extension's own calls.

CARPLAY
The app's name on the Home Screen and in CarPlay is "SipPhone".
- CarPlay: Simple Sip Phone is a CarPlay communication app (CarPlay entitlement granted for com.royhoshen2023.sipphone). After signing in on the iPhone, connect to CarPlay (a car, or Xcode's CarPlay Simulator with the iPhone on USB) and open SipPhone. It has two tabs: Recents and Extensions (with live status). Tap a row to call; the call runs on CarPlay's standard call screen through CallKit. Incoming calls also ring there.
- Phone app: tapping a SipPhone call in the Phone app's Recents calls back through the app.

ABOUT THE PERMISSIONS AND BACKGROUND MODES
- Microphone: used only during calls.
- Siri: the app supports Siri call requests (INStartCallIntent), as CarPlay requires of VoIP calling apps, so it asks for Siri access once.
- Voice over IP background mode and PushKit: the PBX sends a VoIP push when someone calls, and every push is reported to CallKit as an incoming call immediately, as Apple requires.
- Audio background mode: keeps call audio running when the screen locks during a call.
- Camera usage text: required by Apple's checks because the bundled calling library (linphone-sdk) contains video code. The app only makes audio calls and never requests the camera.
- Local network: to reach a PBX or IP phones on the user's own network.

The app collects no data; it only connects to the PBX the user enters and to Apple's push service. Source code (GPLv3): https://github.com/royhoshen2023/simple-sip-phone

Contact for review questions: [YOUR NAME], [EMAIL], [PHONE]
```

### Preparing the test PBX (before submitting)

1. **Reachable from the internet.** App Review is in the US, so the PBX's SIP port (UDP 5060) and
   RTP audio ports must be forwarded to it, and MikoPBX's external address must be your **real
   public IP or a DNS-only hostname** (not a Cloudflare-proxied one, or hang-ups fail). Allow
   the reviewer's traffic in MikoPBX's firewall (SIP and WEB).
2. **A locked-down test extension.** Create a new extension for review with a long random
   password, and give it **no access to outside lines** (MikoPBX → outgoing routes / call
   restrictions), so the account can't be used for toll fraud. Disable or delete it after review.
3. **Something to call:**
   - An **echo test or voice menu (IVR)** extension the reviewer can dial.
   - No callback number: the notes ask the reviewer to contact you, so **be ready to call the test
     extension** while the app is "In Review" (watch App Store Connect and the contact email/phone).
4. **Push module installed** (Simple Sip Phone module 1.7.0 or later, through the push relay or with
   your APNs key), so ringing with the app closed works for the reviewer.
5. **Recordings for the test extension.** On the module's page, keep **Let app users play recordings
   of their own calls** on, with call recording on in MikoPBX. If **Which extensions** isn't **All
   extensions**, make sure the test extension is allowed (`diagnose.php <extension>` tells). Make two or three short calls
   to and from the test extension, so the reviewer's Recordings tab isn't empty, and check
   in the app that they play.
6. Test all of it yourself from **mobile data** (not your Wi-Fi) before submitting.

