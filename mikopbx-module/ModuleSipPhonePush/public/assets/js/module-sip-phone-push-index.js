/* global globalRootUrl, globalTranslate, Form, qrcode */
var ModuleSipPhonePush = {
	$formObj: $('#module-sip-phone-push-form'),
	$mode: $('#push_mode'),
	$recordingsScope: $('#recordings_scope'),

	validateRules: {
		relayUrl: {
			identifier: 'relay_url',
			rules: [{ type: 'sipPhoneRelayUrl', prompt: globalTranslate.module_sipphonepush_ValidateRelayUrl }],
		},
		teamId: {
			identifier: 'team_id',
			rules: [{ type: 'sipPhoneOwnKeyId', prompt: globalTranslate.module_sipphonepush_ValidateTeamId }],
		},
		keyId: {
			identifier: 'key_id',
			rules: [{ type: 'sipPhoneOwnKeyId', prompt: globalTranslate.module_sipphonepush_ValidateKeyId }],
		},
		recordingsExtensions: {
			identifier: 'recordings_extensions',
			rules: [{ type: 'sipPhoneRecordingsList', prompt: globalTranslate.module_sipphonepush_ValidateRecordingsList }],
		},
		waitSeconds: {
			identifier: 'wait_seconds',
			rules: [{ type: 'integer[3..30]', prompt: globalTranslate.module_sipphonepush_ValidateWait }],
		},
	},

	mode: function () {
		return ModuleSipPhonePush.$mode.val() === 'own' ? 'own' : 'relay';
	},

	// Shows the relay address or the Apple key fields, whichever the chosen mode uses.
	showModeFields: function () {
		var own = ModuleSipPhonePush.mode() === 'own';
		$('#relay-settings').toggle(!own);
		$('#own-key-settings').toggle(own);
	},

	recordingsOn: function () {
		return $('#app_recordings').is(':checked');
	},

	recordingsScope: function () {
		return ModuleSipPhonePush.$recordingsScope.val() || 'all';
	},

	// "Which extensions" only while recordings are on; the extension picker only for some extensions.
	showRecordingFields: function () {
		$('#recordings-scope-settings').toggle(ModuleSipPhonePush.recordingsOn());
		$('#recordings-extensions-field').toggle(ModuleSipPhonePush.recordingsScope() !== 'all');
	},

	initialize: function () {
		// Team ID and Key ID are needed only with this PBX's own key.
		$.fn.form.settings.rules.sipPhoneOwnKeyId = function (value) {
			return ModuleSipPhonePush.mode() !== 'own' || /^[A-Za-z0-9]{10}$/.test(value);
		};
		$.fn.form.settings.rules.sipPhoneRelayUrl = function (value) {
			return value === '' || /^https:\/\/[^\s\/]+/.test(value);
		};
		// "Only the extensions chosen below" needs at least one.
		$.fn.form.settings.rules.sipPhoneRecordingsList = function (value) {
			return !ModuleSipPhonePush.recordingsOn() || ModuleSipPhonePush.recordingsScope() !== 'only' || value !== '';
		};

		ModuleSipPhonePush.$mode.dropdown({ onChange: ModuleSipPhonePush.showModeFields });
		$('#app-recordings-toggle').checkbox({ onChange: ModuleSipPhonePush.showRecordingFields });
		ModuleSipPhonePush.$recordingsScope.dropdown({ onChange: ModuleSipPhonePush.showRecordingFields });
		$('#recordings-extensions-dropdown').dropdown({ fullTextSearch: true });
		ModuleSipPhonePush.showModeFields();
		ModuleSipPhonePush.showRecordingFields();

		Form.$formObj = ModuleSipPhonePush.$formObj;
		Form.url = globalRootUrl + 'module-sip-phone-push/module-sip-phone-push/save';
		Form.validateRules = ModuleSipPhonePush.validateRules;
		Form.cbBeforeSendForm = function (settings) {
			var result = settings;
			result.data = ModuleSipPhonePush.$formObj.form('get values');
			result.data.app_recordings = $('#app_recordings').is(':checked') ? '1' : '0';
			return result;
		};
		Form.cbAfterSendForm = function () {
			// Never keep the pasted key in the page after saving.
			ModuleSipPhonePush.$formObj.form('set value', 'auth_key', '');
		};
		Form.initialize();
	},
};

// "Set up a phone with a link": asks the PBX for an extension's setup link (makeLinkAction), then
// shows the message to send, Copy buttons and a QR code of the link. Not part of the settings form.
var SipPhoneSetupLinks = {
	link: '',

	initialize: function () {
		if (!$('#setup-link-form').length) {
			return;
		}
		// A link shown for another extension, address or transport must not be copied by mistake.
		$('#link-extension-dropdown').dropdown({ fullTextSearch: true, onChange: SipPhoneSetupLinks.hide });
		$('#link_transport').dropdown({ onChange: SipPhoneSetupLinks.hide });
		$('#link_server').on('input', SipPhoneSetupLinks.hide);
		$('#make-link-button').on('click', SipPhoneSetupLinks.make);
		$('#copy-link-message').on('click', function () {
			SipPhoneSetupLinks.copy($('#link-message').val());
		});
		$('#copy-link-url').on('click', function () {
			SipPhoneSetupLinks.copy(SipPhoneSetupLinks.link);
		});
	},

	hide: function () {
		SipPhoneSetupLinks.link = '';
		$('#link-result').hide();
		$('#link-message').val('');
		$('#link-qr').empty();
	},

	make: function () {
		var $button = $('#make-link-button');
		$('#link-error').hide();
		SipPhoneSetupLinks.hide();
		$button.addClass('loading disabled');
		$.ajax({
			url: globalRootUrl + 'module-sip-phone-push/module-sip-phone-push/makeLink',
			method: 'POST',
			dataType: 'json',
			data: {
				extension: $('#link_extension').val(),
				server: $('#link_server').val(),
				transport: $('#link_transport').val(),
			},
		}).done(function (response) {
			if (!response || response.success !== true || !response.link) {
				SipPhoneSetupLinks.fail(response && response.error ? response.error : globalTranslate.module_sipphonepush_LinkFailed);
				return;
			}
			SipPhoneSetupLinks.show(response);
		}).fail(function () {
			SipPhoneSetupLinks.fail(globalTranslate.module_sipphonepush_LinkFailed);
		}).always(function () {
			$button.removeClass('loading disabled');
		});
	},

	fail: function (text) {
		$('#link-error').text(text).show();
	},

	show: function (response) {
		// The extension may allow only one transport: show the one the link uses. (Changing the
		// dropdown hides the result, so it comes first.)
		if (response.transport && $('#link_transport').val() !== response.transport) {
			$('#link_transport').dropdown('set selected', response.transport);
		}
		SipPhoneSetupLinks.link = response.link;
		$('#link-message').val(response.text);
		$('#link-note').text(response.note || '').toggle(!!response.note);
		$('#link-copied').hide();
		$('#link-qr').empty();
		if (typeof qrcode === 'function') {
			qrcode.stringToBytes = qrcode.stringToBytesFuncs['UTF-8'];
			var qr = qrcode(0, 'M');
			qr.addData(response.link, 'Byte');
			qr.make();
			$('#link-qr').html(qr.createSvgTag({ cellSize: 4, margin: 4, scalable: true }));
		}
		$('#link-result').show();
	},

	copy: function (text) {
		if (!text) {
			return;
		}
		var done = function () {
			$('#link-copied').stop(true, true).show().delay(2000).fadeOut();
		};
		if (navigator.clipboard && window.isSecureContext) {
			navigator.clipboard.writeText(text).then(done, function () {
				SipPhoneSetupLinks.copyBySelecting(text, done);
			});
		} else {
			SipPhoneSetupLinks.copyBySelecting(text, done);
		}
	},

	// For pages served over plain http, where the Clipboard API isn't available.
	copyBySelecting: function (text, done) {
		var $area = $('<textarea readonly></textarea>').val(text)
			.css({ position: 'fixed', top: 0, left: 0, opacity: 0 }).appendTo('body');
		$area[0].select();
		try {
			if (document.execCommand('copy')) {
				done();
			}
		} catch (e) {
			// Nothing more to try: the admin can still select the message by hand.
		}
		$area.remove();
	},
};

$(document).ready(function () {
	ModuleSipPhonePush.initialize();
	SipPhoneSetupLinks.initialize();
});
