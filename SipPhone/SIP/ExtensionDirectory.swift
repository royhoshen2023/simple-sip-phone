import Foundation

/// One extension from the PBX's list (ModuleSipPhonePush: GET /pbxcore/api/sipphone/extensions).
struct DirectoryEntry: Decodable {
    let number: String
    let name: String
    let status: String   // Available / Unavailable / Disabled / Unknown
    let dnd: Bool?       // Do Not Disturb on (module 1.9.0+)
}

enum DirectoryError: LocalizedError {
    case notConfigured, moduleMissing, unauthorized, http(Int), badResponse

    var errorDescription: String? {
        switch self {
        case .notConfigured: return "Set up your SIP account first."
        case .moduleMissing: return "Install the Simple Sip Phone module on MikoPBX to see all extensions: in the PBX web interface, go to Modules, upload ModuleSipPhonePush.zip and enable it."
        case .unauthorized: return "The PBX rejected your extension or SIP password."
        case .http(let code): return "The PBX returned HTTP \(code)."
        case .badResponse: return "Unexpected answer from the PBX."
        }
    }
}

/// Fetches all extensions from MikoPBX using the account's own SIP credentials (no API key), and makes
/// the module's other calls (Recordings) at the address that answered.
final class ExtensionDirectoryClient: NSObject, URLSessionDelegate {
    static let shared = ExtensionDirectoryClient()

    private let lock = NSLock()
    private var trustedHost: String?
    private lazy var session = URLSession(configuration: .ephemeral, delegate: self, delegateQueue: nil)

    private static let workingBaseKey = "directory.workingBase"

    func forgetWorkingAddress() {
        UserDefaults.standard.removeObject(forKey: Self.workingBaseKey)
    }

    /// Tries each possible PBX web address (the one that worked last time first) until one answers
    /// with the extension list. A wrong password stops the search: that address is the PBX.
    func fetch(_ settings: AccountSettings) async throws -> [DirectoryEntry] {
        guard settings.isComplete else { throw DirectoryError.notConfigured }
        // The PBX rejected this password: another try is another failed sign-in towards a ban.
        guard !RejectedPassword.matches(settings) else { throw DirectoryError.unauthorized }
        var candidates = settings.webBaseCandidates
        guard !candidates.isEmpty else { throw DirectoryError.notConfigured }
        if let saved = UserDefaults.standard.string(forKey: Self.workingBaseKey),
           let index = candidates.firstIndex(where: { $0.absoluteString == saved }) {
            candidates.insert(candidates.remove(at: index), at: 0)
        }

        var firstPbxError: Error?   // an answer from something that looked like the PBX
        var lastError: Error = DirectoryError.notConfigured
        for base in candidates {
            do {
                let entries = try await fetch(from: base, settings: settings)
                UserDefaults.standard.set(base.absoluteString, forKey: Self.workingBaseKey)
                return entries
            } catch DirectoryError.unauthorized {
                throw DirectoryError.unauthorized
            } catch {
                appLog("SipPhone: extension list not at \(base): \(error)")
                if firstPbxError == nil, error is DirectoryError { firstPbxError = error }
                lastError = error
            }
        }
        throw firstPbxError ?? lastError
    }

    private func fetch(from base: URL, settings: AccountSettings) async throws -> [DirectoryEntry] {
        guard let url = URL(string: base.absoluteString + "/pbxcore/api/sipphone/extensions") else {
            throw DirectoryError.notConfigured
        }
        lock.withLock { trustedHost = base.host }

        var request = URLRequest(url: url, timeoutInterval: 8)
        let credentials = Data("\(settings.username):\(settings.password)".utf8).base64EncodedString()
        request.setValue("Basic \(credentials)", forHTTPHeaderField: "Authorization")
        request.setValue("application/json", forHTTPHeaderField: "Accept")

        let (data, response) = try await session.data(for: request)
        let code = (response as? HTTPURLResponse)?.statusCode ?? 0
        switch code {
        case 200: break
        case 401, 403: throw DirectoryError.unauthorized
        case 404: throw DirectoryError.moduleMissing
        default: throw DirectoryError.http(code)
        }
        struct Envelope: Decodable { let result: Bool; let data: [DirectoryEntry] }
        if let envelope = try? JSONDecoder().decode(Envelope.self, from: data), envelope.result {
            return envelope.data
        }
        let snippet = String(decoding: data.prefix(300), as: UTF8.self)
        appLog("SipPhone: unexpected extension list reply from \(url): \(snippet)")
        // Without the SipPhone module, MikoPBX answers this address with its own page or error JSON.
        throw DirectoryError.moduleMissing
    }

    // MARK: - Other module calls

    /// The PBX web address that answered last; finds it first (by loading the extension list) if needed.
    private func workingBase(_ settings: AccountSettings) async throws -> URL {
        guard settings.isComplete else { throw DirectoryError.notConfigured }
        func saved() -> URL? {
            let address = UserDefaults.standard.string(forKey: Self.workingBaseKey)
            return settings.webBaseCandidates.first { $0.absoluteString == address }
        }
        if let base = saved() { return base }
        _ = try await fetch(settings)
        guard let base = saved() else { throw DirectoryError.notConfigured }
        return base
    }

    private func moduleRequest(_ path: String, query: [URLQueryItem], settings: AccountSettings,
                               timeout: TimeInterval) async throws -> URLRequest {
        guard !RejectedPassword.matches(settings) else { throw DirectoryError.unauthorized }
        let base = try await workingBase(settings)
        guard var components = URLComponents(string: base.absoluteString + "/pbxcore/api/sipphone/" + path) else {
            throw DirectoryError.notConfigured
        }
        components.queryItems = query.isEmpty ? nil : query
        guard let url = components.url else { throw DirectoryError.notConfigured }
        lock.withLock { trustedHost = base.host }

        var request = URLRequest(url: url, timeoutInterval: timeout)
        let credentials = Data("\(settings.username):\(settings.password)".utf8).base64EncodedString()
        request.setValue("Basic \(credentials)", forHTTPHeaderField: "Authorization")
        return request
    }

    /// GET /pbxcore/api/sipphone/<path>: the body and the HTTP status.
    func get(_ path: String, query: [URLQueryItem] = [], settings: AccountSettings) async throws -> (Data, Int) {
        var request = try await moduleRequest(path, query: query, settings: settings, timeout: 15)
        request.setValue("application/json", forHTTPHeaderField: "Accept")
        let (data, response) = try await session.data(for: request)
        return (data, (response as? HTTPURLResponse)?.statusCode ?? 0)
    }

    /// POST /pbxcore/api/sipphone/<path> with a JSON body: the answer's body and the HTTP status.
    func post(_ path: String, json: [String: Any], settings: AccountSettings) async throws -> (Data, Int) {
        var request = try await moduleRequest(path, query: [], settings: settings, timeout: 15)
        request.httpMethod = "POST"
        request.setValue("application/json", forHTTPHeaderField: "Accept")
        request.setValue("application/json", forHTTPHeaderField: "Content-Type")
        request.httpBody = try JSONSerialization.data(withJSONObject: json)
        let (data, response) = try await session.data(for: request)
        return (data, (response as? HTTPURLResponse)?.statusCode ?? 0)
    }

    /// Downloads /pbxcore/api/sipphone/<path> to a temporary file: its location, the HTTP status and
    /// the MIME type. The caller moves or deletes the file. A long timeout: the PBX may convert the
    /// recording first.
    func download(_ path: String, query: [URLQueryItem] = [],
                  settings: AccountSettings) async throws -> (file: URL, status: Int, mimeType: String?) {
        let request = try await moduleRequest(path, query: query, settings: settings, timeout: 90)
        let (file, response) = try await session.download(for: request)
        let http = response as? HTTPURLResponse
        return (file, http?.statusCode ?? 0, http?.mimeType)
    }

    // MikoPBX normally uses a self-signed certificate: trust it, but only for the PBX's own host.
    func urlSession(_ session: URLSession, didReceive challenge: URLAuthenticationChallenge,
                    completionHandler: @escaping (URLSession.AuthChallengeDisposition, URLCredential?) -> Void) {
        let space = challenge.protectionSpace
        let host = lock.withLock { trustedHost }
        if space.authenticationMethod == NSURLAuthenticationMethodServerTrust,
           let host, space.host == host, let trust = space.serverTrust {
            completionHandler(.useCredential, URLCredential(trust: trust))
        } else {
            completionHandler(.performDefaultHandling, nil)
        }
    }
}
