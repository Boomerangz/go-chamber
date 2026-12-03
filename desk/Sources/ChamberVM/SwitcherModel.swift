import ChamberCore
import ChamberWire
import Foundation
import Observation

/// The quick switcher of one window: a field over the list of everything
/// there is to go to, what waits for the owner first.
@MainActor @Observable
public final class SwitcherModel {
    /// The switcher is on screen.
    public private(set) var isOpen = false
    /// What was typed. A new query starts at the top of what it finds.
    public var query = "" {
        didSet { if query != oldValue { at = 0 } }
    }

    /// The agents the server has; none known yet offers the usual ones.
    @ObservationIgnored public var agents: @MainActor () -> [CLIStatus] = { [] }
    /// Shows a session.
    @ObservationIgnored public var go: @MainActor (SessionID) -> Void = { _ in }
    /// Starts a session with an agent in a folder.
    @ObservationIgnored public var start: @MainActor (AgentKind, String) -> Void = { _, _ in }

    private let sidebar: SidebarModel
    /// The line the owner moved to; the list may have got shorter since.
    private var at = 0

    public init(sidebar: SidebarModel) {
        self.sidebar = sidebar
    }

    /// What there is to go to for the query, the best first.
    public var entries: [SwitcherEntry] {
        let clis = agents()
        return Switcher.entries(
            sessions: sidebar.listed, query: query, activeID: sidebar.activeID,
            agents: clis.isEmpty ? Switcher.usualAgents : clis.filter(\.found).map(\.agent)
        ) { [sidebar] in
            sidebar.waiting(in: $0.id)
        }
    }

    /// The line Return goes to; nil with nothing listed.
    public var current: Int? {
        let count = entries.count
        return count == 0 ? nil : min(at, count - 1)
    }

    /// The list has not come from the server yet.
    public var isLoading: Bool {
        !sidebar.isLoaded && sidebar.listed.isEmpty
    }

    /// What stands in place of an empty list.
    public var emptyWord: String? {
        guard !isLoading, entries.isEmpty else { return nil }
        let words = query.trimmingCharacters(in: .whitespaces)
        return words.isEmpty ? "No sessions yet" : "Nothing matches “\(words)”"
    }

    /// Brings the switcher up, afresh.
    public func show() {
        query = ""
        at = 0
        isOpen = true
    }

    public func close() {
        isOpen = false
    }

    /// The key that brings it up puts it away again.
    public func toggle() {
        if isOpen { close() } else { show() }
    }

    /// Moves down (1) or up (-1) the list, round its ends.
    public func move(_ step: Int) {
        guard let current else { return }
        let count = entries.count
        at = (current + step + count) % count
    }

    /// The pointer is over a line.
    public func point(_ index: Int) {
        guard entries.indices.contains(index) else { return }
        at = index
    }

    /// Goes where the current line leads.
    public func choose() {
        guard let current else { return }
        open(entries[current])
    }

    /// Goes where a line leads, and puts the switcher away.
    public func open(_ entry: SwitcherEntry) {
        close()
        switch entry.kind {
        case .session(let id): go(id)
        case .new(let agent, let cwd): start(agent, cwd)
        }
    }
}
