import Foundation

/// One ordered v2 transport. The client identity belongs to the terminal
/// pane and survives reopening the transport to the same server.
public struct TerminalV2Connection: Sendable {
    let task: URLSessionWebSocketTask

    public struct Control: Codable, Sendable {
        public var type: String
        public var run: String?
        public var owner: Bool?
        public var epoch: UInt64?
        public var written: UInt64?
        public var uncertain: Bool?
        public var position: UInt64?
        public var bytes: UInt64?
        public var cols: UInt16?
        public var rows: UInt16?
        public var code: Int?
        public var problem: String?
        public var promptId: UInt64?
        public var commandId: UInt64?
        public var prompt: Bool?
    }

    public enum Output: UInt8, Sendable {
        case live = 1
        case snapshot = 2
    }

    public enum Frame: Sendable {
        case control(Control)
        case output(Output, position: UInt64, Data)
    }

    public func receive() async throws -> Frame {
        switch try await task.receive() {
        case .string(let text):
            return .control(try JSONDecoder().decode(Control.self, from: Data(text.utf8)))
        case .data(let data):
            guard (9...16384).contains(data.count), let tag = data.first, let kind = Output(rawValue: tag) else {
                throw APIError.malformed("invalid terminal output frame")
            }
            let position = data.dropFirst().prefix(8).reduce(UInt64.zero) { ($0 << 8) | UInt64($1) }
            return .output(kind, position: position, Data(data.dropFirst(9)))
        @unknown default:
            throw APIError.malformed("unknown terminal frame")
        }
    }

    public func acknowledge(_ bytes: UInt64) async throws {
        try await send(Control(type: "ack", bytes: bytes))
    }

    public func takeControl() async throws {
        try await send(Control(type: "take"))
    }

    public func resize(cols: UInt16, rows: UInt16, epoch: UInt64) async throws {
        try await send(Control(type: "resize", epoch: epoch, cols: cols, rows: rows))
    }

    public func write(_ bytes: Data, epoch: UInt64, offset: UInt64) async throws {
        guard bytes.count <= 16384 - 17 else { throw APIError.malformed("terminal input frame is too large") }
        var frame = Data([3])
        withUnsafeBytes(of: epoch.bigEndian) { frame.append(contentsOf: $0) }
        withUnsafeBytes(of: offset.bigEndian) { frame.append(contentsOf: $0) }
        frame.append(bytes)
        try await task.send(.data(frame))
    }

    private func send(_ control: Control) async throws {
        let data = try JSONEncoder().encode(control)
        try await task.send(.string(String(decoding: data, as: UTF8.self)))
    }

    public func close() {
        task.cancel(with: .goingAway, reason: nil)
    }
}
