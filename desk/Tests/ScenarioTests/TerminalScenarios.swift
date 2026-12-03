import ChamberClient
import Foundation
import Testing

@Suite struct TerminalScenarios {
    @Test func openRenameAndCloseAShellInAServerFolder() async throws {
        try await withServer { server in
            let api = APIClient(address: server.address)
            let before = try await api.terminals()
            #expect(before.shells.isEmpty)
            #expect(before.protocolVersion == 1)
            #expect(before.run?.isEmpty == false)

            let folder = try server.folder("terminal")
            let shell = try await api.openTerminal(in: folder, cols: 90, rows: 30)
            #expect(shell.cwd == folder)
            #expect(shell.status == .running)
            let changed = try await api.renameTerminal(shell.id, to: "Сборка")
            #expect(changed.title == "Сборка")
            let opened = try await api.terminals()
            #expect(opened.run == before.run)
            #expect(opened.shells == [changed])
            try await api.closeTerminal(shell.id)
            let closed = try await api.terminals()
            #expect(closed.shells.isEmpty)
        }
    }

    @Test func shellReplaysScrollbackAndReceivesInputAndWindowSize() async throws {
        try await withServer { server in
            let api = APIClient(address: server.address)
            let shell = try await api.openTerminal(in: try server.folder("pty"), cols: 80, rows: 24)
            let first = TerminalSocket(address: server.address).connectV1(to: shell.id)
            defer { first.close() }
            while try await first.receive() != .ready {}
            try await first.resize(cols: 97, rows: 31)
            try await first.write(Data("stty size\n".utf8))
            var seen = Data()
            while !String(decoding: seen, as: UTF8.self).contains("31 97") {
                if case .output(let bytes) = try await first.receive() { seen.append(bytes) }
            }
            first.close()

            let next = TerminalSocket(address: server.address).connectV1(to: shell.id)
            defer { next.close() }
            var replay = Data()
            loop: while true {
                switch try await next.receive() {
                case .output(let bytes): replay.append(bytes)
                case .ready: break loop
                default: break
                }
            }
            #expect(String(decoding: replay, as: UTF8.self).contains("31 97"))
            try await next.write(Data("exit 7\n".utf8))
            while true {
                if case .exit(let code) = try await next.receive() {
                    #expect(code == 7)
                    break
                }
            }
        }
    }

    @Test func secondClientTakesControlOfAResumableTerminal() async throws {
        try await withServer(terminalV2: true) { server in
            let api = APIClient(address: server.address)
            let list = try await api.terminals()
            #expect(list.protocolVersion == 2)
            let shell = try await api.openTerminal(in: try server.folder("resume"), cols: 80, rows: 24)
            let socket = TerminalSocket(address: server.address)
            let first = socket.connectV2(to: shell.id, client: UUID())
            defer { first.close() }
            let firstHello = try await first.receive()
            guard case .control(let hello) = firstHello else {
                Issue.record("expected a hello before output")
                return
            }
            #expect(hello.type == "hello")
            #expect(hello.owner == true)
            #expect(hello.run == list.run)
            let second = socket.connectV2(to: shell.id, client: UUID())
            defer { second.close() }
            guard case .control(let watching) = try await second.receive() else {
                Issue.record("expected a second hello")
                return
            }
            #expect(watching.owner == false)
            try await second.takeControl()
            var acknowledged: UInt64 = 0
            while true {
                switch try await second.receive() {
                case .output(_, _, let bytes):
                    acknowledged += UInt64(bytes.count)
                    try await second.acknowledge(acknowledged)
                case .control(let message) where message.type == "control" && message.owner == true:
                    let epoch = try #require(message.epoch)
                    #expect(epoch > (hello.epoch ?? 0))
                    let offset = try #require(message.written)
                    try await second.write(Data("exit 13\n".utf8), epoch: epoch, offset: offset)
                case .control(let message) where message.type == "exit":
                    #expect(message.code == 13)
                    return
                default: break
                }
            }
        }
    }
}
