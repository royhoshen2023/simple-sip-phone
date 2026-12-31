import Foundation

/// A setup link from the Simple Sip Phone module for MikoPBX (1.11.0 and later): it opens the app with
/// an extension's account filled in, and one tap on Set up registers it.
///
///     https://www.simplesipphone.app/setup/#v=1&s=<server>&u=<extension>&p=<SIP password>&t=udp|tcp&n=<name>
///     simplesipphone://setup#v=1&s=...    (the button on the website's setup page, if the link didn't open the app)
///
/// Every value is percent-encoded. The part after # never reaches a web server: iOS hands the whole
/// link to the app (a universal link, named in the website's well-known/apple-app-site-association).
/// The module makes it in mikopbx-module/ModuleSipPhonePush/Lib/SetupLink.php, and the website's
/// setup page reads it in website/assets/setup.js; keep the three in step.
struct SetupLink: Identifiable, Equatable {
    let server: String        // host[:port], as AccountSettings.domain
    let username: String      // the extension
    let password: String      // empty if the link has none: the user types it
    let transport: SipTransport
    let name: String          // the extension's name on the PBX, or ""

    var id: String { "\(username)@\(server)" }

    static let webHost = "www.simplesipphone.app"
    static let scheme = "simplesipphone"

    /// The link's account, or nil if the URL isn't a setup link or its details aren't usable.
    init?(url: URL) {
        let scheme = url.scheme?.lowercased()
        let host = url.host?.lowercased()
        let onWebsite = scheme == "https" && host == Self.webHost
            && (url.path == "/setup" || url.path.hasPrefix("/setup/"))
        let fromSetupPage = scheme == Self.scheme && host == "setup"
        guard onWebsite || fromSetupPage,
              let fragment = URLComponents(url: url, resolvingAgainstBaseURL: false)?.percentEncodedFragment
        else { return nil }

        var values: [String: String] = [:]
        for pair in fragment.split(separator: "&") {
            guard let equals = pair.firstIndex(of: "="), equals != pair.startIndex,
                  let value = pair[pair.index(after: equals)...].removingPercentEncoding else { continue }
            values[String(pair[..<equals])] = value
        }

        guard let server = values["s"].flatMap(Self.validServer),
              let username = values["u"].flatMap(Self.validUsername) else { return nil }
        self.server = server
        self.username = username
        password = values["p"] ?? ""
        transport = values["t"]?.lowercased() == "tcp" ? .tcp : .udp
        name = String((values["n"] ?? "").trimmingCharacters(in: .whitespacesAndNewlines).prefix(64))
    }

    /// A host name or IPv4 address, with an optional port from 1 to 65535: the same rule as the module's
    /// SetupLink::normalizeServer. Lowercased.
    static func validServer(_ text: String) -> String? {
        let server = text.trimmingCharacters(in: .whitespaces).lowercased()
        guard server.range(of: #"^[a-z0-9]([a-z0-9.-]*[a-z0-9])?(:[0-9]{1,5})?$"#, options: .regularExpression) != nil
        else { return nil }
        if let colon = server.firstIndex(of: ":") {
            guard let port = Int(server[server.index(after: colon)...]), (1...65535).contains(port) else { return nil }
        }
        return server
    }

    /// An extension or SIP user name: letters, digits, ".", "_" and "-", so it can't change the SIP address.
    static func validUsername(_ text: String) -> String? {
        let username = text.trimmingCharacters(in: .whitespaces)
        return username.range(of: #"^[A-Za-z0-9._-]{1,40}$"#, options: .regularExpression) != nil ? username : nil
    }
}
