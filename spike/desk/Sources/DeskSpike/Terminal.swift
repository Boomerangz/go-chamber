import AppKit
import ChamberWire
import Foundation
import SwiftTerm

/// SwiftTerm fed with raw PTY bytes from go-chamber's v1 terminal socket:
/// binary frames carry output and input, text frames carry resize, ready,
/// resync and exit.
@MainActor final class PTYBridge: NSObject, TerminalViewDelegate {
    let view: TerminalView
    let task: URLSessionWebSocketTask
    let session = URLSession(configuration: .ephemeral)
    /// Bytes parsed by SwiftTerm: `feed` parses before it returns, so this
    /// is what a v2 client could acknowledge right after each frame.
    private(set) var parsedBytes = 0
    private(set) var ready = false
    var onReady: (() -> Void)?
    var log: (String) -> Void = { _ in }

    init(url: URL, token: String, font: NSFont) {
        view = TerminalView(frame: NSRect(x: 0, y: 0, width: 800, height: 300), font: font)
        var request = URLRequest(url: url)
        request.setValue("Bearer \(token)", forHTTPHeaderField: "Authorization")
        task = session.webSocketTask(with: request)
        task.maximumMessageSize = 16 << 20
        super.init()
        view.terminalDelegate = self
    }

    func start() {
        task.resume()
        receive()
    }

    private func receive() {
        task.receive { [weak self] result in
            Task { @MainActor in
                guard let self else { return }
                switch result {
                case .success(.data(let data)):
                    self.view.feed(byteArray: [UInt8](data)[...])
                    self.parsedBytes += data.count
                case .success(.string(let text)):
                    self.control(text)
                case .failure(let error):
                    self.log("terminal socket ended: \(error.localizedDescription) code=\(self.task.closeCode.rawValue)")
                    return
                default: break
                }
                self.receive()
            }
        }
    }

    private func control(_ text: String) {
        struct Ctl: Decodable { var type: String; var code: Int? }
        guard let ctl = try? JSONDecoder().decode(Ctl.self, from: Data(text.utf8)) else { return }
        switch ctl.type {
        case "ready":
            if !ready {
                ready = true
                sendResize(cols: view.terminalDimensions.cols, rows: view.terminalDimensions.rows)
                onReady?()
            }
        case "resync": view.resetToInitialState()
        case "exit": log("shell exited with \(ctl.code ?? -1)")
        default: break
        }
    }

    func type(_ s: String) { task.send(.data(Data(s.utf8))) { _ in } }

    func sendResize(cols: Int, rows: Int) {
        task.send(.string(#"{"type":"resize","cols":\#(cols),"rows":\#(rows)}"#)) { _ in }
    }

    // MARK: TerminalViewDelegate

    nonisolated func sizeChanged(source: TerminalView, newCols: Int, newRows: Int) {
        Task { @MainActor in self.sendResize(cols: newCols, rows: newRows) }
    }

    nonisolated func setTerminalTitle(source: TerminalView, title: String) {}
    nonisolated func hostCurrentDirectoryUpdate(source: TerminalView, directory: String?) {}

    nonisolated func send(source: TerminalView, data: ArraySlice<UInt8>) {
        let bytes = Data(data)
        Task { @MainActor in self.task.send(.data(bytes)) { _ in } }
    }

    nonisolated func scrolled(source: TerminalView, position: Double) {}
    nonisolated func requestOpenLink(source: TerminalView, request: TerminalLinkRequest) {}
    nonisolated func clipboardCopy(source: TerminalView, content: Data) {
        Task { @MainActor in
            NSPasteboard.general.clearContents()
            NSPasteboard.general.setData(content, forType: .string)
        }
    }
    nonisolated func rangeChanged(source: TerminalView, startY: Int, endY: Int) {}
}

/// Opens a shell on the server and returns its PTY socket URL.
func openTerminal(base: URL, token: String, cols: Int, rows: Int) async throws -> URL {
    var request = URLRequest(url: base.appendingPathComponent("api/terminals"))
    request.httpMethod = "POST"
    request.setValue("Bearer \(token)", forHTTPHeaderField: "Authorization")
    request.setValue("application/json", forHTTPHeaderField: "Content-Type")
    request.httpBody = try JSONEncoder().encode(
        OpenTerminal(cwd: NSHomeDirectory(), sessionId: "", cols: UInt16(cols), rows: UInt16(rows)))
    let (data, _) = try await URLSession.shared.data(for: request)
    let terminal = try WireCoding.decoder.decode(ChamberWire.Terminal.self, from: data)
    var c = URLComponents(url: base, resolvingAgainstBaseURL: false)!
    c.scheme = base.scheme == "https" ? "wss" : "ws"
    c.path = "/api/terminals/\(terminal.id)/pty"
    return c.url!
}
