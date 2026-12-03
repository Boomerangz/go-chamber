import ChamberCore
import ChamberVM
import ChamberWire
import Foundation

@MainActor public final class TerminalPaneConnection: TerminalPane {
    private let socket: TerminalSocket
    private let terminal: TerminalID
    private let version: Int
    private let client = UUID()
    private var input = TerminalInput()
    private var dimensions: (UInt16, UInt16)?
    private var ready = false
    private var stopped = false
    private var render: (@MainActor (TerminalPaneEvent) -> Void)?
    private var detach: (() -> Void)?
    private var send: AsyncStream<Command>.Continuation?

    private enum Command: Sendable {
        case bytes(Data)
        case chunk(TerminalInput.Chunk)
        case resize(UInt16, UInt16, UInt64)
        case take
    }

    public init(address: ServerAddress, terminal: TerminalID, version: Int) {
        socket = TerminalSocket(address: address)
        self.terminal = terminal
        self.version = version
    }

    public func run(_ render: @escaping @MainActor (TerminalPaneEvent) -> Void) async {
        guard self.render == nil else { return }
        self.render = render
        defer { self.render = nil }
        var delay = 250
        while !Task.isCancelled && !stopped {
            do {
                if version == 2 { try await runV2(render) } else { try await runV1(render) }
                return
            } catch {
                if ready { delay = 250 }
                ready = false
                input.disconnected()
                guard !stopped, !Task.isCancelled else { return }
                render(.reconnecting(error.localizedDescription))
                try? await Task.sleep(for: .milliseconds(delay))
                delay = min(delay * 2, 10000)
            }
        }
    }

    public func write(_ bytes: Data) {
        guard ready, !stopped else { return }
        if version == 2 {
            guard input.owner, !input.uncertain else { return }
            guard input.append(bytes) else {
                render?(.problem("Terminal input buffer is full"))
                return
            }
            flush()
        } else {
            send?.yield(.bytes(bytes))
        }
    }

    public func resize(cols: UInt16, rows: UInt16) {
        dimensions = (cols, rows)
        sendSize()
    }

    public func takeControl() { send?.yield(.take) }

    public func stop() {
        stopped = true
        send?.finish()
        detach?()
    }

    private func sendSize() {
        guard ready, let (cols, rows) = dimensions, version != 2 || input.owner else { return }
        send?.yield(.resize(cols, rows, input.epoch))
    }

    private func flush() {
        if ready, let chunk = input.next() { send?.yield(.chunk(chunk)) }
    }

    private func runV1(_ render: @MainActor (TerminalPaneEvent) -> Void) async throws {
        let line = socket.connectV1(to: terminal)
        detach = { line.close() }
        let (commands, feed) = AsyncStream<Command>.makeStream()
        send = feed
        let writer = Task {
            do {
                for await command in commands {
                    switch command {
                    case .bytes(let bytes): try await line.write(bytes)
                    case .resize(let cols, let rows, _): try await line.resize(cols: cols, rows: rows)
                    default: break
                    }
                }
            } catch { line.close() }
        }
        defer {
            feed.finish()
            writer.cancel()
            line.close()
            send = nil
            detach = nil
        }
        render(.reset(cols: nil, rows: nil))
        try await withTaskCancellationHandler {
            while !Task.isCancelled {
                switch try await line.receive() {
                case .output(let bytes): render(.bytes(bytes))
                case .resync:
                    ready = false
                    render(.reset(cols: nil, rows: nil))
                case .ready:
                    ready = true
                    sendSize()
                    render(.ready(owner: true))
                case .exit(let code):
                    render(.exited(code))
                    return
                }
            }
        } onCancel: {
            line.close()
        }
    }

    private func runV2(_ render: @MainActor (TerminalPaneEvent) -> Void) async throws {
        let line = socket.connectV2(to: terminal, client: client)
        detach = { line.close() }
        let (commands, feed) = AsyncStream<Command>.makeStream()
        send = feed
        let writer = Task {
            do {
                for await command in commands {
                    switch command {
                    case .chunk(let part): try await line.write(part.bytes, epoch: part.epoch, offset: part.offset)
                    case .take: try await line.takeControl()
                    case .resize(let cols, let rows, let epoch):
                        try await line.resize(cols: cols, rows: rows, epoch: epoch)
                    default: break
                    }
                }
            } catch { line.close() }
        }
        defer {
            feed.finish()
            writer.cancel()
            line.close()
            send = nil
            detach = nil
        }
        var output = TerminalOutput()
        var delivered: UInt64 = 0
        try await withTaskCancellationHandler {
            while !Task.isCancelled {
                switch try await line.receive() {
                case .output(let kind, let position, let bytes):
                    let valid =
                        kind == .live
                        ? output.live(endingAt: position, count: bytes.count)
                        : output.snapshotChunk(at: position, count: bytes.count)
                    guard valid else { throw APIError.malformed("terminal output gap") }
                    render(.bytes(bytes))
                    delivered += UInt64(bytes.count)
                    try await line.acknowledge(delivered)
                case .control(let msg):
                    switch msg.type {
                    case "hello", "inputAck", "control":
                        guard let epoch = msg.epoch, let written = msg.written, let owner = msg.owner else {
                            throw APIError.malformed("missing terminal input state")
                        }
                        let oldOwner = input.owner
                        let uncertain = msg.uncertain == true || msg.problem != nil
                        if msg.type == "hello", let run = msg.run {
                            input.hello(run: run, epoch: epoch, written: written, owner: owner, uncertain: uncertain)
                        } else {
                            input.update(epoch: epoch, written: written, owner: owner, uncertain: uncertain)
                        }
                        if ready && oldOwner != input.owner {
                            sendSize()
                            render(.ready(owner: input.owner))
                        }
                        if uncertain {
                            render(.problem(msg.problem ?? "Input is uncertain. Take control to continue."))
                        }
                        flush()
                    case "snapshot":
                        ready = false
                        output.snapshot(position: msg.position ?? 0, bytes: msg.bytes ?? 0)
                        render(.reset(cols: msg.cols, rows: msg.rows))
                    case "ready":
                        guard output.ready(at: msg.position ?? 0) else {
                            throw APIError.malformed("incomplete terminal snapshot")
                        }
                        ready = true
                        sendSize()
                        render(.ready(owner: input.owner))
                        flush()
                    case "problem": render(.problem(msg.problem ?? "Terminal refused the request"))
                    case "exit":
                        render(.exited(msg.code ?? 0))
                        return
                    case "closed":
                        render(.problem("Terminal closed"))
                        return
                    default: break
                    }
                }
            }
        } onCancel: {
            line.close()
        }
    }
}
