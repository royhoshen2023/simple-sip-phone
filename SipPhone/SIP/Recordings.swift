import Foundation
import AVFAudio

/// A recorded call of this extension (Simple Sip Phone module 1.7+: GET /pbxcore/api/sipphone/recordings).
struct Recording: Decodable, Identifiable, Equatable {
    let id: Int
    let time: TimeInterval   // start, seconds since 1970
    let direction: String    // in / out
    let number: String       // the other party
    let name: String
    let duration: Int        // seconds talked

    var date: Date { Date(timeIntervalSince1970: time) }
    var isOutgoing: Bool { direction == "out" }

    /// The PBX's name for the other party, else the extension list's.
    var knownName: String { name.isEmpty ? PresenceManager.shared.name(for: number) : name }
}

enum RecordingsError: LocalizedError {
    case moduleTooOld, disabled, notFound, badFile

    var errorDescription: String? {
        switch self {
        case .moduleTooOld: return "Update the Simple Sip Phone module on MikoPBX to version 1.7.0 or later to listen to your call recordings."
        case .disabled: return "Call recordings are turned off on your PBX."
        case .notFound: return "This recording is no longer on the PBX."
        case .badFile: return "The PBX sent a recording this iPhone can't play."
        }
    }
}

/// The Recordings tab's list: the account's recorded calls, newest first, a page at a time.
final class RecordingsStore: ObservableObject {
    static let shared = RecordingsStore()

    enum State: Equatable {
        case idle, loading, loaded
        case disabled          // the admin hasn't turned recordings on in the module
        case failed(String)
    }

    @Published private(set) var recordings: [Recording] = []
    @Published private(set) var state = State.idle
    @Published private(set) var hasMore = false
    @Published private(set) var loadMoreError: String?
    private var isLoadingMore = false
    private var account = ""   // whose list this is

    private struct Page: Decodable {
        let result: Bool
        let enabled: Bool
        let data: [Recording]
        let hasMore: Bool
    }

    private static let pageSize = 50

    /// Loads the first page again (opening the tab, pull to refresh, another account).
    @MainActor
    func reload(_ settings: AccountSettings) async {
        guard settings.isComplete else {
            clear(); return
        }
        let owner = Self.owner(settings)
        if owner != account { recordings = []; hasMore = false }
        account = owner
        if recordings.isEmpty { state = .loading }
        do {
            let page = try await Self.page(offset: 0, settings: settings)
            guard account == owner else { return }
            recordings = page.data
            hasMore = page.hasMore
            loadMoreError = nil
            state = page.enabled ? .loaded : .disabled
        } catch is CancellationError {
        } catch let error as URLError where error.code == .cancelled {
        } catch RecordingsError.disabled {
            guard account == owner else { return }
            recordings = []; hasMore = false; state = .disabled
        } catch {
            guard account == owner else { return }
            appLog("SipPhone: loading recordings failed: \(error)")
            // Keep a list that is already on screen; say what went wrong only if there is none.
            state = recordings.isEmpty ? .failed(error.localizedDescription) : .loaded
        }
    }

    /// The next page, when the end of the list comes into view.
    @MainActor
    func loadMore(_ settings: AccountSettings) async {
        guard hasMore, !isLoadingMore, state == .loaded, Self.owner(settings) == account else { return }
        isLoadingMore = true
        defer { isLoadingMore = false }
        let owner = account
        do {
            let page = try await Self.page(offset: recordings.count, settings: settings)
            guard account == owner else { return }
            let known = Set(recordings.map(\.id))
            recordings += page.data.filter { !known.contains($0.id) }
            hasMore = page.hasMore
            loadMoreError = nil
        } catch {
            loadMoreError = error.localizedDescription
        }
    }

    /// Forgets the list (signed out).
    func clear() {
        DispatchQueue.main.async { [self] in
            recordings = []; hasMore = false; loadMoreError = nil; account = ""; state = .idle
        }
    }

    private static func owner(_ settings: AccountSettings) -> String {
        "\(settings.username)@\(settings.domain)".lowercased()
    }

    private static func page(offset: Int, settings: AccountSettings) async throws -> Page {
        let (data, status) = try await ExtensionDirectoryClient.shared.get("recordings", query: [
            URLQueryItem(name: "offset", value: String(offset)),
            URLQueryItem(name: "limit", value: String(pageSize)),
        ], settings: settings)
        switch status {
        case 200: break
        case 401: throw DirectoryError.unauthorized
        case 403: throw RecordingsError.disabled
        case 404: throw RecordingsError.moduleTooOld
        default: throw DirectoryError.http(status)
        }
        guard let page = try? JSONDecoder().decode(Page.self, from: data), page.result else {
            // A module before 1.7.0 doesn't know this address: MikoPBX answers with its own reply.
            appLog("SipPhone: unexpected recordings reply: \(String(decoding: data.prefix(300), as: UTF8.self))")
            throw RecordingsError.moduleTooOld
        }
        return page
    }
}

/// Plays one recording at a time. The file is downloaded from the PBX first (a few seconds at most:
/// a 5-minute call is about 1.2 MB as MP3) and kept in Caches, so playing it again is instant.
final class RecordingPlayer: NSObject, ObservableObject, AVAudioPlayerDelegate {
    static let shared = RecordingPlayer()

    @Published private(set) var current: Recording?
    @Published private(set) var isLoading = false
    @Published private(set) var isPlaying = false
    @Published private(set) var length: TimeInterval = 0
    /// Where playback is; the slider sets it while dragging.
    @Published var position: TimeInterval = 0
    @Published var error: String?

    private var player: AVAudioPlayer?
    private var timer: Timer?
    private var loadTask: Task<Void, Never>?
    private var holdsAudio = false
    private var isScrubbing = false

    /// Tap on a recording: plays it, or pauses / resumes it if it is the current one.
    func toggle(_ recording: Recording, settings: AccountSettings) {
        if current?.id == recording.id {
            if let player {
                player.isPlaying ? pause() : resume()
            }
            return   // still downloading: nothing to do
        }
        stop()
        current = recording
        isLoading = true
        error = nil
        loadTask = Task { @MainActor [weak self] in
            // A task that was cancelled or overtaken by another recording leaves everything alone.
            do {
                let file = try await Self.file(for: recording, settings: settings)
                guard let self, !Task.isCancelled, self.current?.id == recording.id else { return }
                self.isLoading = false
                try self.start(file)
            } catch {
                guard let self, !Task.isCancelled, self.current?.id == recording.id else { return }
                self.isLoading = false
                appLog("SipPhone: playing recording \(recording.id) failed: \(error)")
                self.error = (error as? URLError)?.code == .timedOut
                    ? "The PBX took too long to prepare the recording. Try again."
                    : error.localizedDescription
                self.current = nil
            }
        }
    }

    func pause() {
        player?.pause()
        isPlaying = false
    }

    func resume() {
        guard let player else { return }
        do {
            try takeAudio()
            player.play()
            isPlaying = true
            startTimer()
        } catch {
            self.error = "Can't play audio right now."
        }
    }

    /// The slider: dragging moves the position; letting go jumps there.
    func scrub(editing: Bool) {
        isScrubbing = editing
        if !editing { player?.currentTime = position }
    }

    /// Stops and forgets the current recording (leaving the tab, a call starting, signing out).
    func stop() {
        loadTask?.cancel(); loadTask = nil
        timer?.invalidate(); timer = nil
        player?.stop(); player = nil
        current = nil; isLoading = false; isPlaying = false; position = 0; length = 0
        releaseAudio()
    }

    /// Deletes the downloaded recordings (signing out).
    static func clearCache() {
        try? FileManager.default.removeItem(at: cacheRoot)
    }

    // MARK: - Playing

    private func start(_ file: URL) throws {
        let player: AVAudioPlayer
        do {
            player = try AVAudioPlayer(contentsOf: file)
        } catch {
            try? FileManager.default.removeItem(at: file)   // don't keep a file that won't play
            throw RecordingsError.badFile
        }
        player.delegate = self
        player.prepareToPlay()
        self.player = player
        length = player.duration
        position = 0
        resume()
    }

    private func startTimer() {
        timer?.invalidate()
        timer = Timer.scheduledTimer(withTimeInterval: 0.25, repeats: true) { [weak self] _ in
            guard let self, let player = self.player else { return }
            if !self.isScrubbing { self.position = player.currentTime }
            // Paused by the system (an alarm, Siri, another app's audio).
            if self.isPlaying != player.isPlaying { self.isPlaying = player.isPlaying }
        }
    }

    func audioPlayerDidFinishPlaying(_ player: AVAudioPlayer, successfully flag: Bool) {
        DispatchQueue.main.async { [self] in
            guard player === self.player else { return }
            timer?.invalidate(); timer = nil
            isPlaying = false
            position = 0
            player.currentTime = 0
            releaseAudio()
        }
    }

    private func takeAudio() throws {
        let session = AVAudioSession.sharedInstance()
        try session.setCategory(.playback, mode: .spokenAudio)
        try session.setActive(true)
        holdsAudio = true
    }

    private func releaseAudio() {
        guard holdsAudio else { return }
        holdsAudio = false
        // During a call CallKit owns the audio session: leave it alone.
        guard SipManager.shared.phase == .idle else { return }
        try? AVAudioSession.sharedInstance().setActive(false, options: .notifyOthersOnDeactivation)
    }

    // MARK: - Files

    private static var cacheRoot: URL {
        FileManager.default.urls(for: .cachesDirectory, in: .userDomainMask)[0]
            .appendingPathComponent("Recordings", isDirectory: true)
    }

    /// Per account, as recording ids are only unique on one PBX.
    private static func cacheDirectory(_ settings: AccountSettings) -> URL {
        let account = "\(settings.username)@\(settings.domain)".lowercased()
            .map { $0.isLetter || $0.isNumber ? String($0) : "_" }.joined()
        return cacheRoot.appendingPathComponent(account, isDirectory: true)
    }

    private static func file(for recording: Recording, settings: AccountSettings) async throws -> URL {
        let directory = cacheDirectory(settings)
        let manager = FileManager.default
        for type in ["mp3", "wav"] {
            let cached = directory.appendingPathComponent("\(recording.id).\(type)")
            if manager.fileExists(atPath: cached.path) { return cached }
        }

        let (temporary, status, mimeType) = try await ExtensionDirectoryClient.shared.download(
            "recordings/play", query: [URLQueryItem(name: "id", value: String(recording.id))], settings: settings)
        defer { try? manager.removeItem(at: temporary) }
        switch status {
        case 200: break
        case 401: throw DirectoryError.unauthorized
        case 403: throw RecordingsError.disabled
        case 404: throw RecordingsError.notFound
        default: throw DirectoryError.http(status)
        }
        guard let mimeType, mimeType.hasPrefix("audio/") else { throw RecordingsError.badFile }

        try manager.createDirectory(at: directory, withIntermediateDirectories: true)
        let target = directory.appendingPathComponent("\(recording.id).\(mimeType.contains("wav") ? "wav" : "mp3")")
        try? manager.removeItem(at: target)
        try manager.moveItem(at: temporary, to: target)
        return target
    }
}
