import Foundation
import AVFAudio
import linphonesw
import os

private let appLogger = Logger(subsystem: "com.royhoshen2023.sipphone", category: "SipPhone")

/// Logs a line that shows in full in the Mac Console app (NSLog text appears there as <private>).
func appLog(_ message: String) {
    appLogger.notice("\(message, privacy: .public)")
}

enum CallPhase: Equatable {
    case idle, incoming, outgoing, active, ended
}

/// Owns the linphone SIP core: registration, placing / receiving calls, and in-call controls.
/// The UI and CallKit both drive calls through this object.
final class SipManager: ObservableObject {
    static let shared = SipManager()

    @Published private(set) var registrationText = "Not registered"
    /// Why registering failed, when the PBX's one-word answer needs explaining (shown on the Account tab).
    @Published private(set) var registrationProblem: RegistrationProblem?
    @Published private(set) var isRegistered = false
    @Published private(set) var phase: CallPhase = .idle
    @Published private(set) var remoteParty = ""
    @Published private(set) var isMuted = false
    @Published private(set) var isSpeakerOn = false
    /// This phone put the call on hold (the other side hears the PBX's music on hold).
    @Published private(set) var isOnHold = false
    /// The other side put the call on hold.
    @Published private(set) var isHeldByRemote = false
    /// Why the last call failed (SIP status code and reason), shown on the keypad screen.
    @Published private(set) var lastCallError: String?
    @Published var settings = AccountSettings.load()
    /// A setup link that was opened and waits for the user to confirm it (SetupLinkView, shown once no call is going on).
    @Published var pendingSetup: SetupLink?

    private(set) var core: Core!
    private var coreDelegate: CoreDelegate!
    private(set) lazy var callKit = CallKitManager(sip: self)
    private var pushKit: PushKitManager?
    private var pushToken: String?
    private var started = false
    /// The account as register() last sent it, for RejectedPassword (the form may be edited since).
    private var registeredSettings: AccountSettings?
    /// The PBX rejected the password during a call: stop trying once the calls are over.
    private var stopWhenCallsEnd = false

    private init() {}

    // MARK: - Lifecycle

    func start() {
        guard !started else { return }
        started = true

        #if DEBUG
        LoggingService.Instance.logLevel = .Message   // includes full SIP messages in Xcode's console
        #else
        LoggingService.Instance.logLevel = .Warning
        #endif
        core = try! Factory.Instance.createCore(configPath: "", factoryConfigPath: "", systemContext: nil)
        // "SipPhone/0.0.8 (iOS)" instead of "Unknown", so the PBX's logs and registrations show which phone this is.
        let version = (Bundle.main.object(forInfoDictionaryKey: "CFBundleShortVersionString") as? String) ?? "0"
        core.setUserAgent(name: "SipPhone", version: "\(version) (iOS)")

        // CallKit owns the audio session; linphone only (de)activates it when told to.
        core.callkitEnabled = CallKitManager.isAvailable   // false in the Simulator: linphone rings and manages audio itself
        // Lets linphone receive VoIP pushes (PushKit) and send the token to the registrar
        // in the REGISTER Contact header (needs a push-capable proxy such as Flexisip).
        core.pushNotificationEnabled = false   // PushKitManager owns PushKit
        core.ringDuringIncomingEarlyMedia = false
        // Use IPv4. Many PBXs (e.g. 3CX) only recognise IPv4 LAN subnets and treat
        // IPv6 sources as WAN, rejecting the REGISTER.
        core.ipv6Enabled = false
        // End a call whose other side vanished without a BYE (lost network, crashed phone).
        core.nortpTimeout = 30
        // Keep the NAT mapping to the PBX open so it can reach the app (BYE, CANCEL, re-INVITE) mid-call.
        core.keepAliveEnabled = true
        configureAudioCodecs()

        coreDelegate = CoreDelegateStub(
            onCallStateChanged: { [weak self] _, call, state, message in
                self?.handle(call: call, state: state, message: message)
            },
            onAccountRegistrationStateChanged: { [weak self] _, account, state, message in
                self?.handleRegistration(state: state, message: message, reason: account.error)
            }
        )
        core.addDelegate(delegate: coreDelegate)
        PresenceManager.shared.attach(core: core)   // extension status for the Extensions tab

        _ = callKit // create the CXProvider early so pushes can be reported immediately
        if CallKitManager.isAvailable { pushKit = PushKitManager(sip: self) }
        try? core.start()

        if settings.isComplete {
            if RejectedPassword.matches(settings) {
                // Trying again by itself would count as another failed sign-in on the PBX.
                appLog("SipPhone: not registering: the PBX rejected this password last time (Save & register tries again)")
                registrationText = "Failed: wrong password"
                registrationProblem = .wrongPassword
            } else {
                register()
            }
        }
    }

    /// Use the codecs PBXs and desk phones speak natively: G.722 (HD voice), then G.711 (PCMA/PCMU).
    /// Opus is turned off: Asterisk/MikoPBX has to convert it for every other phone, and its Opus decoder
    /// rejects some of linphone's packets ("Codec opus returned invalid number of samples"), which
    /// drops audio.
    private func configureAudioCodecs() {
        let preferred = ["G722", "PCMA", "PCMU"]
        var ordered: [PayloadType] = []
        var rest: [PayloadType] = []
        for pt in core.audioPayloadTypes {
            let mime = pt.mimeType.uppercased()
            if preferred.contains(mime) {
                _ = pt.enable(enabled: true)
                ordered.append(pt)
            } else {
                // telephone-event (DTMF) is kept; everything else (Opus, Speex, iLBC, ...) is off.
                _ = pt.enable(enabled: mime == "TELEPHONE-EVENT")
                rest.append(pt)
            }
        }
        ordered.sort { (preferred.firstIndex(of: $0.mimeType.uppercased()) ?? 99) < (preferred.firstIndex(of: $1.mimeType.uppercased()) ?? 99) }
        core.audioPayloadTypes = ordered + rest
        appLog("SipPhone: audio codecs: \(ordered.map { $0.mimeType }.joined(separator: ", "))")
    }

    // MARK: - Setup links

    /// A link opened the app (a tapped setup link, or the website's setup page): ask the user to confirm it.
    /// Returns false for links that aren't setup links.
    @discardableResult
    func openSetupLink(_ url: URL) -> Bool {
        guard let link = SetupLink(url: url) else {
            if url.path.contains("setup") || url.scheme == SetupLink.scheme {
                appLog("SipPhone: a setup link was opened but its details are missing or not usable")
            }
            return false
        }
        appLog("SipPhone: setup link opened for \(link.username)@\(link.server) (\(link.transport.rawValue))")
        DispatchQueue.main.async { self.pendingSetup = link }
        return true
    }

    /// The user confirmed a setup link: use its account and register. Without a password in the link the
    /// account is filled in but not saved, for the user to type the password and tap Save & register.
    func applySetup(_ link: SetupLink) {
        var account = settings
        account.username = link.username
        account.domain = link.server
        account.transport = link.transport
        account.password = link.password
        settings = account
        pendingSetup = nil
        guard !link.password.isEmpty else { return }
        appLog("SipPhone: registering \(link.username)@\(link.server) from a setup link")
        register()
    }

    // MARK: - Registration

    func register() {
        settings.save()
        guard settings.isComplete else { return }
        // Saved by the user (or a setup link): try these credentials, even if the PBX rejected them before.
        RejectedPassword.forget()
        registrationProblem = nil
        stopWhenCallsEnd = false
        registeredSettings = settings
        unregister(removeOnly: true)

        // Another extension or PBX: the old extension list doesn't belong to it.
        let identity = "\(settings.username)@\(settings.domain)".lowercased()
        let lastIdentityKey = "sip.lastRegisteredIdentity"
        if let last = UserDefaults.standard.string(forKey: lastIdentityKey), last != identity {
            PresenceManager.shared.accountRemoved(clearList: true)
        }
        UserDefaults.standard.set(identity, forKey: lastIdentityKey)

        do {
            let s = settings
            let host = s.domain.split(separator: ":").first.map(String.init) ?? s.domain
            let auth = try Factory.Instance.createAuthInfo(username: s.username, userid: "", passwd: s.password,
                                                           ha1: "", realm: "", domain: host)
            let params = try core.createAccountParams()

            let identity = try Factory.Instance.createAddress(addr: "sip:\(s.username)@\(s.domain)")
            try params.setIdentityaddress(newValue: identity)

            let server = try Factory.Instance.createAddress(addr: "sip:\(s.domain)")
            try server.setTransport(newValue: s.transport.linphone)
            try params.setServeraddress(newValue: server)

            params.registerEnabled = true
            // Send every request through the PBX, including BYE/CANCEL inside a call. Otherwise linphone
            // sends them to the address in the PBX's Contact header, which is often an external/NAT address
            // the phone can't reach, so hanging up never reaches the other side.
            params.outboundProxyEnabled = true
            // Pushes are handled by PushKitManager, not by linphone.
            params.pushNotificationAllowed = false
            params.remotePushNotificationAllowed = false
            // RFC 8599 push parameters for the PBX push module (see mikopbx-module/), and how long to register.
            applyPushParameters(to: params)

            let account = try core.createAccount(params: params)
            core.addAuthInfo(info: auth)
            try core.addAccount(account: account)
            core.defaultAccount = account
        } catch {
            registrationText = "Config error: \(error.localizedDescription)"
        }
    }

    func unregister(removeOnly: Bool = false) {
        // Stop status subscriptions before the credentials go; Unregister also forgets the extension list.
        PresenceManager.shared.accountRemoved(clearList: !removeOnly)
        for account in core.accountList {
            if !removeOnly, let p = account.params?.clone() {
                p.registerEnabled = false
                account.params = p
            }
            core.removeAccount(account: account)
        }
        core.clearAllAuthInfo()
        if !removeOnly {
            isRegistered = false; registrationText = "Not registered"
            registrationProblem = nil; stopWhenCallsEnd = false
            // Signed out: the call recordings downloaded for this account go too.
            RecordingPlayer.shared.stop()
            RecordingsStore.shared.clear()
            RecordingPlayer.clearCache()
            Task { @MainActor in DoNotDisturb.shared.forget() }
        }
    }

    private func handleRegistration(state: RegistrationState, message: String, reason: Reason) {
        DispatchQueue.main.async {
            // The account removed after a rejected password reports "None" on its way out: keep saying why.
            if self.registrationProblem == .wrongPassword, state == .None || state == .Cleared { return }
            self.isRegistered = state == .Ok
            if state == .Ok {
                RejectedPassword.forget()
                self.stopWhenCallsEnd = false
            }
            if state == .Failed, reason == .Unauthorized {
                self.stopAfterRejectedPassword()
                return
            }
            if state != .Progress && state != .Refreshing {
                self.registrationProblem = state == .Failed && reason == .Forbidden ? .refusedNetwork : nil
            }
            switch state {
            case .Ok: self.registrationText = "Registered"
            case .Progress, .Refreshing: self.registrationText = "Registering…"
            case .Failed: self.registrationText = "Failed: \(message)"
            case .Cleared, .None: self.registrationText = "Not registered"
            @unknown default: self.registrationText = message
            }
        }
    }

    /// The PBX rejected the extension or password: 401 again after linphone answered its challenge. linphone
    /// would try again every minute, and the app on each open and push. Each try counts as a failed sign-in,
    /// and a few in a row make MikoPBX's intrusion protection ban this iPhone's address (from then on every
    /// REGISTER gets 403 Forbidden, whatever the password). So stop until the user taps Save & register.
    private func stopAfterRejectedPassword() {
        registrationText = "Failed: wrong password"
        registrationProblem = .wrongPassword
        RejectedPassword.remember(registeredSettings ?? settings)
        // During a call, the account carries the call's requests: stop once the calls are over.
        if core.calls.contains(where: { ![.End, .Released, .Error].contains($0.state) }) {
            stopWhenCallsEnd = true
            return
        }
        stopWhenCallsEnd = false
        appLog("SipPhone: the PBX rejected the password of \(registeredSettings?.username ?? settings.username), "
            + "not trying again until Save & register")
        // Forget the password first: removing the account sends an unREGISTER, which would sign in with it again.
        core.clearAllAuthInfo()
        unregister(removeOnly: true)
    }

    // MARK: - Push

    /// `pn-provider=apns.dev;pn-prid=<token>:voip;pn-param=<TEAM>.<bundle id>.voip`, or nil without a token.
    private var pushContactParameters: String? {
        guard let token = pushToken, let bundle = Bundle.main.bundleIdentifier else { return nil }
        let team = (Bundle.main.object(forInfoDictionaryKey: "SipPhoneTeamID") as? String) ?? ""
        #if DEBUG
        let provider = "apns.dev"   // Xcode builds get sandbox APNs tokens
        #else
        let provider = "apns"
        #endif
        let param = team.isEmpty ? "\(bundle).voip" : "\(team).\(bundle).voip"
        return "pn-provider=\(provider);pn-prid=\(token):voip;pn-param=\(param)"
    }

    /// Called by PushKitManager when iOS gives (or revokes) the VoIP push token.
    func setPushToken(_ token: String?) {
        guard token != pushToken else { return }
        pushToken = token
        appLog("SipPhone: VoIP push token \(token == nil ? "removed" : "received")")
        // Re-register with the new Contact parameters so the PBX learns the token.
        guard let account = core.defaultAccount, let params = account.params?.clone() else { return }
        applyPushParameters(to: params)
        account.params = params
    }

    /// How long a registration lasts. With a push token: 7 days, so the PBX keeps showing the extension
    /// online while iOS keeps the app asleep (ModuleSipPhonePush 1.6+ allows it; other PBXs shorten it to
    /// their own maximum). A call's push or opening the app renews it. Without a token the app can't be
    /// woken, so it registers for an hour, as linphone does by default.
    static let sleepingRegistration = 7 * 24 * 3600
    static let awakeRegistration = 3600

    private func applyPushParameters(to params: AccountParams) {
        params.contactUriParameters = pushContactParameters ?? ""
        params.expires = pushToken == nil ? Self.awakeRegistration : Self.sleepingRegistration
    }

    /// The app came to the screen: register again, so the PBX has the phone's current address (it may
    /// have changed while the app slept) and the 7 days start over.
    func appBecameActive() {
        guard started, core.defaultAccount != nil else { return }
        appLog("SipPhone: app became active, renewing the registration")
        reconnectIfStale()
        core.refreshRegisters()
        // Do Not Disturb may have been changed elsewhere (another device, the PBX).
        let account = settings
        Task { @MainActor in await DoNotDisturb.shared.refresh(account) }
    }

    /// A VoIP push arrived: register right away so the PBX sees the app is awake and dials it.
    func wakeForPush() {
        // Force a fresh REGISTER even if linphone thinks it is still registered: while the app was
        // suspended the PBX may have dropped the contact, and it waits for this REGISTER before dialing.
        appLog("SipPhone: push woke the app, re-registering (account state: \(core.defaultAccount?.state ?? .None))")
        reconnectIfStale()
        core.refreshRegisters()
    }

    /// Over TCP, the registration and the status subscriptions share one connection to the PBX. While the
    /// app sleeps, iOS can close that connection, or the network can drop it without either side noticing.
    /// A REGISTER sent on a dead connection waited about 30 seconds to time out before linphone opened a
    /// new one, so the app showed "Registering…" or failed, and a call's push could run out of time first.
    /// linphone's own push check finds a dead connection at once: it sends a keep-alive and, unless a call
    /// is going on, closes connections that have received nothing for 2 minutes (the PBX sends a keep-alive
    /// every 90 seconds, so a working one has). The REGISTER after it then goes out on a new connection.
    /// UDP has no connection to lose, so it is left as it was.
    private func reconnectIfStale() {
        guard core.defaultAccount?.params?.transport == .Tcp else { return }
        appLog("SipPhone: checking the TCP connection to the PBX")
        // No Call-ID: the push carries the PBX's call id, not the SIP one. Never nil (linphone needs a string).
        core.processPushNotification(callId: "")
    }

    // MARK: - Calls

    var currentCall: Call? { core.currentCall ?? core.calls.first }

    /// Dial a number/extension through the registrar, or a full SIP URI / IP address
    /// (e.g. `sip:100@192.168.1.50` or just `192.168.1.50`) to call an IP phone directly.
    func dial(_ target: String) {
        let t = target.trimmingCharacters(in: .whitespaces)
        guard !t.isEmpty else { return }
        let uri: String
        if t.hasPrefix("sip:") || t.hasPrefix("sips:") { uri = t }
        else if t.contains("@") { uri = "sip:\(t)" }
        else if t.contains(".") || t.contains(":") { uri = "sip:\(t)" }        // bare IP/host
        else if settings.isComplete { uri = "sip:\(t)@\(settings.domain)" }
        else { return }
        callKit.requestStartCall(handle: uri)
        CallIntentHandler.donate(number: t, name: PresenceManager.shared.name(for: t))
    }

    /// Called from CallKit's CXStartCallAction.
    func performOutgoingCall(to uri: String) -> Call? {
        guard let address = try? Factory.Instance.createAddress(addr: uri),
              let params = try? core.createCallParams(call: nil) else { return nil }
        params.mediaEncryption = .None
        return core.inviteAddressWithParams(addr: address, params: params)
    }

    func answer() { callKit.requestAnswer() }

    private static func describe(_ code: Int) -> String {
        switch code {
        case 403: return "Forbidden"
        case 404: return "Not found (user isn't signed in)"
        case 408: return "Timed out"
        case 480: return "Unavailable (user offline)"
        case 486: return "Busy"
        case 487: return "Cancelled"
        case 488: return "Incompatible audio settings"
        case 603: return "Declined"
        default: return "Call failed"
        }
    }

    func reportProblem(_ text: String) {
        DispatchQueue.main.async { self.lastCallError = text }
    }
    func hangUp() { callKit.requestEnd() }

    func setMuted(_ muted: Bool) { callKit.requestMute(muted) }

    /// Applied from CallKit's CXSetMutedCallAction (also fires when muting from the system UI).
    func applyMute(_ muted: Bool) {
        core.micEnabled = !muted
        DispatchQueue.main.async { self.isMuted = muted }
    }

    /// Hold or resume, through CallKit so the system call screen and CarPlay stay in step.
    func setOnHold(_ onHold: Bool) { callKit.requestHold(onHold) }

    /// Applied from CallKit's CXSetHeldCallAction: the app's Hold button, the system call screen,
    /// CarPlay, or iOS holding the call for a phone call the user answers. Sends the re-INVITE.
    /// Returns false if the call can't be held or resumed in its state.
    @discardableResult
    func applyHold(_ onHold: Bool, call: Call?) -> Bool {
        guard let call else { return false }
        switch (onHold, call.state) {
        case (true, .Paused), (true, .Pausing), (false, .StreamsRunning), (false, .PausedByRemote):
            return true   // already so
        case (true, .StreamsRunning), (true, .PausedByRemote), (false, .Paused):
            break
        default:
            appLog("SipPhone: can't \(onHold ? "hold" : "resume") the call while it is \(call.state)")
            return false
        }
        do {
            if onHold { try call.pause() } else { try call.resume() }
            appLog("SipPhone: call \(onHold ? "put on hold" : "resumed")")
            return true
        } catch {
            appLog("SipPhone: \(onHold ? "hold" : "resume") failed: \(error)")
            return false
        }
    }

    func toggleSpeaker() {
        let on = !isSpeakerOn
        try? AVAudioSession.sharedInstance().overrideOutputAudioPort(on ? .speaker : .none)
        isSpeakerOn = on
    }

    /// Send DTMF, e.g. the door-open code on an intercom / door station.
    func sendDTMF(_ digit: Character) {
        guard let c = digit.asciiValue else { return }
        try? currentCall?.sendDtmf(dtmf: CChar(bitPattern: c))
    }

    /// Back to the keypad once no call is still going (calls that have ended don't count).
    private func returnToIdleIfNoCalls() {
        let live = core.calls.contains { ![.End, .Released, .Error].contains($0.state) }
        if !live, stopWhenCallsEnd { stopAfterRejectedPassword() }
        guard !live, phase == .ended || phase == .active || phase == .outgoing || phase == .incoming else { return }
        phase = .idle; isMuted = false; isSpeakerOn = false; isOnHold = false; isHeldByRemote = false
    }

    private func handle(call: Call, state: Call.State, message: String) {
        let remote = call.remoteAddress?.displayName ?? call.remoteAddress?.username
            ?? call.remoteAddress?.asStringUriOnly() ?? "Unknown"

        appLog("SipPhone: call state -> \(state) (\(message)) dir=\(call.dir) reason=\(call.reason) id=\(call.callLog?.callId ?? "-")")
        callKit.callStateChanged(call: call, state: state, remote: remote)
        if state == .Released { CallHistory.shared.add(from: call) }

        DispatchQueue.main.async {
            switch state {
            case .PushIncomingReceived, .IncomingReceived:
                if self.phase != .incoming { self.lastCallError = nil }
                self.phase = .incoming; self.remoteParty = remote
                if state == .IncomingReceived, !CallKitManager.isAvailable {
                    MissedCallNotifier.shared.notifyIncoming(from: remote)
                }
            case .OutgoingInit:
                self.lastCallError = nil
                self.phase = .outgoing; self.remoteParty = remote
            case .OutgoingProgress, .OutgoingRinging:
                self.phase = .outgoing; self.remoteParty = remote
            case .Connected, .StreamsRunning:
                self.phase = .active
                self.isOnHold = false; self.isHeldByRemote = false
                MissedCallNotifier.shared.clearIncoming()
            case .Pausing, .Paused:
                self.isOnHold = true
            case .PausedByRemote:
                self.isHeldByRemote = true
            case .End, .Error:
                self.phase = .ended
                MissedCallNotifier.shared.clearIncoming()
                if let info = call.errorInfo, info.protocolCode >= 300 {
                    let phrase = (info.phrase ?? "").isEmpty ? Self.describe(info.protocolCode) : info.phrase!
                    self.lastCallError = "\(info.protocolCode) \(phrase)"
                } else if state == .Error {
                    self.lastCallError = message.isEmpty ? "Call failed" : message
                }
                appLog("SipPhone call ended: state=\(state) message=\(message) error=\(self.lastCallError ?? "-")")
                // Close the call screen shortly after, even if linphone's Released event comes late or never.
                DispatchQueue.main.asyncAfter(deadline: .now() + 1.5) { self.returnToIdleIfNoCalls() }
            case .Released:
                self.returnToIdleIfNoCalls()
            default: break
            }
        }
    }
}

private extension SipTransport {
    var linphone: TransportType {
        switch self { case .udp: return .Udp; case .tcp: return .Tcp }
    }
}
