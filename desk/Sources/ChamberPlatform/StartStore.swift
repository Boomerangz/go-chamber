import ChamberVM
import ChamberWire
import Foundation

/// The agent and the folder the last session started with, kept in the
/// settings per server: the form offers them again after the app was quit.
@MainActor
public final class StartStore: StartKeeper {
    private let defaults: UserDefaults
    private let server: String

    public init(defaults: UserDefaults = .standard, server: URL) {
        self.defaults = defaults
        self.server = server.absoluteString
    }

    public var lastAgent: AgentKind? {
        get { mine["agent"].map { AgentKind(rawValue: $0) } }
        set { keep(newValue?.rawValue, as: "agent") }
    }

    public var lastFolder: String {
        get { mine["folder"] ?? "" }
        set { keep(newValue.isEmpty ? nil : newValue, as: "folder") }
    }

    private var all: [String: [String: String]] {
        defaults.dictionary(forKey: "start") as? [String: [String: String]] ?? [:]
    }

    private var mine: [String: String] { all[server] ?? [:] }

    private func keep(_ value: String?, as key: String) {
        var all = all
        var mine = mine
        mine[key] = value
        all[server] = mine.isEmpty ? nil : mine
        defaults.set(all, forKey: "start")
    }
}
