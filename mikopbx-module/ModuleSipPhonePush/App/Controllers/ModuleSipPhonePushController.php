<?php

namespace Modules\ModuleSipPhonePush\App\Controllers;

use MikoPBX\AdminCabinet\Controllers\BaseController;
use MikoPBX\AdminCabinet\Providers\AssetProvider;
use MikoPBX\Common\Models\Extensions;
use Modules\ModuleSipPhonePush\App\Forms\ModuleSipPhonePushForm;
use Modules\ModuleSipPhonePush\Lib\RecordingAccess;
use Modules\ModuleSipPhonePush\Lib\RelayAccount;
use Modules\ModuleSipPhonePush\Lib\SetupLink;
use Modules\ModuleSipPhonePush\Models\ModuleSipPhonePush;
use Modules\ModuleSipPhonePush\Models\PushTokens;

class ModuleSipPhonePushController extends BaseController
{
    private string $moduleUniqueID = 'ModuleSipPhonePush';

    public function initialize(): void
    {
        $this->view->logoImagePath = $this->url->get() . 'assets/img/cache/' . $this->moduleUniqueID . '/logo.svg';
        $this->view->submitMode = null;
        parent::initialize();
    }

    /**
     * Settings page: how pushes are sent, plus the devices that currently have a push token.
     */
    public function indexAction(): void
    {
        $this->assets->collection(AssetProvider::FOOTER_JS)
            ->addJs('js/pbx/main/form.js', true)
            ->addJs('js/cache/' . $this->moduleUniqueID . '/qrcode.js', true)
            ->addJs('js/cache/' . $this->moduleUniqueID . '/module-sip-phone-push-index.js', true);

        $settings = ModuleSipPhonePush::findFirst();
        if ($settings === null) {
            $settings = new ModuleSipPhonePush();
            $settings->wait_seconds = 20;
        }
        $this->view->form = new ModuleSipPhonePushForm($settings);
        $this->view->keyIsSet = trim((string)$settings->auth_key) !== '';

        $devices = [];
        foreach (PushTokens::find(['order' => 'extension, updated_at DESC']) as $record) {
            $devices[] = [
                'extension' => $record->extension,
                // iPhone: the app's bundle id; Android: its Firebase project id.
                'app'       => $record->provider === 'fcm'
                    ? 'Android: ' . $record->topic
                    : 'iPhone: ' . preg_replace('/\.voip$/', '', (string)$record->topic),
                'sandbox'   => $record->provider === 'apns.dev',
                'token'     => substr((string)$record->token, 0, 8) . '…',
                'seen'      => date('Y-m-d H:i', (int)$record->updated_at),
            ];
        }
        $this->view->devices = $devices;
        $this->view->recordingChoices = self::extensionChoices();
        $this->view->linkServer = trim((string)$settings->link_server) ?: SetupLink::suggestedServer();
        $this->view->linkTransport = $settings->link_transport === 'tcp' ? 'tcp' : 'udp';

        $this->view->pick('Modules/' . $this->moduleUniqueID . '/ModuleSipPhonePush/index');
    }

    public function saveAction(): void
    {
        if (!$this->request->isPost()) {
            return;
        }
        $data = $this->request->getPost();
        $record = ModuleSipPhonePush::findFirst();
        if ($record === null) {
            $record = new ModuleSipPhonePush();
        }
        $mode = (string)($data['push_mode'] ?? '');
        $record->push_mode = in_array($mode, ['relay', 'own'], true) ? $mode : null;
        $url = rtrim(trim((string)($data['relay_url'] ?? '')), '/');
        $record->relay_url = preg_match('~^https://[^\s/]+~', $url) ? $url : '';
        $record->team_id = strtoupper(trim((string)($data['team_id'] ?? '')));
        $record->key_id = strtoupper(trim((string)($data['key_id'] ?? '')));
        // The key field is left empty to keep the stored key.
        $newKey = trim((string)($data['auth_key'] ?? ''));
        if ($newKey !== '') {
            $record->auth_key = $newKey;
        }
        $record->wait_seconds = max(3, min(30, (int)($data['wait_seconds'] ?? 20)));
        $recordings = strtolower((string)($data['app_recordings'] ?? ''));
        $record->app_recordings = in_array($recordings, ['1', 'on', 'true'], true) ? 1 : 0;
        $scope = (string)($data['recordings_scope'] ?? '');
        $record->recordings_scope = in_array($scope, RecordingAccess::SCOPES, true) ? $scope : RecordingAccess::ALL;
        $record->recordings_extensions = RecordingAccess::normalize($data['recordings_extensions'] ?? '');

        $this->saveEntity($record);
    }

    /**
     * Makes a setup link for an extension (AJAX from the settings page, signed in as an admin only):
     * {success, link, text, transport, note} or {success: false, error}. The address and transport are kept
     * for next time. See Lib/SetupLink.
     */
    public function makeLinkAction(): void
    {
        if (!$this->request->isPost()) {
            return;
        }
        try {
            $result = SetupLink::make(
                (string)$this->request->getPost('extension'),
                (string)$this->request->getPost('server'),
                (string)$this->request->getPost('transport')
            );
        } catch (\InvalidArgumentException $e) {
            $this->view->success = false;
            $this->view->error = $e->getMessage();
            return;
        }

        $record = ModuleSipPhonePush::findFirst();
        if ($record === null) {
            $record = new ModuleSipPhonePush();
            $record->wait_seconds = 20;
        }
        $record->link_server = SetupLink::normalizeServer((string)$this->request->getPost('server'));
        $record->link_transport = $result['transport'];
        $record->save();

        $this->view->success = true;
        $this->view->link = $result['link'];
        $this->view->text = $result['message'];
        $this->view->transport = $result['transport'];
        $this->view->note = $result['note'];
    }

    /**
     * Push relay account (AJAX from the settings page, signed in as an admin only). The page asks for the
     * status when it opens; each button posts one of these. All answer {success, ...} or
     * {success: false, error}. See Lib/RelayAccount.
     */
    public function relayStatusAction(): void
    {
        $this->relayAnswer(fn(RelayAccount $account) => $account->status());
    }

    public function relayRegisterAction(): void
    {
        $this->relayAnswer(fn(RelayAccount $account) => $account->register((string)$this->request->getPost('email')));
    }

    public function relaySendLinkAction(): void
    {
        $this->relayAnswer(fn(RelayAccount $account) => $account->sendLink((string)$this->request->getPost('email')));
    }

    public function relayNewKeyAction(): void
    {
        $this->relayAnswer(fn(RelayAccount $account) => $account->newKey());
    }

    public function relayUseKeyAction(): void
    {
        $this->relayAnswer(fn(RelayAccount $account) => $account->useKey((string)$this->request->getPost('key')));
    }

    public function relayRemoveAction(): void
    {
        $this->relayAnswer(fn(RelayAccount $account) => $account->remove());
    }

    /** A link to the relay's plans page for this PBX (Plans and billing), which the page opens in a new tab. */
    public function relayBillingLinkAction(): void
    {
        $this->relayAnswer(fn(RelayAccount $account) => $account->billingLink());
    }

    private function relayAnswer(callable $action): void
    {
        if (!$this->request->isPost()) {
            return;
        }
        $account = new RelayAccount();
        $result = $action($account);
        $this->view->success = $result['ok'];
        if (!$result['ok']) {
            $this->view->error = $this->translation->_($result['error'], [
                'relay'  => $account->relayUrl(),
                'detail' => $result['detail'] ?? '',
            ]);
            return;
        }
        unset($result['ok']);
        foreach ($result as $name => $value) {
            $this->view->$name = $value;
        }
    }

    /**
     * The PBX's user extensions for the recordings picker, by number.
     *
     * @return array<int, array{number: string, name: string}>
     */
    private static function extensionChoices(): array
    {
        $choices = [];
        $extensions = Extensions::find([
            'conditions' => 'type = :type:',
            'bind'       => ['type' => Extensions::TYPE_SIP],
            'columns'    => 'number,callerid',
        ]);
        foreach ($extensions as $extension) {
            $choices[] = ['number' => (string)$extension->number, 'name' => trim((string)$extension->callerid)];
        }
        usort($choices, static fn($a, $b) => strnatcmp($a['number'], $b['number']));
        return $choices;
    }
}
