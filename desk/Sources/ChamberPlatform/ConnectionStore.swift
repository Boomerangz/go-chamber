import ChamberVM
import Foundation

/// Keeps secrets by account name.
public protocol SecretStore: Sendable {
    func secret(for account: String) -> String?
    func save(_ secret: String, for account: String) throws
}

/// Where the app remembers its server: the address in the settings, a typed
/// token in the Keychain. The token of a go-chamber on this machine is read
/// from that server's data folder each time and copied nowhere.
@MainActor
public final class ConnectionStore: ConnectionKeeper {
    private let defaults: UserDefaults
    private let secrets: any SecretStore
    private let dataFolder: URL

    /// The settings' own "dataFolder" names the data folder of a server
    /// started with -data; without it, the folder a go-chamber uses by default.
    public init(
        defaults: UserDefaults = .standard, secrets: any SecretStore = KeychainSecrets(), dataFolder: URL? = nil
    ) {
        self.defaults = defaults
        self.secrets = secrets
        self.dataFolder =
            dataFolder
            ?? defaults.string(forKey: "dataFolder").map { URL(filePath: $0) }
            ?? FileManager.default.homeDirectoryForCurrentUser.appending(path: ".go-chamber")
    }

    public func savedURL() -> String? {
        defaults.string(forKey: "serverURL")
    }

    public func saveURL(_ url: String) {
        defaults.set(url, forKey: "serverURL")
    }

    /// The session the window on that server showed last.
    public func lastSession(on server: URL) -> String? {
        (defaults.dictionary(forKey: "lastSessions") as? [String: String])?[server.absoluteString]
    }

    public func saveLastSession(_ id: String?, on server: URL) {
        var all = defaults.dictionary(forKey: "lastSessions") as? [String: String] ?? [:]
        all[server.absoluteString] = id
        defaults.set(all, forKey: "lastSessions")
    }

    public func token(for url: URL) -> String? {
        secrets.secret(for: url.absoluteString)
    }

    public func saveToken(_ token: String, for url: URL) throws {
        try secrets.save(token, for: url.absoluteString)
    }

    public func localToken() -> String? {
        guard let text = try? String(contentsOf: dataFolder.appending(path: "token"), encoding: .utf8) else {
            return nil
        }
        let token = text.trimmingCharacters(in: .whitespacesAndNewlines)
        return token.isEmpty ? nil : token
    }
}
