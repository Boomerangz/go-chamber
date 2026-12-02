import Foundation

/// Where a go-chamber server is and the token that opens it. The server may
/// be on this machine or anywhere the URL reaches.
public struct ServerAddress: Sendable, Equatable {
    public var baseURL: URL
    public var token: String

    public init(baseURL: URL, token: String) {
        self.baseURL = baseURL
        self.token = token
    }

    /// The server runs here, so its data folder (and the token in it) can be
    /// read from disk.
    public var isOnThisMachine: Bool {
        ["127.0.0.1", "localhost", "::1"].contains(baseURL.host(percentEncoded: false)?.lowercased() ?? "")
    }

    /// Reads an address as a person types or pastes it: "mini.local:7777",
    /// a full URL, or the line the server prints at startup, which carries
    /// the token ("http://127.0.0.1:7777/?token=…").
    public static func typed(_ text: String) -> (url: URL, token: String?)? {
        let trimmed = text.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty, !trimmed.contains(" ") else { return nil }
        let spelled = trimmed.contains("://") ? trimmed : "http://" + trimmed
        guard var parts = URLComponents(string: spelled), let scheme = parts.scheme?.lowercased(),
            ["http", "https"].contains(scheme), let host = parts.host, !host.isEmpty
        else { return nil }
        let token = parts.queryItems?.first { $0.name == "token" }?.value
        parts.scheme = scheme
        parts.query = nil
        parts.fragment = nil
        while parts.path.hasSuffix("/") { parts.path.removeLast() }
        guard let url = parts.url else { return nil }
        return (url, token.flatMap { $0.isEmpty ? nil : $0 })
    }
}
