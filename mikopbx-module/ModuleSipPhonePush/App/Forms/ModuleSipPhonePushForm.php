<?php

namespace Modules\ModuleSipPhonePush\App\Forms;

use MikoPBX\AdminCabinet\Forms\BaseForm;
use Modules\ModuleSipPhonePush\Lib\PushSender;
use Modules\ModuleSipPhonePush\Lib\RecordingAccess;
use Phalcon\Forms\Element\Check;
use Phalcon\Forms\Element\Hidden;
use Phalcon\Forms\Element\Numeric;
use Phalcon\Forms\Element\Select;
use Phalcon\Forms\Element\Text;

class ModuleSipPhonePushForm extends BaseForm
{
    public function initialize($entity = null, $options = null): void
    {
        $this->add(new Hidden('id', ['value' => $entity->id]));
        $this->add(new Select('push_mode', [
            'relay' => $this->translation->_('module_sipphonepush_ModeRelay'),
            'own'   => $this->translation->_('module_sipphonepush_ModeOwn'),
        ], [
            'value'    => PushSender::effectiveMode($entity),
            'useEmpty' => false,
            'class'    => 'ui selection dropdown',
        ]));
        $this->add(new Text('relay_url', ['placeholder' => PushSender::DEFAULT_RELAY_URL]));
        $this->add(new Text('team_id', ['placeholder' => 'ABCDE12345', 'maxlength' => 10]));
        $this->add(new Text('key_id', ['placeholder' => 'ABC123DEFG', 'maxlength' => 10]));
        // Never send the stored key back to the browser.
        $this->addTextArea('auth_key', '', 90, [
            'placeholder' => '-----BEGIN PRIVATE KEY-----',
        ]);
        $this->add(new Numeric('wait_seconds', [
            'maxlength' => 2,
            'style'     => 'width: 80px;',
            'value'     => $entity->wait_seconds ?? 20,
        ]));
        $recordings = ['value' => '1'];
        if ((int)$entity->app_recordings === 1) {
            $recordings['checked'] = 'checked';
        }
        $this->add(new Check('app_recordings', $recordings));
        $this->add(new Select('recordings_scope', [
            RecordingAccess::ALL    => $this->translation->_('module_sipphonepush_RecordingsScopeAll'),
            RecordingAccess::ONLY   => $this->translation->_('module_sipphonepush_RecordingsScopeOnly'),
            RecordingAccess::EXCEPT => $this->translation->_('module_sipphonepush_RecordingsScopeExcept'),
        ], [
            'value'    => RecordingAccess::scope($entity),
            'useEmpty' => false,
            'class'    => 'ui selection dropdown',
        ]));
        // The value of the extension picker on the page (a multiple-selection dropdown).
        $this->add(new Hidden('recordings_extensions', [
            'value' => RecordingAccess::normalize($entity->recordings_extensions ?? ''),
        ]));
    }
}
