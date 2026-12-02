import ChamberCore
import Foundation
import Testing

@testable import ChamberClient

@Test func theSocketURLFollowsTheServersScheme() {
    func socket(_ base: String) -> String {
        EventSocket.url(for: ServerAddress(baseURL: URL(string: base)!, token: "t")).absoluteString
    }
    #expect(socket("http://127.0.0.1:7777") == "ws://127.0.0.1:7777/api/ws")
    #expect(socket("https://host.test/chamber/") == "wss://host.test/chamber/api/ws")
}
