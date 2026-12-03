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
}
