<?php

namespace Modules\ModuleSipPhonePush\Lib;

use MikoPBX\Core\System\Processes;
use MikoPBX\Core\System\SystemMessages;
use MikoPBX\Core\System\Util;

/**
 * Shows extensions that use the iPhone app as free while a push can wake the app, also after their
 * registration has run out (the app asleep for days, or an app version that registers for an hour).
 *
 * MikoPBX puts Custom:<ext> into every extension's hint (PJSIP/<ext>&...&Custom:<ext>) and leaves it
 * to modules. Asterisk shows a hint in the "busiest" state of its parts, and NOT_INUSE ranks above
 * UNAVAILABLE but below ringing, in use and on hold. So with Custom:<ext> at NOT_INUSE, SIP presence
 * (the app's Extensions tab), desk phones' BLF and queues (which skip unavailable members) treat the
 * iPhone as free, and a call still shows as it happens. MikoPBX's own busy check before dialing
 * reads PJSIP/<ext>, not the hint, so dialing is unchanged.
 *
 * A push the phone didn't answer (switched off, no network) shows it unavailable again until it
 * registers. Do Not Disturb (see DoNotDisturb) shows the extension as busy, whether or not it uses
 * the app. A Custom state set by something else (another module) is left alone.
 */
final class WakeState
{
    private const FAMILY = 'SipPhonePush';
    private const OURS = 'devstate';    // devstate/<ext>: the Custom state this module set last
    private const FAILED = 'wakefail';  // wakefail/<ext>: latest registration expiry when a wake failed

    /** The phone didn't register after a push: show it unavailable until it registers again. */
    public static function wakeFailed(string $extension, array $contacts): void
    {
        if (!self::valid($extension)) {
            return;
        }
        self::cli('database put ' . self::FAMILY . ' ' . self::FAILED . "/{$extension} " . self::latestExpiry($contacts));
        self::refresh([$extension]);
    }

    /**
     * Brings the extensions' Custom states up to date: the cron calls it every minute for all of them.
     * With $canWake false (pushes can't be sent), none is shown as free.
     *
     * @param string[] $extensions
     */
    public static function refresh(array $extensions, bool $canWake = true): void
    {
        $withApp = $canWake ? array_flip(PushSender::extensionsWithTokens()) : [];
        $dnd = DoNotDisturb::all();
        $db = self::dbEntries();
        $states = self::customStates();
        foreach ($extensions as $extension) {
            if (!self::valid($extension)) {
                continue;
            }
            $failed = $db[self::FAILED . "/{$extension}"] ?? null;
            if ($failed !== null && (!isset($withApp[$extension])
                    || self::latestExpiry(PushSender::getContacts($extension)) > (int)$failed)) {
                // The phone registered since the failed wake (or the app is gone): forget it.
                self::cli('database del ' . self::FAMILY . ' ' . self::FAILED . "/{$extension}");
                $failed = null;
            }
            $want = match (true) {
                isset($dnd[$extension])       => 'BUSY',
                !isset($withApp[$extension])  => 'UNKNOWN',
                $failed === null              => 'NOT_INUSE',
                default                       => 'UNAVAILABLE',
            };
            $current = $states[$extension] ?? 'UNKNOWN';
            $ours = $db[self::OURS . "/{$extension}"] ?? null;
            if ($ours === null && ($want === 'NOT_INUSE' || $want === 'UNAVAILABLE') && $current === $want) {
                // Already what this module sets, but its note is gone (an update can lose it): take the
                // state back, so failed wakes, the API's free status and turning the module off work again.
                // Not BUSY: another module may show its own Do Not Disturb that way.
                self::cli('database put ' . self::FAMILY . ' ' . self::OURS . "/{$extension} {$want}");
                continue;
            }
            if (($current !== 'UNKNOWN' && $current !== $ours) || $current === $want) {
                continue;   // someone else's state, or nothing to change
            }
            self::cli("devstate change Custom:{$extension} {$want}");
            self::cli($want === 'UNKNOWN'
                ? 'database del ' . self::FAMILY . ' ' . self::OURS . "/{$extension}"
                : 'database put ' . self::FAMILY . ' ' . self::OURS . "/{$extension} {$want}");
            SystemMessages::sysLogMsg(PushSender::LOG_TAG, "Extension {$extension} shown as " . match ($want) {
                'BUSY'        => 'busy: Do Not Disturb is on',
                'NOT_INUSE'   => 'free: its iPhone app can be woken by a push',
                'UNAVAILABLE' => 'unavailable: its iPhone didn\'t answer the last push',
                default       => 'by its registration only again',
            }, LOG_INFO);
        }
    }

    /** @return array<string, bool> extensions shown as free because a push can wake them */
    public static function wakeable(): array
    {
        $result = [];
        foreach (self::dbEntries() as $key => $value) {
            if ($value === 'NOT_INUSE' && str_starts_with($key, self::OURS . '/')) {
                $result[substr($key, strlen(self::OURS) + 1)] = true;
            }
        }
        return $result;
    }

    /** The module was turned off: give the extensions back their own state. */
    public static function resetAll(): void
    {
        $states = self::customStates();
        $entries = self::dbEntries();
        // Notes first, then states: a cron run in between then can't leave a state set with no note.
        self::cli('database deltree ' . self::FAMILY);
        foreach ($entries as $key => $value) {
            $extension = substr($key, strlen(self::OURS) + 1);
            if (str_starts_with($key, self::OURS . '/') && self::valid($extension)
                && ($states[$extension] ?? null) === $value) {
                self::cli("devstate change Custom:{$extension} UNKNOWN");
            }
        }
    }

    /** For diagnose.php: what this module set for the extension, and why. */
    public static function describe(string $extension): string
    {
        $db = self::dbEntries();
        $state = self::customStates()[$extension] ?? 'UNKNOWN';
        $text = "Custom:{$extension} = {$state}";
        $ours = $db[self::OURS . "/{$extension}"] ?? null;
        if ($ours === 'BUSY') {
            $text .= ' (Do Not Disturb: shown as busy, calls go to its "on busy" forwarding)';
        } elseif (isset($db[self::FAILED . "/{$extension}"])) {
            $text .= " (the iPhone didn't answer the last push; free again once it registers)";
        } elseif ($ours === 'NOT_INUSE') {
            $text .= ' (set by this module: shown as free, a push wakes the app)';
        }
        return $text;
    }

    private static function latestExpiry(array $contacts): int
    {
        $latest = 0;
        foreach ($contacts as $contact) {
            $latest = max($latest, (int)($contact['expire'] ?? 0));
        }
        return $latest;
    }

    /** @return array<string, string> key below the family (devstate/201) => value */
    private static function dbEntries(): array
    {
        $entries = [];
        foreach (self::cli('database show ' . self::FAMILY) as $line) {
            if (preg_match('~^/' . self::FAMILY . '/(\S+)\s*:\s*(\S*)~', trim($line), $m)) {
                $entries[$m[1]] = $m[2];
            }
        }
        return $entries;
    }

    /** @return array<string, string> extension => Custom device state, for the ones that are set */
    private static function customStates(): array
    {
        $states = [];
        foreach (self::cli('devstate list') as $line) {
            if (preg_match("~Name:\s*'Custom:([^']+)'\s+State:\s*'([A-Z_]+)'~", $line, $m)) {
                $states[$m[1]] = $m[2];
            }
        }
        return $states;
    }

    /** Extension numbers go into CLI commands: digits and letters only. */
    private static function valid(string $extension): bool
    {
        return preg_match('/^[0-9A-Za-z]+$/', $extension) === 1;
    }

    /** @return string[] the command's output lines */
    private static function cli(string $command): array
    {
        $out = [];
        Processes::mwExec(Util::which('asterisk') . ' -rx ' . escapeshellarg($command), $out);
        return $out;
    }
}
