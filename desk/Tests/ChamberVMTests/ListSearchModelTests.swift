import ChamberCore
import ChamberWire
import Foundation
import Testing

@testable import ChamberVM

// The sidebar's search field: the list narrows as the owner types, and the
// server is asked for messages once they pause.

/// Answers searches as the test scripts them, and can hold an answer back.
@MainActor
final class ScriptedSearch: MessageSearch {
    private(set) var asked: [String] = []
    var answers: [String: [SearchHit]] = [:]
    var failure: String?
    var holding = false
    private var held: [CheckedContinuation<Void, Never>] = []

    func search(_ query: String) async throws -> [SearchHit] {
        asked.append(query)
        let answer = answers[query] ?? []
        let failure = failure
        if holding { await withCheckedContinuation { held.append($0) } }
        if let failure { throw FakeServer.Failure(text: failure) }
        return answer
    }

    /// Lets the answers held back go, the oldest first.
    func release() {
        for waiter in held { waiter.resume() }
        held = []
    }
}

private func s(_ id: String, _ title: String, cwd: String = "/p/alpha", archived: Bool = false) -> SessionSnapshot {
    SessionSnapshot(
        id: id, agent: .claude, cwd: cwd, status: .idle, title: title,
        archivedAt: archived ? Date(timeIntervalSince1970: 1_700_000_000) : nil)
}

private func hit(_ session: String, matches: Int = 1) -> SearchHit {
    SearchHit(sessionId: session, itemId: "i", snippet: "a [[heron]] lands", matches: matches)
}

private let shelf = [s("plan", "The plan"), s("wire", "Wire constants", cwd: "/p/beta"), s("fix", "Fix the gate")]
private let now = Date(timeIntervalSince1970: 1_700_000_500)

@MainActor
private func online(_ sessions: [SessionSnapshot] = shelf) async throws -> Bench {
    let bench = Bench()
    bench.server.listed = sessions
    try await eventually { bench.events.connections == 1 }
    bench.events.hello()
    try await eventually("the list") { bench.model.isLoaded }
    return bench
}

@MainActor
private func listed(_ bench: Bench) -> [SessionID] {
    bench.model.rows(now: now).compactMap { row in
        if case .session(let line) = row { line.id } else { nil }
    }
}

@MainActor
private func found(_ bench: Bench) -> [SessionID] {
    bench.model.rows(now: now).compactMap { row in
        if case .messageHit(let line) = row { line.id } else { nil }
    }
}

@MainActor @Suite struct SearchingTheList {
    @Test func theListNarrowsAsTheOwnerTypes() async throws {
        let bench = try await online()
        defer { bench.stop() }
        #expect(!bench.model.isSearching)
        bench.model.query = "pl"
        #expect(bench.model.isSearching)
        #expect(listed(bench) == ["plan"])
        #expect(bench.model.sidebar.projects.map(\.name) == ["alpha"])
        // The server is not asked at every letter.
        #expect(bench.search.asked.isEmpty)
        try await eventually("the pause") { bench.sleep.asked == [SidebarModel.searchPause] }
        #expect(SidebarModel.searchPause == .milliseconds(250))
        #expect(bench.model.messageSearch == .idle)
    }

    @Test func theServerIsAskedOnceTheOwnerPauses() async throws {
        let bench = try await online()
        defer { bench.stop() }
        bench.search.answers["heron"] = [hit("wire", matches: 2)]
        bench.search.holding = true
        bench.model.query = " heron "
        try await eventually { bench.sleep.asked.count == 1 }
        bench.sleep.wake()
        try await eventually("asked") { bench.search.asked == ["heron"] }
        #expect(bench.model.messageSearch == .searching)
        #expect(bench.model.rows(now: now) == [.note(.searching)])
        bench.search.release()
        try await eventually("the hits") { bench.model.hits == [hit("wire", matches: 2)] }
        #expect(bench.model.messageSearch == .idle)
        #expect(found(bench) == ["wire"])
        #expect(bench.model.rows(now: now).first == .messagesHeading)
    }

    @Test func onlyWhatWasTypedLastIsAsked() async throws {
        let bench = try await online()
        defer { bench.stop() }
        bench.model.query = "he"
        bench.model.query = "her"
        bench.model.query = "heron"
        try await eventually { bench.sleep.asked.count == 3 }
        bench.sleep.wake()
        try await eventually("asked") { bench.search.asked == ["heron"] }
        try await eventually("answered") { bench.model.messageSearch == .idle }
        #expect(bench.search.asked == ["heron"])
    }

    @Test func anAnswerToWhatWasTypedBeforeIsDropped() async throws {
        let bench = try await online()
        defer { bench.stop() }
        bench.search.answers = ["her": [hit("fix")], "heron": [hit("wire")]]
        bench.search.holding = true
        bench.model.query = "her"
        try await eventually { bench.sleep.asked.count == 1 }
        bench.sleep.wake()
        try await eventually { bench.search.asked == ["her"] }
        bench.model.query = "heron"
        try await eventually { bench.sleep.asked.count == 2 }
        bench.sleep.wake()
        try await eventually { bench.search.asked == ["her", "heron"] }
        bench.search.release()
        try await eventually("the answer") { bench.model.messageSearch == .idle }
        #expect(bench.model.hits == [hit("wire")])
    }

    @Test func whatWasFoundStaysWhileTheNextIsLookedFor() async throws {
        let bench = try await online()
        defer { bench.stop() }
        bench.search.answers = ["heron": [hit("wire")]]
        bench.model.query = "heron"
        try await eventually { bench.sleep.asked.count == 1 }
        bench.sleep.wake()
        try await eventually { bench.model.hits == [hit("wire")] }
        bench.search.holding = true
        bench.model.query = "herons"
        #expect(bench.model.hits == [hit("wire")])
        try await eventually { bench.sleep.asked.count == 2 }
        bench.sleep.wake()
        try await eventually { bench.model.messageSearch == .searching }
        #expect(found(bench) == ["wire"])
        bench.search.release()
        try await eventually { bench.model.messageSearch == .idle }
        #expect(bench.model.hits.isEmpty)
    }

    @Test func oneLetterIsNotAskedOfTheServer() async throws {
        let bench = try await online()
        defer { bench.stop() }
        bench.search.answers = ["fi": [hit("wire")]]
        bench.model.query = "fi"
        try await eventually { bench.sleep.asked.count == 1 }
        bench.sleep.wake()
        try await eventually { bench.model.hits == [hit("wire")] }
        bench.model.query = "f"
        #expect(bench.model.hits.isEmpty)
        #expect(bench.model.messageSearch == .idle)
        #expect(listed(bench) == ["fix"])
        #expect(bench.sleep.asked.count == 1)
        #expect(bench.search.asked == ["fi"])
    }

    @Test func clearingTheFieldBringsTheListBack() async throws {
        let bench = try await online()
        defer { bench.stop() }
        bench.search.answers = ["heron": [hit("wire")]]
        bench.search.holding = true
        bench.model.query = "heron"
        try await eventually { bench.sleep.asked.count == 1 }
        bench.sleep.wake()
        try await eventually { bench.model.messageSearch == .searching }
        bench.model.query = ""
        #expect(!bench.model.isSearching)
        #expect(bench.model.messageSearch == .idle)
        #expect(Set(listed(bench)) == ["plan", "wire", "fix"])
        // The answer nobody waits for changes nothing.
        bench.search.release()
        for _ in 0..<200 { await Task.yield() }
        #expect(bench.model.hits.isEmpty)
        #expect(found(bench).isEmpty)
    }

    @Test func aSearchThatFailedSaysWhyAndIsTriedAgainAtOnce() async throws {
        let bench = try await online()
        defer { bench.stop() }
        bench.search.answers = ["heron": [hit("wire")]]
        bench.search.failure = "no route to host"
        bench.model.query = "heron"
        try await eventually { bench.sleep.asked.count == 1 }
        bench.sleep.wake()
        try await eventually("the failure") { bench.model.messageSearch == .failed("no route to host") }
        #expect(bench.model.hits.isEmpty)
        #expect(bench.model.rows(now: now) == [.note(.failed("no route to host"))])

        bench.search.failure = nil
        bench.model.retrySearch()
        try await eventually("the hits") { bench.model.hits == [hit("wire")] }
        #expect(bench.model.messageSearch == .idle)
        #expect(bench.sleep.asked.count == 1)
        #expect(bench.search.asked == ["heron", "heron"])
    }

    @Test func whatHappensOnTheServerKeepsToWhatIsLookedFor() async throws {
        let bench = try await online()
        defer { bench.stop() }
        bench.model.query = "plan"
        bench.events.send(.event(Event(seq: 1, sessionId: "new", type: .sessionState, session: s("new", "Plan B"))))
        bench.events.send(.event(Event(seq: 2, sessionId: "odd", type: .sessionState, session: s("odd", "Other"))))
        try await eventually("both heard") { bench.model.listed.count == 5 }
        #expect(Set(listed(bench)) == ["plan", "new"])
    }

    @Test func whatIsPutAwayShowsItsMatchesUnfoldedAndFoldsStayAsTheyWere() async throws {
        let bench = try await online(shelf + [s("old", "Old plan", archived: true), s("lost", "Lost", archived: true)])
        defer { bench.stop() }
        bench.model.fold("/p/alpha")
        #expect(listed(bench) == ["wire"])
        bench.model.query = "plan"
        #expect(listed(bench) == ["plan", "old"])
        #expect(bench.model.archived.map(\.session.id) == ["old"])
        // A project cannot be folded while everything found is shown.
        bench.model.fold("/p/alpha")
        bench.model.foldArchived()
        #expect(listed(bench) == ["plan", "old"])
        bench.model.query = ""
        #expect(listed(bench) == ["wire"])
        #expect(!bench.model.archivedOpen)
    }
}
