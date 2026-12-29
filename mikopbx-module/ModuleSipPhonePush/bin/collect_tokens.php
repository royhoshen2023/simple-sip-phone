<?php

/**
 * Cron (every minute): remembers push tokens from current registrations of all extensions,
 * so a phone can still be woken after its registration has expired. Also makes sure extensions that
 * use the app run without qualify and accept a 7-day registration, so they stay online while the app sleeps,
 * and shows them as free while a push can wake the app (WakeState).
 */

use MikoPBX\Common\Models\Sip;
use MikoPBX\Core\System\Processes;
use MikoPBX\Core\System\Util;
use MikoPBX\Core\System\SystemMessages;
use Modules\ModuleSipPhonePush\Lib\PushSender;
use Modules\ModuleSipPhonePush\Lib\SipPhonePushConf;
use Modules\ModuleSipPhonePush\Lib\WakeState;

require_once 'Globals.php';

try {
    $peers = Sip::find([
        'conditions' => 'type = :type: AND (disabled IS NULL OR disabled <> :disabled:)',
        'bind'       => ['type' => 'peer', 'disabled' => '1'],
        'columns'    => 'extension',
    ]);
    $extensions = [];
    foreach ($peers as $peer) {
        $extension = (string)$peer->extension;
        if ($extension !== '') {
            PushSender::rememberTokens($extension, PushSender::getContacts($extension));
            $extensions[] = $extension;
        }
    }

    // Extensions whose iPhone app a push can wake show as free (presence, BLF, queues), also once
    // their registration has run out.
    WakeState::refresh($extensions, (new PushSender())->isConfigured());

    // Extensions that use the iPhone app should run without qualify and accept a 7-day registration
    // (see SipPhonePushConf), so they stay online while iOS suspends the app. Check what Asterisk is
    // actually using and regenerate pjsip.conf if it doesn't match yet (first use of the app, or the
    // module was just installed or updated). At most once an hour, so a PBX that ignores the settings
    // isn't reloaded every minute.
    if ((new PushSender())->isConfigured()
        && method_exists(\MikoPBX\Core\Asterisk\Configs\SIPConf::class, 'reload')) {
        $asterisk = Util::which('asterisk');
        $pending = [];
        foreach (PushSender::extensionsWithTokens() as $extension) {
            if (!preg_match('/^[0-9A-Za-z_\-]+$/', $extension)) {
                continue;
            }
            $out = [];
            Processes::mwExec("{$asterisk} -rx 'pjsip show aor {$extension}'", $out);
            $aor = implode("\n", $out);
            $qualifyOn = preg_match('/qualify_frequency\s*:\s*(\d+)/', $aor, $m) && (int)$m[1] !== 0;
            $shortLimit = preg_match('/maximum_expiration\s*:\s*(\d+)/', $aor, $m)
                && (int)$m[1] !== SipPhonePushConf::APP_MAX_EXPIRATION;
            if ($qualifyOn || $shortLimit) {
                $pending[] = $extension;
            }
        }
        $stamp = sys_get_temp_dir() . '/sipphone-push-reload';
        $last = is_file($stamp) ? (int)file_get_contents($stamp) : 0;
        if ($pending !== [] && time() - $last > 3600) {
            file_put_contents($stamp, (string)time());
            SystemMessages::sysLogMsg(PushSender::LOG_TAG,
                'Stay-online settings not applied yet for iPhone extensions ' . implode(', ', $pending)
                . ', reloading PJSIP', LOG_WARNING);
            \MikoPBX\Core\Asterisk\Configs\SIPConf::reload();
        }
    }
} catch (\Throwable $e) {
    SystemMessages::sysLogMsg(PushSender::LOG_TAG, 'Token collection failed: ' . $e->getMessage(), LOG_WARNING);
}
