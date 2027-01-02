# SipPhone push relay

A small server that sends SipPhone's incoming-call pushes for any MikoPBX running the
ModuleSipPhonePush module: Apple VoIP pushes to iPhones, and Firebase Cloud Messaging (FCM) data
messages to Android phones. It holds the app's APNs auth key (`.p8`) and its Firebase service
account key, so PBX owners need neither: the module posts each push here and the relay passes it on
to Apple or Google.

- **Private by design.** The PBX encrypts the caller's number and name for the phone, with a key
  derived from the extension's SIP password (which only the PBX and the phone know). The relay,
  and Cloudflare in front of it, only see the device token, the call id and the time. The relay
  refuses requests that carry caller details in clear text, and the app ignores pushes it can't
  decrypt, so the relay can't be used to make a phone ring with a fake call.
- **Accounts.** Each PBX registers from the module's page (module 1.14.0 and later) with an email
  address, and gets a key that it sends with every push. Each account has a plan: how many phones
  the relay wakes for it (the free plan: 5). Pushes without a key keep working until the day set in
  `KEYLESS_UNTIL`. See [Accounts](#accounts).
- **Limited to SipPhone.** It only sends pushes for SipPhone (the iPhone app's topic
  `com.royhoshen2023.sipphone.voip`, the Android app's Firebase project), and limits each device
  token (burst 10, then 20 a minute) and each PBX (burst 100, then 300 a minute).
- **Keeps little.** One SQLite file: each account's email, PBX name, plan and key (as a SHA-256
  hash), and its phones as hashes of their push tokens, to count them. No caller details, ever. It
  logs one line per push: the service (`apns`, `apns.dev` or `fcm`), the first 8 characters of the
  device token, the account's number, call or cancel, the answer and the time it took.
- **Small.** One static Go binary on an empty image (about 6 MB), running as an unprivileged user on
  a read-only filesystem, with one writable volume for the database. Its one dependency is
  [modernc.org/sqlite](https://gitlab.com/cznic/sqlite), SQLite in pure Go. Any machine with Docker
  will do, including a home server: the Cloudflare Tunnel connects out, so no ports are opened.

## Set up

You need Docker (with Compose), a Cloudflare account and a domain whose DNS is on Cloudflare.
On a Synology NAS, follow [Synology NAS](#synology-nas-container-manager) below instead of steps 2, 4 and 5.

1. **APNs key.** Use the key you already have, or make one: [Apple Developer → Keys](https://developer.apple.com/account/resources/authkeys/list)
   → **+** → tick **Apple Push Notifications service (APNs)** → Configure → **Sandbox & Production**
   → Save → Download (Apple lets you download it once). Note its **Key ID**.
   **Firebase key (for Android phones; optional).** In the [Firebase console](https://console.firebase.google.com/),
   open the app's project → ⚙ **Project settings → Service accounts** → **Generate new private key**
   → Generate key. It downloads a `.json` file: keep it private, like the `.p8`. Without it the relay
   still serves iPhones and answers Android pushes with `503 FCMNotConfigured`.
2. **Get this folder.**
   ```bash
   git clone https://github.com/royhoshen2023/simple-sip-phone.git && cd simple-sip-phone/push-relay
   ```
3. **Cloudflare Tunnel.** In the Cloudflare dashboard: **Zero Trust → Networks → Tunnels → Create a
   tunnel → Cloudflared**, name it (e.g. `sipphone-push`), and copy the token from the install
   command it shows (the long string after `--token`). You don't need to install anything it lists.
   Then, under the tunnel's **Public Hostname** (or **Published application routes**), add:
   - Subdomain `push`, your domain, so the address is `push.<your domain>`
   - Service type **HTTP**, URL **`relay:8080`**
4. **Settings.**
   ```bash
   cp .env.example .env
   ```
   Edit `.env` (git ignores it) and fill in three values, and a fourth for Android:
   - `APNS_KEY_ID`: from step 1.
   - `APNS_KEY`: the key itself, on one line. This prints it that way:
     ```bash
     grep -v -- ----- ~/Downloads/AuthKey_XXXXXXXXXX.p8 | tr -d '\n'; echo
     ```
   - `TUNNEL_TOKEN`: from step 3.
   - `FCM_SERVICE_ACCOUNT`: the Firebase key file, as one line of base64. This prints it that way:
     ```bash
     base64 -i ~/Downloads/sipphone-xxxxx-firebase-adminsdk-xxxxx.json | tr -d '\n'; echo
     ```
   - For account emails: `PUBLIC_URL` (`https://push.<your domain>`), and `SMTP_HOST`,
     `SMTP_PORT`, `SMTP_USER`, `SMTP_PASSWORD` and `MAIL_FROM` from your email service. See
     [Email](#email).

   `APNS_TEAM_ID` is already SipPhone's.
5. **Start.**
   ```bash
   docker compose up -d --build
   ```
6. **Check.** From any machine:
   ```bash
   curl https://push.<your domain>/healthz
   ```
   It answers `ok`. `docker compose logs -f relay` shows each push as it goes out.

SipPhone's relay is `https://push.hkb57.link`, the module's default (1.5.0 and later). A relay at
another address goes in the module's **Relay address** field.

**Cloudflare security settings:** PBXs are scripts, not browsers, so they can't pass a challenge.
Leave **Bot Fight Mode** off for this domain (Security → Bots), or add a WAF custom rule that skips
it for the relay's hostname. Otherwise pushes fail with HTTP 403 in the PBX's log. Paddle's
notifications (see [Billing](#billing)) need the same.

### Synology NAS (Container Manager)

1. **Files.** On your computer, download this repository (GitHub → **Code → Download ZIP**) and unzip
   it. In File Station, make a folder such as `docker/SipPush` and upload into it everything in
   `push-relay/`: `Dockerfile`, `go.mod`, `go.sum`, all the `.go` files (the image build runs the
   tests) and `docker-compose.yml` (you may name it `compose.yaml`).
2. **Values.** On your computer, make a plain text file `env.txt` with three lines, and a fourth for
   Android phones (step 4 above says where each comes from):
   ```
   APNS_KEY_ID=ABC123DEFG
   APNS_KEY=MIGTAgEAMBMGByqGSM49AgEGCCqGSM49AwEHBHkwdwIBAQQg...
   TUNNEL_TOKEN=eyJhIjoi...
   FCM_SERVICE_ACCOUNT=ewogICJ0eXBlIjogInNlcnZpY2VfYWNjb3VudCIs...
   PUBLIC_URL=https://push.example.com
   SMTP_HOST=smtp.example.com
   SMTP_USER=...
   SMTP_PASSWORD=...
   MAIL_FROM=SipPhone push relay <relay@example.com>
   ```
   The last five are for account emails ([Email](#email)); without them, confirm accounts by hand.
   For `APNS_KEY`, open the `.p8` file in a text editor and join the lines between `BEGIN` and `END`
   into one, without spaces. Upload `env.txt` to the folder, then rename it to `.env` in File Station
   (right-click → Rename). Your Mac's Finder hides names that start with a dot, which is why it's
   renamed on the NAS. Instead of `.env` you can also put the values straight into the compose file,
   in place of `${APNS_KEY_ID:-}` and the others.
3. **Start.** Container Manager → **Project → Create**. Name it `sippush`, set the path to the folder,
   and choose to use the existing compose file. Skip the web portal and finish. The first build takes a
   minute or two, then both containers run.
4. **Check.** Container Manager → **Container → sippush-relay-1 → Log** shows
   `SipPhone push relay on :8080…` when it's running, ending with `Firebase project <id>` when the
   Firebase key was read (or `Android off`), or names the missing value. The next line starts
   `accounts in /data`, names the plans and says whether email is on. Then run
   `curl https://push.<your domain>/healthz` from any computer.

After changing a value, build the project again (in the project's **Action** menu) so the containers
are recreated with it. A plain restart keeps the old values.

## Update

```bash
git pull && docker compose up -d --build
```

On a Synology, upload the new files and build the project again.

**From a relay without accounts** (before January 2027): the update adds the `relay-data` volume and
`go.sum`, so upload `go.sum` and the new `docker-compose.yml` too. Nothing changes for PBXs until you
set `KEYLESS_UNTIL`: pushes without a key are accepted as before.

## Accounts

1. **Register.** On the module's page, the PBX's admin enters an email address and chooses
   **Register this PBX**. The relay makes an account on the first plan in `PLANS`, answers with its
   key (once: only its hash is kept), and emails a link that confirms the address. The key works at
   once. An account not confirmed within 14 days is refused (`403 EmailNotConfirmed`) until it is.
2. **Pushes.** The module sends the key as `Authorization: Bearer ssr_…`. The relay notes each phone
   the account pushes to. A phone counts toward the plan while it got a push in the last 30 days, and
   stops counting at once when Apple or Google says its token is gone.
3. **More phones than the plan.** They all keep ringing for 14 days, with a notice on the module's
   page and in the PBX's log, and one email. After that, the phones beyond the plan (the ones seen
   last) get `402 PlanLimit`. The plan's first phones never stop ringing for this.
4. **Pushes without a key** (modules before 1.14, or PBXs not registered) are accepted. Once
   `KEYLESS_UNTIL` is set, each answer carries a `Relay-Notice` header with the date, which module
   1.14 shows; from that day they're refused with `401 KeyRequired`.

Notices for the module (unconfirmed, over the plan, suspended, the keyless date) come in the
`Relay-Notice` header of each push's answer, and in `GET /v1/account`.

### Admin commands

Run them in the relay's container, while it runs:

```bash
docker exec sippush-relay-1 /relay admin list
```

The container is named after the Container Manager project: `sippush-relay-1` for a project named
`sippush`, `sippushrelay-relay-1` for one named `sippushrelay`. Container Manager's **Container** list
shows it, as does `sudo docker ps --format '{{.Names}}'`. Use your name in the commands below. With the
wrong name, docker answers `No such container` and the command changes nothing.

| Command | |
| --- | --- |
| `list` | Every account: email, PBX, plan, phones, confirmed, last push, state |
| `show <id>` | One account, with its phones (as token hashes) in the order the plan counts them |
| `plan <id> <plan> [phones]` | Change its plan, e.g. `plan 7 unlimited`; with a number, it may use that many phones instead of the plan's (`plan 7 integrator 120`) |
| `billing <id>` | Its Paddle subscriptions, and the latest notifications about them |
| `billinglink <id>` | Print a link to its plans page, valid for 14 days, e.g. to send by email |
| `confirm <id>` | Confirm its email by hand |
| `suspend <id>`, `resume <id>` | Refuse its pushes (`403 Suspended`), or allow them again |
| `note <id> <text>` | A note of your own, shown by `show` |
| `newkey <id>` | Replace its key and print the new one (the old one stops working) |
| `create <email> [plan] [label]` | Make an account by hand, confirmed, and print its key, e.g. for a PBX you manage |
| `delete <id>` | Delete it, with its key and phones. Refused while it has a live subscription: cancel that in Paddle first |
| `backup` | Write a consistent copy of the database to standard output |

On a Synology, Docker needs root. Without it, the command fails with `permission denied while trying
to connect to the Docker daemon socket at unix:///var/run/docker.sock`. Over SSH, put `sudo` in front:
`sudo docker exec sippush-relay-1 /relay admin list`. Container Manager's terminal won't do, since it
needs a shell and the image has none. Or, without SSH, use a **Task Scheduler** task: Control Panel → Task
Scheduler → Create → Triggered Task → User-defined script. On its **General** tab the user must be
`root`. Give docker's full path, since scheduled tasks may not find it, and write to a file, then
**Run** the task and open the file in File Station. `/volume1/docker/SipPush` stands for the relay's
project folder:

```bash
/usr/local/bin/docker exec sippush-relay-1 /relay admin list > /volume1/docker/SipPush/accounts.txt 2>&1
```

### Backups

The database is the relay's only state. Back it up daily, e.g. with a scheduled Task Scheduler task,
user `root` (make the `backup` folder first):

```bash
/usr/local/bin/docker exec sippush-relay-1 /relay admin backup > /volume1/docker/SipPush/backup/relay-$(date +%F).db
```

and include that folder in Hyper Backup. To restore, stop the project, copy a backup over
`relay.db` in the volume (`docker volume inspect sippush_relay-data` shows where it is: the project's name, then
`_relay-data`), delete
`relay.db-wal` and `relay.db-shm` next to it, and start the project again.

The relay deletes on its own: phones not seen for 90 days, confirmation links after 30 days, and
accounts with no push for a year, unless they have a subscription.

### Email

The relay sends two emails: the confirmation link, and the warning that a PBX has more phones than
its plan (with a link to its plans page when [billing](#billing) is on). Use any SMTP service that sends for your domain (your email provider, or a transactional
one). It needs TLS: port 587 with STARTTLS, or 465; the relay never sends in plain text. Add the
service's SPF and DKIM records to the sender's domain, or the emails land in spam.

Opening the link shows a page with a **Confirm** button; only the button confirms, because mail
scanners open the links in emails by themselves.

Without `SMTP_HOST`, accounts stay unconfirmed until you run `relay admin confirm <id>`, and the
module's page says so.

## Billing

Optional. With `BILLING=paddle`, a PBX's admin buys a larger plan on a page the relay serves:
**Plans and billing** on the module's page (module 1.15 and later), or the link in the over-limit
email. The apps never show prices or links to it. [Paddle](https://www.paddle.com/) is the merchant
of record: it runs the checkout, charges the card, sends invoices and handles VAT and sales tax,
and pays you out. The relay keeps no card details: only Paddle's subscription and customer IDs and
each subscription's plan, status and dates.

How it goes:

1. The module's page asks `POST /v1/account/billing-link` for a link to the account's plans page,
   valid for a day (the email's link works for 14 days). The page lists each plan in `PADDLE_PRICES`
   with its price, as Paddle has it.
2. A plan's button makes a Paddle transaction for that price, with the account's number in
   `custom_data`, and sends the browser to its checkout: the **default payment link**, a page on the
   website that loads Paddle.js (`website/pages/pay.html`).
3. Paddle tells the relay at `POST /v1/billing/paddle` (signed with the notification's secret). A
   subscription belongs to the account whose plans page made its checkout, and to no other: one
   bought some other way (a Paddle link, the dashboard) changes no account, and the log says so.
4. The account's plan is the plan of its subscription's price: active, trialing and past due keep
   it (past due with a notice to update the card); paused and canceled put the account back on the
   first plan in `PLANS`. A plan you set by hand with `relay admin plan` stays when a subscription on
   another plan ends. For the plan in `PER_PHONE_PLAN`, the subscription's quantity is the number of
   phones.
5. With a subscription, the plans page changes its plan, billing cycle or phones (Paddle charges or
   credits the difference at once, after a confirmation), keeps a subscription that was cancelled
   for the period's end, and opens Paddle's customer portal for the card, invoices and cancelling.

Set up in Paddle (first in the sandbox, `sandbox-vendors.paddle.com`):

1. **Catalog → Products**: a product for each plan sold, with a monthly and a yearly price. Set
   each price's quantity to 1 to 1, so a checkout can't buy a plan twice. For the per-phone plan,
   one price per phone, quantity from the plan's number in `PLANS` (e.g. 50) to 10000.
2. **Checkout → Checkout settings**: the default payment link, `https://www.simplesipphone.app/pay/`
   (live: the domain must be approved first).
3. **Developer tools → Authentication**: an API key with write access to transactions,
   subscriptions and customer portal sessions, and read access to prices. **Developer tools →
   Notifications**: a destination `https://<relay>/v1/billing/paddle` for the `subscription.*`
   events; its secret key is `PADDLE_WEBHOOK_SECRET`.
4. In the relay's `.env`: `BILLING=paddle`, `PADDLE_ENVIRONMENT`, the key, the secret,
   `PADDLE_PRICES` (the price IDs, `pri_…`), `PER_PHONE_PLAN`, and `PLANS` with the plans sold, e.g.
   `free:5,team:15,business:50,large:150,integrator:50,unlimited:0`. On start the relay reads the
   prices from Paddle and logs any that don't match (inactive, another cycle, quantity).
5. Buy with Paddle's test card, then check `relay admin billing <id>`. Paddle's **Notifications**
   page can send each event again.

Paddle sends notifications from its own servers: Cloudflare's Bot Fight Mode must stay off for the
relay's hostname (or skip `/v1/billing/paddle`), like for the PBXs. If the relay was down or answered
an error, Paddle tries again later; a notification that comes twice, or late, changes nothing.

## Optional: a second limit at Cloudflare

In the domain's **Security → WAF → Rate limiting rules**, add a rule for the hostname
`push.<your domain>` and path `/v1/push`, e.g. 100 requests per 10 seconds per IP → Block (the
free plan allows one such rule). It stops floods before they reach your machine.

## API (what the module sends)

`POST /v1/push`, with `Authorization: Bearer <key>` from a registered PBX, and JSON:

| Field | Value |
| --- | --- |
| `provider` | `apns` (the default, which modules before 1.13.0 leave out) or `fcm` (Android) |
| `token` | The phone's push token from the `pn-prid` in its SIP registration: hex for APNs, the FCM registration token (case kept) for FCM |
| `environment` | APNs only: `production` (App Store and TestFlight builds) or `sandbox` (Xcode builds) |
| `project` | FCM only: the app's Firebase project id, from the registration's `pn-param` |
| `type` | `call` or `cancel` |
| `callId` | The PBX call id (1–64 of `A-Z a-z 0-9 . _ -`), to match a cancel to its call |
| `enc` | Base64 of AES-256-GCM nonce (12 bytes) ‖ ciphertext ‖ tag (16 bytes) |

Any other field is refused. The answer is Apple's: the same HTTP status and `{"reason": "…"}`
(e.g. `410 {"reason":"Unregistered"}`), `{}` on success, `400 BadRequest: …` for a malformed
request, `429 TooManyRequests` over a limit, and `502 APNsUnreachable` if Apple can't be reached.
The relay's own refusals:

| Answer | Why |
| --- | --- |
| `401 BadKey` | The key isn't one the relay knows (replaced, or the account was deleted) |
| `401 KeyRequired` | No key, and it's `KEYLESS_UNTIL` or later |
| `402 PlanLimit` | A phone beyond the account's plan, after the 14 days of grace |
| `403 EmailNotConfirmed` | The account's email wasn't confirmed within 14 days |
| `403 Suspended` | The relay's operator suspended the account |

Any answer may carry a `Relay-Notice` header: a sentence for the PBX's admin.

FCM's answers are turned into Apple's, so the module handles both alike: a token FCM no longer knows
gives `410 Unregistered`, an invalid one `400 BadDeviceToken`, one from another Firebase project
(or a `project` other than the relay's) `400 DeviceTokenNotForTopic`, and FCM's quota `429
TooManyRequests`. `502 FCMAuthFailed` means Google refused the relay's Firebase key, `502
FCMUnreachable` that Google couldn't be reached, and `503 FCMNotConfigured` that the relay has no
Firebase key.

An iPhone receives `{"aps":{},"v":1,"type":…,"callId":…,"enc":…}`. An Android phone receives a
high-priority FCM data message (dropped if not delivered within 30 seconds) with the string fields
`v` (`"1"`), `type`, `callId` and `enc`, and no notification: the app decides what to show.

**Encryption.** Key = HKDF-SHA256(input = the extension's SIP password, no salt,
info = `SipPhone push v1`, 32 bytes). The plaintext is JSON:
`{"caller","callerName","extension","type","callId","sentAt"}`, `sentAt` in Unix seconds. The
app accepts it only if it decrypts with its own password, `type` and `callId` match the push, and
`sentAt` is within 10 minutes of the phone's clock. Anything else is ended at once without ringing.

`GET /healthz` answers `ok`.

Accounts:

| Request | |
| --- | --- |
| `GET /v1/info` | `{"accounts":true,"keylessUntil":"2027-06-30","signupPlan":{"name":"free","phoneLimit":5}}`: what a PBX without a key is told (`keylessUntil` only once it's set; `"billing":true` with billing on) |
| `POST /v1/accounts` `{"email","label"}` | Registers a PBX (`label`: its name, optional). `201 {"account","key","plan","phoneLimit","emailSending","confirmBy"}` |
| `GET /v1/account` | With the key: `{"account","email","label","plan","phones","phoneLimit","confirmed","suspended","notices":[…]}`, plus `confirmBy` or `graceUntil` when they apply. With billing on, also `billing`: `{"status":"none"}`, or the live subscription's `status`, `plan`, `interval` and `renews`, `ends` or `pauses` (dates), with `phones` for the per-phone plan |
| `POST /v1/account/email` `{"email"}` | Emails a link that confirms this address, the current one (Resend) or a new one; the account's email changes once it's confirmed |
| `POST /v1/account/key` | A new key `{"key"}`; the old one stops working |
| `DELETE /v1/account` | Deletes the account; `409 ActiveSubscription` while it has a live subscription |
| `POST /v1/account/billing-link` | With billing on: `{"url","expires"}`, a link to the account's plans page for a day; else `404 BillingOff` |
| `GET /v1/billing?t=…` | The plans page; its buttons post to `/v1/billing/checkout`, `/change`, `/resume` and `/portal` |
| `POST /v1/billing/paddle` | Paddle's notifications, checked against `PADDLE_WEBHOOK_SECRET` |
| `GET /v1/confirm?t=…` | The emailed link's page, whose button posts to `POST /v1/confirm` |

Registration is limited to 5 at once, then 6 an hour, from one address, and emails to 3 an hour for
one address. A bad key counts against the limit of the address it came from.

## Settings

| Variable | Default | |
| --- | --- | --- |
| `APNS_KEY_ID` | (required) | The key's ID |
| `APNS_KEY` | (required, or the file below) | The `.p8` file's contents: PEM, or its base64 lines joined into one |
| `APNS_KEY_FILE` | `/run/secrets/apns_key` | Read when `APNS_KEY` is empty. To use a file, mount it there and make it readable by user 65534 |
| `APNS_TEAM_ID` | `XPW47L5J64` | SipPhone's Apple team ID |
| `APNS_TOPIC` | `com.royhoshen2023.sipphone.voip` | The app's bundle ID plus `.voip` |
| `FCM_SERVICE_ACCOUNT` | (none: Android off) | The Firebase service account key: the `.json` file's contents, or base64 of them |
| `FCM_SERVICE_ACCOUNT_FILE` | `/run/secrets/fcm_service_account` | Read when `FCM_SERVICE_ACCOUNT` is empty; like `APNS_KEY_FILE` |
| `FCM_URL` | `https://fcm.googleapis.com` | For tests |
| `TOKEN_BURST`, `TOKEN_PER_MINUTE` | 10, 20 | Pushes per device token (0 a minute turns it off) |
| `CLIENT_BURST`, `CLIENT_PER_MINUTE` | 100, 300 | Pushes per PBX address, for pushes without a key |
| `ACCOUNT_BURST`, `ACCOUNT_PER_MINUTE` | 100, 300 | Pushes per account |
| `PLANS` | `free:5,unlimited:0` | `name:phones`, comma-separated; 0 phones: no limit. The first is the plan new accounts get. A plan removed from the list serves any number of phones, so an account on it keeps working |
| `KEYLESS_UNTIL` | (none) | A date (`2027-06-30`, UTC): from that day, pushes without a key are refused |
| `DATA_DIR` | `/data` | Where `relay.db` is kept; compose mounts the `relay-data` volume there |
| `ACCOUNTS` | `on` | `off` runs without a database: keys are ignored and every push is treated as keyless |
| `PUBLIC_URL` | (none; needed with `SMTP_HOST` or `BILLING`) | The relay's `https://` address, for the links in emails and to the plans page |
| `SMTP_HOST`, `SMTP_PORT` | (none: no email), `587` | The email service; 465 means TLS from the start, any other port STARTTLS |
| `SMTP_USER`, `SMTP_PASSWORD` | (none) | Its login |
| `MAIL_FROM` | (needed with `SMTP_HOST`) | The sender, e.g. `SipPhone push relay <relay@example.com>` |
| `BILLING` | (none: off) | `paddle`: sell plans (see [Billing](#billing)); needs `PUBLIC_URL` |
| `PADDLE_ENVIRONMENT` | (needed with billing) | `sandbox` (Paddle's test system) or `live` |
| `PADDLE_API_KEY`, `PADDLE_WEBHOOK_SECRET` | (needed with billing) | From Paddle's Developer tools: the API key, and the notification destination's secret key |
| `PADDLE_PRICES` | (needed with billing) | `plan:month=pri_…` and `plan:year=pri_…`, comma-separated: the Paddle price that buys each plan. The first plan in `PLANS` can't be sold |
| `PER_PHONE_PLAN` | (none) | The plan billed per phone, e.g. `integrator`: its subscription's quantity is the account's number of phones, and its number in `PLANS` the fewest it's sold for |
| `CLIENT_IP_HEADER` | (none; compose sets `CF-Connecting-IP`) | Header with the PBX's address |
| `LISTEN` | `:8080` | |

## Develop

```bash
go test ./...
```

The tests run a fake APNs, a fake Google (OAuth and FCM), a fake Paddle and a fake mail server, and
check the headers, the signatures of the provider token and the OAuth request, validation, Apple's
and Google's answers, the limits, and the accounts: registration, confirmation, keys, plans and their
grace, the keyless date, the admin commands and STARTTLS; and billing: Paddle's signatures, checkouts
and how subscriptions link to accounts, plan changes, notifications out of order or twice, past due
and cancelled subscriptions, the plans page and its links. `docker build` runs them too.
