import ChamberClient
import ChamberVM
import ChamberWire
import Foundation
import Testing

@Suite struct ImportScenarios {
    @MainActor @Test func importsAConversationRecordedByTheCLI() async throws {
        try await withServer { server in
            let folder = try server.folder("Архив")
            let projects = server.scratch.appending(path: "claude/projects/test")
            try FileManager.default.createDirectory(at: projects, withIntermediateDirectories: true)
            let prompt = "Разобрать историю"
            let record: [String: Any] = [
                "type": "user", "uuid": "turn1", "cwd": folder, "message": ["content": prompt],
            ]
            try JSONSerialization.data(withJSONObject: record).write(to: projects.appending(path: "external.jsonl"))

            let client = APIClient(address: server.address)
            let panel = ImportHistoryModel(source: client)
            await panel.load()
            panel.filter = "РАЗОБРАТЬ"
            let available = panel.matches
            let candidate = try #require(available.first { $0.agent == .claude && $0.nativeId == "external" })
            #expect(candidate.title == prompt)
            let session = try #require(await panel.open(candidate))
            #expect(session.status == .detached)
            #expect(session.cwd == folder)
            #expect(panel.matches.isEmpty)
            let history = try await client.history(of: session.id)
            #expect(history.events?.contains { $0.item?.text == prompt } == true)
            #expect(try await client.importSession(candidate).id == session.id)
            #expect(try await !client.externalSessions().contains(candidate))
        }
    }
}
