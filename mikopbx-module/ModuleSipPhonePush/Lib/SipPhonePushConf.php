<?php

namespace Modules\ModuleSipPhonePush\Lib;

use MikoPBX\Core\System\Util;
use MikoPBX\Modules\Config\ConfigClass;

/**
 * Hooks the module into MikoPBX: before an extension is dialed, push its iPhone awake and
 * wait briefly for it to re-register, so the INVITE reaches a live app.
 */
class SipPhonePushConf extends ConfigClass
{
    public const CONTEXT = 'sipphone-push';

    /** Longest registration accepted from the SipPhone app: 7 days (iPhone 0.0.5+ and Android ask for it). */
    public const APP_MAX_EXPIRATION = 604800;

    /** Extensions that use the SipPhone app (have a push token), loaded once per config run. */
    private ?array $appExtensions = null;

    /**
     * Keeps SipPhone-app extensions "online" while the app sleeps in the background.
     *
     * iOS suspends the app soon after it leaves the screen (and Android stops it), so it can't answer Asterisk's
     * qualify OPTIONS or renew its registration. MikoPBX would then mark the contact unavailable
     * and remove it (remove_unavailable), and the registration (an hour, as the app used to ask)
     * would run out, so the extension shows offline. For extensions that registered
     * from the app, qualify is turned off and the app may register for up to 7 days: the contact
     * stays until then, every push wake or app launch renews it, and an incoming call wakes the
     * phone with a VoIP push first (see the AGI script). The minimum isn't raised, so older app
     * versions, which ask for an hour, keep working as before.
     */
    public function overridePJSIPOptions(string $extension, array $options): array
    {
        if (($options['type'] ?? '') !== 'aor' || !in_array($extension, $this->appExtensions(), true)) {
            return $options;
        }
        $options['qualify_frequency'] = '0';
        $options['remove_unavailable'] = 'no';
        $options['maximum_expiration'] = (string)self::APP_MAX_EXPIRATION;
        return $options;
    }

    private function appExtensions(): array
    {
        if ($this->appExtensions === null) {
            $this->appExtensions = [];
            try {
                if ((new PushSender())->isConfigured()) {
                    $this->appExtensions = PushSender::extensionsWithTokens();
                }
            } catch (\Throwable $e) {
                // Module not set up yet: leave the PBX defaults.
            }
        }
        return $this->appExtensions;
    }

    /**
     * Runs in [internal-users] after the extension is known to exist, before busy checks and Dial.
     */
    public function extensionGenInternalUsersPreDial(): string
    {
        return self::preDialStep();
    }

    public function extensionGenContexts(): string
    {
        return '[' . self::CONTEXT . ']' . PHP_EOL
            . 'exten => _X!,1,NoOp(SipPhone push for ${EXTEN} - dialplan ' . self::dialplanMark() . ')' . PHP_EOL . "\t"
            . self::contextSteps() . PHP_EOL;
    }

    /**
     * A fingerprint of the context's steps, shown in its first line, so the cron (collect_tokens.php)
     * and diagnose.php can tell whether Asterisk runs this module version's dialplan.
     */
    public static function dialplanMark(): string
    {
        return substr(sha1(self::contextSteps() . self::preDialStep()), 0, 8);
    }

    /**
     * Whether Asterisk runs this version's dialplan: MikoPBX doesn't always regenerate it when the
     * module is updated, and then the old [sipphone-push] stays in use (for 1.9.0: no Do Not Disturb).
     * True when Asterisk doesn't answer, so nothing is reloaded for that.
     */
    public static function dialplanIsCurrent(): bool
    {
        $context = implode("\n", AsteriskCli::run('dialplan show ' . self::CONTEXT));
        if (trim($context) === '') {
            return true;
        }
        $users = implode("\n", AsteriskCli::run('dialplan show internal-users'));
        return str_contains($context, 'dialplan ' . self::dialplanMark())
            && str_contains($users, 'Gosub(' . self::CONTEXT . ',${EXTEN},1)');
    }

    private static function preDialStep(): string
    {
        return 'same => n,Gosub(' . self::CONTEXT . ',${EXTEN},1)' . " \n\t";
    }

    /** [sipphone-push] after its first line. */
    private static function contextSteps(): string
    {
        $state = '${DEVICE_STATE(PJSIP/${EXTEN})}';
        return ''
            // Do Not Disturb (switched in the app, see DoNotDisturb): no push, and the call is handled
            // as busy by MikoPBX's next step ("on busy" forwarding, or busy for the caller).
            . 'same => n,GotoIf(${DB_EXISTS(' . DoNotDisturb::FAMILY . '/${EXTEN})}?dnd)' . PHP_EOL . "\t"
            // Already on a call or ringing: the app is awake, no push needed.
            . 'same => n,ExecIf($["' . $state . '" == "INUSE" || "' . $state . '" == "BUSY" || "'
            . $state . '" == "RINGING" || "' . $state . '" == "RINGINUSE" || "' . $state . '" == "ONHOLD"]?Return())'
            . PHP_EOL . "\t"
            . 'same => n,AGI(sipphone_push.php,${EXTEN})' . PHP_EOL . "\t"
            . 'same => n,Return()' . PHP_EOL . "\t"
            . 'same => n(dnd),NoOp(${EXTEN} is on Do Not Disturb)' . PHP_EOL . "\t"
            // A queue calling its member: just fail that leg, the queue tries the others.
            . 'same => n,ExecIf($["${QUEUE_SRC_CHAN}x" != "x"]?Hangup(17))' . PHP_EOL . "\t"
            . 'same => n,Set(IS_BUSY=1)' . PHP_EOL . "\t"
            . 'same => n,Return()' . PHP_EOL;
    }

    /**
     * The app's API: /pbxcore/api/sipphone/extensions for the Extensions tab, /recordings and
     * /recordings/play for the Recordings tab, /dnd for Do Not Disturb (GET to read, POST to change).
     * Marked "no auth" for MikoPBX's API keys: the controllers check the extension's own SIP
     * credentials instead.
     */
    public function getPBXCoreRESTAdditionalRoutes(): array
    {
        $prefix = ExtensionsApiController::PREFIX;
        return [
            [ExtensionsApiController::class, 'listAction', $prefix, 'get', '/extensions', true],
            [RecordingsApiController::class, 'listAction', $prefix, 'get', '/recordings', true],
            [RecordingsApiController::class, 'playAction', $prefix, 'get', '/recordings/play', true],
            [DndApiController::class, 'getAction', $prefix, 'get', '/dnd', true],
            [DndApiController::class, 'setAction', $prefix, 'post', '/dnd', true],
        ];
    }

    /**
     * Turned off: extensions are shown by their registration alone again (see WakeState).
     */
    public function onAfterModuleDisable(): void
    {
        WakeState::resetAll();
    }

    /**
     * Every minute, remember push tokens from current registrations.
     */
    public function createCronTasks(array &$tasks): void
    {
        $php = Util::which('php');
        $script = $this->moduleDir . '/bin/collect_tokens.php';
        $tasks[] = "*/1 * * * * {$php} -f {$script} > /dev/null 2> /dev/null" . PHP_EOL;
    }
}
