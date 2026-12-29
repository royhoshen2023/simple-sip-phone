import SwiftUI

/// Recordings of the calls this extension made or answered, from the PBX (Simple Sip Phone module
/// 1.7+, when the admin has turned them on). Tap one to listen.
struct RecordingsView: View {
    @EnvironmentObject var sip: SipManager
    @ObservedObject private var store = RecordingsStore.shared
    @ObservedObject private var player = RecordingPlayer.shared

    var body: some View {
        NavigationStack {
            content
                .navigationTitle("Recordings")
                .safeAreaInset(edge: .bottom) {
                    if let current = player.current {
                        PlayerBar(player: player, title: Self.title(current)) {
                            player.toggle(current, settings: sip.settings)
                        }
                    }
                }
        }
        // Each time the tab opens, and for another account.
        .task(id: "\(sip.settings.username)@\(sip.settings.domain)") { await store.reload(sip.settings) }
        // Leaving the tab, or a call taking over the screen, stops playback.
        .onDisappear { player.stop() }
        .alert("Can't play the recording", isPresented: Binding(
            get: { player.error != nil },
            set: { if !$0 { player.error = nil } }
        )) {
            Button("OK", role: .cancel) {}
        } message: {
            Text(player.error ?? "")
        }
    }

    @ViewBuilder private var content: some View {
        if !sip.settings.isComplete {
            Placeholder(icon: "waveform", title: "No account", text: "Set up your SIP account first.")
        } else if store.state == .disabled {
            Placeholder(icon: "waveform", title: "Recordings are turned off",
                        text: "Your PBX administrator can turn them on in MikoPBX: Modules → Simple Sip Phone → “Let app users play recordings of their own calls”.") {
                Task { await store.reload(sip.settings) }
            }
        } else if let message = failureMessage {
            Placeholder(icon: "exclamationmark.triangle", title: "Can't load recordings", text: message) {
                Task { await store.reload(sip.settings) }
            }
        } else if store.recordings.isEmpty {
            if store.state == .loaded {
                Placeholder(icon: "waveform", title: "No recordings",
                            text: "Recordings of the calls you make or answer appear here when the PBX records them.") {
                    Task { await store.reload(sip.settings) }
                }
            } else {
                ProgressView().frame(maxWidth: .infinity, maxHeight: .infinity)
            }
        } else {
            List {
                ForEach(store.recordings) { recording in
                    Button { player.toggle(recording, settings: sip.settings) } label: {
                        RecordingRow(recording: recording, title: Self.title(recording),
                                     isCurrent: player.current?.id == recording.id,
                                     isPlaying: player.isPlaying, isLoading: player.isLoading)
                    }
                    .buttonStyle(.plain)
                }
                if store.hasMore {
                    HStack {
                        Spacer()
                        if store.loadMoreError != nil {
                            Button("Load more") { Task { await store.loadMore(sip.settings) } }
                        } else {
                            ProgressView()
                        }
                        Spacer()
                    }
                    .listRowSeparator(.hidden)
                    // The end of the list came into view: load the next page.
                    .task(id: store.recordings.count) { await store.loadMore(sip.settings) }
                }
            }
            .listStyle(.plain)
            .refreshable { await store.reload(sip.settings) }
        }
    }

    private var failureMessage: String? {
        if case .failed(let message) = store.state { return message }
        return nil
    }

    private static func title(_ recording: Recording) -> String {
        let name = recording.knownName
        return name.isEmpty ? recording.number : name
    }
}

private struct RecordingRow: View {
    let recording: Recording
    let title: String
    let isCurrent: Bool
    let isPlaying: Bool
    let isLoading: Bool

    var body: some View {
        HStack(spacing: 12) {
            Group {
                if isCurrent && isLoading {
                    ProgressView()
                } else {
                    Image(systemName: isCurrent && isPlaying ? "pause.circle.fill" : "play.circle.fill")
                        .font(.title2)
                        .foregroundStyle(.tint)
                }
            }
            .frame(width: 30)
            VStack(alignment: .leading, spacing: 2) {
                Text(title).font(.headline).lineLimit(1)
                HStack(spacing: 4) {
                    Image(systemName: recording.isOutgoing ? "phone.arrow.up.right" : "phone.arrow.down.left")
                    Text(detail)
                }
                .font(.caption).foregroundStyle(.secondary).lineLimit(1)
            }
            Spacer()
            VStack(alignment: .trailing, spacing: 2) {
                Text(when)
                Text(CallRecord.durationText(recording.duration)).monospacedDigit()
            }
            .font(.caption).foregroundStyle(.secondary)
        }
        .contentShape(Rectangle())
        .accessibilityElement(children: .combine)
        .accessibilityHint(isCurrent && isPlaying ? "Pauses the recording" : "Plays the recording")
    }

    /// The number under a name, else which way the call went.
    private var detail: String {
        title != recording.number ? recording.number : (recording.isOutgoing ? "Outgoing" : "Incoming")
    }

    /// "12:30", "Yesterday 12:30", "Mon 12:30" or a date and time.
    private var when: String {
        let date = recording.date
        let calendar = Calendar.current
        let time = date.formatted(date: .omitted, time: .shortened)
        if calendar.isDateInToday(date) { return time }
        if calendar.isDateInYesterday(date) { return "Yesterday \(time)" }
        if let days = calendar.dateComponents([.day], from: date, to: Date()).day, days < 7 {
            return "\(date.formatted(.dateTime.weekday(.abbreviated))) \(time)"
        }
        return date.formatted(date: .numeric, time: .shortened)
    }
}

/// Play / pause, position and a slider for the current recording, above the tab bar.
private struct PlayerBar: View {
    @ObservedObject var player: RecordingPlayer
    let title: String
    let toggle: () -> Void

    var body: some View {
        VStack(spacing: 6) {
            HStack {
                Text(title).font(.subheadline.weight(.semibold)).lineLimit(1)
                Spacer()
                Button { player.stop() } label: {
                    Image(systemName: "xmark.circle.fill").foregroundStyle(.secondary)
                }
                .accessibilityLabel("Close player")
            }
            HStack(spacing: 10) {
                Button(action: toggle) {
                    Image(systemName: player.isPlaying ? "pause.fill" : "play.fill")
                        .font(.title3)
                        .frame(width: 28, height: 28)
                }
                .disabled(player.isLoading)
                .accessibilityLabel(player.isPlaying ? "Pause" : "Play")
                if player.isLoading {
                    Text("Getting the recording from the PBX…").foregroundStyle(.secondary)
                    Spacer()
                } else {
                    Text(Self.time(player.position)).monospacedDigit()
                    Slider(value: $player.position, in: 0...max(player.length, 1),
                           onEditingChanged: player.scrub(editing:))
                        .accessibilityLabel("Position")
                    Text("-" + Self.time(max(0, player.length - player.position))).monospacedDigit()
                }
            }
            .font(.caption)
        }
        .padding(.horizontal)
        .padding(.vertical, 10)
        .background(.bar)
        .overlay(alignment: .top) { Divider() }
    }

    private static func time(_ seconds: TimeInterval) -> String {
        CallRecord.durationText(Int(seconds.rounded(.down)))
    }
}

/// A message filling the screen, with an optional "Try again".
private struct Placeholder: View {
    let icon: String
    let title: String
    let text: String
    var retry: (() -> Void)?

    var body: some View {
        VStack(spacing: 12) {
            Image(systemName: icon).font(.system(size: 48)).foregroundStyle(.secondary)
            Text(title).font(.headline)
            Text(text).font(.subheadline).foregroundStyle(.secondary).multilineTextAlignment(.center)
            if let retry {
                Button("Try again", action: retry).padding(.top, 4)
            }
        }
        .padding(.horizontal, 32)
        .frame(maxWidth: .infinity, maxHeight: .infinity)
    }
}
