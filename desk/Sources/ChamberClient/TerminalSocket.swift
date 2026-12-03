import ChamberCore
import ChamberWire
import Foundation

public struct TerminalSocket: Sendable {
    public let address: ServerAddress
    private let session: URLSession

    public init(address: ServerAddress, session: URLSession = URLSession(configuration: .ephemeral)) {
        self.address = address
        self.session = session
    }

    public func connectV1(to id: TerminalID) -> TerminalV1Connection {
        TerminalV1Connection(task: connect(to: id))
    }

    public func connectV2(to id: TerminalID, client: UUID) -> TerminalV2Connection {
        TerminalV2Connection(
            task: connect(
                to: id,
                query: [
                    URLQueryItem(name: "v", value: "2"), URLQueryItem(name: "client", value: client.uuidString),
                ]))
    }

    private func connect(to id: TerminalID, query: [URLQueryItem] = []) -> URLSessionWebSocketTask {
        let url = address.baseURL.appending(path: "api/terminals").appending(component: id).appending(path: "pty")
        var parts = URLComponents(url: url, resolvingAgainstBaseURL: false)
        parts?.scheme = url.scheme == "https" ? "wss" : "ws"
        if !query.isEmpty { parts?.queryItems = query }
        var request = URLRequest(url: parts?.url ?? url)
        request.setValue("Bearer \(address.token)", forHTTPHeaderField: "Authorization")
        let task = session.webSocketTask(with: request)
        task.maximumMessageSize = 16 << 20
        task.resume()
        return task
    }
}

public struct TerminalV1Connection: Sendable {
    public enum Frame: Sendable, Equatable {
        case output(Data)
        case resync
        case ready
        case exit(Int)
    }

    fileprivate let task: URLSessionWebSocketTask

    /// One frame at a time, so a slow renderer bounds how much output is in flight.
    public func receive() async throws -> Frame {
        while true {
            switch try await task.receive() {
            case .data(let bytes): return .output(bytes)
            case .string(let text):
                let data = Data(text.utf8)
                switch try WireCoding.decoder.decode(TerminalControl.self, from: data).type {
                case "resync": return .resync
                case "ready": return .ready
                case "exit": return .exit(try WireCoding.decoder.decode(TerminalExit.self, from: data).code)
                default: continue
                }
            @unknown default: continue
            }
        }
    }

    public func write(_ bytes: Data) async throws {
        try await task.send(.data(bytes))
    }

    public func resize(cols: UInt16, rows: UInt16) async throws {
        let data = try WireCoding.encoder.encode(TerminalControl(type: "resize", cols: cols, rows: rows))
        try await task.send(.string(String(decoding: data, as: UTF8.self)))
    }

    public func close() {
        task.cancel(with: .goingAway, reason: nil)
    }
}
