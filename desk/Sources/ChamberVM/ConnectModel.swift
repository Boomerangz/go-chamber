import ChamberCore
import Foundation
import Observation

/// Remembers where the client connects, between launches.
public protocol ConnectionKeeper: Sendable {
    @MainActor func savedURL() -> String?
    @MainActor func saveURL(_ url: String)
    /// The token kept for a server (the Keychain, in the app).
    @MainActor func token(for url: URL) -> String?
    @MainActor func saveToken(_ token: String, for url: URL) throws
    /// The token file of a go-chamber on this machine, when there is one.
    @MainActor func localToken() -> String?
}

/// What asking an address "are you a go-chamber?" came to.
public enum ProbeResult: Equatable, Sendable {
    case ok(protocolVersion: Int)
    case unauthorized
    case unreachable(String)
    /// Something answered, but not as a go-chamber does.
    case notChamber(String)
}

public protocol ServerProbe: Sendable {
    func probe(_ address: ServerAddress) async -> ProbeResult
}

/// The step before any window content: which server, with what token.
@MainActor @Observable
public final class ConnectModel {
    public enum State: Equatable, Sendable {
        case editing
        case checking
        case failed(String)
        case connected(ServerAddress)
    }

    /// Where a go-chamber started without flags listens.
    public static let localServer = "http://127.0.0.1:7777"

    public private(set) var state: State = .editing
    /// Something worth knowing that did not stop the connection.
    public private(set) var notice: String?
    public var urlText: String
    public var tokenText = ""

    private let keeper: any ConnectionKeeper
    private let probe: any ServerProbe

    public init(keeper: any ConnectionKeeper, probe: any ServerProbe, localServer: String = ConnectModel.localServer) {
        self.keeper = keeper
        self.probe = probe
        urlText = localServer
    }

    /// At launch: goes back to the server used last, or to the one on this
    /// machine when its token file is there; otherwise shows the form.
    public func start() async {
        if let saved = keeper.savedURL() {
            urlText = saved
            await connect(returning: true)
        } else if keeper.localToken() != nil {
            await connect()
        }
    }

    /// Checks the typed address and token and, when the server takes them,
    /// remembers both.
    public func connect() async {
        await connect(returning: false)
    }

    public func disconnect() {
        tokenText = ""
        notice = nil
        state = .editing
    }

    private func connect(returning: Bool) async {
        notice = nil
        guard let typed = ServerAddress.typed(urlText) else {
            state = .failed("That is not a server address.")
            return
        }
        urlText = typed.url.absoluteString
        let entered = tokenText.trimmingCharacters(in: .whitespacesAndNewlines)
        var address = ServerAddress(baseURL: typed.url, token: typed.token ?? entered)
        // A token the owner gave is theirs to keep; one read from the
        // server's own folder stays there.
        let given = !address.token.isEmpty
        if !given {
            let kept = keeper.token(for: typed.url) ?? (address.isOnThisMachine ? keeper.localToken() : nil)
            guard let kept else {
                state = .failed("Enter the server's token.")
                return
            }
            address.token = kept
        }
        state = .checking
        switch await probe.probe(address) {
        case .ok:
            remember(address, token: given)
            state = .connected(address)
        case .unauthorized:
            state = .failed("The server refuses this token.")
        case .unreachable(let why):
            // A server known from before may only be restarting: its window
            // opens and keeps trying.
            state = returning ? .connected(address) : .failed("The server does not answer: \(why)")
        case .notChamber(let why):
            state = .failed("That address is not a go-chamber server: \(why)")
        }
    }

    private func remember(_ address: ServerAddress, token: Bool) {
        keeper.saveURL(address.baseURL.absoluteString)
        guard token else { return }
        do {
            try keeper.saveToken(address.token, for: address.baseURL)
        } catch {
            notice = "The token was not saved: \(error)"
        }
    }
}
