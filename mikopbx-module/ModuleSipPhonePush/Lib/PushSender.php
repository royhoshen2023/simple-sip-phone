<?php

namespace Modules\ModuleSipPhonePush\Lib;

use MikoPBX\Common\Models\Sip;
use MikoPBX\Core\System\SystemMessages;
use MikoPBX\Core\System\Util;
use Modules\ModuleSipPhonePush\Models\ModuleSipPhonePush;
use Modules\ModuleSipPhonePush\Models\PushTokens;

/**
 * Sends pushes to wake the SipPhone app for incoming calls: Apple VoIP pushes to the iPhone app,
 * through the SipPhone push relay (no Apple key needed on the PBX) or straight to APNs with this
 * PBX's own auth key, and Firebase (FCM) messages to the Android app, always through the relay,
 * which holds the app's Firebase key.
 *
 * Through the relay, the caller's number and name are encrypted for the phone with a key derived
 * from the extension's SIP password, so the relay only sees the push token and the call id.
 *
 * The app puts RFC 8599 push parameters in the Contact of its REGISTER, e.g.
 *   sip:201@10.0.0.5:5060;transport=tcp;pn-provider=apns.dev;pn-prid=<hex token>:voip;pn-param=TEAMID.com.example.app.voip
 *   sip:201@10.0.0.6:5060;transport=tcp;pn-provider=fcm;pn-prid=<FCM token>;pn-param=<Firebase project id>
 * Asterisk keeps that URI, so we read the token from the extension's contacts and remember it,
 * because the contact disappears once a suspended app stops refreshing its registration.
 */
class PushSender
{
    public const LOG_TAG = 'ModuleSipPhonePush';
    private const TOKEN_MAX_AGE = 60 * 86400;   // forget tokens not seen for 60 days
    private const JWT_MAX_AGE = 50 * 60;        // APNs accepts a provider token for up to 60 minutes

    /** The SipPhone push relay (push-relay/ in the app's repository). */
    public const DEFAULT_RELAY_URL = 'https://push.hkb57.link';
    /** HKDF info string; the app derives the same key from its SIP password. */
    private const ENCRYPTION_INFO = 'SipPhone push v1';

    private ?ModuleSipPhonePush $settings;

    /** What the last send() got back from APNs, e.g. "HTTP 200" or "HTTP 400 BadDeviceToken" (for diagnostics). */
    public string $lastResult = '';

    public function __construct()
    {
        $settings = ModuleSipPhonePush::findFirst();
        $this->settings = $settings ?: null;
    }

    public function isConfigured(): bool
    {
        return $this->mode() === 'relay' ? $this->relayUrl() !== '' : $this->hasOwnKey();
    }

    /** 'relay' or 'own'. */
    public function mode(): string
    {
        return self::effectiveMode($this->settings);
    }

    public static function effectiveMode(?ModuleSipPhonePush $settings): string
    {
        $mode = (string)($settings->push_mode ?? '');
        if ($mode === 'relay' || $mode === 'own') {
            return $mode;
        }
        return $settings !== null && trim((string)$settings->auth_key) !== '' ? 'own' : 'relay';
    }

    public function hasOwnKey(): bool
    {
        return $this->settings !== null
            && trim((string)$this->settings->team_id) !== ''
            && trim((string)$this->settings->key_id) !== ''
            && trim((string)$this->settings->auth_key) !== '';
    }

    public function relayUrl(): string
    {
        $url = rtrim(trim((string)($this->settings->relay_url ?? '')), '/');
        return $url !== '' ? $url : self::DEFAULT_RELAY_URL;
    }

    public function waitSeconds(): int
    {
        $seconds = (int)($this->settings->wait_seconds ?? 20);
        return max(3, min(30, $seconds ?: 20));
    }

    // MARK: - Contacts and tokens

    /**
     * Current registrations of an extension as [['uri' => string, 'expire' => int], ...].
     */
    public static function getContacts(string $extension): array
    {
        $contacts = [];
        try {
            $am = Util::getAstManager('off');
            foreach ($am->getPjSipPeerContacts($extension) as $contact) {
                $contacts[] = [
                    'uri'    => trim((string)($contact['URI'] ?? ''), '<> '),
                    'expire' => (int)($contact['RegExpire'] ?? 0),
                ];
            }
        } catch (\Throwable $e) {
            SystemMessages::sysLogMsg(self::LOG_TAG, 'Reading contacts failed: ' . $e->getMessage(), LOG_WARNING);
        }
        return $contacts;
    }

    /**
     * Extracts the push target from a contact URI, or null if it has none: for APNs the token
     * (lowercase hex) and the app's VoIP topic, for FCM the token (case kept) and the Firebase
     * project id as the topic.
     *
     * @return array{token: string, provider: string, topic: string}|null
     */
    public static function parsePushParams(string $uri): ?array
    {
        $params = [];
        foreach (array_slice(explode(';', trim($uri, '<> ')), 1) as $part) {
            [$key, $value] = array_pad(explode('=', $part, 2), 2, '');
            $params[strtolower(trim($key))] = rawurldecode(trim($value));
        }

        $provider = strtolower($params['pn-provider'] ?? '');
        if ($provider === 'fcm') {
            // The Android app: pn-prid is the whole FCM token, which contains ':' and is case-sensitive.
            $token = $params['pn-prid'] ?? '';
            $project = $params['pn-param'] ?? '';
            if (!preg_match('/^[A-Za-z0-9_:-]{32,1000}$/', $token)
                || !preg_match('/^[a-z][a-z0-9-]{4,28}[a-z0-9]$/', $project)) {
                return null;
            }
            return ['token' => $token, 'provider' => 'fcm', 'topic' => $project];
        }
        if ($provider !== 'apns' && $provider !== 'apns.dev') {
            return null;
        }

        // pn-prid: "<token>:voip", or linphone's "<voip token>:voip&<remote token>:remote"
        $token = '';
        foreach (explode('&', $params['pn-prid'] ?? '') as $item) {
            [$value, $type] = array_pad(explode(':', $item, 2), 2, '');
            if ($type === '' || $type === 'voip') {
                $token = $value;
                break;
            }
        }

        // pn-param: "<TEAM ID>.<bundle id>.<services>", e.g. "ABCDE12345.com.example.app.voip"
        $param = $params['pn-param'] ?? '';
        if (preg_match('/^[A-Z0-9]{10}\.(.+)$/', $param, $m)) {
            $param = $m[1];
        }
        $bundle = preg_replace('/\.(voip|remote)(&(voip|remote))*$/', '', $param);

        if (!preg_match('/^[0-9a-fA-F]{32,256}$/', $token) || $bundle === '' || $bundle === null) {
            return null;
        }

        return ['token' => strtolower($token), 'provider' => $provider, 'topic' => $bundle . '.voip'];
    }

    /**
     * Saves push targets found in the given contacts.
     */
    public static function rememberTokens(string $extension, array $contacts): void
    {
        foreach ($contacts as $contact) {
            $target = self::parsePushParams($contact['uri']);
            if ($target === null) {
                continue;
            }
            $record = PushTokens::findFirst([
                'conditions' => 'extension = :ext: AND token = :token:',
                'bind'       => ['ext' => $extension, 'token' => $target['token']],
            ]);
            if ($record === null) {
                $record = new PushTokens();
                $record->extension = $extension;
                $record->token = $target['token'];
            }
            $record->provider = $target['provider'];
            $record->topic = $target['topic'];
            $record->updated_at = time();
            $record->save();
        }
    }

    /**
     * Known push targets for an extension, newest first.
     */
    public static function storedTargets(string $extension): array
    {
        $records = PushTokens::find([
            'conditions' => 'extension = :ext: AND updated_at > :since:',
            'bind'       => ['ext' => $extension, 'since' => time() - self::TOKEN_MAX_AGE],
            'order'      => 'updated_at DESC',
        ]);
        $targets = [];
        foreach ($records as $record) {
            $targets[] = [
                'token'    => (string)$record->token,
                'provider' => (string)$record->provider,
                'topic'    => (string)$record->topic,
            ];
        }
        return $targets;
    }

    /**
     * The tokens to push a call to. Each reinstall or new build of the app gets a new token,
     * and old ones can still reach the same phone, which then rings once per token. So push
     * only to the tokens in the extension's current contacts, or else to the newest stored one.
     */
    public static function callTargets(string $extension): array
    {
        $live = [];
        foreach (self::getContacts($extension) as $contact) {
            $target = self::parsePushParams($contact['uri']);
            if ($target !== null) {
                $live[$target['token']] = $target;
            }
        }
        if ($live !== []) {
            return array_values($live);
        }
        $stored = self::storedTargets($extension);
        return $stored === [] ? [] : [$stored[0]];
    }

    /**
     * Extensions with a recent push token, i.e. that registered from the SipPhone app (iPhone or Android).
     *
     * @return string[]
     */
    public static function extensionsWithTokens(): array
    {
        $records = PushTokens::find([
            'conditions' => 'updated_at > :since:',
            'bind'       => ['since' => time() - self::TOKEN_MAX_AGE],
            'columns'    => 'extension',
        ]);
        $extensions = [];
        foreach ($records as $record) {
            $extensions[(string)$record->extension] = true;
        }
        // PHP turns a numeric key such as "201" into the integer 201, so cast back: callers compare
        // with the extension as a string (SipPhonePushConf's strict in_array would never match).
        return array_map('strval', array_keys($extensions));
    }

    public static function forgetToken(string $extension, string $token): void
    {
        $record = PushTokens::findFirst([
            'conditions' => 'extension = :ext: AND token = :token:',
            'bind'       => ['ext' => $extension, 'token' => $token],
        ]);
        $record?->delete();
    }

    /**
     * Apple or Google says the app behind this token is gone (HTTP 410: deleted from the phone, or the
     * phone was erased). Forgets the token and removes that phone's registration, so the extension shows as
     * unregistered (or in the state of its other phones) instead of reachable for up to 7 days. The
     * extension itself, its settings and its other phones are left as they are.
     *
     * Asterisk has no command to remove one registration, so the contact is marked as expired in
     * Asterisk's database (family registrar/contact, a JSON object per contact): Asterisk leaves an
     * expired contact out of calls at once, and its registrar deletes it within 30 seconds the same way
     * as a registration that ran out, with the usual status and BLF updates.
     *
     * The extension's other stored tokens that no current registration carries go too. They're from
     * this phone's earlier installs or builds: a push only reaches one of them once the newer ones are
     * gone, so they would keep the extension shown as free (see WakeState) until each failed a call.
     */
    public static function forgetDevice(string $extension, string $token): void
    {
        self::forgetToken($extension, $token);
        $removed = 0;
        $live = [];
        try {
            $am = Util::getAstManager('off');
            foreach ($am->getPjSipPeerContacts($extension) as $contact) {
                $target = self::parsePushParams(trim((string)($contact['URI'] ?? ''), '<> '));
                if ($target === null) {
                    continue;
                }
                if ($target['token'] !== $token) {
                    $live[$target['token']] = true;
                } elseif (self::expireContact($am, (string)($contact['ID'] ?? ''))) {
                    $removed++;
                }
            }
        } catch (\Throwable $e) {
            SystemMessages::sysLogMsg(self::LOG_TAG, 'Removing the registration failed: ' . $e->getMessage(), LOG_WARNING);
        }
        foreach (PushTokens::find(['conditions' => 'extension = :ext:', 'bind' => ['ext' => $extension]]) as $record) {
            if (!isset($live[(string)$record->token])) {
                $record->delete();
            }
        }
        $short = substr($token, 0, 8);
        SystemMessages::sysLogMsg(self::LOG_TAG, "The push service says the app behind token {$short}… is no longer on that phone: "
            . ($removed > 0 ? "removed that phone's registration of {$extension}" : "forgot it (no registration of {$extension} had it)"),
            LOG_WARNING);
        WakeState::refresh([$extension]);
    }

    /**
     * Marks a registration (contact) as expired in Asterisk's database; see forgetDevice. Only
     * registered contacts ("<aor>;@<hash>"), never ones written in the configuration ("<aor>@@<hash>").
     *
     * @param \MikoPBX\Core\Asterisk\AsteriskManager $am
     */
    private static function expireContact($am, string $id): bool
    {
        if (!preg_match('/^[^\s;@]+;@[0-9a-f]+$/', $id)) {
            return false;
        }
        $value = (string)($am->DBGet('registrar/contact', $id)['data']['DBGetResponse'][0]['Val'] ?? '');
        $fields = json_decode($value, true);
        // Asterisk reads the object back only if every value is a string: leave anything else alone.
        if (!is_array($fields) || !isset($fields['expiration_time'])
            || array_filter($fields, static fn($field) => !is_string($field)) !== []) {
            SystemMessages::sysLogMsg(self::LOG_TAG, "Contact {$id} isn't stored as expected, left as it is", LOG_WARNING);
            return false;
        }
        $fields['expiration_time'] = (string)(time() - 1);
        $json = json_encode($fields, JSON_UNESCAPED_SLASHES | JSON_UNESCAPED_UNICODE);
        if ($json === false || preg_match('/[\x00-\x1f]/', $json)) {
            return false;   // a line break would end the AMI header
        }
        return ($am->DBPut('registrar/contact', $id, $json)['Response'] ?? '') === 'Success';
    }

    /** @return array<string, int> contact URI => registration expiry */
    public static function snapshot(array $contacts): array
    {
        $result = [];
        foreach ($contacts as $contact) {
            $result[$contact['uri']] = $contact['expire'];
        }
        return $result;
    }

    /**
     * True once the phone has registered again after the push: a new contact, or an existing
     * one whose expiry moved forward.
     */
    public static function hasReRegistered(array $before, array $now): bool
    {
        foreach ($now as $uri => $expire) {
            if (!array_key_exists($uri, $before) || $expire > $before[$uri]) {
                return true;
            }
        }
        return false;
    }

    // MARK: - Sending

    /**
     * Pushes an incoming-call notification to every device of the extension.
     * Returns true if at least one push was accepted by APNs.
     */
    /**
     * Tells the phone to stop ringing: the caller hung up before the phone could take the call.
     */
    public function notifyCallCancelled(string $extension, string $callerNum, string $callId): bool
    {
        if (!$this->isConfigured()) {
            return false;
        }
        $payload = [
            'aps'       => new \stdClass(),
            'type'      => 'cancel',
            'callId'    => $callId,
            'extension' => $extension,
            'caller'    => $callerNum,
            'sentAt'    => time(),
        ];
        $sent = false;
        foreach (self::callTargets($extension) as $target) {
            $sent = $this->send($target, $payload) === 'ok' || $sent;
        }
        return $sent;
    }

    public function notifyIncomingCall(string $extension, string $callerNum, string $callerName, string $callId): bool
    {
        if (!$this->isConfigured()) {
            return false;
        }
        self::rememberTokens($extension, self::getContacts($extension));
        $targets = self::callTargets($extension);
        if (empty($targets)) {
            return false;
        }

        $payload = [
            'aps'        => new \stdClass(),
            'type'       => 'call',
            'callId'     => $callId,
            'extension'  => $extension,
            'caller'     => $callerNum,
            'callerName' => $callerName !== '' ? $callerName : $callerNum,
            'sentAt'     => time(),
        ];

        $sent = false;
        foreach ($targets as $target) {
            $result = $this->send($target, $payload);
            if ($result === 'ok') {
                $sent = true;
            } elseif ($result === 'gone') {
                self::forgetDevice($extension, $target['token']);
            } elseif ($result === 'invalid') {
                self::forgetToken($extension, $target['token']);
            }
        }
        return $sent;
    }

    /**
     * @return string 'ok', 'gone' (HTTP 410: the app is no longer on that phone), 'invalid' (Apple or Google
     *                refuses the token, e.g. for another app or environment: forget it) or 'error'
     */
    public function send(array $target, array $payload): string
    {
        // Android phones are always reached through the relay: only it has the app's Firebase key.
        $relay = $this->mode() === 'relay' || $target['provider'] === 'fcm';
        [$code, $body, $error] = $relay ? $this->sendViaRelay($target, $payload) : $this->sendDirect($target, $payload);

        $reason = (string)(json_decode((string)$body, true)['reason'] ?? $error);
        $this->lastResult = $code > 0 ? trim("HTTP {$code} {$reason}") : $reason;
        if ($code === 200) {
            return 'ok';
        }
        $short = substr($target['token'], 0, 8);
        $via = $relay ? 'Push relay' : 'APNs';
        $hint = $relay ? self::relayHint($reason) : '';
        if ($hint !== '') {
            $this->lastResult .= " ({$hint})";
        }
        SystemMessages::sysLogMsg(self::LOG_TAG, "{$via} refused push to {$short}…: {$this->lastResult}", LOG_WARNING);

        if (!$relay && ($reason === 'ExpiredProviderToken' || $reason === 'InvalidProviderToken')) {
            @unlink(self::jwtCachePath());
        }
        if ($code === 410) {
            return 'gone';
        }
        if (in_array($reason, ['BadDeviceToken', 'Unregistered', 'DeviceTokenNotForTopic'], true)) {
            return 'invalid';
        }
        return 'error';
    }

    /** @return array{0:int,1:string,2:string} HTTP code, body, error */
    private function sendDirect(array $target, array $payload): array
    {
        try {
            $jwt = $this->providerToken();
        } catch (\Throwable $e) {
            SystemMessages::sysLogMsg(self::LOG_TAG, 'APNs key error: ' . $e->getMessage(), LOG_ERR);
            return [0, '', 'APNs key error: ' . $e->getMessage()];
        }

        $host = $target['provider'] === 'apns.dev' ? 'api.sandbox.push.apple.com' : 'api.push.apple.com';
        $json = (string)json_encode($payload);
        if (self::curlHasHttp2()) {
            return self::postWithCurl($host, $target, $jwt, $json);
        }
        // MikoPBX's libcurl is often built without HTTP/2, which APNs requires: use the bundled helper.
        return self::postWithHelper($host, $target, $jwt, $json);
    }

    // MARK: - Push relay

    /** What to do about the relay's own refusals (push-relay/README.md, "API"), for the log. */
    public static function relayHint(string $reason): string
    {
        return match ($reason) {
            'KeyRequired'       => 'the relay needs this PBX registered: Simple Sip Phone module page, Push relay account, Register this PBX',
            'BadKey'            => 'the relay doesn\'t know this PBX\'s key: register again, or use a key, under Push relay account on the module page',
            'PlanLimit'         => 'this phone is beyond the PBX\'s relay plan: see Push relay account (Plans and billing) on the module page',
            'EmailNotConfirmed' => 'confirm the relay account with the link it emailed, or Resend, under Push relay account on the module page',
            'Suspended'         => 'the relay account is suspended',
            default             => '',
        };
    }

    /** This PBX's relay key for the relay in use, or '' (pushes go without one). */
    public function relayKey(): string
    {
        return RelayAccount::keyFor($this->settings, $this->relayUrl());
    }

    /**
     * Logs what the relay says about this PBX's account (its Relay-Notice header): once, then again
     * only when it changes or after 6 hours, so every call doesn't repeat it.
     */
    private static function noteRelayNotice(string $notice): void
    {
        $file = sys_get_temp_dir() . '/sipphone-push-relay-notice';
        $last = is_file($file) ? (string)@file_get_contents($file) : '';
        [$at, $text] = array_pad(explode("\n", $last, 2), 2, '');
        if ($notice === '') {
            if ($last !== '') {
                @unlink($file);
            }
            return;
        }
        if ($text === $notice && time() - (int)$at < 6 * 3600) {
            return;
        }
        @file_put_contents($file, time() . "\n" . $notice);
        SystemMessages::sysLogMsg(self::LOG_TAG, "Push relay: {$notice}", LOG_WARNING);
    }

    /**
     * Posts the push to the relay, with the caller details encrypted for the phone. The relay
     * answers with APNs' own status code and reason, and turns FCM's answers into APNs' ones.
     *
     * @return array{0:int,1:string,2:string} HTTP code, body, error
     */
    private function sendViaRelay(array $target, array $payload): array
    {
        $extension = (string)($payload['extension'] ?? '');
        $type = ($payload['type'] ?? '') === 'cancel' ? 'cancel' : 'call';
        $callId = self::relayCallId((string)($payload['callId'] ?? ''));
        $caller = (string)($payload['caller'] ?? '');
        $enc = self::encryptForPhone($extension, [
            'caller'     => $caller,
            'callerName' => (string)($payload['callerName'] ?? $caller),
            'extension'  => $extension,
            'type'       => $type,
            'callId'     => $callId,
            'sentAt'     => (int)($payload['sentAt'] ?? time()),
        ]);
        if ($enc === null) {
            return [0, '', "extension {$extension} has no SIP password to encrypt the push with"];
        }
        if ($target['provider'] === 'fcm') {
            // Needs a relay that knows FCM (push-relay from January 2027): older ones refuse these fields (HTTP 400).
            $request = [
                'provider' => 'fcm',
                'token'    => (string)$target['token'],
                'project'  => (string)$target['topic'],
            ];
        } else {
            // Exactly what earlier versions sent, so any relay takes it.
            $request = [
                'token'       => (string)$target['token'],
                'environment' => $target['provider'] === 'apns.dev' ? 'sandbox' : 'production',
            ];
        }
        $request += [
            'type'   => $type,
            'callId' => $callId,
            'enc'    => $enc,
        ];

        $headers = ['content-type: application/json', 'user-agent: ModuleSipPhonePush'];
        $key = $this->relayKey();
        if ($key !== '') {
            $headers[] = 'authorization: Bearer ' . $key;
        }
        $notice = '';
        $ch = curl_init($this->relayUrl() . '/v1/push');
        curl_setopt_array($ch, [
            CURLOPT_POST           => true,
            CURLOPT_POSTFIELDS     => (string)json_encode($request),
            CURLOPT_HTTPHEADER     => $headers,
            CURLOPT_RETURNTRANSFER => true,
            CURLOPT_CONNECTTIMEOUT => 3,
            CURLOPT_TIMEOUT        => 8,
            // The relay's notes about this PBX's account, e.g. the day pushes without a key stop working.
            CURLOPT_HEADERFUNCTION => static function ($ch, string $line) use (&$notice): int {
                if (stripos($line, 'relay-notice:') === 0) {
                    $notice = trim(substr($line, strlen('relay-notice:')));
                }
                return strlen($line);
            },
        ]);
        $body = curl_exec($ch);
        $code = (int)curl_getinfo($ch, CURLINFO_HTTP_CODE);
        $error = curl_error($ch);
        curl_close($ch);
        if ($code === 0 && $error === '') {
            $error = 'push relay unreachable';
        }
        if ($code > 0) {
            self::noteRelayNotice($notice);
        }
        return [$code, (string)$body, $error];
    }

    /** "ok", or what went wrong reaching the relay's health check. */
    public function relayHealth(): string
    {
        $ch = curl_init($this->relayUrl() . '/healthz');
        curl_setopt_array($ch, [
            CURLOPT_RETURNTRANSFER => true,
            CURLOPT_CONNECTTIMEOUT => 3,
            CURLOPT_TIMEOUT        => 5,
            CURLOPT_HTTPHEADER     => ['user-agent: ModuleSipPhonePush'],
        ]);
        $body = trim((string)curl_exec($ch));
        $code = (int)curl_getinfo($ch, CURLINFO_HTTP_CODE);
        $error = curl_error($ch);
        curl_close($ch);
        if ($code === 200 && $body === 'ok') {
            return 'ok';
        }
        return $code > 0 ? "HTTP {$code}" : ($error !== '' ? $error : 'no answer');
    }

    /** The relay takes call ids of 1-64 characters from A-Z a-z 0-9 . _ - */
    public static function relayCallId(string $callId): string
    {
        $clean = substr((string)preg_replace('/[^A-Za-z0-9._-]/', '', $callId), 0, 64);
        return $clean !== '' ? $clean : 'call-' . time();
    }

    /**
     * Encrypts the fields for the extension's phone, or null if the extension has no SIP password.
     */
    public static function encryptForPhone(string $extension, array $fields): ?string
    {
        $peer = $extension === '' ? null : Sip::findFirst([
            'conditions' => "extension = :ext: AND type = 'peer'",
            'bind'       => ['ext' => $extension],
        ]);
        $secret = (string)($peer->secret ?? '');
        return $secret === '' ? null : self::seal($secret, $fields);
    }

    /**
     * AES-256-GCM with a key derived from the SIP password (HKDF-SHA256, no salt, info
     * "SipPhone push v1"). Returns base64 of nonce (12 bytes) || ciphertext || tag (16 bytes),
     * the layout of CryptoKit's AES.GCM.SealedBox(combined:).
     */
    public static function seal(string $password, array $fields): string
    {
        $key = hash_hkdf('sha256', $password, 32, self::ENCRYPTION_INFO);
        $nonce = random_bytes(12);
        $tag = '';
        $plain = (string)json_encode($fields, JSON_UNESCAPED_UNICODE | JSON_UNESCAPED_SLASHES);
        $cipher = openssl_encrypt($plain, 'aes-256-gcm', $key, OPENSSL_RAW_DATA, $nonce, $tag, '', 16);
        if ($cipher === false) {
            throw new \RuntimeException('encryption failed');
        }
        return base64_encode($nonce . $cipher . $tag);
    }

    private static function curlHasHttp2(): bool
    {
        return function_exists('curl_version') && defined('CURL_HTTP_VERSION_2_0') && defined('CURL_VERSION_HTTP2')
            && (curl_version()['features'] & CURL_VERSION_HTTP2);
    }

    /** @return array{0:int,1:string,2:string} HTTP code, body, error */
    private static function postWithCurl(string $host, array $target, string $jwt, string $json): array
    {
        $ch = curl_init("https://{$host}/3/device/{$target['token']}");
        curl_setopt_array($ch, [
            CURLOPT_HTTP_VERSION   => CURL_HTTP_VERSION_2_0,
            CURLOPT_POST           => true,
            CURLOPT_POSTFIELDS     => $json,
            CURLOPT_HTTPHEADER     => [
                'authorization: bearer ' . $jwt,
                'apns-topic: ' . $target['topic'],
                'apns-push-type: voip',
                'apns-priority: 10',
                'apns-expiration: 0',
                'content-type: application/json',
            ],
            CURLOPT_RETURNTRANSFER => true,
            CURLOPT_CONNECTTIMEOUT => 3,
            CURLOPT_TIMEOUT        => 5,
        ]);
        $body = curl_exec($ch);
        $code = (int)curl_getinfo($ch, CURLINFO_HTTP_CODE);
        $error = curl_error($ch);
        curl_close($ch);
        return [$code, (string)$body, $error];
    }

    /** The bundled apns-send binary for this CPU, made executable; null if there is none. */
    public static function helperPath(): ?string
    {
        $arch = match (php_uname('m')) {
            'x86_64', 'amd64' => 'amd64',
            'aarch64', 'arm64' => 'arm64',
            default => '',
        };
        $path = dirname(__DIR__) . "/bin/apns-send-{$arch}";
        if ($arch === '' || !is_file($path)) {
            return null;
        }
        if (!is_executable($path)) {
            @chmod($path, 0755);
        }
        return is_executable($path) ? $path : null;
    }

    /** @return array{0:int,1:string,2:string} HTTP code, body, error */
    private static function postWithHelper(string $host, array $target, string $jwt, string $json): array
    {
        $helper = self::helperPath();
        if ($helper === null) {
            return [0, '', 'libcurl has no HTTP/2 and no apns-send helper for ' . php_uname('m')];
        }
        $cmd = [$helper, $host, (string)$target['token'], (string)$target['topic']];
        $env = ['APNS_JWT' => $jwt, 'PATH' => '/usr/bin:/bin'];
        // Point Go at the same CA bundle PHP's OpenSSL uses, in case it's not in a standard place.
        $locations = function_exists('openssl_get_cert_locations') ? openssl_get_cert_locations() : [];
        foreach ([ini_get('curl.cainfo'), ini_get('openssl.cafile'), $locations['default_cert_file'] ?? ''] as $ca) {
            if (is_string($ca) && $ca !== '' && is_file($ca)) {
                $env['SSL_CERT_FILE'] = $ca;
                break;
            }
        }
        $proc = proc_open($cmd, [0 => ['pipe', 'r'], 1 => ['pipe', 'w'], 2 => ['pipe', 'w']], $pipes, null, $env);
        if (!is_resource($proc)) {
            return [0, '', 'could not start apns-send'];
        }
        fwrite($pipes[0], $json);
        fclose($pipes[0]);
        $out = (string)stream_get_contents($pipes[1]);
        $err = trim((string)stream_get_contents($pipes[2]));
        fclose($pipes[1]);
        fclose($pipes[2]);
        proc_close($proc);

        $parts = explode("\n", $out, 2);
        $code = ctype_digit(trim($parts[0])) ? (int)trim($parts[0]) : 0;
        return [$code, $parts[1] ?? '', $err !== '' ? $err : ($code === 0 ? 'apns-send failed' : '')];
    }

    // MARK: - APNs provider token (JWT, ES256)

    private function providerToken(): string
    {
        $teamId = trim((string)$this->settings->team_id);
        $keyId = trim((string)$this->settings->key_id);
        $cacheKey = $teamId . '/' . $keyId;

        $cache = @json_decode((string)@file_get_contents(self::jwtCachePath()), true);
        if (is_array($cache) && ($cache['key'] ?? '') === $cacheKey
            && time() - (int)($cache['iat'] ?? 0) < self::JWT_MAX_AGE) {
            return (string)$cache['jwt'];
        }

        $iat = time();
        $jwt = self::makeJwt($teamId, $keyId, (string)$this->settings->auth_key, $iat);
        @file_put_contents(self::jwtCachePath(), json_encode(['key' => $cacheKey, 'iat' => $iat, 'jwt' => $jwt]));
        @chmod(self::jwtCachePath(), 0600);
        return $jwt;
    }

    private static function jwtCachePath(): string
    {
        return sys_get_temp_dir() . '/ModuleSipPhonePush-apns-jwt.json';
    }

    public static function makeJwt(string $teamId, string $keyId, string $authKey, int $iat): string
    {
        $header = self::base64url(json_encode(['alg' => 'ES256', 'kid' => $keyId]));
        $claims = self::base64url(json_encode(['iss' => $teamId, 'iat' => $iat]));
        $key = openssl_pkey_get_private(self::normalizePem($authKey));
        if ($key === false) {
            throw new \RuntimeException('the .p8 auth key could not be read');
        }
        if (!openssl_sign("{$header}.{$claims}", $der, $key, OPENSSL_ALGO_SHA256)) {
            throw new \RuntimeException('signing failed');
        }
        return "{$header}.{$claims}." . self::base64url(self::derToRaw($der));
    }

    /** Accepts the .p8 file as pasted, with or without its BEGIN/END lines. */
    public static function normalizePem(string $key): string
    {
        $body = preg_replace('/-----[^-]+-----|\s+/', '', $key);
        return "-----BEGIN PRIVATE KEY-----\n" . chunk_split($body, 64, "\n") . "-----END PRIVATE KEY-----\n";
    }

    /** OpenSSL returns an ASN.1 DER ECDSA signature; JWT ES256 wants raw r||s (64 bytes). */
    public static function derToRaw(string $der): string
    {
        $offset = 2;
        if (ord($der[1]) & 0x80) {
            $offset += ord($der[1]) & 0x7f;
        }
        $raw = '';
        for ($i = 0; $i < 2; $i++) {
            if (ord($der[$offset]) !== 0x02) {
                throw new \RuntimeException('unexpected signature format');
            }
            $length = ord($der[$offset + 1]);
            $int = ltrim(substr($der, $offset + 2, $length), "\x00");
            $raw .= str_pad($int, 32, "\x00", STR_PAD_LEFT);
            $offset += 2 + $length;
        }
        return $raw;
    }

    private static function base64url(string $data): string
    {
        return rtrim(strtr(base64_encode($data), '+/', '-_'), '=');
    }
}
