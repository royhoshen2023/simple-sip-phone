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

// "Push relay account": this PBX's registration with the SipPhone push relay (the relay* actions, see
// Lib/RelayAccount). The page asks for the status when it opens, and again after each button.
var SipPhoneRelayAccount = {
	url: function (action) {
		return globalRootUrl + 'module-sip-phone-push/module-sip-phone-push/' + action;
	},

	// A translation with its %name% placeholders filled in.
	t: function (key, values) {
		var text = globalTranslate[key] || key;
		$.each(values || {}, function (name, value) {
			text = text.split('%' + name + '%').join(String(value));
		});
		return text;
	},

	initialize: function () {
		if (!$('#relay-account').length) {
			return;
		}
		var self = SipPhoneRelayAccount;
		$('#relay-register-button').on('click', function () {
			self.post('relayRegister', { email: String($('#relay_register_email').val() || '').trim() }, $(this), function (response) {
				return response.emailSending ? 'module_sipphonepush_RelayRegistered' : 'module_sipphonepush_RelayRegisteredNoEmail';
			});
		});
		$('#relay-use-key-toggle').on('click', function () {
			$('#relay-use-key').toggle();
		});
		$('#relay-use-key-button').on('click', function () {
			self.post('relayUseKey', { key: String($('#relay_key_input').val() || '').trim() }, $(this), function () {
				$('#relay_key_input').val('');
				return 'module_sipphonepush_RelayKeyUsed';
			});
		});
		$('#relay-resend-button').on('click', function () {
			self.post('relaySendLink', { email: $('#relay-account-email').text() }, $(this), function () {
				return 'module_sipphonepush_RelayLinkSent';
			});
		});
		$('#relay-change-email-toggle').on('click', function () {
			$('#relay-change-email').toggle();
		});
		$('#relay-change-email-button').on('click', function () {
			self.post('relaySendLink', { email: String($('#relay_new_email').val() || '').trim() }, $(this), function () {
				$('#relay_new_email').val('');
				$('#relay-change-email').hide();
				return 'module_sipphonepush_RelayLinkSentNew';
			});
		});
		$('#relay-new-key-button').on('click', function () {
			if (window.confirm(self.t('module_sipphonepush_RelayNewKeyConfirm'))) {
				self.post('relayNewKey', {}, $(this), function () {
					return 'module_sipphonepush_RelayNewKeyDone';
				});
			}
		});
		$('#relay-remove-button').on('click', function () {
			if (window.confirm(self.t('module_sipphonepush_RelayRemoveConfirm'))) {
				self.post('relayRemove', {}, $(this), function () {
					return 'module_sipphonepush_RelayRemoved';
				});
			}
		});
		$('#relay-billing-button').on('click', self.openBilling);
		self.load();
	},

	// Plans and billing: asks the relay for a link to this PBX's plans page and opens it in a new tab.
	// The tab is opened before the request, while the click still allows it, then sent to the link.
	openBilling: function () {
		var $button = $(this);
		var tab = window.open('', '_blank');
		if (tab) {
			tab.opener = null;
		}
		$('#relay-account-error, #relay-account-done, #relay-billing-blocked').hide();
		$button.addClass('loading disabled');
		$.ajax({ url: SipPhoneRelayAccount.url('relayBillingLink'), method: 'POST', dataType: 'json' })
			.done(function (response) {
				if (!response || response.success !== true || !/^https:\/\//.test(response.url || '')) {
					if (tab) {
						tab.close();
					}
					$('#relay-account-error').text(response && response.error ? response.error
						: SipPhoneRelayAccount.t('module_sipphonepush_RelayStatusFailed')).show();
					return;
				}
				if (tab) {
					tab.location.href = response.url;
					$('#relay-account-done').text(SipPhoneRelayAccount.t('module_sipphonepush_RelayBillingOpened')).show();
				} else {
					$('#relay-billing-link').attr('href', response.url);
					$('#relay-billing-blocked').show();
				}
			})
			.fail(function () {
				if (tab) {
					tab.close();
				}
				$('#relay-account-error').text(SipPhoneRelayAccount.t('module_sipphonepush_RelayStatusFailed')).show();
			})
			.always(function () {
				$button.removeClass('loading disabled');
			});
	},

	// The subscription line: what it is and what it does next.
	billingText: function (b) {
		var self = SipPhoneRelayAccount;
		if (b.status === 'none') {
			return self.t('module_sipphonepush_RelayBillingNone');
		}
		var plan = b.plan + (b.phones > 0 ? ', ' + self.t('module_sipphonepush_RelayBillingPhones', { phones: b.phones }) : '');
		var cycle = self.t(b.interval === 'year' ? 'module_sipphonepush_RelayCycleYear' : 'module_sipphonepush_RelayCycleMonth');
		var text;
		if (b.status === 'past_due') {
			text = self.t('module_sipphonepush_RelayBillingPastDue', { plan: plan });
		} else if (b.ends) {
			text = self.t('module_sipphonepush_RelayBillingEnds', { plan: plan, cycle: cycle, date: b.ends });
		} else if (b.pauses) {
			text = self.t('module_sipphonepush_RelayBillingPauses', { plan: plan, cycle: cycle, date: b.pauses });
		} else {
			text = self.t('module_sipphonepush_RelayBillingRenews', { plan: plan, cycle: cycle, date: b.renews });
		}
		if (b.subscriptions > 1) {
			text += ' ' + self.t('module_sipphonepush_RelayBillingSeveral', { count: b.subscriptions });
		}
		return text;
	},

	load: function () {
		$('#relay-account-loading').show();
		$.ajax({ url: SipPhoneRelayAccount.url('relayStatus'), method: 'POST', dataType: 'json' })
			.done(SipPhoneRelayAccount.show)
			.fail(function () {
				SipPhoneRelayAccount.show(null);
			})
			.always(function () {
				$('#relay-account-loading').hide();
			});
	},

	list: function ($list, items) {
		$list.empty();
		$.each(items, function (i, item) {
			$list.append($('<li></li>').text(item));
		});
	},

	show: function (s) {
		var self = SipPhoneRelayAccount;
		var banner = [];
		$('#relay-register, #relay-registered, #relay-account-state').hide();
		if (!s || s.success !== true) {
			$('#relay-account-state').text(self.t('module_sipphonepush_RelayStatusFailed')).show();
			return;
		}
		if (s.state === 'registered') {
			$('#relay-account-email').text(s.email);
			$('#relay-account-confirmed').empty().append($('<span class="ui mini label"></span>')
				.addClass(s.confirmed ? 'green' : 'orange')
				.text(self.t(s.confirmed ? 'module_sipphonepush_RelayConfirmed' : 'module_sipphonepush_RelayNotConfirmed')));
			$('#relay-account-plan').text(s.plan + (s.suspended ? ' (' + self.t('module_sipphonepush_RelaySuspended') + ')' : ''));
			$('#relay-account-phones').text(s.phoneLimit > 0
				? self.t('module_sipphonepush_RelayPhonesOf', { phones: s.phones, limit: s.phoneLimit })
				: self.t('module_sipphonepush_RelayPhonesAny', { phones: s.phones }));
			self.list($('#relay-account-notices ul'), s.notices || []);
			$('#relay-account-notices').toggle((s.notices || []).length > 0);
			$('#relay-resend-button').toggle(!s.confirmed);
			// A relay that sells plans answers with billing; others (and relays before billing) without.
			if (s.billing) {
				$('#relay-account-billing').text(self.billingText(s.billing));
			}
			$('#relay-account-billing-row, #relay-billing-button').toggle(!!s.billing);
			banner = s.notices || [];
			$('#relay-registered').show();
		} else if (s.state === 'unregistered' || s.state === 'bad-key') {
			var parts = [];
			if (s.state === 'bad-key') {
				parts.push(self.t('module_sipphonepush_RelayBadKey'));
			}
			if (s.otherRelay) {
				parts.push(self.t('module_sipphonepush_RelayOtherRelay', { relay: s.otherRelay }));
			}
			parts.push(s.signupPhones > 0
				? self.t('module_sipphonepush_RelayRegisterText', { phones: s.signupPhones })
				: self.t('module_sipphonepush_RelayRegisterTextAny'));
			parts.push(s.keylessUntil
				? self.t('module_sipphonepush_RelayKeylessUntil', { date: s.keylessUntil })
				: self.t('module_sipphonepush_RelayKeylessOpen'));
			$('#relay-register-text').text(parts.join(' '));
			if (!$('#relay_register_email').val() && s.email) {
				$('#relay_register_email').val(s.email);
			}
			if (s.state === 'bad-key') {
				banner.push(self.t('module_sipphonepush_RelayBadKey'));
			} else if (s.keylessUntil) {
				banner.push(self.t('module_sipphonepush_RelayBannerKeyless', { date: s.keylessUntil }));
			}
			$('#relay-register').show();
		} else if (s.state === 'no-accounts') {
			$('#relay-account-state').text(self.t('module_sipphonepush_RelayNoAccounts', { relay: s.relay })).show();
		} else {
			$('#relay-account-state').text(self.t('module_sipphonepush_RelayUnreachable', { relay: s.relay, detail: s.detail || '' })).show();
		}
		self.list($('#relay-account-banner-list'), banner);
		$('#relay-account-banner').toggle(banner.length > 0);
	},

	// Posts one button's action; on success shows the message doneKey(response) names and reloads the status.
	post: function (action, data, $button, doneKey) {
		$('#relay-account-error, #relay-account-done').hide();
		$button.addClass('loading disabled');
		$.ajax({ url: SipPhoneRelayAccount.url(action), method: 'POST', dataType: 'json', data: data })
			.done(function (response) {
				if (!response || response.success !== true) {
					$('#relay-account-error').text(response && response.error ? response.error
						: SipPhoneRelayAccount.t('module_sipphonepush_RelayStatusFailed')).show();
					return;
				}
				$('#relay-account-done').text(SipPhoneRelayAccount.t(doneKey(response))).show();
				SipPhoneRelayAccount.load();
			})
			.fail(function () {
				$('#relay-account-error').text(SipPhoneRelayAccount.t('module_sipphonepush_RelayStatusFailed')).show();
			})
			.always(function () {
				$button.removeClass('loading disabled');
			});
	},
};

$(document).ready(function () {
	ModuleSipPhonePush.initialize();
	SipPhoneSetupLinks.initialize();
	SipPhoneRelayAccount.initialize();
});
