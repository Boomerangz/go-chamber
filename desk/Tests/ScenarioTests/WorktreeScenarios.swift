import ChamberClient
import ChamberVM
import ChamberWire
import Foundation
import Testing

@Suite struct WorktreeScenarios {
    private func git(_ args: [String], at folder: String) throws {
        let proc = Process()
        proc.executableURL = URL(filePath: "/usr/bin/git")
        proc.arguments =
            [
                "-c", "user.name=Scenario", "-c", "user.email=scenario@example.invalid",
                "-c", "commit.gpgsign=false", "-c", "core.hooksPath=/dev/null", "-C", folder,
            ] + args
        try proc.run()
        proc.waitUntilExit()
        try #require(proc.terminationStatus == 0)
    }

    @MainActor @Test func createInspectRemoveAndContinueAWorktree() async throws {
        try await withServer { server in
            let repo = try server.folder("репозиторий")
            try git(["init", "-b", "main"], at: repo)
            try git(["commit", "--allow-empty", "-m", "base"], at: repo)
            let api = APIClient(address: server.address)
            let session = try await api.createWorktree(agent: .claude, cwd: repo, branch: "feature")
            let tree = try #require(session.worktree)
            let connection = EventSocket(address: server.address).connect()
            defer { connection.close() }
            let events = FrameLog(connection)
            _ = try await events.first { frame -> Bool? in
                if case .serverVersion = frame { true } else { nil }
            }
            try await api.sendMessage("first turn", to: session.id)
            _ = try await events.first { frame -> Bool? in
                if case .event(let event) = frame, event.type == .turnEnded, event.sessionId == session.id {
                    true
                } else {
                    nil
                }
            }
            let name = "имя +.txt"
            try Data("первая строка\n".utf8).write(to: URL(filePath: tree.path).appending(component: name))
            let changes = try await api.changes(of: session.id)
            #expect(changes.files?.first?.path == name)
            let diff = try await api.diff(of: name, in: session.id)
            #expect(diff.contains("+первая строка"))
            let panel = ChangesModel(session: session.id, source: api)
            await panel.refresh()
            #expect(panel.files.map(\.path) == [name])
            await panel.select(name)
            #expect(panel.rows.last?.text == "первая строка")
            let refused = await panel.remove(force: false)
            #expect(refused == nil)
            #expect(panel.needsForce)
            try git(["add", "--", name], at: tree.path)
            try git(["commit", "-m", "change"], at: tree.path)
            let removed = try #require(await panel.remove(force: false))
            #expect(removed.worktree?.removed == true)
            let fork = try await api.fork(session.id, as: nil)
            let forkPanel = ChangesModel(session: fork.id, source: api)
            await forkPanel.refresh()
            let unmerged = forkPanel.unmerged
            #expect(unmerged?.ahead == 1)
            #expect(unmerged?.branch == tree.branch)
            let resumed = try await api.createWorktree(agent: .claude, cwd: repo, branch: "feature", continuing: true)
            #expect(resumed.worktree?.branch == tree.branch)
        }
    }
}
