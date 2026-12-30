import Foundation

/// Do Not Disturb for the signed-in extension. It's kept on the PBX by the Simple Sip Phone module
/// (1.9.0+, GET/POST /pbxcore/api/sipphone/dnd): while it's on, the PBX sends no push and handles calls
/// to the extension as busy, so they go to its "on busy" forwarding (for example voicemail). The app
/// only shows and switches it; without the module the Keypad's moon button stays hidden.
/// Changed on the main thread only (its public methods are main-actor).
final class DoNotDisturb: ObservableObject {
    static let shared = DoNotDisturb()

    /// As the PBX last said, remembered per account so the Keypad shows it at launch.
    @Published private(set) var isOn = false
    /// The PBX has the module's Do Not Disturb API (it answered once).
    @Published private(set) var isSupported = false
    @Published private(set) var isSaving = false
    /// Why the last change failed, shown under the Keypad's status.
    @Published private(set) var error: String?

    private var account = ""

    private init() {}

    private struct Answer: Decodable { let dnd: Bool }

    /// Loads the state from the PBX: when the Keypad appears, after registering and when the app comes back.
    /// Shows the state last known for the account at once, before the PBX answers.
    @MainActor
    func refresh(_ settings: AccountSettings) async {
        guard settings.isComplete else { return }
        select(settings)
        let key = account
        // Offline or the web interface unreachable: keep what we had.
        guard let answer = try? await ExtensionDirectoryClient.shared.get("dnd", settings: settings),
              key == account else { return }
        let (data, status) = answer
        switch status {
        case 200:
            if let answer = try? JSONDecoder().decode(Answer.self, from: data) { apply(answer.dnd, supported: true) }
        case 404:
            apply(false, supported: false)   // no module, or one older than 1.9.0
        default:
            break
        }
    }

    /// Turns Do Not Disturb on or off on the PBX.
    @MainActor
    func setOn(_ on: Bool, settings: AccountSettings) async {
        guard settings.isComplete, !isSaving else { return }
        select(settings)
        let key = account
        isSaving = true
        error = nil
        defer { if key == account { isSaving = false } }
        do {
            let (data, status) = try await ExtensionDirectoryClient.shared.post("dnd", json: ["on": on], settings: settings)
            guard key == account else { return }
            switch status {
            case 200:
                guard let answer = try? JSONDecoder().decode(Answer.self, from: data) else {
                    error = "Unexpected answer from the PBX."
                    return
                }
                apply(answer.dnd, supported: true)
                PresenceManager.shared.setDoNotDisturb(answer.dnd, for: settings.username)
            case 401:
                error = "The PBX rejected your extension or SIP password."
            case 404:
                apply(false, supported: false)
                error = "Do Not Disturb needs the Simple Sip Phone module 1.9.0 or later on the PBX."
            default:
                error = "The PBX returned HTTP \(status)."
            }
        } catch {
            guard key == account else { return }
            self.error = "Couldn't reach the PBX: \(error.localizedDescription)"
        }
    }

    /// Signed out: forget this account's state (the PBX keeps it; signing in again loads it).
    @MainActor
    func forget() {
        if !account.isEmpty {
            UserDefaults.standard.removeObject(forKey: Self.cacheKey(account))
        }
        account = ""
        isOn = false
        isSupported = false
        isSaving = false
        error = nil
    }

    // MARK: - Cache

    private static func accountKey(_ settings: AccountSettings) -> String {
        "\(settings.username)@\(settings.domain)".lowercased()
    }

    private static func cacheKey(_ account: String) -> String { "dnd.\(account)" }

    /// Another account than before: show what was last known for it.
    private func select(_ settings: AccountSettings) {
        let key = Self.accountKey(settings)
        guard key != account else { return }
        account = key
        let cached = UserDefaults.standard.string(forKey: Self.cacheKey(key))
        isOn = cached == "on"
        isSupported = cached == "on" || cached == "off"
        isSaving = false
        error = nil
    }

    private func apply(_ on: Bool, supported: Bool) {
        isOn = on
        isSupported = supported
        UserDefaults.standard.set(supported ? (on ? "on" : "off") : "unsupported", forKey: Self.cacheKey(account))
    }
}
