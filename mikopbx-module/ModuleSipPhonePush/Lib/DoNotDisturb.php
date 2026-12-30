<?php

namespace Modules\ModuleSipPhonePush\Lib;

use MikoPBX\Core\System\SystemMessages;

/**
 * Do Not Disturb for an extension, switched from the SipPhone app (see DndApiController).
 *
 * The flag is kept in Asterisk's database as SipPhoneDND/<ext>, which the dialplan reads directly
 * ([sipphone-push], see SipPhonePushConf): a call to the extension then sends no push and is handled
 * as if the extension were busy, so MikoPBX applies its "on busy" call forwarding (for example to
 * voicemail; without one the caller hears busy), and a queue passes it over. While it is on,
 * WakeState shows the extension as busy on desk phones' BLF, in SIP presence and to queues.
 *
 * It has its own family, not WakeState's, so a module update (which clears that one) keeps it.
 * While the module is turned off the flag has no effect.
 */
final class DoNotDisturb
{
    public const FAMILY = 'SipPhoneDND';

    /**
     * Extensions with Do Not Disturb on. Look them up with isset(): PHP turns number keys such as
     * "201" into integers.
     *
     * @return array<string, bool>
     */
    public static function all(): array
    {
        $on = [];
        foreach (self::cli('database show ' . self::FAMILY) as $line) {
            if (preg_match('~^/' . self::FAMILY . '/([0-9A-Za-z]+)\s*:~', trim($line), $m)) {
                $on[$m[1]] = true;
            }
        }
        return $on;
    }

    public static function isOn(string $extension): bool
    {
        return isset(self::all()[$extension]);
    }

    /**
     * Turns Do Not Disturb on or off and shows the change at once. Returns the state now in effect;
     * throws if Asterisk didn't take the change (it couldn't be reached), so the app shows an error.
     */
    public static function set(string $extension, bool $on): bool
    {
        if (!self::valid($extension)) {
            throw new \InvalidArgumentException("Invalid extension: {$extension}");
        }
        self::cli($on
            ? 'database put ' . self::FAMILY . " {$extension} 1"
            : 'database del ' . self::FAMILY . " {$extension}");
        if (self::isOn($extension) !== $on) {
            throw new \RuntimeException("Asterisk didn't save Do Not Disturb for extension {$extension}");
        }
        SystemMessages::sysLogMsg(PushSender::LOG_TAG,
            "Extension {$extension}: Do Not Disturb " . ($on ? 'on' : 'off'), LOG_INFO);
        WakeState::refresh([$extension], (new PushSender())->isConfigured());
        return $on;
    }

    /** Extension numbers go into CLI commands: digits and letters only. */
    private static function valid(string $extension): bool
    {
        return preg_match('/^[0-9A-Za-z]+$/', $extension) === 1;
    }

    /** Runs an Asterisk CLI command; the output lines. */
    private static function cli(string $command): array
    {
        return AsteriskCli::run($command);
    }
}
