<?php

namespace Modules\ModuleSipPhonePush\Lib;

use MikoPBX\Common\Models\PbxSettings;
use MikoPBX\Core\System\Processes;
use MikoPBX\Core\System\SystemMessages;
use MikoPBX\Core\System\Util;

/**
 * Runs an Asterisk CLI command and returns its output lines, from wherever the module's code runs.
 *
 * The cron job, the AGI script and diagnose.php run as root and use `asterisk -rx`. The app's API runs
 * in MikoPBX's web PHP (php-fpm) as the user www, which can't open Asterisk's control socket, so
 * `asterisk -rx` fails there without a word. There the command goes through the Asterisk Manager
 * Interface on 127.0.0.1 instead, as MikoPBX's own internal AMI user (phpagi, localhost only). MikoPBX's
 * AsteriskManager class isn't used for it: the web PHP doesn't register it, its "is Asterisk running"
 * check needs root, and it keeps only the last line of a command's output.
 */
final class AsteriskCli
{
    private const AMI_USER = 'phpagi';
    private const AMI_SECRET = 'phpagi';

    /** @return string[] the command's output lines; empty if Asterisk couldn't be reached */
    public static function run(string $command): array
    {
        if (self::isRoot()) {
            $out = [];
            Processes::mwExec(Util::which('asterisk') . ' -rx ' . escapeshellarg($command), $out);
            return $out;
        }
        return self::viaManager($command) ?? [];
    }

    /** For diagnose.php: whether the web API's way to Asterisk (AMI) works. */
    public static function managerWorks(): bool
    {
        $out = self::viaManager('core show version');
        return $out !== null && str_contains(implode("\n", $out), 'Asterisk');
    }

    private static function isRoot(): bool
    {
        return function_exists('posix_geteuid') && posix_geteuid() === 0;
    }

    /** @return string[]|null the output lines, null if AMI couldn't be reached or refused the login */
    private static function viaManager(string $command): ?array
    {
        if (preg_match('/[\x00-\x1f]/', $command)) {
            return null;   // a line break would end the AMI header
        }
        $port = (int)PbxSettings::getValueByKey('AMIPort');
        $port = $port > 0 && $port < 65536 ? $port : 5038;
        $socket = @fsockopen('127.0.0.1', $port, $errno, $error, 2);
        if ($socket === false) {
            self::warn("can't connect to the Asterisk Manager on port {$port}: {$error}");
            return null;
        }
        stream_set_timeout($socket, 5);
        try {
            fgets($socket);   // "Asterisk Call Manager/x.y"
            self::send($socket, ['Action' => 'Login', 'Username' => self::AMI_USER,
                'Secret' => self::AMI_SECRET, 'Events' => 'off', 'ActionID' => 'sipphone-login']);
            $login = self::readResponse($socket, 'sipphone-login');
            if (($login['Response'] ?? '') !== 'Success') {
                self::warn('the Asterisk Manager refused the login: ' . ($login['Message'] ?? 'no answer'));
                return null;
            }
            self::send($socket, ['Action' => 'Command', 'Command' => $command, 'ActionID' => 'sipphone-cmd']);
            $reply = self::readResponse($socket, 'sipphone-cmd');
            self::send($socket, ['Action' => 'Logoff']);
            if ($reply === null) {
                self::warn("no answer from the Asterisk Manager to \"{$command}\"");
                return null;
            }
            return $reply['output'];
        } finally {
            fclose($socket);
        }
    }

    /** @param resource $socket */
    private static function send($socket, array $headers): void
    {
        $packet = '';
        foreach ($headers as $name => $value) {
            $packet .= "{$name}: {$value}\r\n";
        }
        fwrite($socket, $packet . "\r\n");
    }

    /**
     * Reads packets until the response to $actionId; events are skipped. Command output comes as
     * "Output:" lines (Asterisk 14 and later) or as raw lines up to "--END COMMAND--" (older).
     *
     * @param resource $socket
     * @return array{output: string[]}|null headers, plus the command output lines
     */
    private static function readResponse($socket, string $actionId): ?array
    {
        while (true) {
            $headers = ['output' => []];
            $follows = false;
            while (($line = fgets($socket)) !== false) {
                $line = rtrim($line, "\r\n");
                if ($follows) {
                    if (str_starts_with($line, '--END COMMAND--')) {
                        $follows = false;
                    } elseif ($headers['output'] === [] && preg_match('/^(Privilege|ActionID): (.*)$/', $line, $m)) {
                        $headers[$m[1]] = $m[2];
                    } else {
                        $headers['output'][] = $line;
                    }
                    continue;
                }
                if ($line === '') {
                    break;   // end of the packet
                }
                $colon = strpos($line, ':');
                $name = $colon === false ? $line : substr($line, 0, $colon);
                $value = $colon === false ? '' : substr($line, $colon + 1);
                if (str_starts_with($value, ' ')) {
                    $value = substr($value, 1);   // "Name: value": the output keeps its own indent
                }
                if ($name === 'Output') {
                    $headers['output'][] = $value;
                } elseif ($colon === false) {
                    $headers['output'][] = $line;   // an old-style output line
                } else {
                    $headers[$name] = $value;
                    if ($name === 'Response' && $value === 'Follows') {
                        $follows = true;
                    }
                }
            }
            if ($line === false && count($headers) === 1 && $headers['output'] === []) {
                return null;   // closed or timed out
            }
            if (isset($headers['Response']) && ($headers['ActionID'] ?? $actionId) === $actionId) {
                return $headers;
            }
            if ($line === false) {
                return null;
            }
        }
    }

    private static function warn(string $text): void
    {
        SystemMessages::sysLogMsg(PushSender::LOG_TAG, "Asterisk command failed: {$text}", LOG_WARNING);
    }
}
