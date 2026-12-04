import ChamberCore
import ChamberWire
import Observation

public protocol ChangesSource: Sendable {
    func changes(of session: SessionID) async throws -> Changes
    func diff(of path: String, in session: SessionID) async throws -> String
    func unmerged(of session: SessionID) async throws -> Unmerged?
    func removeFolder(of session: SessionID, force: Bool) async throws -> SessionSnapshot
}

public enum RemovalRefusal: Error { case dirty }

@MainActor @Observable public final class ChangesModel {
    public let session: SessionID
    public private(set) var summary: Changes?
    public var files: [FileChange] { summary?.files ?? [] }
    public private(set) var unmerged: Unmerged?
    public private(set) var selected: String?
    public private(set) var raw = ""
    public private(set) var rows: [UnifiedDiff.Row] = []
    public private(set) var failure: String?
    public private(set) var needsForce = false
    public private(set) var removing = false
    public private(set) var loadingDiff = false
    @ObservationIgnored private let source: any ChangesSource
    @ObservationIgnored private var refreshID = 0
    @ObservationIgnored private var selectionID = 0

    public init(session: SessionID, source: any ChangesSource) {
        self.session = session
        self.source = source
    }

    public func refresh() async {
        refreshID += 1
        let request = refreshID
        do {
            async let report = source.changes(of: session)
            async let branch = source.unmerged(of: session)
            let (changes, unmerged) = try await (report, branch)
            guard request == refreshID else { return }
            summary = changes
            self.unmerged = unmerged
            failure = nil
            let retained = files.first { $0.path == selected } ?? files.first
            await select(retained?.path)
        } catch {
            if request == refreshID { failure = String(describing: error) }
        }
    }

    public func select(_ path: String?) async {
        selectionID += 1
        let request = selectionID
        // The file being read is read again after every turn: its lines stay
        // until the new ones are here. Another file starts from nothing.
        if path != selected || path == nil {
            rows = []
            raw = ""
        }
        selected = path
        loadingDiff = false
        failure = nil
        guard let path else { return }
        loadingDiff = true
        defer { if request == selectionID { loadingDiff = false } }
        do {
            let diff = try await source.diff(of: path, in: session)
            guard request == selectionID else { return }
            let parsed = await Task.detached(priority: .userInitiated) { UnifiedDiff.rows(diff) }.value
            guard request == selectionID else { return }
            raw = diff
            rows = parsed
        } catch {
            guard request == selectionID else { return }
            // What could not be read again is not shown as if it had been.
            rows = []
            raw = ""
            failure = String(describing: error)
        }
    }

    public func remove(force: Bool) async -> SessionSnapshot? {
        guard !removing, !force || needsForce else { return nil }
        removing = true
        defer { removing = false }
        do {
            let result = try await source.removeFolder(of: session, force: force)
            needsForce = false
            await refresh()
            return result
        } catch RemovalRefusal.dirty {
            needsForce = true
            failure = "This worktree has uncommitted changes."
        } catch {
            needsForce = false
            failure = String(describing: error)
        }
        return nil
    }
}
