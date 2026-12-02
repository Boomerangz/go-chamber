import ChamberVM
import ChamberWire
import Foundation

/// What was typed and not sent, kept in the settings per server: a draft
/// is there again after the app was quit.
@MainActor
public final class DraftStore: DraftKeeper {
    private let defaults: UserDefaults
    private let server: String

    public init(defaults: UserDefaults = .standard, server: URL) {
        self.defaults = defaults
        self.server = server.absoluteString
    }

    public func draft(of session: SessionID) -> String {
        all[server]?[session] ?? ""
    }

    public func keep(_ draft: String, of session: SessionID) {
        var all = all
        var mine = all[server] ?? [:]
        mine[session] = draft.isEmpty ? nil : draft
        all[server] = mine.isEmpty ? nil : mine
        defaults.set(all, forKey: "drafts")
    }

    private var all: [String: [String: String]] {
        defaults.dictionary(forKey: "drafts") as? [String: [String: String]] ?? [:]
    }
}
