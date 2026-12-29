<?php

namespace Modules\ModuleSipPhonePush\Lib;

use MikoPBX\Common\Models\Sip;
use MikoPBX\Core\System\SystemMessages;

/**
 * Login for the app's API calls with the extension's own SIP credentials (HTTP Basic: extension +
 * SIP password), so the app needs no API key. Failed logins are logged in the same format as the
 * web interface's, so MikoPBX's fail2ban blocks brute-force attempts.
 *
 * For controllers (uses $this->request and $this->response).
 */
trait SipCredentials
{
    /**
     * Returns the extension number if the request carries valid SIP credentials.
     */
    private function authenticatedExtension(): ?string
    {
        $header = (string)$this->request->getHeader('Authorization');
        if (!preg_match('/^Basic\s+(\S+)$/i', $header, $m)) {
            return null;
        }
        $decoded = base64_decode($m[1], true);
        if ($decoded === false || !str_contains($decoded, ':')) {
            return null;
        }
        [$user, $password] = explode(':', $decoded, 2);

        $peer = $user === '' ? null : Sip::findFirst([
            'conditions' => "extension = :ext: AND type = 'peer'",
            'bind'       => ['ext' => $user],
        ]);
        if ($peer !== null && $peer->disabled !== '1' && $password !== ''
            && hash_equals((string)$peer->secret, $password)) {
            return $user;
        }

        $ip = (string)$this->request->getClientAddress();
        $agent = str_replace(["\r", "\n"], ' ', (string)$this->request->getUserAgent());
        // Same message as the web login, which MikoPBX's fail2ban jail watches.
        SystemMessages::sysLogMsg('web_auth', "From: {$ip} UserAgent: {$agent} Wrong password", LOG_WARNING);
        return null;
    }

    private function rejectLogin(): void
    {
        $this->response->setHeader('WWW-Authenticate', 'Basic realm="SipPhone"');
        $this->response->setPayloadError('Wrong extension or SIP password', 401);
    }
}
