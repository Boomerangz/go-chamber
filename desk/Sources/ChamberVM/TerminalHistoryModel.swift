import ChamberWire
import Foundation
import Observation

@MainActor @Observable public final class TerminalHistoryModel: Identifiable {
    public private(set) var lines: [TerminalHistoryLine] = []
    public private(set) var evictedThrough: UInt64 = 0
    public private(set) var loading = false
    public private(set) var error: String?
    public var hasOlder: Bool { before != 0 }
    private var before: UInt64 = 0
    private var query = ""
    private var generation = 0
    private let terminal: TerminalID
    private let server: any TerminalService
    private let pageSize: Int

    public init(server: any TerminalService, terminal: TerminalID, pageSize: Int = 200) {
        self.server = server
        self.terminal = terminal
        self.pageSize = pageSize
    }

    public func search(_ query: String) async {
        if self.query != query {
            lines = []
            before = 0
            evictedThrough = 0
        }
        self.query = query
        await load(nil)
    }

    public func older() async {
        guard hasOlder, !loading else { return }
        await load(before)
    }

    private func load(_ cursor: UInt64?) async {
        generation += 1
        let request = generation
        loading = true
        error = nil
        defer { if generation == request { loading = false } }
        do {
            let page = try await server.terminalHistory(terminal, before: cursor, limit: pageSize, query: query)
            guard generation == request, !Task.isCancelled else { return }
            let batch = page.lines ?? []
            lines = cursor == nil ? batch : batch + lines
            before = page.nextBefore
            evictedThrough = page.evictedThrough
        } catch {
            if generation == request, !Task.isCancelled { self.error = String(describing: error) }
        }
    }
}
