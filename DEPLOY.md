# Deploying SipPhone

There are three ways to get the app onto iPhones. Pick the first one that fits.

| Way | Who can install | Apple review | How long it lasts |
|---|---|---|---|
| 1. Run from Xcode | Your own devices, plugged in | No | 1 year (paid account) |
| 2. TestFlight, internal testers | Up to 100 people in your App Store Connect team | No | 90 days per build |
| 2b. TestFlight, external testers | Up to 10,000 people with a link | Light "beta review" | 90 days per build |
| 3. App Store | Everyone | Full App Review | Permanent |

For a phone app that talks to your own MikoPBX, **TestFlight** is usually the right choice.

## Before the first upload (once)

1. **Bump the version** in `project.yml`:
   - `MARKETING_VERSION`: the version people see (1.0, 1.1, …).
   - `CURRENT_PROJECT_VERSION`: must go up for **every** upload (1, 2, 3, …).

   Then run `./xcodegen/bin/xcodegen generate`.
2. **Create the app record.** In [App Store Connect](https://appstoreconnect.apple.com) → **Apps** → **+** → **New App**:
   - Platform: iOS.
   - Name: anything not taken (for example "SipPhone for MikoPBX").
   - Bundle ID: `com.royhoshen2023.sipphone` (pick it from the list).
   - SKU: any text, for example `sipphone`.
3. **Push (VoIP calls while the app is closed).** Release builds get **production** push tokens. The app announces `pn-provider=apns` and the MikoPBX module sends to production automatically (through the relay, or to `api.push.apple.com` with its own key). The same `.p8` key works for development and production, so nothing changes on the PBX.
   - **Push relay:** App Store users' PBXs send pushes through the relay you run (`push-relay/`, at `https://push.hkb57.link`), which holds the `.p8`. Keep it running: if it's down, their phones only ring while the app is open. Setup and updates: [push-relay/README.md](push-relay/README.md).

## Reminders for upcoming versions

Check this list when preparing each new version; remove an item once it's done.

- 0.0.8: put the Focus fix in What's New, e.g. "A call that a Focus such as Driving doesn't let ring now
  goes to your voicemail or call forwarding, and shows as a missed call, instead of a banner in CarPlay
  that couldn't answer it."
  Also: "When the PBX refuses your network (Failed: Forbidden), the Account tab now says why and what
  your administrator can do. After a wrong password, the app stops trying until you tap Save & register,
  so repeated failed sign-ins can't get your iPhone blocked by the PBX. The app now names itself to the
  PBX (SipPhone and its version)."
- 0.0.8: the repository is now `simple-sip-phone`. In the version's Description, change the source-code
  link at the end to `github.com/royhoshen2023/simple-sip-phone`, and in App Review Information the
  source link likewise (both texts are in `design/app-store/listing.md`).
- 0.0.9 (the version after 0.0.8's build 58): put in What's New, e.g. "Declining a call now tells the caller
  you're busy, and the PBX applies your busy forwarding, instead of showing them Forbidden." (The app declines
  with 486 Busy Here instead of 603, which Asterisk passes on to the caller as 403 Forbidden.)

## Upload a build (every release)

1. In Xcode, choose **Any iOS Device (arm64)** as the run destination (top bar), not a simulator or your phone.
2. **Product → Archive**. When it finishes, the Organizer window opens.
3. Select the archive → **Distribute App** → **App Store Connect** → **Upload**. Keep the defaults (automatic signing).
4. Wait 5–30 minutes for "Processing" to finish in App Store Connect → your app → **TestFlight**.
5. **Export compliance (encryption):** besides iOS's own HTTPS, the app contains linphone's own implementations of published, standard encryption (TLS for SIP, SRTP/ZRTP for media). In App Store Connect that's **"Standard encryption algorithms instead of, or in addition to, using or accessing the encryption within Apple's operating system"**, and **"available in France?" → No**. With France excluded, Apple asks for no documentation, so `project.yml` sets `ITSAppUsesNonExemptEncryption: false` and builds from 45 on skip the question. Builds uploaded before that need the answers once, by hand.
   - **France:** the only document Apple would ask for is the French encryption declaration, filed with ANSSI (France's cybersecurity agency), and it's needed only to sell in France. Keep France unticked in Availability unless that's done. Then upload ANSSI's acknowledgment as App Encryption Documentation, and put the code Apple returns in `ITSEncryptionExportComplianceCode`.
   - **US:** Apple notes that apps in this situation may have to file a year-end self-classification report with the US Bureau of Industry and Security (BIS). Check BIS's "Annual Self Classification Report" page.

### TestFlight, internal testers (no review)

1. App Store Connect → **Users and Access** → add each person (role: Developer, Marketing or similar).
2. Your app → **TestFlight** → **Internal Testing** → **+** → create a group, add those people, add the build.
3. They install **TestFlight** from the App Store, accept the email invite, and tap **Install**.

### TestFlight, external testers (link)

1. Your app → **TestFlight** → **External Testing** → **+** → create a group and add the build.
2. Fill in **Test Information**: a contact email, and **sign-in details for the reviewer**. Give them a SIP extension on a PBX they can reach from the internet, or explain that the app needs the tester's own MikoPBX.
3. After the beta review (usually under a day), enable the **public link** and share it.

## App Store (public)

Extra things App Review checks for this app:

- **A working test account.** In **App Review Information**, give a SIP server, extension and password reachable from the internet. Without one, the app is usually rejected because the reviewer can't make a call.
- **CarPlay.** Reviewers try it; the review notes in `design/app-store/listing.md` explain how. It needs the
  CarPlay communication entitlement on the App ID, which Apple granted and `project.yml` signs every build with.
  CarPlay's rules require VoIP calling apps to support Siri call requests (`INStartCallIntent`), so the app keeps
  that support, but the listing doesn't advertise Siri: it doesn't work in every Siri language and region.
- **VoIP push rules.** Every VoIP push must show a call. The app and module already do this; don't reuse VoIP pushes for anything else.
- **Licence.** The app is GPLv3 (see `LICENSE`) because linphone-sdk is. Keep this repository public so every user can get the source, and link it as the app's **Support URL** or in the description. The FSF considers Apple's App Store terms to conflict with the GPL; only linphone's copyright holder (Belledonne Communications) can object, so ask them for a written OK before a public release, or buy their commercial licence instead.
- **Availability:** untick **China mainland** (Apple doesn't allow CallKit apps there) and **France** (needs the encryption declaration above).
- **Store listing:** screenshots (6.9" and 6.5" iPhone), a description, a support URL, a privacy policy URL, and the privacy "nutrition label". The app collects no data; it only talks to the user's own PBX.

Then: your app → **App Store** tab → fill in the version page → choose the build → **Add for Review** → **Submit**.

## Releasing the MikoPBX module

App Store users download ModuleSipPhonePush from the repository's Releases page, which
`.github/workflows/module-release.yml` fills in when a `module-v*` tag is pushed. For a new version:

1. Raise `version` in `mikopbx-module/ModuleSipPhonePush/module.json`.
2. Add a `## X.Y.Z` section at the top of `mikopbx-module/CHANGELOG.md`. It becomes the release notes.
3. Commit to `main`, then tag that commit and push the tag:
   ```bash
   git tag module-vX.Y.Z && git push origin module-vX.Y.Z
   ```

The workflow refuses a tag whose version differs from `module.json` or has no changelog section. It
checks the PHP files, builds the zip with `build.sh` and publishes the release with the zip attached.
It starts when the tag is created, so tagging a `[ci skip]` commit works too.

**1.13.0 (Android) needs the relay first.** Its Android pushes carry fields an older relay refuses, so
update the relay on the NAS (with `FCM_SERVICE_ACCOUNT` in its `.env`, see
[push-relay/README.md](push-relay/README.md)) before tagging `module-v1.13.0`. iPhone pushes are the
same as before and work with either relay.

**1.14.0 (relay accounts): done 2 January 2027.** The relay with accounts runs on the NAS, with
`KEYLESS_UNTIL` unset, so PBXs without a key still work. `module-v1.14.0` is released, and your PBX is
registered, confirmed and on the `unlimited` plan. Admin commands run as root, in the container named
after the Container Manager project (see "Admin commands" in [push-relay/README.md](push-relay/README.md)).
Left: set `KEYLESS_UNTIL` only once you've announced the date.

**1.15.0 (plans and billing) needs the relay's billing first.** The module shows **Plans and billing**
only when the relay answers with a subscription status, which it does once `BILLING=paddle` is set (see
"Billing" in [push-relay/README.md](push-relay/README.md)). With billing off, 1.15.0 looks like 1.14.0,
so it can be released before or after. Before charging anyone:

1. Paddle: a sandbox account, then the live account approved for a seller in Israel with payouts to
   your bank. Live approval asks for the website's pricing, terms and refund pages (`pricing/`,
   `terms/`): review the terms draft first, and set `billing_email` in `website/build.py`.
2. In the sandbox: the products and prices from `website/pages/pricing.html`, the default payment link
   `https://www.simplesipphone.app/pay/`, the notification destination, and `paddle_client_token`
   (`test_…`) in `website/build.py`. Buy with the test card, change the plan, cancel in the portal, and
   check `relay admin billing <id>` after each step.
3. Belledonne's written OK for the app's linphone-sdk licence (above), before the relay earns money.
4. Live: the same in the live account, the relay's `.env` with the live key, secret and price IDs, and
   the live `paddle_client_token` (`live_…`). Then tell registered PBXs (`relay admin list`) about the
   plans, and only later set `KEYLESS_UNTIL`.

If a tag was pushed but no release appeared (Actions shows no "Module release" run for it), delete
the tag and push it again on the latest `main`:
```bash
git push origin :refs/tags/module-vX.Y.Z
```
```bash
git tag -f module-vX.Y.Z && git push origin module-vX.Y.Z
```

## The website

The site in `website/` is published on GitHub Pages by the **Website** workflow
(`.github/workflows/website.yml`). It runs on each push to `main` that changes the site, `PRIVACY.md`,
the module's `CHANGELOG.md` or the What's New texts in `design/app-store/listing.md`, so a new
version's notes appear on the site once they're committed. It builds the pages, checks every link,
and fails without publishing if one is broken. Run it by hand from **Actions → Website → Run workflow**.

The site's address is **https://www.simplesipphone.app**: the custom domain under **Settings → Pages**,
with **Enforce HTTPS** on. In the domain's DNS, `www` is a CNAME to `royhoshen2023.github.io`, and the
bare `simplesipphone.app` has GitHub Pages' A records (`185.199.108.153` to `185.199.111.153`), so it
forwards to `www`. GitHub also sends the old address, `royhoshen2023.github.io/simple-sip-phone`, there. Once, before the first run: **Settings → Pages →
Build and deployment → Source: GitHub Actions**. After changing the domain, run the workflow again,
so the site's links and sitemap use the new address.

The App Store listing points to the site: **Support URL** https://www.simplesipphone.app/support/,
**Marketing URL** https://www.simplesipphone.app/, and **Privacy Policy URL**
https://www.simplesipphone.app/privacy/. Keep those pages at those addresses.

Every "Get the app" button opens the App Store page set in `app_store_url` at the top of
`website/build.py`: https://apps.apple.com/app/simple-sip-phone/id6849597540 (with no country in it, so
each visitor gets their own store).

## Private distribution to a company

If the app is only for one organisation's staff, an **Unlisted App** (request it from Apple after a normal review) or **Custom App** via Apple Business Manager keeps it out of search. Both still go through App Review.

## The repository's name

The repository was renamed from `sip-client-ios` to `simple-sip-phone` on 31 December 2026. GitHub forwards
the old web, clone and release addresses to the new one, so older links in App Store texts, PBX notes or
clones keep working. **Never create a repository named `sip-client-ios`**: GitHub would stop forwarding.
A clone made before the rename: `git remote set-url origin https://github.com/royhoshen2023/simple-sip-phone.git`.
A new cloud session needs `simple-sip-phone` selected under the environment's Repositories.

## Automating it (optional)

Xcode Cloud can archive and upload to TestFlight on every push to `main`: `ci_scripts/ci_post_clone.sh` already generates the project. In the workflow, set the environment variable `DEVELOPMENT_TEAM` to your Team ID and add a **TestFlight Internal Testing** post-action.

Set the workflow's **Start Conditions → Branch Changes → Files and Folders** to `SipPhone`,
`project.yml`, `Config` and `ci_scripts`, so commits that only change the website, the module or the
docs don't build the app. Don't use `[ci skip]` for those instead: GitHub Actions also skips such
commits, so the website wouldn't update.
