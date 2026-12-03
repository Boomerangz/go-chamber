import ChamberCore
import ChamberWire
import Foundation
import Observation

/// Where the composer's completions come from.
public protocol CompletionSource: Sendable {
    /// The files and folders of the session's folder a query finds.
    func files(matching query: String, in session: SessionID) async throws -> [FileMatch]
    /// The commands and skills the session's agent takes.
    func commands(of session: SessionID) async throws -> [Command]
}

/// A composer that completes nothing.
public struct NoCompletions: CompletionSource {
    public init() {}
    public func files(matching query: String, in session: SessionID) async throws -> [FileMatch] { [] }
    public func commands(of session: SessionID) async throws -> [Command] { [] }
}

/// The list the composer offers for the word under the caret, and the
/// choice in it.
@MainActor @Observable
public final class CompletionModel {
    /// How long typing rests before the server is asked for files.
    public static let pause: Duration = .milliseconds(80)
    /// How long an agent's list of commands is good for: they change on
    /// disk, and after a plugin is installed.
    public static let commandsLast: TimeInterval = 300

    /// The session's agent: Codex calls its skills with "$".
    public var agent: AgentKind?
    /// The word being completed.
    public private(set) var token: Completion.Token?
    /// The option Return takes.
    public private(set) var active = 0

    private struct Key: Equatable {
        var kind: Completion.Kind
        var query: String
    }

    private struct Answer {
        var key: Key
        var options: [Completion.Option]
        var failure: String?
    }

    private var answer: Answer?
    @ObservationIgnored private let session: SessionID
    @ObservationIgnored private let source: any CompletionSource
    @ObservationIgnored private let now: @MainActor () -> Date
    @ObservationIgnored private let sleep: @MainActor (Duration) async -> Void
    @ObservationIgnored private var looking: Task<Void, Never>?
    @ObservationIgnored private var listing: (at: Date, task: Task<[Command], any Error>)?

    public init(
        session: SessionID, source: any CompletionSource, now: @escaping @MainActor () -> Date = { Date() },
        sleep: @escaping @MainActor (Duration) async -> Void = { try? await Task.sleep(for: $0) }
    ) {
        self.session = session
        self.source = source
        self.now = now
        self.sleep = sleep
    }

    /// What is offered: the answer for the word as it is typed now, or the
    /// last one of its kind while the next is looked up.
    public var options: [Completion.Option] {
        isAnswered || isStale ? answer?.options ?? [] : []
    }

    public var isOpen: Bool { !options.isEmpty }

    /// The list on screen is for what was typed a moment ago: it stays,
    /// dimmed, so it does not blink with every key.
    public var isStale: Bool {
        guard let token, let answer, !isAnswered else { return false }
        return answer.failure == nil && answer.key.kind == token.kind && !answer.options.isEmpty
    }

    /// A lookup is on its way and there is nothing to show meanwhile.
    public var isSearching: Bool { token != nil && !isAnswered && !isStale }

    /// What stands in place of the list: a lookup on its way, one that
    /// found nothing, or one that failed.
    public var note: String? {
        guard let token, !isOpen else { return nil }
        guard isAnswered else { return "searching…" }
        if let failure = answer?.failure {
            return "Couldn't list \(token.kind == .file ? "files" : "commands"): \(failure)"
        }
        return "no matches"
    }

    /// The field says what it holds and where its caret is.
    public func track(_ text: String, caret: Int) {
        let next = Completion.token(in: text, caret: caret, agent: agent)
        guard next != token else { return }
        let asked = key
        token = next
        if key != asked { look() }
    }

    /// Puts the list away until the word changes.
    public func dismiss() {
        looking?.cancel()
        looking = nil
        token = nil
    }

    /// Moves the choice, round the ends.
    public func move(by step: Int) {
        let count = options.count
        guard count > 0 else { return }
        active = ((active + step) % count + count) % count
    }

    /// The pointer is over an option.
    public func point(at index: Int) {
        if options.indices.contains(index) { active = index }
    }

    /// The text with the chosen option, or the given one, in place of the
    /// word, and where the caret goes. Nil while there is nothing to take:
    /// a list that is dimmed is for another word.
    public func take(_ option: Completion.Option? = nil, in text: String) -> (text: String, caret: Int)? {
        guard let token, isAnswered, let option = option ?? options[safe: active] else { return nil }
        let edit = Completion.apply(option.insert, dir: option.dir, to: text, at: token)
        // A folder stays open: the field reports the caret, and what is
        // inside it is looked up.
        if !option.dir { dismiss() }
        return edit
    }

    /// Makes the next lookup ask the agent for its commands again.
    public func forgetCommands() {
        listing = nil
    }

    // MARK: - Internals

    private var key: Key? {
        token.map { Key(kind: $0.kind, query: $0.query) }
    }

    private var isAnswered: Bool {
        guard let key else { return false }
        return answer?.key == key
    }

    private func look() {
        looking?.cancel()
        looking = nil
        guard let key, !isAnswered else { return }
        looking = Task {
            var found = Answer(key: key, options: [])
            do {
                switch key.kind {
                case .file:
                    // Files are asked for as the owner types: not on every key.
                    await sleep(Self.pause)
                    guard !Task.isCancelled else { return }
                    found.options = Completion.options(
                        files: try await source.files(matching: key.query, in: session))
                case .command:
                    found.options = Completion.options(commands: try await commands(), query: key.query)
                }
            } catch {
                found.failure = "\(error)"
            }
            guard !Task.isCancelled, self.key == key else { return }
            answer = found
            active = 0
        }
    }

    /// The agent's commands: asked for once while the list is fresh.
    private func commands() async throws -> [Command] {
        if let listing, now().timeIntervalSince(listing.at) < Self.commandsLast {
            return try await listing.task.value
        }
        let task = Task { [source, session] in try await source.commands(of: session) }
        listing = (now(), task)
        do {
            return try await task.value
        } catch {
            // A list that failed is asked for again next time.
            if listing?.task == task { listing = nil }
            throw error
        }
    }
}

extension Array {
    fileprivate subscript(safe index: Int) -> Element? {
        indices.contains(index) ? self[index] : nil
    }
}
