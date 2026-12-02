import ChamberCore
import ChamberWire
import Foundation
import Observation

/// One server's window: the sidebar and the session open beside it. The
/// sidebar holds the connection; what it hears goes on to the open
/// transcript.
@MainActor @Observable
public final class WorkspaceModel {
    /// How many transcripts left behind are kept for a revisit.
    public static let keptTranscripts = 5

    public let sidebar: SidebarModel
    /// The open session's transcript.
    public private(set) var transcript: TranscriptModel?

    @ObservationIgnored private let history: any HistorySource
    @ObservationIgnored private let sleep: @MainActor (Duration) async -> Void
    @ObservationIgnored private let remember: @MainActor (SessionID?) -> Void
    /// The session to come back to, until the list has been asked about it.
    @ObservationIgnored private var lastOpen: SessionID?
    @ObservationIgnored private var kept = Recent<SessionID, TranscriptModel.Kept>(limit: keptTranscripts)
    @ObservationIgnored private var catchingUp: Task<Void, Never>?

    /// lastOpen is the session this server's window showed last time: it
    /// opens again once the list has it. remember is told what to come
    /// back to next time.
    public init(
        sidebar: SidebarModel, history: any HistorySource, lastOpen: SessionID? = nil,
        remember: @escaping @MainActor (SessionID?) -> Void = { _ in },
        sleep: @escaping @MainActor (Duration) async -> Void = { try? await Task.sleep(for: $0) }
    ) {
        self.sidebar = sidebar
        self.history = history
        self.lastOpen = lastOpen
        self.remember = remember
        self.sleep = sleep
        sidebar.listener = { [weak self] in self?.take($0) }
        sidebar.loaded = { [weak self] in self?.comeBack() }
    }

    /// Keeps the window connected until cancelled or refused.
    public func run() async {
        await sidebar.run()
    }

    /// Shows a session. The one already open stays as it is, unless its
    /// transcript failed to load: then opening it tries anew.
    public func open(_ id: SessionID) {
        if let transcript, transcript.sessionID == id, !transcript.phase.isFailed { return }
        // What the owner picks is where they are, whatever was open before.
        lastOpen = nil
        if sidebar.activeID != id { remember(id) }
        leave()
        let opened = TranscriptModel(session: id, history: history, kept: kept[id], sleep: sleep)
        transcript = opened
        sidebar.activeID = id
        catchUp(opened)
    }

    /// Leaves nothing open.
    public func close() {
        leave()
        transcript = nil
        sidebar.activeID = nil
        lastOpen = nil
        remember(nil)
    }

    // MARK: - Internals

    /// Opens what was open last time, if the server still has it.
    private func comeBack() {
        guard let id = lastOpen else { return }
        lastOpen = nil
        guard transcript == nil, sidebar.session(id) != nil else { return }
        open(id)
    }

    /// Ends the visit to the open session, keeping a whole transcript for
    /// the next one.
    private func leave() {
        catchingUp?.cancel()
        catchingUp = nil
        guard let transcript else { return }
        if let whole = transcript.kept { kept.put(whole, for: transcript.sessionID) }
        transcript.close()
    }

    private func take(_ frame: SocketFrame) {
        switch frame {
        case .serverVersion:
            // A socket hears only what happens from now on: what was said
            // before it connected is in history.
            if let transcript { catchUp(transcript) }
        case .event(let event):
            transcript?.receive(event)
        case .presence:
            break
        }
    }

    private func catchUp(_ transcript: TranscriptModel) {
        catchingUp = Task { await transcript.resync() }
    }
}

extension TranscriptFeed.Phase {
    public var isFailed: Bool {
        if case .failed = self { true } else { false }
    }
}
