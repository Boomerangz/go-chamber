import Foundation
import Network

/// The events socket on Network.framework's `NWProtocolWebSocket`: the
/// fallback in case `URLSessionWebSocketTask` fails a check.
public final class NWSocket: Sendable {
    public let events: AsyncStream<SocketEvent>
    public let connection: NWConnection
    private let sink: AsyncStream<SocketEvent>.Continuation
    private let queue = DispatchQueue(label: "spike.nwsocket")

    public init(url: URL, token: String, extraHeaders: [(String, String)] = []) {
        let (stream, sink) = AsyncStream<SocketEvent>.makeStream()
        events = stream
        self.sink = sink
        let options = NWProtocolWebSocket.Options()
        options.autoReplyPing = true
        options.maximumMessageSize = 16 << 20
        options.setAdditionalHeaders([("Authorization", "Bearer \(token)")] + extraHeaders)
        let parameters = NWParameters(tls: url.scheme == "wss" ? .init() : nil)
        parameters.defaultProtocolStack.applicationProtocols.insert(options, at: 0)
        connection = NWConnection(to: .url(url), using: parameters)
    }

    public func connect() {
        let sink = sink
        connection.stateUpdateHandler = { state in
            switch state {
            case .ready: sink.yield(.open)
            case .failed(let error): sink.yield(.failed("\(error)")); sink.finish()
            case .waiting(let error): sink.yield(.failed("waiting: \(error)"))
            default: break
            }
        }
        connection.start(queue: queue)
    }

    public func read() { receive() }

    private func receive() {
        connection.receiveMessage { [self] data, context, _, error in
            let meta = context?.protocolMetadata(definition: NWProtocolWebSocket.definition) as? NWProtocolWebSocket.Metadata
            if let error, meta?.opcode != .close {
                sink.yield(.failed("\(error)"))
                sink.finish()
                return
            }
            switch meta?.opcode {
            case .text: sink.yield(.frame(Frame.decode(data ?? Data())))
            case .binary: sink.yield(.binary(data ?? Data()))
            case .close:
                let code: Int =
                    switch meta?.closeCode {
                    case .protocolCode(let c): Int(c.rawValue)
                    case .applicationCode(let c): Int(c)
                    case .privateCode(let c): Int(c)
                    default: -1
                    }
                sink.yield(.closed(code: code, reason: String(decoding: data ?? Data(), as: UTF8.self)))
                sink.finish()
                connection.cancel()
                return
            default: break
            }
            receive()
        }
    }

    public func send(_ text: String) {
        let meta = NWProtocolWebSocket.Metadata(opcode: .text)
        let context = NWConnection.ContentContext(identifier: "text", metadata: [meta])
        connection.send(content: Data(text.utf8), contentContext: context, isComplete: true, completion: .idempotent)
    }

    public func close() { connection.cancel() }
}
