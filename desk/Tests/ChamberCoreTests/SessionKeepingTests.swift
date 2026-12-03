import ChamberWire
import Foundation
import Testing

@testable import ChamberCore

// What a session's menu offers: the rules of the web's SessionMenu.tsx.

private func s(
    _ id: String = "a", status: SessionStatus = .idle, title: String? = nil, pinned: Bool? = nil,
    parentId: String? = nil, archived: Bool = false
) -> SessionSnapshot {
    SessionSnapshot(
        pinned: pinned, id: id, agent: .claude, cwd: "/p", parentId: parentId, status: status, title: title,
        archivedAt: archived ? Date(timeIntervalSince1970: 1_800_000_000) : nil)
}

@Suite struct WhatAMenuOffers {
    @Test func aSessionAtRestIsNamedPinnedPutAwayOrDeleted() {
        #expect(SessionList.offers(for: s()) == [.rename, .pin, .archive, .delete(blocked: false)])
    }

    @Test func aPinnedOneIsLetGo() {
        #expect(SessionList.offers(for: s(pinned: true)) == [.rename, .unpin, .archive, .delete(blocked: false)])
    }

    @Test func aRunningOneIsStoppedBeforeItIsDeleted() {
        #expect(
            SessionList.offers(for: s(status: .running)) == [.rename, .pin, .stop, .archive, .delete(blocked: true)])
    }

    @Test func aSubagentIsNotPinned() {
        #expect(SessionList.offers(for: s(parentId: "p")) == [.rename, .archive, .delete(blocked: false)])
    }

    @Test func onePutAwayComesBackAndIsNotPinned() {
        #expect(
            SessionList.offers(for: s(pinned: true, archived: true)) == [.rename, .unarchive, .delete(blocked: false)])
    }

    @Test func everyOfferHasItsWords() {
        let all: [SessionOffer] = [.rename, .pin, .unpin, .stop, .archive, .unarchive, .delete(blocked: false)]
        #expect(all.map(\.title) == ["Rename", "Pin", "Unpin", "Stop turn", "Archive", "Unarchive", "Delete…"])
        #expect(SessionOffer.delete(blocked: true).title == "Delete… (stop first)")
        #expect(SessionOffer.delete(blocked: true).isBlocked)
        #expect(!SessionOffer.delete(blocked: false).isBlocked)
        #expect(!SessionOffer.stop.isBlocked)
    }
}

@Suite struct TheWordForOnePutAway {
    @Test func itNamesTheSession() {
        #expect(SessionList.archivedWord(s(title: "The plan")) == "Archived The plan")
        #expect(SessionList.archivedWord(s()) == "Archived New Claude session")
    }

    @Test func aLongNameIsCut() {
        let long = String(repeating: "x", count: 61)
        #expect(SessionList.archivedWord(s(title: long)) == "Archived " + String(repeating: "x", count: 59) + "…")
        let fits = String(repeating: "x", count: 60)
        #expect(SessionList.archivedWord(s(title: fits)) == "Archived " + fits)
    }

    @Test func theQuestionBeforeDeletingNamesItToo() {
        #expect(SessionList.deleteQuestion(s(title: "The plan")) == "Delete “The plan” from go-chamber?")
    }
}
