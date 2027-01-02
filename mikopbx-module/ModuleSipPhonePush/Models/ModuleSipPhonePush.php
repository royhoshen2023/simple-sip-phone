<?php

namespace Modules\ModuleSipPhonePush\Models;

use MikoPBX\Modules\Models\ModulesModelsBase;

/**
 * Module settings: how VoIP pushes are sent (the SipPhone push relay, or this PBX's own APNs key).
 */
class ModuleSipPhonePush extends ModulesModelsBase
{
    /**
     * @Primary
     * @Identity
     * @Column(type="integer", nullable=false)
     */
    public $id;

    /**
     * Apple Developer Team ID (10 characters)
     *
     * @Column(type="string", nullable=true)
     */
    public $team_id;

    /**
     * APNs auth key ID (10 characters, from the .p8 file name)
     *
     * @Column(type="string", nullable=true)
     */
    public $key_id;

    /**
     * Contents of the APNs .p8 auth key (PEM)
     *
     * @Column(type="string", nullable=true)
     */
    public $auth_key;

    /**
     * 'relay' (send through the SipPhone push relay) or 'own' (sign with the APNs key above).
     * Empty: 'own' if a key is stored, else 'relay'.
     *
     * @Column(type="string", nullable=true)
     */
    public $push_mode;

    /**
     * Push relay address; empty for PushSender::DEFAULT_RELAY_URL
     *
     * @Column(type="string", nullable=true)
     */
    public $relay_url;

    /**
     * This PBX's key for the push relay (Lib/RelayAccount), from Register this PBX on the module's page.
     * Never shown on the page: the relay keeps only its hash.
     *
     * @Column(type="string", nullable=true)
     */
    public $relay_key;

    /**
     * The relay address relay_key is for: the key is sent only there.
     *
     * @Column(type="string", nullable=true)
     */
    public $relay_key_url;

    /**
     * The email address this PBX registered with, to fill in the page's fields.
     *
     * @Column(type="string", nullable=true)
     */
    public $relay_email;

    /**
     * Seconds to wait for the woken phone to re-register before dialing
     *
     * @Column(type="integer", default="10", nullable=true)
     */
    public $wait_seconds;

    /**
     * 1: app users may list and play the recordings of their own calls (Recordings tab). Off by default.
     * @Column(type="integer", default="0", nullable=true)
     */
    public $app_recordings;

    /**
     * Which extensions get recordings: 'all' (empty: all), 'only' or 'except' the ones in
     * recordings_extensions. See Lib/RecordingAccess.
     *
     * @Column(type="string", nullable=true)
     */
    public $recordings_scope;

    /**
     * Comma-separated extension numbers for recordings_scope 'only' or 'except', e.g. "201,203".
     *
     * @Column(type="string", nullable=true)
     */
    public $recordings_extensions;

    /**
     * Setup links (Lib/SetupLink): the address phones use for SIP, as last entered on the page.
     * Empty: a guess from the network settings.
     *
     * @Column(type="string", nullable=true)
     */
    public $link_server;

    /**
     * Setup links: 'udp' or 'tcp', as last chosen on the page.
     *
     * @Column(type="string", nullable=true)
     */
    public $link_transport;

    public function initialize(): void
    {
        $this->setSource('m_ModuleSipPhonePush');
        parent::initialize();
    }
}
