import ChamberWire
import Foundation
import Observation

public protocol ExternalHistorySource: Sendable {
    func externalSessions() async throws -> [ExternalSession]
    func importSession(_ candidate: ExternalSession) async throws -> SessionSnapshot
}

@MainActor @Observable public final class ImportHistoryModel {
    public private(set) var sessions: [ExternalSession] = []
    public private(set) var loading = false
    public private(set) var importing: ExternalSession?
    public private(set) var failure: String?
    public var filter = ""
    public var matches: [ExternalSession] {
        let query = filter.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !query.isEmpty else { return sessions }
        return sessions.filter {
            ($0.title ?? "").localizedCaseInsensitiveContains(query) || $0.cwd.localizedCaseInsensitiveContains(query)
        }
    }
    @ObservationIgnored private let source: any ExternalHistorySource
    @ObservationIgnored private var generation = 0

    public init(source: any ExternalHistorySource) { self.source = source }

    public func load() async {
        generation += 1
        let mine = generation
        loading = true
        failure = nil
        defer { if generation == mine { loading = false } }
        do {
            let found = try await source.externalSessions()
            if generation == mine { sessions = found }
        } catch {
            if generation == mine { failure = String(describing: error) }
        }
    }

    public func open(_ entry: ExternalSession) async -> SessionSnapshot? {
        guard importing == nil else { return nil }
        importing = entry
        failure = nil
        defer { importing = nil }
        do {
            let session = try await source.importSession(entry)
            generation += 1
            loading = false
            sessions.removeAll { $0.agent == entry.agent && $0.nativeId == entry.nativeId }
            return session
        } catch {
            failure = String(describing: error)
            return nil
        }
    }
}
