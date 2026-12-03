import ChamberWire
import Foundation
import Testing

@testable import ChamberCore

// Going through the list by the keyboard: the web's nextIndex and
// nextWaiting.

private func s(_ id: String, parentId: String? = nil, archived: Bool = false) -> SessionSnapshot {
    SessionSnapshot(
        id: id, agent: .claude, cwd: "/p/alpha", parentId: parentId, status: .idle, title: id,
        archivedAt: archived ? Date(timeIntervalSince1970: 1_700_000_000) : nil)
}

@Suite struct SteppingThroughTheList {
    private let list: [SessionID] = ["a", "b", "c"]

    @Test func aStepGoesToTheNeighbourAndStopsAtTheEnds() {
        #expect(SessionList.step(from: "a", in: list, by: 1) == "b")
        #expect(SessionList.step(from: "b", in: list, by: -1) == "a")
        #expect(SessionList.step(from: "c", in: list, by: 1) == "c")
        #expect(SessionList.step(from: "a", in: list, by: -1) == "a")
    }

    @Test func withNothingOpenItStartsAtTheEndItComesFrom() {
        #expect(SessionList.step(from: nil, in: list, by: 1) == "a")
        #expect(SessionList.step(from: nil, in: list, by: -1) == "c")
        // An open session the list does not show is no place in it.
        #expect(SessionList.step(from: "hidden", in: list, by: 1) == "a")
        #expect(SessionList.step(from: "hidden", in: list, by: -1) == "c")
    }

    @Test func anEmptyListLeadsNowhere() {
        #expect(SessionList.step(from: "a", in: [], by: 1) == nil)
        #expect(SessionList.step(from: nil, in: [], by: -1) == nil)
    }

    @Test func theSessionsOfTheListAreItsRowsAndItsHitsTopToBottom() {
        let sessions = [s("top"), s("kid", parentId: "top"), s("other"), s("old", archived: true)]
        let now = Date(timeIntervalSince1970: 1_700_000_500)
        let folded = SidebarRows.rows(
            of: Sidebar(groups: SessionList.groups(sessions)), now: now, archived: SessionList.archived(sessions))
        #expect(SidebarRows.sessions(in: folded) == ["top", "kid", "other"])
        let open = SidebarRows.rows(
            of: Sidebar(groups: SessionList.groups(sessions)), now: now, archived: SessionList.archived(sessions),
            archivedOpen: true)
        #expect(SidebarRows.sessions(in: open) == ["top", "kid", "other", "old"])
        let found = SidebarRows.rows(
            of: Sidebar(groups: SessionList.groups(sessions, query: "kid")), now: now,
            search: ListSearch(
                query: "kid", hits: [SearchHit(sessionId: "other", itemId: "i", snippet: "[[kid]]", matches: 1)]),
            listed: sessions)
        #expect(SidebarRows.sessions(in: found) == ["top", "kid", "other"])
    }
}

@Suite struct TheNextSessionThatWaits {
    @Test func itIsTheOneAfterTheOpenSessionRoundTheList() {
        #expect(SessionList.nextWaiting(after: "a", among: ["a", "b", "c"]) == "b")
        #expect(SessionList.nextWaiting(after: "c", among: ["a", "b", "c"]) == "a")
        #expect(SessionList.nextWaiting(after: "a", among: ["a"]) == "a")
    }

    @Test func fromElsewhereItIsTheFirst() {
        #expect(SessionList.nextWaiting(after: "x", among: ["a", "b"]) == "a")
        #expect(SessionList.nextWaiting(after: nil, among: ["a", "b"]) == "a")
    }

    @Test func nothingWaitingLeadsNowhere() {
        #expect(SessionList.nextWaiting(after: "a", among: []) == nil)
    }
}
