<?php

namespace Modules\ModuleSipPhonePush\Lib;

use Modules\ModuleSipPhonePush\Models\ModuleSipPhonePush;

/**
 * Which extensions may play their call recordings in the app (v1.10.0).
 *
 * "Let app users play recordings of their own calls" turns it on for the PBX, and "Which extensions"
 * narrows it: all of them (the default, as in 1.7 to 1.9), only the chosen ones, or all except the
 * chosen ones. The chosen extensions are stored as a comma-separated list ("201,203").
 */
final class RecordingAccess
{
    public const ALL = 'all';
    public const ONLY = 'only';
    public const EXCEPT = 'except';
    public const SCOPES = [self::ALL, self::ONLY, self::EXCEPT];

    /** Recordings are on for this extension. */
    public const ON = 'on';
    /** "Let app users play recordings" is off. */
    public const OFF = 'off';
    /** On, but not for this extension. */
    public const NOT_THIS_EXTENSION = 'extension';

    /**
     * ON, OFF or NOT_THIS_EXTENSION for an extension. Reads the module settings unless given them.
     */
    public static function state(string $extension, ?object $settings = null): string
    {
        $settings ??= self::settings();
        if ($settings === null || (int)($settings->app_recordings ?? 0) !== 1) {
            return self::OFF;
        }
        $listed = in_array($extension, self::extensions($settings), true);
        $allowed = match (self::scope($settings)) {
            self::ONLY   => $listed,
            self::EXCEPT => !$listed,
            default      => true,
        };
        return $allowed ? self::ON : self::NOT_THIS_EXTENSION;
    }

    public static function allowed(string $extension, ?object $settings = null): bool
    {
        return self::state($extension, $settings) === self::ON;
    }

    /** ALL, ONLY or EXCEPT; ALL when not set (settings saved before 1.10.0). */
    public static function scope(?object $settings): string
    {
        $scope = (string)($settings->recordings_scope ?? '');
        return in_array($scope, self::SCOPES, true) ? $scope : self::ALL;
    }

    /** @return string[] the chosen extensions */
    public static function extensions(?object $settings): array
    {
        return self::parse($settings->recordings_extensions ?? '');
    }

    /**
     * "201, 203,203;x-1" or ['201', '203'] gives ['201', '203']: extension numbers, each once, sorted.
     *
     * @param string|array|null $value
     * @return string[]
     */
    public static function parse($value): array
    {
        $items = is_array($value) ? $value : preg_split('/[\s,;]+/', (string)$value);
        $list = [];
        foreach ($items as $item) {
            $item = trim((string)$item);
            if (preg_match('/^[0-9A-Za-z]+$/', $item) && !in_array($item, $list, true)) {
                $list[] = $item;
            }
        }
        usort($list, 'strnatcmp');
        return $list;
    }

    /** The list as it is stored: "201,203". */
    public static function normalize($value): string
    {
        return implode(',', self::parse($value));
    }

    /** One line for diagnose.php: who gets recordings. */
    public static function describe(?object $settings = null): string
    {
        $settings ??= self::settings();
        if ($settings === null || (int)($settings->app_recordings ?? 0) !== 1) {
            return 'off ("Let app users play recordings of their own calls" in the module settings)';
        }
        $list = implode(', ', self::extensions($settings));
        return match (self::scope($settings)) {
            self::ONLY   => $list === '' ? 'on, but for no extension (the list is empty)' : "on, only for {$list}",
            self::EXCEPT => $list === '' ? 'on, for all extensions' : "on, for all extensions except {$list}",
            default      => 'on, for all extensions',
        };
    }

    private static function settings(): ?object
    {
        return ModuleSipPhonePush::findFirst() ?: null;
    }
}
