import Foundation

/// The events socket on `URLSessionWebSocketTask`. Headers go on the
/// upgrade request; the close code comes from the delegate and the task.
public final class URLSessionSocket: Sendable {
    public let events: AsyncStream<SocketEvent>
    public let task: URLSessionWebSocketTask
    private let session: URLSession
    private let sink: AsyncStream<SocketEvent>.Continuation

    /// `extraHeaders` lets a test add an Origin to prove the server rejects
    /// a foreign one; by default only Authorization is set.
    public init(url: URL, token: String, extraHeaders: [String: String] = [:]) {
        let (stream, sink) = AsyncStream<SocketEvent>.makeStream()
        events = stream
        self.sink = sink
        var request = URLRequest(url: url)
        request.setValue("Bearer \(token)", forHTTPHeaderField: "Authorization")
        for (name, value) in extraHeaders { request.setValue(value, forHTTPHeaderField: name) }
        let delegate = Delegate(sink: sink)
        session = URLSession(configuration: .ephemeral, delegate: delegate, delegateQueue: nil)
        task = session.webSocketTask(with: request)
        task.maximumMessageSize = 16 << 20
    }

    /// Opens the connection without reading; frames queue up until `read()`.
    public func connect() { task.resume() }

    /// Reads frames until the socket ends.
    public func read() {
        let task = task
        let sink = sink
        Task {
            while true {
                do {
                    switch try await task.receive() {
                    case .string(let text): sink.yield(.frame(Frame.decode(Data(text.utf8))))
                    case .data(let data): sink.yield(.binary(data))
                    @unknown default: break
                    }
                } catch {
                    // The delegate reports a clean close; the task's own
                    // closeCode is the fallback when it does not.
                    let code = task.closeCode.rawValue
                    if code != URLSessionWebSocketTask.CloseCode.invalid.rawValue {
                        let reason = task.closeReason.map { String(decoding: $0, as: UTF8.self) } ?? ""
                        sink.yield(.closed(code: code, reason: reason))
                    } else {
                        sink.yield(.failed("\(error)"))
                    }
                    sink.finish()
                    return
                }
            }
        }
    }

    public func send(_ text: String) async throws { try await task.send(.string(text)) }

    public func close() {
        task.cancel(with: .normalClosure, reason: nil)
        session.invalidateAndCancel()
    }

    final class Delegate: NSObject, URLSessionWebSocketDelegate, Sendable {
        let sink: AsyncStream<SocketEvent>.Continuation
        init(sink: AsyncStream<SocketEvent>.Continuation) { self.sink = sink }

        func urlSession(
            _ session: URLSession, webSocketTask: URLSessionWebSocketTask, didOpenWithProtocol protocol: String?
        ) {
            sink.yield(.open)
        }

        func urlSession(
            _ session: URLSession, webSocketTask: URLSessionWebSocketTask,
            didCloseWith closeCode: URLSessionWebSocketTask.CloseCode, reason: Data?
        ) {
            sink.yield(.closed(code: closeCode.rawValue, reason: reason.map { String(decoding: $0, as: UTF8.self) } ?? ""))
        }

        func urlSession(_ session: URLSession, task: URLSessionTask, didCompleteWithError error: (any Error)?) {
            if let error { sink.yield(.failed("complete: \(error.localizedDescription)")) }
        }
    }
}
