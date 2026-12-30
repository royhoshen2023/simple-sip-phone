<?php

namespace Modules\ModuleSipPhonePush\Lib;

use MikoPBX\Core\System\SystemMessages;
use Phalcon\Mvc\Controller;

/**
 * GET  /pbxcore/api/sipphone/dnd  : whether Do Not Disturb is on for the caller's extension
 * POST /pbxcore/api/sipphone/dnd  : turn it on or off ("on": true/false as JSON, or on=1/0)
 *
 * Both answer {"result": true, "dnd": <bool>}. Authenticated with the caller's own SIP credentials
 * (see SipCredentials), and only for that extension. What Do Not Disturb does: DoNotDisturb.
 */
class DndApiController extends Controller
{
    use SipCredentials;

    public function getAction(): void
    {
        $me = $this->authenticatedExtension();
        if ($me === null) {
            $this->rejectLogin();
            return;
        }
        $this->response->setPayloadSuccess(['result' => true, 'dnd' => DoNotDisturb::isOn($me)]);
    }

    public function setAction(): void
    {
        $me = $this->authenticatedExtension();
        if ($me === null) {
            $this->rejectLogin();
            return;
        }
        $on = $this->requestedState();
        if ($on === null) {
            $this->response->setPayloadError('Send "on": true or false', 400);
            return;
        }
        try {
            $this->response->setPayloadSuccess(['result' => true, 'dnd' => DoNotDisturb::set($me, $on)]);
        } catch (\Throwable $e) {
            SystemMessages::sysLogMsg(PushSender::LOG_TAG, 'Do Not Disturb change failed: ' . $e->getMessage(), LOG_WARNING);
            $this->response->setPayloadError('Do Not Disturb could not be changed', 500);
        }
    }

    /** "on" from a JSON body, form data or the query string; null if missing or not a yes/no. */
    private function requestedState(): ?bool
    {
        $value = null;
        $json = json_decode((string)$this->request->getRawBody(), true);
        if (is_array($json) && array_key_exists('on', $json)) {
            $value = $json['on'];
        } elseif ($this->request->getPost('on') !== null) {
            $value = $this->request->getPost('on');
        } elseif ($this->request->getQuery('on') !== null) {
            $value = $this->request->getQuery('on');
        }
        if (is_bool($value)) {
            return $value;
        }
        return match (strtolower(trim((string)$value))) {
            '1', 'true', 'on', 'yes' => true,
            '0', 'false', 'off', 'no' => false,
            default => null,
        };
    }
}
