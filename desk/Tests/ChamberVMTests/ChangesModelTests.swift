import ChamberCore
import ChamberWire
import Testing

@testable import ChamberVM

/// A server whose diffs wait for the test.
@MainActor
private final class ScriptedChanges: ChangesSource {
    var files = [FileChange(path: "a.txt", status: "modified", added: 1, removed: 0)]
    private(set) var asked: [String] = []
    private var diffs: [CheckedContinuation<String, any Error>] = []

    func changes(of session: SessionID) async throws -> Changes {
        Changes(repository: true, files: files, commits: 0)
    }

    func diff(of path: String, in session: SessionID) async throws -> String {
        asked.append(path)
        return try await withCheckedThrowingContinuation { diffs.append($0) }
    }

    func unmerged(of session: SessionID) async throws -> Unmerged? { nil }

    func removeFolder(of session: SessionID, force: Bool) async throws -> SessionSnapshot {
        throw RemovalRefusal.dirty
    }

    func answer(_ diff: String) { diffs.removeFirst().resume(returning: diff) }
}

@MainActor private func settled(_ condition: () -> Bool) async {
    for _ in 0..<200 where !condition() { await Task.yield() }
}

@MainActor @Test func aRefreshKeepsTheDiffBeingReadUntilTheNewOneArrives() async {
    let source = ScriptedChanges()
    let model = ChangesModel(session: "s1", source: source)
    let first = Task { await model.refresh() }
    await settled { source.asked.count == 1 }
    source.answer("@@ -1 +1 @@\n-old\n+new\n")
    await first.value
    #expect(model.rows.count == 3)

    // The turn ended: the same file is read again.
    let second = Task { await model.refresh() }
    await settled { source.asked.count == 2 }
    #expect(model.selected == "a.txt")
    #expect(model.rows.count == 3, "the diff on screen stays while its replacement loads")
    #expect(!model.raw.isEmpty)
    source.answer("@@ -1 +1,2 @@\n-old\n+new\n+more\n")
    await second.value
    #expect(model.rows.count == 4)
    #expect(model.raw.hasSuffix("+more\n"))
}

@MainActor @Test func anotherFileStartsFromAnEmptyDiff() async {
    let source = ScriptedChanges()
    source.files.append(FileChange(path: "b.txt", status: "added", added: 2, removed: 0))
    let model = ChangesModel(session: "s1", source: source)
    let first = Task { await model.refresh() }
    await settled { source.asked.count == 1 }
    source.answer("@@ -1 +1 @@\n-old\n+new\n")
    await first.value

    let other = Task { await model.select("b.txt") }
    await settled { source.asked.count == 2 }
    #expect(model.rows.isEmpty, "one file's lines are never shown under another's name")
    #expect(model.loadingDiff)
    source.answer("@@ -0,0 +1 @@\n+b\n")
    await other.value
    #expect(model.rows.count == 2)
}
