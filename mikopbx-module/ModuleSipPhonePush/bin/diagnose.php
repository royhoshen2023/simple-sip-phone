<?php

/**
 * Prints what the module sees, for troubleshooting over SSH:
 *
 *   php -f bin/diagnose.php                 overview of all extensions that use the app
 *   php -f bin/diagnose.php 201             the same, plus extension 201's live contacts
 *   php -f bin/diagnose.php 201 push        also sends a test call push (the iPhone rings for ~25 s)
 *   php -f bin/diagnose.php 201 reload      also regenerates pjsip.conf and the dialplan, and shows the result
 */

use MikoPBX\Core\System\Processes;
use MikoPBX\Core\System\Util;
use Modules\ModuleSipPhonePush\Lib\AsteriskCli;
use Modules\ModuleSipPhonePush\Lib\DoNotDisturb;
use Modules\ModuleSipPhonePush\Lib\PushSender;
use Modules\ModuleSipPhonePush\Lib\RecordingAccess;
use Modules\ModuleSipPhonePush\Lib\RelayAccount;
use Modules\ModuleSipPhonePush\Lib\SipPhonePushConf;
use Modules\ModuleSipPhonePush\Lib\WakeState;

require_once 'Globals.php';

$extension = preg_replace('/[^0-9A-Za-z_\-]/', '', $argv[1] ?? '');
$action = $argv[2] ?? '';
$asterisk = Util::which('asterisk');

function line(string $label, string $value): void
{
    printf("%-28s %s\n", $label . ':', $value);
}

function aorSettings(string $asterisk, string $ext): string
{
    $out = [];
    Processes::mwExec("{$asterisk} -rx 'pjsip show aor {$ext}'", $out);
    $found = [];
    foreach ($out as $row) {
        if (preg_match('/^\s*(qualify_frequency|remove_unavailable|maximum_expiration)\s*:\s*(\S+)/', $row, $m)) {
            $found[] = "{$m[1]}={$m[2]}";
        }
    }
    return $found ? implode(', ', $found) : '(no such AOR)';
}

/** What presence and BLF show for the extension: its hint's state (Idle, Unavailable, InUse...). */
function hintState(string $asterisk, string $ext): string
{
    $out = [];
    Processes::mwExec("{$asterisk} -rx 'core show hint {$ext}'", $out);
    foreach ($out as $row) {
        if (str_starts_with(trim($row), "{$ext}@") && preg_match('/State:\s*(\S+)/', $row, $m)) {
            return $m[1];
        }
    }
    return '(no hint)';
}

$sender = new PushSender();
echo "== ModuleSipPhonePush diagnostics ==\n";
if ($sender->mode() === 'relay') {
    line('Pushes sent via', 'SipPhone push relay, ' . $sender->relayUrl());
    $health = $sender->relayHealth();
    line('Relay reachable', $health === 'ok' ? 'yes' : "NO ({$health}: the PBX must reach it over HTTPS, port 443)");
} else {
    line('Pushes sent via', "this PBX's own APNs key");
    line('APNs key configured', $sender->isConfigured() ? 'yes' : 'NO (enter Team ID, Key ID and .p8 key in the module settings)');
    $http2 = function_exists('curl_version') && defined('CURL_VERSION_HTTP2') && (curl_version()['features'] & CURL_VERSION_HTTP2);
    line('PHP libcurl HTTP/2', $http2 ? 'yes' : 'no (the bundled helper is used)');
    line('CPU', php_uname('m'));
    line('apns-send helper', PushSender::helperPath() ?? 'MISSING');
}
// Android phones always use the relay, so its account matters in both modes.
$account = (new RelayAccount())->status();
line('Relay account', match ($account['state']) {
    'registered'   => sprintf('account %d, plan %s, %s, email %s%s', $account['account'], $account['plan'],
        $account['phoneLimit'] > 0 ? "{$account['phones']} of {$account['phoneLimit']} phones" : "{$account['phones']} phones",
        $account['confirmed'] ? 'confirmed' : 'NOT confirmed', $account['suspended'] ? ', SUSPENDED' : ''),
    'unregistered' => 'not registered: ' . ($account['keylessUntil'] !== ''
        ? "pushes work without it until {$account['keylessUntil']}"
        : 'pushes work without it for now') . ' (module page, Push relay account)',
    'bad-key'      => 'the relay doesn\'t know the stored key: register again on the module page',
    'no-accounts'  => 'none needed (this relay has no accounts)',
    default        => "unknown: the relay couldn't be asked ({$account['detail']})",
});
$billing = $account['billing'] ?? null;
if (is_array($billing)) {
    line('  subscription', $billing['status'] === 'none' ? 'none' : sprintf('%s, %s%s, %s%s', $billing['plan'],
        $billing['interval'] === 'year' ? 'yearly' : 'monthly',
        $billing['phones'] > 0 ? ", {$billing['phones']} phones" : '', $billing['status'],
        $billing['ends'] !== '' ? ", ends {$billing['ends']}" : ($billing['renews'] !== '' ? ", renews {$billing['renews']}" : '')));
}
foreach ($account['notices'] ?? [] as $notice) {
    line('  relay says', $notice);
}
line('Module overrides hook', method_exists(SipPhonePushConf::class, 'overridePJSIPOptions') ? 'present' : 'MISSING');
line('Dialplan', SipPhonePushConf::dialplanIsCurrent()
    ? 'current (dialplan ' . SipPhonePushConf::dialplanMark() . ')'
    : 'OUTDATED: Asterisk runs an older [sipphone-push]; the cron regenerates it within a minute, or run "diagnose.php <extension> reload"');

line('Recordings in the app', RecordingAccess::describe());

$stamp = sys_get_temp_dir() . '/sipphone-push-reload';
line('Last automatic reload', is_file($stamp) ? date('Y-m-d H:i:s', (int)file_get_contents($stamp)) : 'never');
$stamp = sys_get_temp_dir() . '/sipphone-push-dialplan-reload';
line('Last dialplan reload', is_file($stamp) ? date('Y-m-d H:i:s', (int)file_get_contents($stamp)) : 'never');

echo "\n== Extensions with a push token (use the app) ==\n";
$apps = PushSender::extensionsWithTokens();
if ($apps === []) {
    echo "(none yet: register the app on a real iPhone, or an Android phone with a push-enabled build, then wait a minute)\n";
}
$conf = new SipPhonePushConf();
foreach ($apps as $ext) {
    $override = $conf->overridePJSIPOptions($ext, ['type' => 'aor', 'qualify_frequency' => '60',
        'remove_unavailable' => 'yes', 'maximum_expiration' => '3600']);
    line($ext, 'Asterisk: ' . aorSettings($asterisk, $ext)
        . ' | module wants: qualify_frequency=' . $override['qualify_frequency']
        . ', maximum_expiration=' . $override['maximum_expiration']);
    foreach (PushSender::storedTargets($ext) as $t) {
        line('  token', substr($t['token'], 0, 8) . "… {$t['provider']} {$t['topic']}");
    }
    line('  shown as', WakeState::describe($ext) . ' | hint: ' . hintState($asterisk, $ext));
}

if ($extension !== '') {
    echo "\n== Do Not Disturb ==\n";
    line($extension, DoNotDisturb::isOn($extension)
        ? 'ON (no push; calls go to its "on busy" forwarding, or the caller hears busy)'
        : 'off');
    line('app API', AsteriskCli::managerWorks()
        ? 'reaches Asterisk (Manager on 127.0.0.1)'
        : 'CAN\'T reach Asterisk: the app can\'t read or change Do Not Disturb (see the log)');

    echo "\n== Recordings in the app ==\n";
    line($extension, match (RecordingAccess::state($extension)) {
        RecordingAccess::ON  => 'can play the recordings of its own calls',
        RecordingAccess::OFF => 'no: recordings are turned off for all extensions',
        default              => 'no: not chosen for recordings ("Which extensions" in the module settings)',
    });

    echo "\n== Live contacts of {$extension} ==\n";
    $contacts = PushSender::getContacts($extension);
    if ($contacts === []) {
        echo "(not registered)\n";
    }
    foreach ($contacts as $c) {
        $p = PushSender::parsePushParams($c['uri']);
        echo preg_replace('/pn-prid=[^;]*/', 'pn-prid=…', $c['uri']) . "\n";
        line('  push params', $p ? "{$p['provider']} " . substr($p['token'], 0, 8) . "… {$p['topic']}"
            : 'none (not the SipPhone app, the iPhone Simulator, or an Android build without push)');
    }
    PushSender::rememberTokens($extension, $contacts);
}

if ($extension !== '' && $action === 'push') {
    echo "\n== Test push to {$extension} ==\n";
    $targets = PushSender::storedTargets($extension);
    if ($targets === []) {
        echo "No push token for {$extension}.\n";
    }
    $payload = ['aps' => new \stdClass(), 'type' => 'call', 'callId' => 'test-' . time(), 'extension' => $extension,
                'caller' => 'test', 'callerName' => 'SipPhone test', 'sentAt' => time()];
    foreach ($targets as $t) {
        $result = $sender->send($t, $payload);
        line(substr($t['token'], 0, 8) . '…', "{$result} ({$sender->lastResult})"
            . ($result === 'gone' ? ': the app is no longer on that phone; the next call removes its registration' : ''));
    }
}

if ($extension !== '' && $action === 'reload') {
    echo "\n== Regenerating pjsip.conf and the dialplan ==\n";
    \MikoPBX\Core\Asterisk\Configs\SIPConf::reload();
    \MikoPBX\Core\Asterisk\Configs\ExtensionsConf::reload();
    sleep(2);
    line($extension, aorSettings($asterisk, $extension));
    line('Dialplan', SipPhonePushConf::dialplanIsCurrent() ? 'current' : 'STILL OUTDATED');
}
