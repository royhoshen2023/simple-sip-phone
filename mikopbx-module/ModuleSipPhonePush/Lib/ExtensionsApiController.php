<?php

namespace Modules\ModuleSipPhonePush\Lib;

use MikoPBX\Common\Models\Extensions;
use MikoPBX\Common\Models\Sip;
use MikoPBX\Core\System\SystemMessages;
use MikoPBX\PBXCoreREST\Lib\Extensions\GetAllStatusesAction;
use Phalcon\Mvc\Controller;

/**
 * GET /pbxcore/api/sipphone/extensions
 *
 * Lists all SIP extensions with name and status for the SipPhone app's Extensions tab.
 * Authenticated with the caller's own SIP credentials (see SipCredentials).
 */
class ExtensionsApiController extends Controller
{
    use SipCredentials;

    public const PREFIX = '/pbxcore/api/sipphone';

    public function listAction(): void
    {
        $me = $this->authenticatedExtension();
        if ($me === null) {
            $this->rejectLogin();
            return;
        }

        $disabled = [];
        foreach (Sip::find(['conditions' => "type = 'peer' AND disabled = '1'", 'columns' => 'extension']) as $peer) {
            $disabled[(string)$peer->extension] = true;
        }
        $statuses = self::currentStatuses();
        $wakeable = WakeState::wakeable();
        $dnd = DoNotDisturb::all();

        $list = [];
        $extensions = Extensions::find([
            'conditions' => 'type = :type:',
            'bind'       => ['type' => Extensions::TYPE_SIP],
            'columns'    => 'number,callerid',
        ]);
        foreach ($extensions as $extension) {
            $number = (string)$extension->number;
            $list[] = [
                'number' => $number,
                'name'   => (string)$extension->callerid,
                'status' => isset($disabled[$number]) ? 'Disabled' : self::shownStatus($statuses[$number] ?? 'Unknown', isset($wakeable[$number])),
                'dnd'    => isset($dnd[$number]),
            ];
        }
        usort($list, static fn($a, $b) => strnatcmp($a['number'], $b['number']));

        $this->response->setPayloadSuccess(['result' => true, 'data' => $list, 'you' => $me]);
    }

    /** Not registered, but a push wakes its SipPhone app: free for calls, as SIP presence shows it. */
    private static function shownStatus(string $status, bool $wakeable): string
    {
        return $wakeable && $status !== 'Available' ? 'Available' : $status;
    }

    /** @return array<string, string> extension => Available / Unavailable / Unknown */
    private static function currentStatuses(): array
    {
        try {
            $result = GetAllStatusesAction::main(['simplified' => true, 'publishEvents' => false]);
            $statuses = [];
            foreach ((array)$result->data as $number => $row) {
                $statuses[(string)$number] = (string)($row['status'] ?? 'Unknown');
            }
            return $statuses;
        } catch (\Throwable $e) {
            SystemMessages::sysLogMsg(PushSender::LOG_TAG, 'Reading statuses failed: ' . $e->getMessage(), LOG_WARNING);
            return [];
        }
    }
}
