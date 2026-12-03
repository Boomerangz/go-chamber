import ChamberClient
import ChamberVM
import Foundation
import Testing

@MainActor @Suite struct TerminalWorkspaceScenarios {
    @Test func workspaceFollowsTheSelectedShellAndItsSession() async throws {
        try await withServer { server in
            let api = APIClient(address: server.address)
            let model = TerminalWorkspaceModel(server: api)
            let folder = try server.folder("Пример")
            let session = try await api.createSession(agent: .claude, cwd: folder)
            await model.refresh()
            #expect(model.shells.isEmpty)
            await model.open(in: folder, session: session.id)
            let first = try #require(model.selected)
            #expect(first.sessionId == session.id)
            await model.open(in: folder)
            let second = try #require(model.selected)
            #expect(second.id != first.id)
            model.select(first.id)
            await model.rename(first.id, to: "Журнал")
            #expect(model.selected?.title == "Журнал")
            await model.close(first.id)
            #expect(model.selected?.id == second.id)
            try await api.closeTerminal(second.id)
            await model.refresh()
            #expect(model.selected == nil)
            #expect(model.shells.isEmpty)
        }
    }

    @Test(arguments: [false, true])
    func aPaneShowsTheShellAndCanTypeAfterReplay(v2: Bool) async throws {
        try await withServer(terminalV2: v2) { server in
            let api = APIClient(address: server.address)
            let shell = try await api.openTerminal(in: try server.folder("screen"), cols: 80, rows: 24)
            let pane = TerminalPaneConnection(address: server.address, terminal: shell.id, version: v2 ? 2 : 1)
            var output = Data()
            var sent = false
            var exitCode: Int?
            await pane.run { event in
                switch event {
                case .bytes(let bytes): output.append(bytes)
                case .ready(let owner) where owner && !sent:
                    sent = true
                    pane.resize(cols: 91, rows: 32)
                    pane.write(Data("stty size; exit 14\n".utf8))
                case .exited(let code): exitCode = code
                default: break
                }
            }
            #expect(sent)
            #expect(exitCode == 14)
            #expect(String(decoding: output, as: UTF8.self).contains("32 91"))
        }
    }

    @Test func aHistoryReaderCanSearchAndPageAnExitedShell() async throws {
        try await withServer(terminalV2: true) { server in
            let api = APIClient(address: server.address)
            let shell = try await api.openTerminal(in: try server.folder("history"), cols: 80, rows: 3)
            let pane = TerminalPaneConnection(address: server.address, terminal: shell.id, version: 2)
            var sent = false
            await pane.run { event in
                if case .ready(true) = event, !sent {
                    sent = true
                    pane.write(Data("i=0; while [ $i -lt 30 ]; do echo log+$i; i=$((i+1)); done; exit\n".utf8))
                }
            }
            let reader = TerminalHistoryModel(server: api, terminal: shell.id, pageSize: 3)
            await reader.search("log+")
            #expect(reader.lines.count == 3)
            #expect(reader.hasOlder)
            let tail = reader.lines
            await reader.older()
            #expect(reader.lines.count == 6)
            #expect(Array(reader.lines.suffix(3)) == tail)
            await reader.search("nothing-matches")
            #expect(reader.lines.isEmpty)
            #expect(!reader.hasOlder)
        }
    }
}
