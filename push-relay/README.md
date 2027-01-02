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
it for the relay's hostname. Otherwise pushes fail with HTTP 403 in the PBX's log.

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
   1.14 shows; from that day they're refused with `401 KeyRequired`. The relay can't tell these PBXs
   apart, so this date is one for all of them.
5. **Access dates.** An account can have an access date: the last day on its own plan (`until`, or the
   admin panel). From the next day it has the first plan in `PLANS` (the one registrations get), with the
   usual 14 days of grace for phones beyond it; its own plan stays stored, so renewing only means moving
   the date. 14 days before, the module's page and the PBX's log say so, and the relay emails the
   confirmed address once (a new date gets a new reminder). On the first plan, a date changes nothing.

Notices for the module (unconfirmed, over the plan, suspended, plan ending, the keyless date) come in the
`Relay-Notice` header of each push's answer, and in `GET /v1/account`.

The relay counts each day's pushes per account (and those without a key), as delivered, refused by the
relay, or refused by Apple or Google, for the admin panel. It keeps 90 days.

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
| `list` | Every account: email, PBX, plan, access date, phones, confirmed, last push, state |
| `show <id>` | One account, with its phones (as token hashes) in the order the plan counts them |
| `plan <id> <plan>` | Change its plan, e.g. `plan 7 unlimited` |
| `until <id> <YYYY-MM-DD\|none>` | Its access date: the last day on its plan, e.g. `until 7 2027-12-31`; `none` for no end |
| `confirm <id>` | Confirm its email by hand |
| `suspend <id>`, `resume <id>` | Refuse its pushes (`403 Suspended`), or allow them again |
| `note <id> <text>` | A note of your own, shown by `show` |
| `newkey <id>` | Replace its key and print the new one (the old one stops working) |
| `create <email> [plan] [label]` | Make an account by hand, confirmed, and print its key, e.g. for a PBX you manage |
| `delete <id>` | Delete it, with its key, phones and push counts |
| `backup` | Write a consistent copy of the database to standard output |
| `check` | Test a backup that comes on standard input (`docker exec -i`), and say what's in it |
| `restore` | Check a backup, then replace the database's contents with it (see [Backups](#backups)) |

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

The database is the relay's only state: without it, every registered PBX's key stops working. Keep a
copy every night, in a folder outside the relay's project folder, so that replacing or deleting the
project's files can't take the copies with them.

**Every night, on a Synology:** Control Panel → Task Scheduler → Create → Scheduled Task →
User-defined script.
- **General:** a name such as "SipPhone relay backup", and user `root`.
- **Schedule:** daily, at a quiet time such as 03:17.
- **Task Settings:** tick **Send run details by email** and **Send run details only when the script
  terminates abnormally**, so a night that fails emails you. This needs Control Panel → Notification →
  Email to be set up. Paste this script into **Run command**, with your relay's container name
  (`sudo docker ps` shows it) and the folder for the copies:

```sh
# SipPhone relay: a copy of its database every night, each kept for 14 days.
container=sippush-relay-1          # the relay's container (docker ps shows it)
dir=/volume1/docker/relay-backups  # where the copies go: not inside the relay's project folder
keep=14                            # days to keep each copy

PATH=/usr/local/bin:/usr/bin:/bin:$PATH  # scheduled tasks may not find docker otherwise
umask 077                                # the copies hold email addresses and key hashes
mkdir -p "$dir" || exit 1
file="$dir/relay-$(date +%Y-%m-%d).db"
if docker exec "$container" /relay admin backup > "$file.part" &&
  [ "$(head -c 15 "$file.part")" = "SQLite format 3" ]; then
  mv -f "$file.part" "$file"
else
  rm -f "$file.part"
  echo "No backup: is the container $container running? (docker ps)" >&2
  exit 1
fi
find "$dir" -name 'relay-*.db' -type f -mmin +$((keep * 1440 - 60)) -exec rm -f {} \;
echo "Saved $file, $(wc -c < "$file") bytes"
```

Then select the task, choose **Run**, and check that the folder has today's copy. To keep copies off the
NAS too, include the folder in Hyper Backup. The admin panel's **Settings → Download backup** gives the
same copy at any time.

**Test a copy** now and then, say once a month. `check` says what's in it and changes nothing. The
copies belong to `root`, so the whole command runs with `sudo sh -c`; `-i` passes the file to the
relay:

```bash
sudo sh -c 'docker exec -i sippush-relay-1 /relay admin check < /volume1/docker/relay-backups/relay-2027-01-02.db'
```

**Restore a copy** with `restore`, the same way:

```bash
sudo sh -c 'docker exec -i sippush-relay-1 /relay admin restore < /volume1/docker/relay-backups/relay-2027-01-02.db'
```

- **First it checks the copy.** It refuses a copy that's damaged, isn't a relay database, or comes from
  a newer relay, and changes nothing. A copy from an older relay is brought up to date.
- **Then it replaces everything at once:** every account, key, phone, saved setting and push count,
  with the copy's. It keeps the database as it was in `before-restore.db` in the data folder, for 14
  days.
- **The relay keeps running.** Restart it afterwards, so it uses the copy's saved settings too: in
  Container Manager, open the project and choose Action → Restart, or run
  `sudo docker restart sippush-relay-1`.
- **PBXs registered after the copy was made** aren't in it: they register again on the module's page
  (module 1.14.1 or later), or you make their accounts in the admin panel.

To undo a restore, restore `before-restore.db`:

```bash
sudo docker cp sippush-relay-1:/data/before-restore.db /tmp/before-restore.db
```
```bash
sudo sh -c 'docker exec -i sippush-relay-1 /relay admin restore < /tmp/before-restore.db'
```

The relay deletes on its own: phones not seen for 90 days, push counts after 90 days, confirmation links
after 30 days, and accounts with no push for a year (unless their access date is still to come).

### Email

The relay sends three emails: the confirmation link, the warning that a PBX has more phones than
its plan, and the reminder 14 days before an account's access date ends. Use any SMTP service that sends for your domain (your email provider, or a transactional
one). It needs TLS: port 587 with STARTTLS, or 465; the relay never sends in plain text. Add the
service's SPF and DKIM records to the sender's domain, or the emails land in spam.

Opening the link shows a page with a **Confirm** button; only the button confirms, because mail
scanners open the links in emails by themselves.

Without `SMTP_HOST`, accounts stay unconfirmed until you run `relay admin confirm <id>`, and the
module's page says so.

## Admin panel

Web pages for what the admin commands do, readable on a phone:

- **Overview:** accounts by plan, phones (iPhone and Android), pushes today, in 7 and 30 days with a
  daily chart, pushes without a key, and the accounts that need a look (not confirmed, over their plan,
  plan ending, suspended).
- **Accounts:** search by number, email or PBX, filter by plan or state. An account's page has its
  phones, its pushes for 30 days, and its actions: plan, access date, note, confirm, suspend or resume,
  a new key (shown once), delete (type its number).
- **Add account:** for a PBX you manage: confirmed at once, its key shown once.
- **Settings:** the keyless date and the plans, used at once, without a rebuild, instead of
  `KEYLESS_UNTIL` and `PLANS` (**Use it again**, beside the `.env` value, goes back to it). A plan that
  accounts are on can't be removed. And **Download backup**.

The panel follows the device's light or dark mode, and works on a phone.

The panel runs in the relay on a second port, `ADMIN_LISTEN` (off while it's empty), which only
cloudflared reaches: don't publish it. You open it at its own hostname, say `admin.example.com`, behind
**Cloudflare Access**, which signs you in with a code emailed to you (free for up to 50 users). The relay
checks Access's signed token on every request too (its signature with your team's keys, the
application's AUD tag, the time, and that the address is in `ADMIN_EMAILS`), so a mistake in
Cloudflare's settings can't open the panel. Forms only work from the panel's own pages, changes are
logged (`panel: account=7 until=2027-06-30`, without email addresses), and the pages have no JavaScript.

Set it up in this order, so the hostname is never open without sign-in:

1. **Cloudflare Access.** In the Cloudflare dashboard, open **Zero Trust** (the first time, choose a
   team name and the Free plan). **Access controls → Applications → Add an application → Self-hosted**
   (or *Self-hosted and private*). Name it, **Add public hostname** `admin` on your domain, and add a
   policy: action **Allow**, include **Emails** = your address. Sign-in by **One-time PIN** is on by
   default. Save.
2. **Its AUD tag and your team domain.** Open the application → **Edit** → **Additional settings**, and
   copy the **Application Audience (AUD) Tag**. Your team domain (`yourteam.cloudflareaccess.com`) is in
   **Zero Trust → Settings**.
3. **The tunnel's route.** **Networking → Tunnels** → your tunnel → **Routes → Add route → Published
   application** (older dashboards: **Public hostnames → Add**): `admin` on your domain, service
   **HTTP**, URL `relay:8091`.
4. **The relay.** Add to `.env` (or the compose file's values): `ADMIN_LISTEN=:8091`, `ACCESS_TEAM`
   (the team domain), `ACCESS_AUD` (the tag) and `ADMIN_EMAILS` (your address), and build the project
   again. The log says `admin panel on :8091, through Cloudflare Access (yourteam.cloudflareaccess.com) for 1 address`.
5. Open `https://admin.<your domain>`: Cloudflare asks for your address and emails a code, then the
   panel shows. Opened any other way, it answers `403`.

With `ADMIN_LISTEN` set and one of the other three missing, the relay doesn't start and says which.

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
| `GET /v1/info` | `{"accounts":true,"keylessUntil":"2027-06-30","signupPlan":{"name":"free","phoneLimit":5}}`: what a PBX without a key is told (`keylessUntil` only once it's set) |
| `POST /v1/accounts` `{"email","label"}` | Registers a PBX (`label`: its name, optional). `201 {"account","key","plan","phoneLimit","emailSending","confirmBy"}` |
| `GET /v1/account` | With the key: `{"account","email","label","plan","phones","phoneLimit","confirmed","suspended","notices":[…]}`, plus `confirmBy` or `graceUntil` when they apply, and `accessUntil` and `planAfter` when it has an access date (`plan` is the plan in effect) |
| `POST /v1/account/email` `{"email"}` | Emails a link that confirms this address, the current one (Resend) or a new one; the account's email changes once it's confirmed |
| `POST /v1/account/key` | A new key `{"key"}`; the old one stops working |
| `DELETE /v1/account` | Deletes the account |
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
| `PLANS` | `free:5,unlimited:0` | `name:phones`, comma-separated; 0 phones: no limit. The first is the plan new accounts get, and the one an account has after its access date. A plan removed from the list serves any number of phones, so an account on it keeps working. Plans saved in the admin panel are used instead |
| `KEYLESS_UNTIL` | (none) | A date (`2027-06-30`, UTC): from that day, pushes without a key are refused. A date saved in the admin panel is used instead |
| `DATA_DIR` | `/data` | Where `relay.db` is kept; compose mounts the `relay-data` volume there |
| `ACCOUNTS` | `on` | `off` runs without a database: keys are ignored and every push is treated as keyless |
| `PUBLIC_URL` | (none; needed with `SMTP_HOST`) | The relay's `https://` address, for the links in emails |
| `SMTP_HOST`, `SMTP_PORT` | (none: no email), `587` | The email service; 465 means TLS from the start, any other port STARTTLS |
| `SMTP_USER`, `SMTP_PASSWORD` | (none) | Its login |
| `MAIL_FROM` | (needed with `SMTP_HOST`) | The sender, e.g. `SipPhone push relay <relay@example.com>` |
| `CLIENT_IP_HEADER` | (none; compose sets `CF-Connecting-IP`) | Header with the PBX's address |
| `LISTEN` | `:8080` | |
| `ADMIN_LISTEN` | (none: no panel) | The admin panel's address, e.g. `:8091`; another port than `LISTEN` |
| `ACCESS_TEAM` | (needed with `ADMIN_LISTEN`) | The Cloudflare Zero Trust team domain, e.g. `yourteam.cloudflareaccess.com` (or just `yourteam`) |
| `ACCESS_AUD` | (needed with `ADMIN_LISTEN`) | The Access application's Application Audience (AUD) Tag |
| `ADMIN_EMAILS` | (needed with `ADMIN_LISTEN`) | The addresses that may use the panel, comma-separated |

## Develop

```bash
go test ./...
```

The tests run a fake APNs, a fake Google (OAuth and FCM) and a fake mail server, and check the
headers, the signatures of the provider token and the OAuth request, validation, Apple's and Google's
answers, the limits, and the accounts: registration, confirmation, keys, plans and their grace,
the keyless date, access dates, push counts, saved settings, the database migration, the admin
commands, STARTTLS, and the admin panel behind a fake Cloudflare Access (its token checks, the forms'
origin and token, every action, escaping and the backup). `docker build` runs them too.
