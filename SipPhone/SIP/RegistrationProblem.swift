import Foundation
import CryptoKit

/// Why registering failed, when the PBX's one-word answer needs explaining.
enum RegistrationProblem: Equatable {
    /// 403 before any password challenge: the PBX refuses this phone's network address (MikoPBX's
    /// intrusion protection, i.e. fail2ban, or a network filter), so a new password won't help.
    case refusedNetwork
    /// 401/407: the PBX rejected the extension or password, and the app stopped trying (see RejectedPassword).
    case wrongPassword

    /// Shown under the status on the Account tab.
    var advice: String {
        switch self {
        case .refusedNetwork:
            return "The PBX refuses this iPhone's network address, before it even checks the password. "
                + "This usually means its intrusion protection blocked the address after failed sign-ins, or the "
                + "extension only accepts some networks. Ask your administrator to unblock it (in MikoPBX: Network "
                + "and Firewall → Intrusion protection) or to allow your network, then tap Save & register."
        case .wrongPassword:
            return "The PBX rejected the extension or SIP password. The app stopped trying, because repeated "
                + "failed sign-ins make the PBX's intrusion protection block this iPhone. Check both with your "
                + "administrator, or open a new setup link from them, then tap Save & register."
        }
    }

    /// Shown small on the keypad, under the status.
    var keypadNote: String {
        switch self {
        case .refusedNetwork: return "The PBX refuses this network. See the Account tab."
        case .wrongPassword: return "The app stopped trying. See the Account tab."
        }
    }
}

/// The account whose password the PBX rejected, kept so the app doesn't try it again by itself: not when it
/// opens or relaunches, not for the module's API (each try counts towards a ban). Only a hash is stored. Tapping
/// Save & register, or a setup link, tries again.
enum RejectedPassword {
    private static let key = "sip.rejectedPassword"

    private static func fingerprint(_ s: AccountSettings) -> String {
        let text = "\(s.username.lowercased())\n\(s.domain.lowercased())\n\(s.password)"
        return SHA256.hash(data: Data(text.utf8)).map { String(format: "%02x", $0) }.joined()
    }

    static func remember(_ settings: AccountSettings) {
        UserDefaults.standard.set(fingerprint(settings), forKey: key)
    }

    static func forget() {
        UserDefaults.standard.removeObject(forKey: key)
    }

    /// Whether these are the credentials the PBX rejected. Safe from any thread.
    static func matches(_ settings: AccountSettings) -> Bool {
        guard let saved = UserDefaults.standard.string(forKey: key) else { return false }
        return saved == fingerprint(settings)
    }
}
