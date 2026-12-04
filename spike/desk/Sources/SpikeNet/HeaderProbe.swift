import Foundation
import Network

/// A plain TCP listener that records the first HTTP request it receives and
/// refuses it: shows exactly which headers a WebSocket client sends on the
/// upgrade request.
public final class HeaderProbe: Sendable {
    public let port: UInt16
    public let request: AsyncStream<String>
    private let listener: NWListener

    public init() async throws {
        let listener = try NWListener(using: .tcp, on: .any)
        let (stream, sink) = AsyncStream<String>.makeStream()
        request = stream
        self.listener = listener
        let queue = DispatchQueue(label: "spike.headerprobe")
        listener.newConnectionHandler = { conn in
            conn.start(queue: queue)
            @Sendable func read(_ acc: Data) {
                conn.receive(minimumIncompleteLength: 1, maximumLength: 65536) { data, _, done, _ in
                    let all = acc + (data ?? Data())
                    if let text = String(data: all, encoding: .utf8), text.contains("\r\n\r\n") || done {
                        sink.yield(text)
                        let reply = Data("HTTP/1.1 400 Bad Request\r\nContent-Length: 0\r\nConnection: close\r\n\r\n".utf8)
                        conn.send(content: reply, completion: .contentProcessed { _ in conn.cancel() })
                    } else {
                        read(all)
                    }
                }
            }
            read(Data())
        }
        let ready = AsyncStream<UInt16>.makeStream()
        listener.stateUpdateHandler = { state in
            if case .ready = state, let port = listener.port?.rawValue { ready.continuation.yield(port) }
        }
        listener.start(queue: queue)
        var it = ready.stream.makeAsyncIterator()
        port = await it.next() ?? 0
    }

    public func cancel() { listener.cancel() }
}
