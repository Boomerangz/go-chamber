import ChamberWire
import Foundation
import Testing

@testable import ChamberClient

@Test func theHelloFrameIsTheServersVersion() throws {
    let frame = try SocketFrame(json: Data(#"{"type":"server.version","version":"1.4.0","protocol":1}"#.utf8))
    #expect(frame == .serverVersion(ServerVersionFrame(type: "server.version", version: "1.4.0", protocol: 1)))
}

@Test func aPresenceFrameSaysWhichClientIsActive() throws {
    let frame = try SocketFrame(json: Data(#"{"type":"presence","active":"desk-1"}"#.utf8))
    #expect(frame == .presence(PresenceFrame(type: "presence", active: "desk-1")))
}

@Test func anyOtherTypeIsADomainEvent() throws {
    let frame = try SocketFrame(json: Data(#"{"seq":7,"sessionId":"s1","type":"turn.started"}"#.utf8))
    #expect(frame == .event(Event(seq: 7, sessionId: "s1", type: .turnStarted)))
}

@Test func anEventOfAnUnknownTypeStillArrives() throws {
    let frame = try SocketFrame(json: Data(#"{"seq":8,"sessionId":"s1","type":"from.the.future"}"#.utf8))
    #expect(frame == .event(Event(seq: 8, sessionId: "s1", type: .unknown("from.the.future"))))
}

@Test func aFrameThatIsNotAnObjectIsRefused() {
    #expect(throws: (any Error).self) { try SocketFrame(json: Data("[1,2]".utf8)) }
    #expect(throws: (any Error).self) { try SocketFrame(json: Data(#"{"seq":1}"#.utf8)) }
}

@Test func theSocketURLFollowsTheServersScheme() {
    func socket(_ base: String) -> String {
        EventSocket.url(for: ServerAddress(baseURL: URL(string: base)!, token: "t")).absoluteString
    }
    #expect(socket("http://127.0.0.1:7777") == "ws://127.0.0.1:7777/api/ws")
    #expect(socket("https://host.test/chamber/") == "wss://host.test/chamber/api/ws")
}

@Test func closeCodesBecomeEnds() {
    #expect(SocketEnd(closeCode: 4001, reason: "missed events; reconnect") == .lagged)
    #expect(SocketEnd(closeCode: 1001, reason: "going away") == .closed(code: 1001, reason: "going away"))
}
