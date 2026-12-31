import SwiftUI
import UIKit

struct ContentView: View {
    @EnvironmentObject var sip: SipManager
    @ObservedObject private var history = CallHistory.shared
    @ObservedObject private var notifier = MissedCallNotifier.shared
    @State private var tab = Tab.keypad

    enum Tab { case keypad, recents, extensions, recordings, account }

    var body: some View {
        if sip.phase == .idle {
            TabView(selection: $tab) {
                DialerView()
                    .tabItem { Label("Keypad", systemImage: "circle.grid.3x3.fill") }
                    .tag(Tab.keypad)
                RecentsView()
                    .tabItem { Label("Recents", systemImage: "clock.fill") }
                    .badge(history.unseenMissed)
                    .tag(Tab.recents)
                ExtensionsView()
                    .tabItem { Label("Extensions", systemImage: "person.3.fill") }
                    .tag(Tab.extensions)
                RecordingsView()
                    .tabItem { Label("Recordings", systemImage: "waveform") }
                    .tag(Tab.recordings)
                AccountView()
                    .tabItem { Label("Account", systemImage: "person.crop.circle") }
                    .tag(Tab.account)
            }
            // Tapping a missed-call notification opens Recents.
            .onReceive(notifier.$openRecents) { open in
                guard open else { return }
                tab = .recents
                notifier.openRecents = false
            }
            // A setup link was opened (shown only here, so it waits while a call is going on).
            .sheet(item: $sip.pendingSetup) { link in
                SetupLinkView(link: link) { tab = .account }
                    .environmentObject(sip)
            }
        } else {
            InCallView()
        }
    }
}

struct AccountView: View {
    @EnvironmentObject var sip: SipManager

    var body: some View {
        NavigationStack {
            Form {
                Section {
                    HStack {
                        Circle().fill(sip.isRegistered ? .green : .gray).frame(width: 10, height: 10)
                        Text(sip.registrationText)
                    }
                } header: {
                    Text("Status")
                } footer: {
                    if let hint = sip.registrationHint { Text(hint) }
                }
                Section("SIP account") {
                    TextField("Username / extension", text: $sip.settings.username)
                        .textInputAutocapitalization(.never).autocorrectionDisabled()
                    SecureField("Password", text: $sip.settings.password)
                    TextField("Server (PBX host or IP[:port])", text: $sip.settings.domain)
                        .textInputAutocapitalization(.never).autocorrectionDisabled()
                        .keyboardType(.URL)
                    Picker("Transport", selection: $sip.settings.transport) {
                        ForEach(SipTransport.allCases) { Text($0.rawValue).tag($0) }
                    }
                }
                Section {
                    Button("Save & register") { sip.register() }
                        .disabled(!sip.settings.isComplete)
                    Button("Unregister", role: .destructive) { sip.unregister() }
                }
            }
            .navigationTitle("Account")
        }
    }
}

struct DialerView: View {
    @EnvironmentObject var sip: SipManager
    @ObservedObject private var history = CallHistory.shared
    @ObservedObject private var presence = PresenceManager.shared
    @ObservedObject private var dnd = DoNotDisturb.shared
    @State private var number = ""

    var body: some View {
        VStack(spacing: 0) {
            // Registration state and the last call's problem, small at the top.
            VStack(spacing: 4) {
                HStack(spacing: 6) {
                    Circle().fill(dnd.isOn ? Color.purple : sip.isRegistered ? Color.green : Color.gray).frame(width: 7, height: 7)
                    Text(statusText)
                        .foregroundStyle(dnd.isOn ? AnyShapeStyle(.purple) : AnyShapeStyle(.secondary))
                    if dnd.isSupported { dndButton }
                }
                .font(.caption).foregroundStyle(.secondary)
                if let error = dnd.error {
                    Text(error).font(.caption).foregroundStyle(.red).multilineTextAlignment(.center)
                        .padding(.horizontal, 24)
                }
                if sip.registrationHint != nil {
                    Text("The PBX refuses this network. See the Account tab.").font(.caption).foregroundStyle(.secondary)
                }
                if let error = sip.lastCallError {
                    Text("Last call failed: \(error)").font(.caption).foregroundStyle(.red)
                }
            }
            .padding(.top, 8)
            // On appear and whenever the registration or the account changes.
            .task(id: "\(sip.settings.username)@\(sip.settings.domain)|\(sip.isRegistered)") {
                await dnd.refresh(sip.settings)
            }

            Spacer(minLength: 12)

            // The number, large. Tap it to type a sip: address or IP with the keyboard.
            TextField("", text: $number)
                .font(.system(size: number.count > 12 ? 30 : 40, weight: .regular))
                .multilineTextAlignment(.center)
                .lineLimit(1)
                .minimumScaleFactor(0.5)
                .textInputAutocapitalization(.never)
                .autocorrectionDisabled()
                .frame(height: 56)
                .padding(.horizontal, 24)
                .accessibilityLabel("Number")

            matchedExtension
                .frame(height: 22)   // the same with or without a match, so the keypad doesn't move
                .padding(.horizontal, 24)

            // The name line already keeps the keypad away from the number, so this may shrink to
            // nothing: the whole Keypad still fits an iPhone SE.
            Spacer(minLength: 0)

            KeypadGrid { key in number.append(key) }

            // Call button, with delete to its right once something is typed.
            HStack(spacing: 0) {
                Color.clear.frame(width: KeypadGrid.keySize, height: KeypadGrid.keySize)
                Button(action: call) {
                    Image(systemName: "phone.fill")
                        .font(.system(size: 32))
                        .foregroundStyle(.white)
                        .frame(width: KeypadGrid.keySize, height: KeypadGrid.keySize)
                        .background(Circle().fill(Color(red: 0.12, green: 0.55, blue: 0.24)))
                }
                .buttonStyle(KeyPressStyle())
                .accessibilityLabel(number.isEmpty ? "Redial" : "Call")
                .padding(.horizontal, KeypadGrid.spacing)

                Button { if !number.isEmpty { number.removeLast() } } label: {
                    Image(systemName: "delete.left.fill")
                        .font(.system(size: 24))
                        .foregroundStyle(.secondary)
                        .frame(width: KeypadGrid.keySize, height: KeypadGrid.keySize)
                }
                .simultaneousGesture(LongPressGesture(minimumDuration: 0.6).onEnded { _ in number = "" })
                .opacity(number.isEmpty ? 0 : 1)
                .disabled(number.isEmpty)
                .accessibilityLabel("Delete")
            }
            .padding(.top, 20)
            .padding(.bottom, 24)
        }
        .frame(maxWidth: .infinity)
    }

    /// "Registered", or "Do Not Disturb" while it's on (with the registration problem, if there is one).
    private var statusText: String {
        guard dnd.isOn else { return sip.registrationText }
        return sip.isRegistered ? "Do Not Disturb" : "\(sip.registrationText) · Do Not Disturb"
    }

    /// Turns Do Not Disturb on or off on the PBX: calls then go to the extension's "on busy" forwarding.
    private var dndButton: some View {
        Button {
            Task { await dnd.setOn(!dnd.isOn, settings: sip.settings) }
        } label: {
            Group {
                if dnd.isSaving {
                    ProgressView().controlSize(.mini)
                } else {
                    Image(systemName: dnd.isOn ? "moon.fill" : "moon")
                        .font(.system(size: 15))
                        .foregroundStyle(dnd.isOn ? AnyShapeStyle(.purple) : AnyShapeStyle(.secondary))
                }
            }
            .frame(width: 36, height: 28)
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .disabled(dnd.isSaving)
        .accessibilityLabel("Do Not Disturb")
        .accessibilityValue(dnd.isOn ? "On" : "Off")
        .accessibilityHint("Calls go to your forwarding when busy, or the caller hears busy")
    }

    /// The PBX extension the typed number belongs to, with its live status, as on the Extensions tab.
    @ViewBuilder private var matchedExtension: some View {
        if let ext = presence.extensionMatching(number) {
            let live = presence.presence[ext.number]
            let status = ext.statusText(live: live)
            HStack(spacing: 6) {
                Circle().fill(ext.statusColor(live: live)).frame(width: 8, height: 8)
                if !ext.name.isEmpty {
                    Text(ext.name).foregroundStyle(.primary)
                    Text("·").foregroundStyle(.secondary)
                }
                Text(status).foregroundStyle(.secondary)
            }
            .font(.subheadline)
            .lineLimit(1)
            .accessibilityElement(children: .ignore)
            .accessibilityLabel(ext.name.isEmpty ? status : "\(ext.name), \(status)")
        } else {
            Color.clear   // keeps the line's height when nothing matches
        }
    }

    /// Calls the typed number; with nothing typed, fills in the last number called (like the Phone app).
    private func call() {
        if number.isEmpty {
            if let last = history.records.first(where: { $0.direction == .outgoing }) { number = last.number }
            return
        }
        sip.dial(number)
    }
}

struct InCallView: View {
    @EnvironmentObject var sip: SipManager
    @State private var showKeypad = false

    var status: String {
        switch sip.phase {
        case .incoming: return "Incoming call"
        case .outgoing: return "Calling…"
        case .active:
            if sip.isOnHold { return "On hold" }
            if sip.isHeldByRemote { return "\(sip.remoteParty) put you on hold" }
            return "Connected"
        case .ended: return "Call ended"
        case .idle: return ""
        }
    }

    var body: some View {
        VStack(spacing: 24) {
            Spacer()
            Text(sip.remoteParty).font(.largeTitle).bold()
            Text(status)
                .foregroundStyle(sip.isOnHold || sip.isHeldByRemote ? AnyShapeStyle(.orange) : AnyShapeStyle(.secondary))
            if let problem = sip.lastCallError {
                Text(problem).font(.footnote).foregroundStyle(.orange).multilineTextAlignment(.center)
            }
            Spacer()
            if showKeypad {
                KeypadGrid { key in if let c = key.first, key != "+" { sip.sendDTMF(c) } }
            } else if sip.phase == .active {
                HStack(spacing: 0) {
                    CallControl(icon: sip.isMuted ? "mic.slash.fill" : "mic.fill", label: "Mute", active: sip.isMuted) {
                        sip.setMuted(!sip.isMuted)
                    }
                    // No tones while on hold: nobody would hear them.
                    CallControl(icon: "circle.grid.3x3.fill", label: "Keypad", disabled: sip.isOnHold) { showKeypad = true }
                    CallControl(icon: "speaker.wave.3.fill", label: "Speaker", active: sip.isSpeakerOn) { sip.toggleSpeaker() }
                    CallControl(icon: "pause.fill", label: "Hold", active: sip.isOnHold) { sip.setOnHold(!sip.isOnHold) }
                }
                .padding(.horizontal, 4)
            }
            if showKeypad { Button("Hide keypad") { showKeypad = false } }
            HStack(spacing: 80) {
                if sip.phase == .incoming {
                    RoundButton(icon: "phone.fill", tint: .green) { sip.answer() }
                }
                RoundButton(icon: "phone.down.fill", tint: .red) { sip.hangUp() }
            }
            .padding(.bottom, 40)
        }
        .padding()
    }
}

/// Phone-style keypad: round keys with the digit and its letters. Hold 0 for +.
struct KeypadGrid: View {
    static let keySize: CGFloat = 80
    static let spacing: CGFloat = 26

    let onTap: (String) -> Void

    private struct Key: Hashable { let digit: String; let letters: String }

    private static let rows: [[Key]] = [
        [Key(digit: "1", letters: ""), Key(digit: "2", letters: "ABC"), Key(digit: "3", letters: "DEF")],
        [Key(digit: "4", letters: "GHI"), Key(digit: "5", letters: "JKL"), Key(digit: "6", letters: "MNO")],
        [Key(digit: "7", letters: "PQRS"), Key(digit: "8", letters: "TUV"), Key(digit: "9", letters: "WXYZ")],
        [Key(digit: "*", letters: ""), Key(digit: "0", letters: "+"), Key(digit: "#", letters: "")],
    ]

    var body: some View {
        VStack(spacing: 16) {
            ForEach(Self.rows.indices, id: \.self) { r in
                HStack(spacing: Self.spacing) {
                    ForEach(Self.rows[r], id: \.self) { key in
                        KeyButton(digit: key.digit, letters: key.letters, onTap: onTap)
                    }
                }
            }
        }
    }
}

private struct KeyButton: View {
    let digit: String
    let letters: String
    let onTap: (String) -> Void
    @State private var longPressed = false

    var body: some View {
        Button {
            if longPressed { longPressed = false; return }
            tapped(digit)
        } label: {
            VStack(spacing: -2) {
                Text(digit)
                    .font(.system(size: digit == "*" ? 40 : 36, weight: .regular))
                    .offset(y: digit == "*" ? 6 : 0)
                if !letters.isEmpty {
                    Text(letters)
                        .font(.system(size: 10, weight: .bold))
                        .tracking(2)
                }
            }
            .foregroundStyle(.primary)
            .frame(width: KeypadGrid.keySize, height: KeypadGrid.keySize)
            .background(Circle().fill(Color(.systemGray5)))
        }
        .buttonStyle(KeyPressStyle())
        .simultaneousGesture(LongPressGesture(minimumDuration: 0.5).onEnded { _ in
            guard digit == "0" else { return }
            longPressed = true
            tapped("+")
        })
        .accessibilityLabel(digit == "*" ? "star" : digit == "#" ? "pound" : digit)
    }

    private func tapped(_ key: String) {
        UIImpactFeedbackGenerator(style: .light).impactOccurred()
        onTap(key)
    }
}

/// Keys light up while pressed, like the Phone app.
struct KeyPressStyle: ButtonStyle {
    func makeBody(configuration: Configuration) -> some View {
        configuration.label
            .brightness(configuration.isPressed ? 0.25 : 0)
            .animation(.easeOut(duration: configuration.isPressed ? 0 : 0.25), value: configuration.isPressed)
    }
}

/// An in-call button with its name under it. Four share the screen's width, also on an iPhone SE.
private struct CallControl: View {
    let icon: String
    let label: String
    var active = false
    var disabled = false
    let action: () -> Void

    var body: some View {
        Button(action: action) {
            VStack(spacing: 6) {
                Image(systemName: icon).font(.title2)
                    .frame(width: 64, height: 64)
                    .background(active ? Color.white : Color(.secondarySystemBackground))
                    .foregroundStyle(active ? .black : .primary)
                    .clipShape(Circle())
                Text(label).font(.caption).foregroundStyle(.secondary)
            }
            .frame(maxWidth: .infinity)
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .disabled(disabled)
        .opacity(disabled ? 0.4 : 1)
        .accessibilityLabel(label)
        .accessibilityAddTraits(active ? .isSelected : [])
    }
}

struct RoundButton: View {
    let icon: String
    var active = false
    var tint: Color? = nil
    let action: () -> Void
    var body: some View {
        Button(action: action) {
            Image(systemName: icon).font(.title2)
                .frame(width: 72, height: 72)
                .background(tint ?? (active ? Color.white : Color(.secondarySystemBackground)))
                .foregroundStyle(tint != nil ? .white : (active ? .black : .primary))
                .clipShape(Circle())
        }
    }
}
