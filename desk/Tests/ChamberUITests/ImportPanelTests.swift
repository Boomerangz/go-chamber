import ChamberVM
import ChamberWire
import SwiftUI
import Testing

@testable import ChamberUI

private struct ImportList: ExternalHistorySource {
    func externalSessions() async throws -> [ExternalSession] {
        [
            ExternalSession(agent: .claude, nativeId: "a", cwd: "/work/Проверка", title: "История проекта"),
            ExternalSession(agent: .codex, nativeId: "b", cwd: "/work/other", title: "Review changes"),
        ]
    }
    func importSession(_ entry: ExternalSession) async throws -> SessionSnapshot {
        SessionSnapshot(id: "local", agent: entry.agent, cwd: entry.cwd, status: .detached)
    }
}

@MainActor @Suite(.enabled(if: Snapshot.canRender)) struct ImportPanelTests {
    @Test func conversationsShowTheirTitleAgentAndServerFolder() async throws {
        let model = ImportHistoryModel(source: ImportList())
        await model.load()
        let result = try Snapshot.verify(
            ImportHistoryPanel(model: model) { _ in }, named: "import-history", size: CGSize(width: 620, height: 380))
        #expect(result.matched, "\(result)")
    }
}
