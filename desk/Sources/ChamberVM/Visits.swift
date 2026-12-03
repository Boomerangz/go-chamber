import ChamberCore
import ChamberWire
import Foundation

/// Where the server is told that the owner looks at a session.
public protocol SeenReporter: Sendable {
    /// The owner looks at the session, having read up to item; nil when
    /// its end is not what they look at. Answers with the session as it is
    /// afterwards.
    func markSeen(_ session: SessionID, upTo item: ItemID?) async throws -> SessionSnapshot
}

/// A window whose looks stay its own.
public struct NoSeen: SeenReporter {
    public init() {}

    public func markSeen(_ session: SessionID, upTo item: ItemID?) async throws -> SessionSnapshot {
        throw KeepingUnavailable()
    }
}

/// Tells the server where the owner looks, once they settle for a moment:
/// a streaming turn would otherwise report every reply.
@MainActor
final class Visits {
    /// How long a look waits for a later one before it is told.
    static let settle: Duration = .milliseconds(800)

    private struct Look {
        var item: ItemID?
        var key: String
        var number: Int
    }

    private let reporter: any SeenReporter
    private let sleep: @MainActor (Duration) async -> Void
    private let learned: @MainActor (SessionSnapshot) -> Void
    private var waiting: [SessionID: Look] = [:]
    /// The last look told per session, until the server's echo makes
    /// asking quiet: it keeps a slow echo from asking twice.
    private var sent: [SessionID: String] = [:]
    private var looks = 0

    /// learned is given the session as the server answered with it.
    init(
        reporter: any SeenReporter, sleep: @escaping @MainActor (Duration) async -> Void,
        learned: @escaping @MainActor (SessionSnapshot) -> Void
    ) {
        self.reporter = reporter
        self.sleep = sleep
        self.learned = learned
    }

    /// The owner looks at the session, having read up to item. endedAt is
    /// the turn end they saw.
    func report(_ id: SessionID, item: ItemID?, endedAt: Date?) {
        let key = "\(item ?? "")|\(endedAt?.timeIntervalSince1970 ?? 0)"
        // Told already, or waiting to be: the same look is one look.
        guard sent[id] != key, waiting[id]?.key != key else { return }
        looks += 1
        let mine = looks
        waiting[id] = Look(item: item, key: key, number: mine)
        Task {
            await sleep(Self.settle)
            if waiting[id]?.number == mine { flush(id) }
        }
    }

    /// Tells a waiting look at once: the owner is leaving.
    func flush(_ id: SessionID) {
        guard let look = waiting.removeValue(forKey: id) else { return }
        sent[id] = look.key
        Task {
            do {
                learned(try await reporter.markSeen(id, upTo: look.item))
            } catch {
                // Not told: the next look tries again.
                if sent[id] == look.key { sent[id] = nil }
            }
        }
    }
}
