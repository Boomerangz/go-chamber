import ChamberWire
import Foundation
import Testing

@testable import ChamberCore

private struct WebChat: Decodable {
    let items: [ItemID: Item]
    let order: [ItemID]
    let status: SessionStatus
    let lastSeq: Int
    let result: TurnResult?
    let turnResults: [ItemID: TurnResult]?
    let usage: Usage?
    let requests: [RequestID: Request]
    let lastTurnFailed: Bool?
}

/// Replay a Go server recording from the fake CLI smoke against the states
/// produced by scripts/desk-reducer-reference using the web reducer.
@Test func recordedChatMatchesTheWebReducerAcrossReconnects() throws {
    let folder = URL(filePath: #filePath)
        .deletingLastPathComponent().deletingLastPathComponent().deletingLastPathComponent()
        .appending(path: "testdata/reducer")
    let events = try WireCoding.decoder.decode(
        [Event].self, from: Data(contentsOf: folder.appending(path: "events.json")))
    let reference = try WireCoding.decoder.decode(
        [WebChat].self, from: Data(contentsOf: folder.appending(path: "states.json")))
    try #require(!events.isEmpty && !reference.isEmpty)
    var chat = ChatState()
    for expected in reference {
        let start = chat.lastSeq
        chat.apply(events.filter { $0.seq >= start && $0.seq <= expected.lastSeq })
        #expect(chat.lastSeq == expected.lastSeq)
        #expect(chat.items == expected.items)
        #expect(chat.order == expected.order)
        #expect(chat.status == expected.status)
        #expect(chat.result == expected.result)
        #expect(chat.turnResults == expected.turnResults ?? [:])
        #expect(chat.requests == expected.requests)
        #expect(chat.usage == expected.usage)
        #expect(chat.lastTurnFailed == expected.lastTurnFailed ?? false)
    }
    #expect(chat.lastSeq == events.last?.seq)
}
