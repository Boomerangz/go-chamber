import ChamberCore
import ChamberWire
import Foundation
import Observation

/// What the owner tells a session to do. A call throws when the server did
/// not take it; the error's description says why.
public protocol SessionActions: Sendable {
    /// Starts a turn with the message.
    func send(_ text: String, images: [String], to session: SessionID) async throws
    /// Says something to the turn that is running.
    func steer(_ text: String, in session: SessionID) async throws
    /// Stops the running turn.
    func interrupt(_ session: SessionID) async throws
    /// Goes on with a turn that was cut short.
    func resume(_ session: SessionID) async throws
    /// Hands the server a picture for the next message; the id it goes
    /// under.
    func attach(_ image: Data, to session: SessionID) async throws -> String
}

/// A file the owner picked, pasted or dropped into the composer.
public struct PickedFile: Equatable, Sendable {
    public var name: String
    public var data: Data
    /// It is a picture of a kind the agents take.
    public var isImage: Bool

    public init(name: String, data: Data, isImage: Bool) {
        self.name = name
        self.data = data
        self.isImage = isImage
    }
}

/// A key the list of completions takes from the field while it is up.
public enum CompletionKey: Equatable, Sendable {
    case up, down, accept, dismiss
}

/// Where what was typed and not sent waits for the next launch.
@MainActor
public protocol DraftKeeper: AnyObject {
    func draft(of session: SessionID) -> String
    /// Keeps the draft; an empty one is forgotten.
    func keep(_ draft: String, of session: SessionID)
}

/// Drafts that last as long as the app runs.
@MainActor
public final class MemoryDrafts: DraftKeeper {
    private var kept: [SessionID: String] = [:]

    public init() {}

    public func draft(of session: SessionID) -> String { kept[session] ?? "" }

    public func keep(_ draft: String, of session: SessionID) {
        kept[session] = draft.isEmpty ? nil : draft
    }
}

/// One session's composer: what is typed, and the messages on their way.
/// They go out one at a time in the order written, each to the running turn
/// or as a new one, whichever the session is in when its time comes.
///
/// It outlives a visit to the session: a queue keeps going while the owner
/// reads another transcript.
@MainActor @Observable
public final class ComposerModel {
    /// How long an accepted message counts as a turn that has not shown yet.
    public static let starting: Duration = .seconds(8)
    /// How long a delivered message waits for its echo in the transcript.
    public static let echo: Duration = .seconds(30)
    /// How long a stop or a continue waits for the turn to change.
    public static let holding: Duration = .seconds(10)

    public let sessionID: SessionID
    /// What is typed and not sent.
    public var text: String {
        didSet {
            guard text != oldValue else { return }
            drafts.keep(text, of: sessionID)
            // A cleared composer has nothing to complete.
            if text.isEmpty { completion.dismiss() }
        }
    }
    /// What is offered for the word under the caret.
    public let completion: CompletionModel
    /// Where the field is to put its caret: after a completion was taken.
    public private(set) var caretAsked: Int?
    public private(set) var outbox = Outbox()
    /// The pictures of the message being written.
    public private(set) var attachments = Attachments()
    /// Why the owner's last word did not get through, until the next one.
    public private(set) var failure: String?
    public private(set) var isStopping = false
    public private(set) var isContinuing = false

    /// The session's status as the server last said it.
    public var status: SessionStatus = .detached {
        didSet { if status != oldValue { pump() } }
    }
    /// The window is connected: messages wait while it is not.
    public var online = false {
        didSet { if online, !oldValue { pump() } }
    }

    /// A message was accepted and its turn has not shown yet.
    private var awaitsTurn = false
    @ObservationIgnored private let actions: any SessionActions
    @ObservationIgnored private let drafts: any DraftKeeper
    @ObservationIgnored private let sleep: @MainActor (Duration) async -> Void
    @ObservationIgnored private var sending = false
    /// The pictures in the tray as they were picked, by their keys: for
    /// their thumbnails, and for a second try.
    private var picked: [Int: PickedFile] = [:]
    /// Counts the turns seen starting and ending.
    @ObservationIgnored private var turnMoves = 0
    @ObservationIgnored private var startHold: Task<Void, Never>?
    @ObservationIgnored private var stopHold: Task<Void, Never>?
    @ObservationIgnored private var continueHold: Task<Void, Never>?

    public init(
        session: SessionID, actions: any SessionActions, drafts: any DraftKeeper,
        completions: any CompletionSource = NoCompletions(),
        sleep: @escaping @MainActor (Duration) async -> Void = { try? await Task.sleep(for: $0) }
    ) {
        sessionID = session
        self.actions = actions
        self.drafts = drafts
        self.sleep = sleep
        completion = CompletionModel(session: session, source: completions, sleep: sleep)
        text = drafts.draft(of: session)
    }

    /// A turn is running, or is about to.
    public var isBusy: Bool { status == .running || awaitsTurn }

    /// A message sent mid-upload would go without the pictures still on
    /// their way.
    public var canSubmit: Bool {
        if attachments.isUploading, !isBusy { return false }
        return Composer.canSubmit(text: text, images: attachments.ids.count, busy: isBusy)
    }

    public var sendLabel: String {
        Composer.label(busy: isBusy, inFlight: outbox.inFlight, uploading: attachments.isUploading)
    }

    public var placeholder: String { Composer.placeholder(busy: isBusy) }

    /// The turn was cut short and can go on.
    public var canContinue: Bool { status == .interrupted }

    /// The field says what it holds and where its caret is.
    public func caret(at offset: Int, in text: String) {
        completion.track(text, caret: offset)
    }

    /// The field put its caret where it was asked to.
    public func caretPlaced() {
        caretAsked = nil
    }

    /// The field lost the keyboard: nothing is being typed.
    public func leftField() {
        completion.dismiss()
    }

    /// A key the list of completions may take; false leaves it to the field.
    public func steer(_ key: CompletionKey) -> Bool {
        switch key {
        case .up, .down:
            guard completion.isOpen else { return false }
            completion.move(by: key == .up ? -1 : 1)
            return true
        case .accept:
            if completion.isOpen {
                take()
                return true
            }
            // A list on its way: Return waits for it, not sends.
            return completion.isSearching
        case .dismiss:
            guard completion.token != nil else { return false }
            completion.dismiss()
            return true
        }
    }

    /// Puts the chosen completion, or the given one, in place of the word.
    public func take(_ option: Completion.Option? = nil) {
        guard let edit = completion.take(option, in: text) else { return }
        text = edit.text
        caretAsked = edit.caret
    }

    /// Sends what is typed. after is the owner's last message in the
    /// transcript: the echo of this one comes later than that.
    public func submit(after: ItemID?) {
        // Behind a running turn, or a message on its way that may start
        // one, this one may well steer: words only.
        let wordsOnly = isBusy || outbox.hasUnsent
        if !wordsOnly, attachments.isUploading { return }
        guard outbox.enqueue(text, images: wordsOnly ? [] : attachments.ids, after: after) != nil else { return }
        text = ""
        caretAsked = nil
        failure = nil
        pump()
    }

    /// Takes what the owner picked, pasted or dropped: pictures go to the
    /// server one after another, anything else is said not to be one.
    public func attach(_ files: [PickedFile]) {
        attachments.clearFailures()
        // A running turn takes words only.
        guard !isBusy else {
            attachments.refuse("images", Attachments.locked)
            return
        }
        var queue: [Int] = []
        for file in files {
            guard file.isImage else {
                attachments.refuse(file.name, "only images can be attached: \(file.name)")
                continue
            }
            let key = attachments.begin(file.name)
            picked[key] = file
            queue.append(key)
        }
        Task { [actions, sessionID] in
            for key in queue {
                guard let file = picked[key] else { continue }
                do {
                    attachments.finish(key, as: try await actions.attach(file.data, to: sessionID))
                } catch {
                    attachments.fail(key, "\(error)")
                }
            }
        }
    }

    /// Sends a picture that failed to upload once more.
    public func retry(_ key: Int) {
        guard attachments.failed.contains(where: { $0.key == key && $0.retriable }),
            let file = picked.removeValue(forKey: key)
        else { return }
        attach([file])
    }

    /// Takes a picture out of the message.
    public func remove(_ id: String) {
        attachments.remove(id)
        tidy()
    }

    /// Puts a complaint about a picture away.
    public func dismiss(_ key: Int) {
        attachments.dismiss(key)
        tidy()
    }

    /// The bytes of a picture in the tray, for its thumbnail.
    public func thumbnail(of key: Int) -> Data? {
        picked[key]?.data
    }

    /// Stops the running turn.
    public func stop() {
        guard !isStopping else { return }
        isStopping = true
        failure = nil
        stopHold = held(Self.holding) { $0.isStopping = false }
        Task { [actions, sessionID] in
            do {
                try await actions.interrupt(sessionID)
            } catch {
                release(&stopHold)
                isStopping = false
                failure = "Couldn't stop the turn: \(error)"
            }
        }
    }

    /// Goes on with the turn that was cut short.
    public func resume() {
        guard !isContinuing else { return }
        isContinuing = true
        failure = nil
        continueHold = held(Self.holding) { $0.isContinuing = false }
        Task { [actions, sessionID] in
            do {
                try await actions.resume(sessionID)
            } catch {
                release(&continueHold)
                isContinuing = false
                failure = "Couldn't continue: \(error)"
            }
        }
    }

    /// A turn of the session started or ended: whatever waited for that
    /// waits no more.
    public func turnMoved() {
        turnMoves += 1
        release(&startHold)
        release(&stopHold)
        release(&continueHold)
        awaitsTurn = false
        isStopping = false
        isContinuing = false
        // A turn may have written a command or installed a plugin.
        completion.forgetCommands()
        pump()
    }

    // MARK: - Internals

    /// Sends the next message, unless one is on its way or the server is
    /// away.
    private func pump() {
        guard !sending, online, let next = outbox.next else { return }
        let steer = isBusy
        let moves = turnMoves
        sending = true
        outbox.begin(next.key, steer: steer)
        Task { [actions, sessionID] in
            do {
                if steer {
                    try await actions.steer(next.value, in: sessionID)
                } else {
                    try await actions.send(next.value, images: next.images, to: sessionID)
                    // The pictures went with it.
                    attachments.sent(next.images)
                    tidy()
                }
                delivered(next.key, startsTurn: !steer && moves == turnMoves)
            } catch {
                let back = outbox.giveBack(from: next.key)
                text = Outbox.restore(back, before: text)
                failure = "Couldn't send the message: \(error)"
            }
            sending = false
            pump()
        }
    }

    /// Forgets the bytes of pictures that are in the tray no more.
    private func tidy() {
        let held = Set(attachments.pictures.map(\.key) + attachments.pending.map(\.key) + attachments.failed.map(\.key))
        picked = picked.filter { held.contains($0.key) }
    }

    private func delivered(_ key: Int, startsTurn: Bool) {
        outbox.delivered(key)
        _ = held(Self.echo) { $0.outbox.forget(key) }
        // The server took the message; the turn it starts shows a moment
        // later, and until then the session still reads as idle.
        guard startsTurn else { return }
        awaitsTurn = true
        startHold = held(Self.starting) { $0.awaitsTurn = false }
    }

    /// Does something after a while, unless released first.
    private func held(_ time: Duration, _ then: @escaping @MainActor (ComposerModel) -> Void) -> Task<Void, Never> {
        Task {
            await sleep(time)
            guard !Task.isCancelled else { return }
            then(self)
            pump()
        }
    }

    private func release(_ hold: inout Task<Void, Never>?) {
        hold?.cancel()
        hold = nil
    }
}
