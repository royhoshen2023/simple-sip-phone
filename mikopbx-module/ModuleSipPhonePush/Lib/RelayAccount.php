<?php

namespace Modules\ModuleSipPhonePush\Lib;

use MikoPBX\Common\Models\PbxSettings;
use Modules\ModuleSipPhonePush\Models\ModuleSipPhonePush;

/**
 * This PBX's account with the SipPhone push relay (push-relay/README.md, "Accounts" in the app's
 * repository). Registering gets a key, which the module keeps and sends with every push
 * (PushSender::sendViaRelay). The relay keeps only the key's hash, so the key is never shown again:
 * a lost key is replaced with New key.
 *
 * Each method answers ['ok' => true, ...] or ['ok' => false, 'error' => <message key in Messages/en.php>,
 * 'detail' => <what the relay or curl said>].
 */
final class RelayAccount
{
    public const KEY_PATTERN = '/^ssr_[A-Za-z0-9_-]{43}$/';

    private ModuleSipPhonePush $settings;
    private string $relayUrl;

    public function __construct()
    {
        $settings = ModuleSipPhonePush::findFirst();
        if ($settings === null) {
            $settings = new ModuleSipPhonePush();
            $settings->wait_seconds = 20;
        }
        $this->settings = $settings;
        $this->relayUrl = (new PushSender())->relayUrl();
    }

    public function relayUrl(): string
    {
        return $this->relayUrl;
    }

    /** The key for the relay at $relayUrl, or '' (none, or one for another relay address). */
    public static function keyFor(?ModuleSipPhonePush $settings, string $relayUrl): string
    {
        $key = trim((string)($settings->relay_key ?? ''));
        $for = rtrim(trim((string)($settings->relay_key_url ?? '')), '/');
        return $key !== '' && $for === $relayUrl ? $key : '';
    }

    private function key(): string
    {
        return self::keyFor($this->settings, $this->relayUrl);
    }

    /**
     * What the page shows: state 'registered' (with the account), 'unregistered' (with the relay's
     * keyless date and free plan), 'bad-key' (the relay doesn't know the stored key), 'no-accounts' (a
     * relay without accounts: nothing to do) or 'unreachable'.
     */
    public function status(): array
    {
        $base = ['ok' => true, 'relay' => $this->relayUrl];
        $key = $this->key();
        if ($key !== '') {
            [$code, $json, $error] = $this->call('GET', '/v1/account', null, $key);
            if ($code === 200 && is_array($json)) {
                return $base + ['state' => 'registered'] + self::accountFields($json);
            }
            if ($code === 401) {
                return $base + ['state' => 'bad-key', 'email' => (string)$this->settings->relay_email] + $this->info();
            }
            return $base + ['state' => 'unreachable', 'detail' => self::describe($code, $json, $error)];
        }
        $info = $this->info();
        if (isset($info['unreachable'])) {
            return $base + ['state' => 'unreachable', 'detail' => $info['unreachable']];
        }
        $other = rtrim(trim((string)$this->settings->relay_key_url), '/');
        return $base + [
            'state'      => ($info['accounts'] ?? false) ? 'unregistered' : 'no-accounts',
            'email'      => (string)$this->settings->relay_email,
            'otherRelay' => trim((string)$this->settings->relay_key) !== '' && $other !== $this->relayUrl ? $other : '',
        ] + $info;
    }

    /** GET /v1/info: whether the relay has accounts, its keyless date and the plan new accounts get. */
    private function info(): array
    {
        [$code, $json, $error] = $this->call('GET', '/v1/info', null);
        if ($code === 404) {
            return ['accounts' => false];   // a relay from before accounts (December 2026)
        }
        if ($code !== 200 || !is_array($json)) {
            return ['unreachable' => self::describe($code, $json, $error)];
        }
        return [
            'accounts'     => (bool)($json['accounts'] ?? false),
            'keylessUntil' => (string)($json['keylessUntil'] ?? ''),
            'signupPlan'   => (string)($json['signupPlan']['name'] ?? ''),
            'signupPhones' => (int)($json['signupPlan']['phoneLimit'] ?? 0),
        ];
    }

    private static function accountFields(array $json): array
    {
        $notices = [];
        foreach ((array)($json['notices'] ?? []) as $notice) {
            $notices[] = (string)$notice;
        }
        return [
            'account'    => (int)($json['account'] ?? 0),
            'email'      => (string)($json['email'] ?? ''),
            'label'      => (string)($json['label'] ?? ''),
            'plan'       => (string)($json['plan'] ?? ''),
            'phones'     => (int)($json['phones'] ?? 0),
            'phoneLimit' => (int)($json['phoneLimit'] ?? 0),
            'confirmed'  => (bool)($json['confirmed'] ?? false),
            'suspended'  => (bool)($json['suspended'] ?? false),
            'confirmBy'  => (string)($json['confirmBy'] ?? ''),
            'graceUntil' => (string)($json['graceUntil'] ?? ''),
            'notices'    => $notices,
            'billing'    => self::billingFields($json['billing'] ?? null),
        ];
    }

    /**
     * The account's subscription, from a relay that sells plans (module 1.15): null when it sells none.
     * status is 'none' or the subscription's (active, trialing, past_due); with one, its plan,
     * interval (month or year), phones (the per-phone plan) and the date it renews, ends or pauses.
     */
    private static function billingFields(mixed $billing): ?array
    {
        if (!is_array($billing)) {
            return null;
        }
        return [
            'status'        => (string)($billing['status'] ?? 'none'),
            'plan'          => (string)($billing['plan'] ?? ''),
            'interval'      => (string)($billing['interval'] ?? ''),
            'phones'        => (int)($billing['phones'] ?? 0),
            'renews'        => (string)($billing['renews'] ?? ''),
            'ends'          => (string)($billing['ends'] ?? ''),
            'pauses'        => (string)($billing['pauses'] ?? ''),
            'subscriptions' => (int)($billing['subscriptions'] ?? 1),
        ];
    }

    /**
     * A link to this PBX's plans page at the relay, where its owner buys or changes a plan (outside the
     * apps, which never show prices). It works for a day.
     */
    public function billingLink(): array
    {
        $key = $this->key();
        if ($key === '') {
            return self::fail('module_sipphonepush_RelayErrNotRegistered');
        }
        [$code, $json, $error] = $this->call('POST', '/v1/account/billing-link', [], $key);
        $url = (string)($json['url'] ?? '');
        if ($code !== 200) {
            return $this->failFrom($code, $json, $error);
        }
        // The relay's plans page (at its PUBLIC_URL, which can differ from the relay address), nothing else.
        if (!preg_match('~^https://[^/\s"\'<>]+/v1/billing\?t=[A-Za-z0-9_-]+$~', $url)) {
            return self::fail('module_sipphonepush_RelayErrOther', 'no plans page link in the answer');
        }
        return ['ok' => true, 'url' => $url, 'expires' => (string)($json['expires'] ?? '')];
    }

    /** Registers this PBX with the email address and keeps the key the relay answers with. */
    public function register(string $email): array
    {
        $email = trim($email);
        if (filter_var($email, FILTER_VALIDATE_EMAIL) === false) {
            return self::fail('module_sipphonepush_RelayErrEmail');
        }
        if ($this->key() !== '') {
            return self::fail('module_sipphonepush_RelayErrAlready');
        }
        [$code, $json, $error] = $this->call('POST', '/v1/accounts', ['email' => $email, 'label' => self::pbxLabel()]);
        $key = (string)($json['key'] ?? '');
        if ($code !== 201 || !preg_match(self::KEY_PATTERN, $key)) {
            return $this->failFrom($code, $json, $error);
        }
        $this->settings->relay_email = $email;
        if (!$this->keep($key)) {
            return self::fail('module_sipphonepush_RelayErrSave', $key);
        }
        return ['ok' => true, 'emailSending' => (bool)($json['emailSending'] ?? false)];
    }

    /** Emails a new confirmation link, to the account's address or a new one. */
    public function sendLink(string $email): array
    {
        $key = $this->key();
        if ($key === '') {
            return self::fail('module_sipphonepush_RelayErrNotRegistered');
        }
        $email = trim($email);
        if (filter_var($email, FILTER_VALIDATE_EMAIL) === false) {
            return self::fail('module_sipphonepush_RelayErrEmail');
        }
        [$code, $json, $error] = $this->call('POST', '/v1/account/email', ['email' => $email], $key);
        if ($code !== 200) {
            return $this->failFrom($code, $json, $error);
        }
        return ['ok' => true, 'emailSending' => (bool)($json['emailSending'] ?? false)];
    }

    /** Replaces the key: the relay stops taking the old one. */
    public function newKey(): array
    {
        $key = $this->key();
        if ($key === '') {
            return self::fail('module_sipphonepush_RelayErrNotRegistered');
        }
        [$code, $json, $error] = $this->call('POST', '/v1/account/key', [], $key);
        $newKey = (string)($json['key'] ?? '');
        if ($code !== 200 || !preg_match(self::KEY_PATTERN, $newKey)) {
            return $this->failFrom($code, $json, $error);
        }
        if (!$this->keep($newKey)) {
            return self::fail('module_sipphonepush_RelayErrSave', $newKey);
        }
        return ['ok' => true];
    }

    /** Uses a key given by the relay's operator, after checking that the relay knows it. */
    public function useKey(string $key): array
    {
        $key = trim($key);
        if (!preg_match(self::KEY_PATTERN, $key)) {
            return self::fail('module_sipphonepush_RelayErrKeyFormat');
        }
        [$code, $json, $error] = $this->call('GET', '/v1/account', null, $key);
        if ($code !== 200 || !is_array($json)) {
            return $this->failFrom($code, $json, $error);
        }
        $this->settings->relay_email = (string)($json['email'] ?? '');
        return $this->keep($key) ? ['ok' => true] : self::fail('module_sipphonepush_RelayErrSave', $key);
    }

    /** Deletes the account at the relay (if it still has it) and forgets the key. */
    public function remove(): array
    {
        $key = $this->key();
        if ($key !== '') {
            [$code, $json, $error] = $this->call('DELETE', '/v1/account', null, $key);
            if ($code !== 200 && $code !== 401) {
                return $this->failFrom($code, $json, $error);
            }
        }
        $this->settings->relay_key = '';
        $this->settings->relay_key_url = '';
        return $this->settings->save() ? ['ok' => true] : self::fail('module_sipphonepush_RelayErrSettings');
    }

    private function keep(string $key): bool
    {
        $this->settings->relay_key = $key;
        $this->settings->relay_key_url = $this->relayUrl;
        return $this->settings->save();
    }

    /** The PBX's name in MikoPBX (General settings), else its host name: how the relay's owner tells PBXs apart. */
    private static function pbxLabel(): string
    {
        $name = '';
        try {
            $name = trim((string)PbxSettings::getValueByKey('PBXName'));
        } catch (\Throwable $e) {
            // An older or newer MikoPBX without this setting: use the host name.
        }
        return $name !== '' ? $name : (string)gethostname();   // the relay keeps the first 64 characters
    }

    private static function fail(string $error, string $detail = ''): array
    {
        return ['ok' => false, 'error' => $error, 'detail' => $detail];
    }

    /** Turns the relay's refusal into a message key. */
    private function failFrom(int $code, ?array $json, string $error): array
    {
        $reason = (string)($json['reason'] ?? '');
        $message = match (true) {
            $code === 0                      => 'module_sipphonepush_RelayErrUnreachable',
            $reason === 'BillingOff'         => 'module_sipphonepush_RelayErrBillingOff',
            $reason === 'ActiveSubscription' => 'module_sipphonepush_RelayErrActiveSubscription',
            $code === 404                    => 'module_sipphonepush_RelayErrNoAccounts',
            $reason === 'BadKey'             => 'module_sipphonepush_RelayErrBadKey',
            $reason === 'TooManyRequests'    => 'module_sipphonepush_RelayErrTooMany',
            str_starts_with($reason, 'BadRequest') => 'module_sipphonepush_RelayErrEmail',
            $reason === 'AccountsUnavailable' => 'module_sipphonepush_RelayErrNoAccounts',
            default                          => 'module_sipphonepush_RelayErrOther',
        };
        return self::fail($message, self::describe($code, $json, $error));
    }

    private static function describe(int $code, ?array $json, string $error): string
    {
        if ($code === 0) {
            return $error !== '' ? $error : 'no answer';
        }
        $reason = (string)($json['reason'] ?? '');
        return trim("HTTP {$code} {$reason}");
    }

    /** @return array{0:int,1:?array,2:string} HTTP code, decoded JSON (null if none), curl error */
    private function call(string $method, string $path, ?array $body, string $key = ''): array
    {
        $headers = ['user-agent: ModuleSipPhonePush', 'accept: application/json'];
        if ($key !== '') {
            $headers[] = 'authorization: Bearer ' . $key;
        }
        $ch = curl_init($this->relayUrl . $path);
        $options = [
            CURLOPT_CUSTOMREQUEST  => $method,
            CURLOPT_RETURNTRANSFER => true,
            CURLOPT_CONNECTTIMEOUT => 5,
            CURLOPT_TIMEOUT        => 15,
        ];
        if ($body !== null) {
            $headers[] = 'content-type: application/json';
            $options[CURLOPT_POSTFIELDS] = $body === [] ? '{}' : (string)json_encode($body);
        }
        $options[CURLOPT_HTTPHEADER] = $headers;
        curl_setopt_array($ch, $options);
        $raw = curl_exec($ch);
        $code = (int)curl_getinfo($ch, CURLINFO_HTTP_CODE);
        $error = curl_error($ch);
        curl_close($ch);
        $json = json_decode((string)$raw, true);
        return [$code, is_array($json) ? $json : null, $error];
    }
}
