import ChamberWire
import Foundation

/// One message of the event socket.
public enum SocketFrame: Sendable, Equatable {
    /// The first frame: which server this is and the protocol it speaks.
    case serverVersion(ServerVersionFrame)
    /// Which client the owner was at last.
    case presence(PresenceFrame)
    case event(Event)

    init(json: Data) throws {
        struct Kind: Decodable {
            var type: String
        }
        switch try WireCoding.decoder.decode(Kind.self, from: json).type {
        case Wire.frameServerVersion:
            self = .serverVersion(try WireCoding.decoder.decode(ServerVersionFrame.self, from: json))
        case Wire.framePresence:
            self = .presence(try WireCoding.decoder.decode(PresenceFrame.self, from: json))
        default:
            self = .event(try WireCoding.decoder.decode(Event.self, from: json))
        }
    }
}

/// Why a connection's stream of frames stopped.
public enum SocketEnd: Error, Equatable, Sendable {
    /// The token is wrong or missing.
    case unauthorized
    /// The client read too slowly and the server dropped events: reconnect
    /// and fetch what was missed over HTTP.
    case lagged
    case closed(code: Int, reason: String)
    /// The connection broke or never opened.
    case failed(String)

    init(closeCode: Int, reason: String) {
        self = closeCode == Wire.statusLagged ? .lagged : .closed(code: closeCode, reason: reason)
    }
}

/// The server's stream of events, GET /api/ws.
public struct EventSocket: Sendable {
    public let address: ServerAddress
    private let session: URLSession

    public init(address: ServerAddress, session: URLSession = URLSession(configuration: .ephemeral)) {
        self.address = address
        self.session = session
    }

    static func url(for address: ServerAddress) -> URL {
        let http = address.baseURL.appending(path: "api/ws")
        var parts = URLComponents(url: http, resolvingAgainstBaseURL: false)
        parts?.scheme = http.scheme == "https" ? "wss" : "ws"
        return parts?.url ?? http
    }

    /// Opens one connection. Its frames end by throwing a SocketEnd; a new
    /// connection is a new call.
    public func connect() -> EventConnection {
        // No Origin header (the server refuses a foreign one), and URLSession
        // answers the server's pings itself.
        var request = URLRequest(url: Self.url(for: address))
        request.setValue("Bearer \(address.token)", forHTTPHeaderField: "Authorization")
        return EventConnection(task: session.webSocketTask(with: request))
    }
}

/// One open event socket.
public final class EventConnection: Sendable {
    /// What the server sends, for a single reader. Frames that cannot be
    /// read are skipped: a newer server may send what this client does not
    /// know.
    public let frames: AsyncThrowingStream<SocketFrame, any Error>
    private let task: URLSessionWebSocketTask

    init(task: URLSessionWebSocketTask) {
        self.task = task
        frames = AsyncThrowingStream { continuation in
            let reading = Task {
                do {
                    while true {
                        let data: Data
                        switch try await task.receive() {
                        case .data(let binary): data = binary
                        case .string(let text): data = Data(text.utf8)
                        @unknown default: continue
                        }
                        if let frame = try? SocketFrame(json: data) { continuation.yield(frame) }
                    }
                } catch {
                    continuation.finish(throwing: Self.end(of: task, after: error))
                }
            }
            continuation.onTermination = { _ in
                reading.cancel()
                task.cancel(with: .goingAway, reason: nil)
            }
        }
        task.resume()
    }

    /// Tells the server what this client shows and whether the owner is at it.
    public func send(_ presence: PresenceFrame) async throws {
        let data = try WireCoding.encoder.encode(presence)
        try await task.send(.string(String(decoding: data, as: UTF8.self)))
    }

    public func close() {
        task.cancel(with: .goingAway, reason: nil)
    }

    private static func end(of task: URLSessionWebSocketTask, after error: any Error) -> SocketEnd {
        if (task.response as? HTTPURLResponse)?.statusCode == 401 { return .unauthorized }
        if task.closeCode != .invalid {
            let reason = task.closeReason.map { String(decoding: $0, as: UTF8.self) } ?? ""
            return SocketEnd(closeCode: task.closeCode.rawValue, reason: reason)
        }
        return .failed(error.localizedDescription)
    }
}
