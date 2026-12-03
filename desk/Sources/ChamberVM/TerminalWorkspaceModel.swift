import ChamberWire
import Foundation
import Observation

public protocol TerminalService: Sendable {
    func terminalHistory(_ id: TerminalID, before: UInt64?, limit: Int, query: String) async throws
        -> TerminalHistoryPage
    func terminals() async throws -> (shells: [Terminal], run: String?, protocolVersion: Int)
    func openTerminal(in folder: String, session: SessionID, cols: UInt16, rows: UInt16) async throws -> Terminal
    func renameTerminal(_ id: TerminalID, to title: String) async throws -> Terminal
    func closeTerminal(_ id: TerminalID) async throws
}

@MainActor @Observable
public final class TerminalWorkspaceModel {
    public private(set) var shells: [Terminal] = []
    public private(set) var selection: TerminalID?
    public private(set) var run: String?
    public private(set) var protocolVersion = 1
    public private(set) var busy = false
    public private(set) var error: String?
    @ObservationIgnored private let server: any TerminalService
    @ObservationIgnored private var revision = 0

    public enum Place { case dock, workspace }
    public var place: Place?
    public let pane: @MainActor (TerminalID, Int) -> (any TerminalPane)?

    public init(
        server: any TerminalService,
        pane: @escaping @MainActor (TerminalID, Int) -> (any TerminalPane)? = { _, _ in nil }
    ) {
        self.server = server
        self.pane = pane
    }
    public var selected: Terminal? { shells.first { $0.id == selection } }

    public func refresh() async {
        revision += 1
        let request = revision
        do {
            let list = try await server.terminals()
            guard request == revision else { return }
            if run != list.run { selection = nil }
            shells = list.shells
            protocolVersion = list.protocolVersion
            run = list.run
            if selected == nil { selection = shells.first?.id }
            error = nil
        } catch {
            if request == revision { self.error = String(describing: error) }
        }
    }

    public func history(for id: TerminalID) -> TerminalHistoryModel {
        TerminalHistoryModel(server: server, terminal: id)
    }

    public func select(_ id: TerminalID) {
        if shells.contains(where: { $0.id == id }) { selection = id }
    }

    public func open(in folder: String, session: SessionID = "") async {
        await change {
            let shell = try await server.openTerminal(in: folder, session: session, cols: 80, rows: 24)
            await refresh()
            select(shell.id)
        }
    }

    public func rename(_ id: TerminalID, to title: String) async {
        await change {
            _ = try await server.renameTerminal(id, to: title)
            await refresh()
        }
    }

    public func close(_ id: TerminalID) async {
        await change {
            try await server.closeTerminal(id)
            await refresh()
        }
    }

    private func change(_ action: () async throws -> Void) async {
        guard !busy else { return }
        busy = true
        defer { busy = false }
        do { try await action() } catch { self.error = String(describing: error) }
    }
}
