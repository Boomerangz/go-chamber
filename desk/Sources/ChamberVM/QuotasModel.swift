import ChamberCore
import ChamberWire
import Foundation
import Observation

/// Where the subscription limits are read, and asked for anew.
public protocol QuotaSource: Sendable {
    /// What every agent reported last.
    func quotas() async throws -> [QuotaSnapshot]
    /// Has an agent report its limits now.
    func refreshQuota(of agent: AgentKind) async throws -> QuotaSnapshot
}

/// A server that keeps no quotas.
public struct NoQuotas: QuotaSource {
    public struct Unsupported: Error, CustomStringConvertible {
        public var description: String { "quotas are not supported" }
    }

    public init() {}
    public func quotas() async throws -> [QuotaSnapshot] { [] }
    public func refreshQuota(of agent: AgentKind) async throws -> QuotaSnapshot { throw Unsupported() }
}

/// The agents' subscription limits, kept current: loaded with each
/// connection, heard over the socket, and asked for when the owner says.
@MainActor @Observable
public final class QuotasModel {
    public enum Status: Equatable, Sendable {
        /// Not asked yet.
        case idle
        case loading
        case ready
        /// The list could not be loaded and none is shown.
        case failed(String)
    }

    public private(set) var snapshots: [QuotaSnapshot] = []
    public private(set) var status: Status = .idle
    /// The agents being asked for fresh numbers.
    public private(set) var refreshing: Set<AgentKind> = []
    /// Why the last asking came to nothing: every agent asked refused.
    public private(set) var refusal: String?
    /// The list of every window is unfolded.
    public var isOpen = false

    @ObservationIgnored private let source: any QuotaSource
    @ObservationIgnored private var loads = 0
    /// What the socket said since the load under way began.
    @ObservationIgnored private var heard: [QuotaSnapshot] = []

    public init(source: any QuotaSource) {
        self.source = source
    }

    /// Nothing could be loaded and nothing is known.
    public var isDown: Bool { loadFailure != nil && snapshots.isEmpty }

    /// Why the list could not be loaded, in the window's words.
    public var loadFailure: String? {
        if case .failed(let reason) = status { "Couldn't load quotas: \(reason)" } else { nil }
    }

    public func briefs(now: Date) -> [QuotaBrief] {
        snapshots.map { Quotas.brief(of: $0, now: now) }
    }

    public func cards(now: Date, calendar: Calendar = .current) -> [QuotaCard] {
        snapshots.map { Quotas.card(of: $0, now: now, calendar: calendar) }
    }

    /// Reads the list anew. A list already shown stays if this fails.
    public func load() async {
        loads += 1
        let mine = loads
        heard = []
        if status != .ready { status = .loading }
        do {
            let list = try await source.quotas()
            guard mine == loads else { return }
            // What the socket said meanwhile is newer than the answer.
            snapshots = heard.reduce(list) { Quotas.merged($0, with: $1) }
            status = .ready
        } catch {
            guard mine == loads, status != .ready else { return }
            status = .failed("\(error)")
        }
    }

    /// An agent reported its limits on the socket.
    public func hear(_ event: Event) {
        guard event.type == .quota, let report = event.quota else { return }
        heard.append(report)
        snapshots = Quotas.merged(snapshots, with: report)
    }

    /// Asks the agents for fresh numbers, one asking at a time for each. It
    /// fails only when every agent asked refused.
    public func refresh(_ agents: [AgentKind]) async {
        guard !agents.isEmpty, refreshing.isDisjoint(with: agents) else { return }
        refreshing.formUnion(agents)
        defer { refreshing.subtract(agents) }
        let source = source
        let refusals = await withTaskGroup(of: (Int, String?).self) { group in
            for (place, agent) in agents.enumerated() {
                group.addTask {
                    do {
                        _ = try await source.refreshQuota(of: agent)
                        return (place, nil)
                    } catch {
                        return (place, "\(error)")
                    }
                }
            }
            var answers: [(Int, String?)] = []
            for await answer in group { answers.append(answer) }
            return answers.sorted { $0.0 < $1.0 }.map(\.1)
        }
        if let first = refusals[0], refusals.allSatisfy({ $0 != nil }) {
            refusal = first
            return
        }
        refusal = nil
        await load()
    }
}
