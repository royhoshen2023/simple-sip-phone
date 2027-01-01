package com.royhoshen2023.sipphone.sip

import android.content.Context
import android.os.SystemClock
import com.royhoshen2023.sipphone.BuildConfig
import com.royhoshen2023.sipphone.telecom.CallController
import com.royhoshen2023.sipphone.telecom.CallNotifications
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.update
import org.linphone.core.Account
import org.linphone.core.AudioDevice
import org.linphone.core.Call
import org.linphone.core.Core
import org.linphone.core.CoreListenerStub
import org.linphone.core.Factory
import org.linphone.core.LogLevel
import org.linphone.core.MediaEncryption
import org.linphone.core.PayloadType
import org.linphone.core.Reason
import org.linphone.core.RegistrationState
import org.linphone.core.TransportType

enum class CallPhase { IDLE, INCOMING, OUTGOING, ACTIVE, ENDED }

/** Where the call's sound goes. */
enum class AudioRoute(val label: String) {
    PHONE("Phone"), SPEAKER("Speaker"), BLUETOOTH("Bluetooth"), HEADSET("Headset")
}

/** What the screens show. */
data class SipState(
    val registrationText: String = "Not registered",
    val isRegistered: Boolean = false,
    /** Why registering failed, when the PBX's one-word answer needs explaining (shown on the Account tab). */
    val problem: RegistrationProblem? = null,
    val phase: CallPhase = CallPhase.IDLE,
    val remoteParty: String = "",
    val isMuted: Boolean = false,
    /** This phone put the call on hold (the other side hears the PBX's music on hold). */
    val isOnHold: Boolean = false,
    /** The other side put the call on hold. */
    val isHeldByRemote: Boolean = false,
    val lastCallError: String? = null,
    /** SystemClock.elapsedRealtime() when the call was answered, for the timer. */
    val connectedAt: Long? = null,
    val audioRoutes: List<AudioRoute> = listOf(AudioRoute.PHONE, AudioRoute.SPEAKER),
    val audioRoute: AudioRoute = AudioRoute.PHONE,
)

/**
 * Owns the linphone SIP core: registration, placing and receiving calls, and in-call controls, as the
 * iPhone app's SipManager.swift (keep the two in step). Everything here runs on the main thread, where
 * linphone's core lives and iterates.
 */
object SipManager {
    private lateinit var context: Context
    private lateinit var store: AccountStore
    private lateinit var rejectedPassword: RejectedPassword
    lateinit var core: Core
        private set
    private lateinit var telecom: CallController
    private var started = false

    private val _state = MutableStateFlow(SipState())
    val state: StateFlow<SipState> = _state.asStateFlow()

    /** The account as edited on the Account tab; saved by register(). */
    private val _settings = MutableStateFlow(AccountSettings())
    val settings: StateFlow<AccountSettings> = _settings.asStateFlow()

    /** A setup link waiting for the user to confirm it. */
    private val _pendingSetup = MutableStateFlow<SetupLink?>(null)
    val pendingSetup: StateFlow<SetupLink?> = _pendingSetup.asStateFlow()

    private var registeredSettings: AccountSettings? = null
    private var stopWhenCallsEnd = false
    /** Call-IDs of the calls this phone ended or declined, so Android hears whose side hung up. */
    private val endedHere = mutableSetOf<String>()
    /** Call-IDs whose sound was already sent to a headset or Bluetooth device when they connected. */
    private val routedOnConnect = mutableSetOf<String>()
    /** Call-IDs of calls turned away because another call was going on: never shown, their end changes nothing. */
    private val turnedAway = mutableSetOf<String>()

    fun start(appContext: Context) {
        if (started) return
        started = true
        context = appContext.applicationContext
        store = AccountStore(context)
        rejectedPassword = RejectedPassword(context)
        _settings.value = store.load()

        val factory = Factory.instance()
        factory.enableLogcatLogs(true)
        // Debug builds include the full SIP messages, which Share log on the Account tab then contains.
        factory.loggingService.setLogLevel(if (BuildConfig.DEBUG) LogLevel.Message else LogLevel.Warning)
        factory.loggingService.addListener { _, _, level, message -> AppLog.keep("[$level] $message") }

        core = factory.createCore("", "", context)
        // "SipPhone/0.1.0 (Android)" instead of linphone's own name, so the PBX's logs and registrations
        // show which phone this is.
        core.setUserAgent("SipPhone", "${BuildConfig.VERSION_NAME} (Android)")
        core.ringDuringIncomingEarlyMedia = false
        // Use IPv4. Many PBXs only recognise IPv4 LAN subnets and treat IPv6 sources as WAN, rejecting the REGISTER.
        core.isIpv6Enabled = false
        // End a call whose other side vanished without a BYE (lost network, crashed phone).
        core.nortpTimeout = 30
        // Keep the NAT mapping to the PBX open so it can reach the app (BYE, CANCEL, re-INVITE) mid-call.
        core.isKeepAliveEnabled = true
        // The phone's own ringtone (linphone checks the ring/vibrate/silent switch and Do Not Disturb mutes it).
        core.isNativeRingingEnabled = true
        configureAudioCodecs()

        telecom = CallController(context)
        // With Android's call system in charge, it also handles audio focus (other apps' sound pausing).
        core.config.setBool("audio", "android_disable_audio_focus_requests", telecom.isEnabled)

        core.addListener(object : CoreListenerStub() {
            override fun onCallStateChanged(core: Core, call: Call, state: Call.State, message: String) =
                handle(call, state, message)

            override fun onAccountRegistrationStateChanged(core: Core, account: Account, state: RegistrationState, message: String) =
                handleRegistration(state, message, account.error)

            override fun onAudioDevicesListUpdated(core: Core) = refreshAudioRoutes()
            override fun onAudioDeviceChanged(core: Core, audioDevice: AudioDevice) = refreshAudioRoutes()
        })
        core.start()

        val s = _settings.value
        if (s.isComplete) {
            if (rejectedPassword.matches(s)) {
                // Trying again by itself would count as another failed sign-in on the PBX.
                AppLog.log("SipPhone: not registering: the PBX rejected this password last time (Save & register tries again)")
                _state.update { it.copy(registrationText = "Failed: wrong password", problem = RegistrationProblem.WRONG_PASSWORD) }
            } else {
                register()
            }
        }
    }

    /**
     * Use the codecs PBXs and desk phones speak natively: G.722 (HD voice), then G.711 (PCMA/PCMU).
     * Opus is turned off: Asterisk/MikoPBX has to convert it for every other phone, and its Opus decoder
     * rejects some of linphone's packets, which drops audio.
     */
    private fun configureAudioCodecs() {
        val preferred = listOf("G722", "PCMA", "PCMU")
        val ordered = mutableListOf<PayloadType>()
        val rest = mutableListOf<PayloadType>()
        for (pt in core.audioPayloadTypes) {
            val mime = pt.mimeType.uppercase()
            if (mime in preferred) {
                pt.enable(true)
                ordered += pt
            } else {
                // telephone-event (DTMF) is kept; everything else (Opus, Speex, iLBC, ...) is off.
                pt.enable(mime == "TELEPHONE-EVENT")
                rest += pt
            }
        }
        ordered.sortBy { preferred.indexOf(it.mimeType.uppercase()) }
        core.audioPayloadTypes = (ordered + rest).toTypedArray()
        AppLog.log("SipPhone: audio codecs: ${ordered.joinToString { it.mimeType }}")
    }

    // region Account

    fun editSettings(change: (AccountSettings) -> AccountSettings) = _settings.update(change)

    /** A link opened the app: ask the user to confirm it. Returns false for links that aren't setup links. */
    fun openSetupLink(url: String): Boolean {
        val link = SetupLink.parse(url)
        if (link == null) {
            if ("setup" in url) AppLog.log("SipPhone: a setup link was opened but its details are missing or not usable")
            return false
        }
        AppLog.log("SipPhone: setup link opened for ${link.username}@${link.server} (${link.transport.label})")
        _pendingSetup.value = link
        return true
    }

    fun dismissSetup() { _pendingSetup.value = null }

    /**
     * The user confirmed a setup link: use its account and register. Without a password in the link the
     * account is filled in but not saved, for the user to type the password and tap Save & register.
     */
    fun applySetup(link: SetupLink) {
        _settings.update {
            it.copy(username = link.username, domain = link.server, transport = link.transport, password = link.password)
        }
        _pendingSetup.value = null
        if (link.password.isEmpty()) return
        AppLog.log("SipPhone: registering ${link.username}@${link.server} from a setup link")
        register()
    }

    fun register() {
        val s = _settings.value.trimmed()
        _settings.value = s
        store.save(s)
        if (!s.isComplete) return
        // Saved by the user (or a setup link): try these credentials, even if the PBX rejected them before.
        rejectedPassword.forget()
        _state.update { it.copy(problem = null) }
        stopWhenCallsEnd = false
        registeredSettings = s
        unregister(removeOnly = true)

        try {
            val factory = Factory.instance()
            val auth = factory.createAuthInfo(s.username, "", s.password, "", "", s.host)
            val params = core.createAccountParams()
            params.setIdentityAddress(
                factory.createAddress("sip:${s.username}@${s.domain}")
                    ?: throw IllegalArgumentException("the user name or server isn't valid")
            )
            val server = factory.createAddress("sip:${s.domain}")
                ?: throw IllegalArgumentException("the server isn't a valid address")
            server.setTransport(if (s.transport == SipTransport.TCP) TransportType.Tcp else TransportType.Udp)
            params.setServerAddress(server)
            params.isRegisterEnabled = true
            // Send every request through the PBX, including BYE/CANCEL inside a call. Otherwise linphone
            // sends them to the address in the PBX's Contact header, which is often an external/NAT address
            // the phone can't reach, so hanging up never reaches the other side.
            params.isOutboundProxyEnabled = true
            // Pushes are the app's own business (phase 2), not linphone's.
            params.pushNotificationAllowed = false
            params.remotePushNotificationAllowed = false
            // No push token yet: the app can't be woken, so it registers for an hour, as linphone does by default.
            params.contactUriParameters = ""
            params.expires = AWAKE_REGISTRATION

            val account = core.createAccount(params)
            core.addAuthInfo(auth)
            core.addAccount(account)
            core.defaultAccount = account
        } catch (e: Exception) {
            _state.update { it.copy(registrationText = "Config error: ${e.message}") }
        }
    }

    fun unregister(removeOnly: Boolean = false) {
        for (account in core.accountList) {
            if (!removeOnly) {
                account.params.clone().let {
                    it.isRegisterEnabled = false
                    account.setParams(it)
                }
            }
            core.removeAccount(account)
        }
        core.clearAllAuthInfo()
        if (!removeOnly) {
            stopWhenCallsEnd = false
            _state.update { it.copy(isRegistered = false, registrationText = "Not registered", problem = null) }
        }
    }

    private fun handleRegistration(state: RegistrationState, message: String, reason: Reason) {
        val current = _state.value
        // The account removed after a rejected password reports "None" on its way out: keep saying why.
        if (current.problem == RegistrationProblem.WRONG_PASSWORD &&
            (state == RegistrationState.None || state == RegistrationState.Cleared)) return
        if (state == RegistrationState.Ok) {
            rejectedPassword.forget()
            stopWhenCallsEnd = false
        }
        if (state == RegistrationState.Failed && reason == Reason.Unauthorized) {
            _state.update { it.copy(isRegistered = false) }
            stopAfterRejectedPassword()
            return
        }
        _state.update {
            it.copy(
                isRegistered = state == RegistrationState.Ok,
                problem = if (state == RegistrationState.Progress || state == RegistrationState.Refreshing) it.problem
                    else if (state == RegistrationState.Failed && reason == Reason.Forbidden) RegistrationProblem.REFUSED_NETWORK
                    else null,
                registrationText = when (state) {
                    RegistrationState.Ok -> "Registered"
                    RegistrationState.Progress, RegistrationState.Refreshing -> "Registering…"
                    RegistrationState.Failed -> "Failed: $message"
                    else -> "Not registered"
                },
            )
        }
    }

    /**
     * The PBX rejected the extension or password: 401 again after linphone answered its challenge. linphone
     * would try again every minute, and the app each time it opens. Each try counts as a failed sign-in,
     * and a few in a row make MikoPBX's intrusion protection ban this phone's address (from then on every
     * REGISTER gets 403 Forbidden, whatever the password). So stop until the user taps Save & register.
     */
    private fun stopAfterRejectedPassword() {
        _state.update { it.copy(registrationText = "Failed: wrong password", problem = RegistrationProblem.WRONG_PASSWORD) }
        rejectedPassword.remember(registeredSettings ?: _settings.value)
        // During a call, the account carries the call's requests: stop once the calls are over.
        if (hasLiveCall()) {
            stopWhenCallsEnd = true
            return
        }
        stopWhenCallsEnd = false
        AppLog.log("SipPhone: the PBX rejected the password of ${(registeredSettings ?: _settings.value).username}, not trying again until Save & register")
        // Forget the password first: removing the account sends an unREGISTER, which would sign in with it again.
        core.clearAllAuthInfo()
        unregister(removeOnly = true)
    }

    /** The app came to the screen: register again, so the PBX has the phone's current address. */
    fun appBecameActive() {
        if (!started) return
        core.enterForeground()
        if (core.defaultAccount == null) return
        AppLog.log("SipPhone: app became active, renewing the registration")
        reconnectIfStale()
        core.refreshRegisters()
    }

    fun appWentToBackground() {
        if (started) core.enterBackground()
    }

    /**
     * Over TCP, a connection to the PBX can die while the app is in the background without either side
     * noticing, and a REGISTER sent on it waits about 30 seconds to time out. linphone's push check finds a
     * dead connection at once and opens a new one (see the iPhone app's reconnectIfStale).
     */
    private fun reconnectIfStale() {
        if (core.defaultAccount?.params?.transport != TransportType.Tcp) return
        AppLog.log("SipPhone: checking the TCP connection to the PBX")
        core.processPushNotification("")
    }

    // endregion

    // region Calls

    private val currentCall: Call? get() = core.currentCall ?: core.calls.firstOrNull()

    private fun Call.isLive() = state != Call.State.End && state != Call.State.Released && state != Call.State.Error

    private fun Call.isRinging() = state == Call.State.IncomingReceived || state == Call.State.IncomingEarlyMedia

    private fun hasLiveCall() = core.calls.any { it.isLive() }

    private val Call.id: String get() = callLog.callId ?: ""

    /** Dial a number or extension through the registrar, or a full SIP address or IP address to call an IP phone directly. */
    fun dial(typed: String) {
        val uri = dialTarget(typed, _settings.value) ?: return
        context.getSharedPreferences("calls", Context.MODE_PRIVATE).edit().putString("lastDialed", typed.trim()).apply()
        val address = Factory.instance().createAddress(uri) ?: run {
            _state.update { it.copy(lastCallError = "Not a valid number or address") }
            return
        }
        val params = core.createCallParams(null) ?: return
        params.mediaEncryption = MediaEncryption.None
        if (core.inviteAddressWithParams(address, params) == null) {
            _state.update { it.copy(lastCallError = "Call failed") }
        }
    }

    /** The number called last, for Redial. */
    fun lastDialed(): String = context.getSharedPreferences("calls", Context.MODE_PRIVATE).getString("lastDialed", "") ?: ""

    fun answer() {
        val call = core.calls.firstOrNull { it.isRinging() } ?: return
        AppLog.log("SipPhone: answering")
        call.accept()
    }

    /** Ends the call, or declines the ringing one. */
    fun hangUp() {
        val call = core.calls.firstOrNull { it.isRinging() } ?: currentCall ?: return
        end(call)
    }

    /**
     * Hangs up, or turns a ringing call away as busy (486 Busy Here), as desk phones do: MikoPBX then
     * treats it like a busy phone, with the extension's "on busy" forwarding (voicemail, a mobile) or a
     * busy caller. A 603 Decline reaches the caller as 403 Forbidden, since Asterisk maps it to "call
     * rejected" (see the iPhone app's CallKitManager.endSipCall).
     */
    private fun end(call: Call) {
        endedHere += call.id
        if (call.isRinging()) {
            AppLog.log("SipPhone: declining the call as busy (486)")
            if (call.decline(Reason.Busy) != 0) call.terminate()
        } else {
            call.terminate()
        }
    }

    /** Asked by Android (a watch, a car or a Bluetooth headset): answer this call. False if it isn't ringing. */
    fun answerFromSystem(call: Call): Boolean {
        if (!call.isRinging()) return false
        AppLog.log("SipPhone: answering (asked by Android)")
        return call.accept() == 0
    }

    /** Asked by Android (a watch, a car, a Bluetooth headset, or the call screen): end this call. */
    fun endFromSystem(call: Call) {
        if (!call.isLive()) return
        end(call)
    }

    fun wasEndedHere(call: Call) = call.id in endedHere

    fun setMuted(muted: Boolean) {
        core.isMicEnabled = !muted
        _state.update { it.copy(isMuted = muted) }
    }

    /** Hold or resume. Returns false if the call can't be held or resumed in its state. */
    fun setOnHold(onHold: Boolean, call: Call? = currentCall): Boolean {
        call ?: return false
        val state = call.state
        when {
            onHold && (state == Call.State.Paused || state == Call.State.Pausing) -> return true
            !onHold && (state == Call.State.StreamsRunning || state == Call.State.PausedByRemote) -> return true
            onHold && (state == Call.State.StreamsRunning || state == Call.State.PausedByRemote) -> {}
            !onHold && state == Call.State.Paused -> {}
            else -> {
                AppLog.log("SipPhone: can't ${if (onHold) "hold" else "resume"} the call while it is $state")
                return false
            }
        }
        val result = if (onHold) call.pause() else call.resume()
        AppLog.log("SipPhone: call ${if (onHold) "put on hold" else "resumed"}${if (result != 0) " failed ($result)" else ""}")
        return result == 0
    }

    /** Send DTMF, e.g. the door-open code on an intercom or door station. */
    fun sendDtmf(digit: Char) {
        currentCall?.sendDtmf(digit)
    }

    private fun AudioDevice.route(): AudioRoute? = when (type) {
        AudioDevice.Type.Earpiece -> AudioRoute.PHONE
        AudioDevice.Type.Speaker -> AudioRoute.SPEAKER
        AudioDevice.Type.Bluetooth, AudioDevice.Type.HearingAid -> AudioRoute.BLUETOOTH
        AudioDevice.Type.Headset, AudioDevice.Type.Headphones, AudioDevice.Type.GenericUsb -> AudioRoute.HEADSET
        else -> null
    }

    private fun refreshAudioRoutes() {
        val outputs = core.audioDevices.filter { it.hasCapability(AudioDevice.Capabilities.CapabilityPlay) }
        val routes = outputs.mapNotNull { it.route() }.distinct().sortedBy { it.ordinal }
        val current = (currentCall?.outputAudioDevice ?: core.outputAudioDevice)?.route() ?: AudioRoute.PHONE
        _state.update { it.copy(audioRoutes = routes.ifEmpty { listOf(AudioRoute.PHONE, AudioRoute.SPEAKER) }, audioRoute = current) }
    }

    fun selectAudio(route: AudioRoute) {
        val call = currentCall ?: return
        val devices = core.audioDevices
        val output = devices.firstOrNull { it.route() == route && it.hasCapability(AudioDevice.Capabilities.CapabilityPlay) } ?: return
        call.outputAudioDevice = output
        // A headset or Bluetooth device's own microphone with it; the phone's otherwise.
        val input = when (route) {
            AudioRoute.BLUETOOTH, AudioRoute.HEADSET ->
                devices.firstOrNull { it.route() == route && it.hasCapability(AudioDevice.Capabilities.CapabilityRecord) }
            else -> devices.firstOrNull { it.type == AudioDevice.Type.Microphone }
        }
        input?.let { call.inputAudioDevice = it }
        AppLog.log("SipPhone: sound to ${route.label} (${output.deviceName})")
        refreshAudioRoutes()
    }

    /** A call that connects while a Bluetooth device or headset is there uses it, as phone calls do. */
    private fun routeOnConnect(call: Call) {
        if (!routedOnConnect.add(call.id)) return
        val routes = core.audioDevices.filter { it.hasCapability(AudioDevice.Capabilities.CapabilityPlay) }.mapNotNull { it.route() }
        when {
            AudioRoute.BLUETOOTH in routes -> selectAudio(AudioRoute.BLUETOOTH)
            AudioRoute.HEADSET in routes -> selectAudio(AudioRoute.HEADSET)
            else -> refreshAudioRoutes()
        }
    }

    private fun describe(code: Int): String = when (code) {
        403 -> "Forbidden"
        404 -> "Not found (user isn't signed in)"
        408 -> "Timed out"
        480 -> "Unavailable (user offline)"
        486 -> "Busy"
        487 -> "Cancelled"
        488 -> "Incompatible audio settings"
        603 -> "Declined"
        else -> "Call failed"
    }

    /** Back to the keypad once no call is still going (calls that have ended don't count). */
    private fun returnToIdleIfNoCalls() {
        val live = hasLiveCall()
        if (!live && stopWhenCallsEnd) stopAfterRejectedPassword()
        val phase = _state.value.phase
        if (live || phase == CallPhase.IDLE) return
        _state.update {
            it.copy(phase = CallPhase.IDLE, isMuted = false, isOnHold = false, isHeldByRemote = false, connectedAt = null)
        }
        core.isMicEnabled = true
        CallNotifications.cancel(context)   // if it was shown without the call service
        endedHere.clear()
        routedOnConnect.clear()
    }

    private fun handle(call: Call, state: Call.State, message: String) {
        val address = call.remoteAddress
        val remote = address.displayName?.takeIf { it.isNotEmpty() } ?: address.username?.takeIf { it.isNotEmpty() }
            ?: address.asStringUriOnly() ?: "Unknown"
        AppLog.log("SipPhone: call state -> $state ($message) dir=${call.dir} reason=${call.reason} id=${call.id}")
        if (call.id in turnedAway) {
            if (state == Call.State.Released) turnedAway -= call.id
            return
        }

        when (state) {
            Call.State.IncomingReceived, Call.State.PushIncomingReceived -> {
                if (core.calls.any { it.id != call.id && it.isLive() }) {
                    // One call at a time, as on the iPhone: turn the new caller away without touching the current call.
                    AppLog.log("SipPhone: second incoming call while busy, declining it as busy (486)")
                    turnedAway += call.id
                    call.decline(Reason.Busy)
                    return
                }
                _state.update {
                    it.copy(
                        lastCallError = if (it.phase != CallPhase.INCOMING) null else it.lastCallError,
                        phase = CallPhase.INCOMING, remoteParty = remote,
                    )
                }
                if (state == Call.State.IncomingReceived) callStarted(call, remote)
            }
            Call.State.OutgoingInit -> {
                _state.update { it.copy(lastCallError = null, phase = CallPhase.OUTGOING, remoteParty = remote) }
                callStarted(call, remote)
            }
            Call.State.OutgoingProgress, Call.State.OutgoingRinging, Call.State.OutgoingEarlyMedia ->
                _state.update { it.copy(phase = CallPhase.OUTGOING, remoteParty = remote) }
            Call.State.Connected, Call.State.StreamsRunning -> {
                _state.update {
                    it.copy(
                        phase = CallPhase.ACTIVE, isOnHold = false, isHeldByRemote = false,
                        connectedAt = it.connectedAt ?: SystemClock.elapsedRealtime(),
                    )
                }
                if (state == Call.State.StreamsRunning) routeOnConnect(call)
            }
            Call.State.Pausing, Call.State.Paused -> _state.update { it.copy(isOnHold = true) }
            Call.State.PausedByRemote -> _state.update { it.copy(isHeldByRemote = true) }
            Call.State.End, Call.State.Error -> {
                val info = call.errorInfo
                val error = when {
                    info != null && info.protocolCode >= 300 ->
                        "${info.protocolCode} ${info.phrase?.takeIf { it.isNotEmpty() } ?: describe(info.protocolCode)}"
                    state == Call.State.Error -> message.ifEmpty { "Call failed" }
                    else -> null
                }
                _state.update { it.copy(phase = CallPhase.ENDED, lastCallError = error ?: it.lastCallError) }
                AppLog.log("SipPhone call ended: state=$state message=$message error=${error ?: "-"}")
                // Close the call screen shortly after, even if linphone's Released event comes late or never.
                android.os.Handler(android.os.Looper.getMainLooper()).postDelayed({ returnToIdleIfNoCalls() }, 1500)
            }
            Call.State.Released -> returnToIdleIfNoCalls()
            else -> {}
        }
    }

    /**
     * A call to show: Android's call system, then the call notification and the service that keeps the app
     * running for it. CallController starts the service once the call system has the call: from the
     * background, Android allows it only in that order.
     */
    private fun callStarted(call: Call, remote: String) {
        telecom.add(call, remote)
    }

    // endregion

    /** How long a registration lasts without a push token: an hour, as linphone does by default. */
    private const val AWAKE_REGISTRATION = 3600
}
