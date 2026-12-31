import SwiftUI

/// Asks the user to confirm a setup link from the PBX administrator (see SetupLink.swift) before the app
/// signs in with it. Shown as a sheet over the tabs.
struct SetupLinkView: View {
    let link: SetupLink
    /// Called after Set up, to show the Account tab with the registration status.
    let onSetUp: () -> Void

    @EnvironmentObject var sip: SipManager
    @Environment(\.dismiss) private var dismiss

    init(link: SetupLink, onSetUp: @escaping () -> Void) {
        self.link = link
        self.onSetUp = onSetUp
    }

    /// The saved account this link would replace, if it's another one.
    private var replaced: String? {
        let current = sip.settings
        guard current.isComplete else { return nil }
        let same = current.username == link.username && current.domain.lowercased() == link.server
        return same ? nil : "\(current.username)@\(current.domain)"
    }

    var body: some View {
        NavigationStack {
            Form {
                Section {
                    LabeledContent("Extension", value: link.name.isEmpty ? link.username : "\(link.username) · \(link.name)")
                    LabeledContent("Server", value: link.server)
                    LabeledContent("Transport", value: link.transport.rawValue)
                    LabeledContent("Password", value: link.password.isEmpty ? "Not in the link" : "Included")
                } header: {
                    Text("From your PBX administrator")
                } footer: {
                    VStack(alignment: .leading, spacing: 6) {
                        if let replaced {
                            Text("This replaces your current account, \(replaced).")
                        }
                        if link.password.isEmpty {
                            Text("Type the password your administrator gave you in the Account tab, then tap Save & register.")
                        } else {
                            Text("Once you're set up, you can delete the message with the link: it contains your password.")
                        }
                    }
                }
                Section {
                    Button {
                        sip.applySetup(link)
                        onSetUp()
                        dismiss()
                    } label: {
                        Text(link.password.isEmpty ? "Continue" : "Set up").bold().frame(maxWidth: .infinity)
                    }
                }
            }
            .navigationTitle("Set up Simple Sip Phone")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("Cancel") { dismiss() }
                }
            }
        }
        .presentationDetents([.medium, .large])
    }
}
