import ChamberCore
import ChamberWire
import Foundation
import Observation

/// Where the list's housekeeping is done: each call answers with the
/// session as it is afterwards.
public protocol SessionKeeper: Sendable {
    /// Names a session; an empty name takes its name away.
    func rename(_ session: SessionID, to title: String) async throws -> SessionSnapshot
    func setPinned(_ on: Bool, of session: SessionID) async throws -> SessionSnapshot
    func archive(_ session: SessionID) async throws -> SessionSnapshot
    func unarchive(_ session: SessionID) async throws -> SessionSnapshot
    /// Removes go-chamber's record of a session and of its subagents.
    func delete(_ session: SessionID) async throws
    /// Stops the turn a session runs.
    func interrupt(_ session: SessionID) async throws
    /// Starts a separate session from what this one has said, with its own
    /// agent (nil) or another. Answers with the fork.
    func fork(_ session: SessionID, as agent: AgentKind?) async throws -> SessionSnapshot
}

public struct KeepingUnavailable: Error, CustomStringConvertible, Sendable {
    public var description: String { "this window changes no sessions" }
}

/// A window whose list is only read.
public struct NoKeeper: SessionKeeper {
    public init() {}

    public func rename(_ session: SessionID, to title: String) async throws -> SessionSnapshot {
        throw KeepingUnavailable()
    }
    public func setPinned(_ on: Bool, of session: SessionID) async throws -> SessionSnapshot {
        throw KeepingUnavailable()
    }
    public func archive(_ session: SessionID) async throws -> SessionSnapshot { throw KeepingUnavailable() }
    public func unarchive(_ session: SessionID) async throws -> SessionSnapshot { throw KeepingUnavailable() }
    public func delete(_ session: SessionID) async throws { throw KeepingUnavailable() }
    public func interrupt(_ session: SessionID) async throws { throw KeepingUnavailable() }
    public func fork(_ session: SessionID, as agent: AgentKind?) async throws -> SessionSnapshot {
        throw KeepingUnavailable()
    }
}

/// The housekeeping of the list: a session is named, pinned, put away,
/// brought back and deleted, and a turn stopped, from its row.
@MainActor @Observable
public final class KeepingModel {
    /// What the list says about what was just done to it.
    public struct Word: Equatable, Sendable {
        public var text: String
        /// Something could not be done.
        public var failed: Bool
        /// The session put away, which this word offers back.
        public var undo: SessionID?

        public init(text: String, failed: Bool = false, undo: SessionID? = nil) {
            self.text = text
            self.failed = failed
            self.undo = undo
        }
    }

    /// How long a word that reports no failure stays.
    public static let wordStays: Duration = .seconds(8)

    public private(set) var word: Word?
    /// The session whose name is being typed.
    public private(set) var renaming: SessionID?
    /// Where it is typed: in its row of the list, or in the heading.
    public private(set) var renamingIn = NamePlace.list
    /// The question asked before a session is forked.
    public private(set) var forkForm: ForkForm?
    /// The session a fork is being made of.
    public private(set) var forking: SessionID?
    /// The name as typed so far.
    public var name = ""
    /// The session the owner is asked about deleting.
    public private(set) var doomed: SessionSnapshot?
    /// The sessions with a call on its way: a second one waits its turn.
    public private(set) var busy: Set<SessionID> = []

    @ObservationIgnored private let keeper: any SessionKeeper
    @ObservationIgnored private let sidebar: SidebarModel
    @ObservationIgnored private let sleep: @MainActor (Duration) async -> Void
    /// Told a session the owner deleted, once the server did it.
    @ObservationIgnored public var gone: @MainActor (SessionID) -> Void
    /// The agents the server has, as far as the window knows.
    @ObservationIgnored public var agents: @MainActor () -> [CLIStatus] = { [] }
    /// Told a fork once it was made.
    @ObservationIgnored public var forked: @MainActor (SessionSnapshot) -> Void = { _ in }
    /// Counts the words said, so that an earlier word's time does not take
    /// a later one away.
    @ObservationIgnored private var said = 0

    public init(
        keeper: any SessionKeeper, sidebar: SidebarModel,
        sleep: @escaping @MainActor (Duration) async -> Void = { try? await Task.sleep(for: $0) },
        gone: @escaping @MainActor (SessionID) -> Void = { _ in }
    ) {
        self.keeper = keeper
        self.sidebar = sidebar
        self.sleep = sleep
        self.gone = gone
    }

    /// Does what was picked from a session's menu.
    public func choose(_ offer: SessionOffer, for id: SessionID) {
        switch offer {
        case .rename: beginRename(id)
        case .pin: pin(id, true)
        case .unpin: pin(id, false)
        case .stop: stop(id)
        case .archive: archive(id)
        case .unarchive: unarchive(id)
        case .delete(let blocked): if !blocked { askDelete(id) }
        }
    }

    // MARK: - The name

    /// Starts typing a session's name, from the one it has.
    public func beginRename(_ id: SessionID, in place: NamePlace = .list) {
        guard let session = sidebar.session(id) else { return }
        renaming = id
        renamingIn = place
        name = session.title ?? ""
    }

    /// Whether a session's name is being typed there.
    public func isNaming(_ id: SessionID, in place: NamePlace) -> Bool {
        renaming == id && renamingIn == place
    }

    /// Gives the session the name typed. The one it has is not sent again.
    public func commitRename() {
        guard let id = renaming else { return }
        renaming = nil
        let title = name.trimmingCharacters(in: .whitespacesAndNewlines)
        guard let session = sidebar.session(id), title != session.title ?? "" else { return }
        change(id, "rename the session") { try await $0.rename(id, to: title) }
    }

    public func cancelRename() {
        renaming = nil
    }

    // MARK: - Pinned, put away

    public func pin(_ id: SessionID, _ on: Bool) {
        change(id, on ? "pin the session" : "unpin the session") { try await $0.setPinned(on, of: id) }
    }

    /// Puts a session away. The list says where it went, and offers it
    /// back for a while.
    public func archive(_ id: SessionID) {
        let words = sidebar.session(id).map(SessionList.archivedWord)
        change(id, "archive the session") {
            try await $0.archive(id)
        } then: { [weak self] in
            if let words { self?.say(Word(text: words, undo: id)) }
        }
    }

    public func unarchive(_ id: SessionID) {
        change(id, "unarchive the session") {
            try await $0.unarchive(id)
        } then: { [weak self] in
            // Back in the list: there is nothing left to offer.
            if self?.word?.undo == id { self?.word = nil }
        }
    }

    /// Brings back the session the word offers.
    public func undo() {
        guard let id = word?.undo else { return }
        unarchive(id)
    }

    /// Puts the word away.
    public func dismiss() {
        word = nil
    }

    // MARK: - A turn, a session

    /// Stops the turn a session runs, wherever it is in the list.
    public func stop(_ id: SessionID) {
        run(id, "stop the turn") { [keeper] in try await keeper.interrupt(id) }
    }

    /// Asks before deleting.
    public func askDelete(_ id: SessionID) {
        doomed = sidebar.session(id)
    }

    /// The answer was to keep it.
    public func keep() {
        doomed = nil
    }

    /// Deletes the session asked about. It leaves the list when the
    /// server has done it.
    public func delete() {
        guard let id = doomed?.id else { return }
        doomed = nil
        run(id, "delete the session") { [keeper] in
            try await keeper.delete(id)
        } then: { [weak self] in
            self?.sidebar.forget(id)
            self?.gone(id)
        }
    }

    // MARK: - A fork

    /// Asks which agent a fork of the session goes on with. One fork is
    /// made at a time.
    public func askFork(_ id: SessionID) {
        guard forking == nil, let session = sidebar.session(id), SessionList.canFork(session) else { return }
        forkForm = ForkForm(session: session, agents: agents())
    }

    public func pickFork(_ agent: AgentKind) {
        forkForm?.picked = agent
    }

    public func cancelFork() {
        forkForm = nil
    }

    /// Makes the fork asked about. The list has it once the server made
    /// it, and whoever listens is handed it.
    public func fork() {
        guard forking == nil, let form = forkForm, form.blocked == nil else { return }
        forkForm = nil
        let id = form.session.id
        forking = id
        Task { [keeper] in
            defer { forking = nil }
            do {
                let fork = try await keeper.fork(id, as: form.sends)
                sidebar.learn(fork)
                forked(fork)
            } catch {
                say(Word(text: "Couldn't fork the session: \(error)", failed: true))
            }
        }
    }

    /// A session is gone from the server: what was being asked about it
    /// has nothing to be about.
    public func forget(_ id: SessionID) {
        if renaming == id { renaming = nil }
        if forkForm?.session.id == id { forkForm = nil }
        if doomed?.id == id { doomed = nil }
        if word?.undo == id { word = nil }
    }

    // MARK: - Internals

    /// A call that answers with the session as it is afterwards.
    private func change(
        _ id: SessionID, _ what: String,
        _ call: @escaping @Sendable (any SessionKeeper) async throws -> SessionSnapshot,
        then: @escaping @MainActor () -> Void = {}
    ) {
        run(id, what) { [keeper, weak self] in
            let session = try await call(keeper)
            self?.sidebar.learn(session)
        } then: {
            then()
        }
    }

    private func run(
        _ id: SessionID, _ what: String, _ call: @escaping @MainActor () async throws -> Void,
        then: @escaping @MainActor () -> Void = {}
    ) {
        guard !busy.contains(id) else { return }
        busy.insert(id)
        Task {
            defer { busy.remove(id) }
            do {
                try await call()
                then()
            } catch {
                say(Word(text: "Couldn't \(what): \(error)", failed: true))
            }
        }
    }

    /// A failure is said until the owner puts it away; anything else goes
    /// by itself.
    private func say(_ next: Word) {
        said += 1
        word = next
        guard !next.failed else { return }
        let mine = said
        Task {
            await sleep(Self.wordStays)
            if said == mine { word = nil }
        }
    }
}
