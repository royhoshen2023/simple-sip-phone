{{ form(['action': 'module-sip-phone-push/module-sip-phone-push/save', 'method': 'post', 'role': 'form', 'class': 'ui large form', 'id': 'module-sip-phone-push-form']) }}
    {{ form.render('id') }}

    <div class="ui info message">
        {{ t._('module_sipphonepush_Intro') }}
    </div>

    <h4 class="ui dividing header">{{ t._('module_sipphonepush_ModeHeader') }}</h4>

    <div class="ten wide field">
        <label>{{ t._('module_sipphonepush_PushMode') }}</label>
        {{ form.render('push_mode') }}
    </div>

    <div id="relay-settings">
        <div class="ui message">{{ t._('module_sipphonepush_RelayInfo') }}</div>
        <div class="ten wide field">
            <label>{{ t._('module_sipphonepush_RelayUrl') }}</label>
            {{ form.render('relay_url') }}
        </div>
    </div>

    <div id="own-key-settings">
    <h4 class="ui dividing header">{{ t._('module_sipphonepush_ApnsHeader') }}</h4>
    <div class="ui message">{{ t._('module_sipphonepush_OwnKeyInfo') }}</div>

    <div class="four wide field">
        <label>{{ t._('module_sipphonepush_TeamId') }}</label>
        {{ form.render('team_id') }}
    </div>

    <div class="four wide field">
        <label>{{ t._('module_sipphonepush_KeyId') }}</label>
        {{ form.render('key_id') }}
    </div>

    <div class="ten wide field">
        <label>{{ t._('module_sipphonepush_AuthKey') }}</label>
        {% if keyIsSet %}
            <div class="ui green text">{{ t._('module_sipphonepush_AuthKeyStored') }}</div>
        {% endif %}
        {{ form.render('auth_key') }}
    </div>
    </div>

    <div class="field">
        <label>{{ t._('module_sipphonepush_WaitSeconds') }}</label>
        {{ form.render('wait_seconds') }}
    </div>

    <h4 class="ui dividing header">{{ t._('module_sipphonepush_RecordingsHeader') }}</h4>
    <div class="field">
        <div class="ui toggle checkbox" id="app-recordings-toggle">
            {{ form.render('app_recordings') }}
            <label>{{ t._('module_sipphonepush_AppRecordings') }}</label>
        </div>
    </div>
    <div id="recordings-scope-settings">
        <div class="ten wide field">
            <label>{{ t._('module_sipphonepush_RecordingsScope') }}</label>
            {{ form.render('recordings_scope') }}
        </div>
        <div class="ten wide field" id="recordings-extensions-field">
            <label>{{ t._('module_sipphonepush_RecordingsExtensions') }}</label>
            <div class="ui fluid multiple search selection dropdown" id="recordings-extensions-dropdown">
                {{ form.render('recordings_extensions') }}
                <i class="dropdown icon"></i>
                <div class="default text">{{ t._('module_sipphonepush_RecordingsExtensionsPlaceholder') }}</div>
                <div class="menu">
                    {% for choice in recordingChoices %}
                        <div class="item" data-value="{{ choice['number']|e }}">{{ choice['number']|e }}{% if choice['name'] != '' %} {{ choice['name']|e }}{% endif %}</div>
                    {% endfor %}
                </div>
            </div>
        </div>
    </div>
    <div class="ui message">{{ t._('module_sipphonepush_RecordingsInfo') }}</div>

    {{ partial("partials/submitbutton", ['indexurl': 'module-sip-phone-push/module-sip-phone-push/index']) }}
</form>

<h4 class="ui dividing header">{{ t._('module_sipphonepush_LinkHeader') }}</h4>
<div class="ui message">{{ t._('module_sipphonepush_LinkInfo') }}</div>
<div class="ui large form" id="setup-link-form">
    <div class="fields">
        <div class="five wide field">
            <label>{{ t._('module_sipphonepush_LinkExtension') }}</label>
            <div class="ui fluid search selection dropdown" id="link-extension-dropdown">
                <input type="hidden" id="link_extension">
                <i class="dropdown icon"></i>
                <div class="default text">{{ t._('module_sipphonepush_LinkExtensionPlaceholder') }}</div>
                <div class="menu">
                    {% for choice in recordingChoices %}
                        <div class="item" data-value="{{ choice['number']|e }}">{{ choice['number']|e }}{% if choice['name'] != '' %} {{ choice['name']|e }}{% endif %}</div>
                    {% endfor %}
                </div>
            </div>
        </div>
        <div class="six wide field">
            <label>{{ t._('module_sipphonepush_LinkServer') }}</label>
            <input type="text" id="link_server" value="{{ linkServer|e }}" placeholder="pbx.example.com" autocomplete="off" spellcheck="false">
        </div>
        <div class="three wide field">
            <label>{{ t._('module_sipphonepush_LinkTransport') }}</label>
            <select class="ui selection dropdown" id="link_transport">
                <option value="udp"{% if linkTransport == 'udp' %} selected{% endif %}>UDP</option>
                <option value="tcp"{% if linkTransport == 'tcp' %} selected{% endif %}>TCP</option>
            </select>
        </div>
    </div>
    <button type="button" class="ui blue button" id="make-link-button"><i class="linkify icon"></i> {{ t._('module_sipphonepush_LinkMake') }}</button>
    <div class="ui error message" id="link-error" style="display: none;"></div>
</div>

<div id="link-result" style="display: none; margin-top: 1.5em;">
    <div class="ui warning message">{{ t._('module_sipphonepush_LinkWarning') }}</div>
    <div class="ui info message" id="link-note" style="display: none;"></div>
    <div class="ui stackable grid">
        <div class="ten wide column">
            <div class="ui form">
                <div class="field">
                    <label>{{ t._('module_sipphonepush_LinkMessage') }}</label>
                    <textarea id="link-message" rows="4" readonly spellcheck="false"></textarea>
                </div>
            </div>
            <div style="margin-top: 1em;">
                <button type="button" class="ui button" id="copy-link-message"><i class="copy icon"></i> {{ t._('module_sipphonepush_LinkCopyMessage') }}</button>
                <button type="button" class="ui basic button" id="copy-link-url"><i class="linkify icon"></i> {{ t._('module_sipphonepush_LinkCopyLink') }}</button>
                <span class="ui green text" id="link-copied" style="display: none; margin-left: .5em;">{{ t._('module_sipphonepush_LinkCopied') }}</span>
            </div>
        </div>
        <div class="six wide column center aligned">
            <div id="link-qr" style="max-width: 260px; margin: 0 auto; background: #fff; padding: 8px;"></div>
            <p style="margin-top: .6em;">{{ t._('module_sipphonepush_LinkQrHint') }}</p>
        </div>
    </div>
</div>

<h4 class="ui dividing header">{{ t._('module_sipphonepush_DevicesHeader') }}</h4>
{% if devices|length == 0 %}
    <p>{{ t._('module_sipphonepush_NoDevices') }}</p>
{% else %}
    <table class="ui very basic compact table">
        <thead>
        <tr>
            <th>{{ t._('module_sipphonepush_ColExtension') }}</th>
            <th>{{ t._('module_sipphonepush_ColApp') }}</th>
            <th>{{ t._('module_sipphonepush_ColToken') }}</th>
            <th>{{ t._('module_sipphonepush_ColSeen') }}</th>
        </tr>
        </thead>
        <tbody>
        {% for device in devices %}
            <tr>
                <td>{{ device['extension'] }}</td>
                <td>{{ device['app'] }}{% if device['sandbox'] %} <span class="ui mini label">sandbox</span>{% endif %}</td>
                <td><code>{{ device['token'] }}</code></td>
                <td>{{ device['seen'] }}</td>
            </tr>
        {% endfor %}
        </tbody>
    </table>
{% endif %}
