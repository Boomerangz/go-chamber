import Foundation
import Testing

@testable import ChamberCore

@Suite struct TypedAddresses {
    func typed(_ text: String) -> (url: String, token: String?)? {
        ServerAddress.typed(text).map { ($0.url.absoluteString, $0.token) }
    }

    @Test func aBareHostAndPortIsPlainHTTP() {
        #expect(typed("127.0.0.1:7777")?.url == "http://127.0.0.1:7777")
        #expect(typed("  mini.local:7777 ")?.url == "http://mini.local:7777")
    }

    @Test func aSchemeIsKept() {
        #expect(typed("https://chamber.example.com")?.url == "https://chamber.example.com")
        #expect(typed("HTTP://Mini.local:7777/")?.url == "http://Mini.local:7777")
    }

    @Test func aPathBehindAProxyIsKeptWithoutItsTrailingSlash() {
        #expect(typed("https://example.com/chamber/")?.url == "https://example.com/chamber")
    }

    @Test func theStartupLineOfTheServerGivesTheTokenToo() {
        let line = typed("http://127.0.0.1:7777/?token=s3cret")
        #expect(line?.url == "http://127.0.0.1:7777")
        #expect(line?.token == "s3cret")
        #expect(typed("127.0.0.1:7777")?.token == nil)
        #expect(typed("http://127.0.0.1:7777/?token=")?.token == nil)
    }

    @Test func whatIsNotAnAddressIsRefused() {
        #expect(typed("") == nil)
        #expect(typed("   ") == nil)
        #expect(typed("ftp://example.com") == nil)
        #expect(typed("http://") == nil)
        #expect(typed("not an address") == nil)
    }

    @Test func aServerOnThisMachineIsLocal() {
        func local(_ text: String) -> Bool {
            ServerAddress(baseURL: URL(string: text)!, token: "").isOnThisMachine
        }
        #expect(local("http://127.0.0.1:7777"))
        #expect(local("http://localhost:7777"))
        #expect(local("http://[::1]:7777"))
        #expect(!local("http://mini.local:7777"))
        #expect(!local("https://chamber.example.com"))
    }
}
