import ChamberCore
import ChamberWire
import Foundation
import Testing

@testable import ChamberVM

@MainActor
final class FakeKeeper: ConnectionKeeper {
    var url: String?
    var tokens: [String: String] = [:]
    /// The token file of a server on this machine.
    var local: String?
    var refusesToSave = false

    func savedURL() -> String? { url }
    func saveURL(_ url: String) { self.url = url }
    func token(for url: URL) -> String? { tokens[url.absoluteString] }
    func saveToken(_ token: String, for url: URL) throws {
        if refusesToSave { throw FakeServer.Failure(text: "keychain is locked") }
        tokens[url.absoluteString] = token
    }
    func localToken() -> String? { local }
}

@MainActor
final class FakeProbe: ServerProbe {
    var answers: [String: ProbeResult] = [:]
    var fallback: ProbeResult = .unreachable("connection refused")
    private(set) var asked: [ServerAddress] = []

    func probe(_ address: ServerAddress) async -> ProbeResult {
        asked.append(address)
        return answers[address.token] ?? fallback
    }
}

@MainActor
private func bench() -> (ConnectModel, FakeKeeper, FakeProbe) {
    let keeper = FakeKeeper()
    let probe = FakeProbe()
    probe.answers["good"] = .ok(protocolVersion: Wire.protocolVersion)
    return (ConnectModel(keeper: keeper, probe: probe), keeper, probe)
}

private func address(_ url: String, _ token: String) -> ServerAddress {
    ServerAddress(baseURL: URL(string: url)!, token: token)
}

@MainActor @Suite struct FirstRun {
    @Test func offersTheLocalServerAndWaitsForTheOwner() async {
        let (model, _, probe) = bench()
        await model.start()
        #expect(model.state == .editing)
        #expect(model.urlText == "http://127.0.0.1:7777")
        #expect(model.tokenText == "")
        #expect(probe.asked.isEmpty)
    }

    @Test func aLocalServerOpensWithTheTokenFromItsDataFolder() async {
        let (model, keeper, probe) = bench()
        keeper.local = "good"
        await model.start()
        #expect(model.state == .connected(address("http://127.0.0.1:7777", "good")))
        #expect(probe.asked == [address("http://127.0.0.1:7777", "good")])
        // A token read from the server's own folder is not copied anywhere.
        #expect(keeper.tokens.isEmpty)
        #expect(keeper.url == "http://127.0.0.1:7777")
    }

    @Test func aLocalServerThatIsNotRunningLeavesTheForm() async {
        let (model, keeper, _) = bench()
        keeper.local = "stale"
        await model.start()
        #expect(model.state == .failed("The server does not answer: connection refused"))
    }
}

@MainActor @Suite struct Typing {
    @Test func connectsWithATypedAddressAndTokenAndRemembersBoth() async {
        let (model, keeper, _) = bench()
        model.urlText = "mini.local:7777"
        model.tokenText = " good "
        await model.connect()
        #expect(model.state == .connected(address("http://mini.local:7777", "good")))
        #expect(keeper.url == "http://mini.local:7777")
        #expect(keeper.tokens == ["http://mini.local:7777": "good"])
    }

    @Test func thePastedStartupLineCarriesItsToken() async {
        let (model, _, _) = bench()
        model.urlText = "http://mini.local:7777/?token=good"
        await model.connect()
        #expect(model.state == .connected(address("http://mini.local:7777", "good")))
        #expect(model.urlText == "http://mini.local:7777")
    }

    @Test func aRemoteServerWithoutATokenAsksForOne() async {
        let (model, keeper, probe) = bench()
        keeper.local = "good"
        model.urlText = "mini.local:7777"
        await model.connect()
        // The token file of this machine opens nothing elsewhere.
        #expect(model.state == .failed("Enter the server's token."))
        #expect(probe.asked.isEmpty)
    }

    @Test func aTypedTokenWinsOverTheRememberedOne() async {
        let (model, keeper, probe) = bench()
        keeper.tokens["http://mini.local:7777"] = "old"
        model.urlText = "mini.local:7777"
        model.tokenText = "good"
        await model.connect()
        #expect(probe.asked.map(\.token) == ["good"])
        #expect(keeper.tokens["http://mini.local:7777"] == "good")
    }

    @Test func whatIsNotAnAddressIsSaidSo() async {
        let (model, _, probe) = bench()
        model.urlText = "not an address"
        await model.connect()
        #expect(model.state == .failed("That is not a server address."))
        #expect(probe.asked.isEmpty)
    }

    @Test func aRefusedTokenIsSaidSoAndNotRemembered() async {
        let (model, keeper, probe) = bench()
        probe.answers["wrong"] = .unauthorized
        model.urlText = "mini.local:7777"
        model.tokenText = "wrong"
        await model.connect()
        #expect(model.state == .failed("The server refuses this token."))
        #expect(keeper.tokens.isEmpty)
        #expect(keeper.url == nil)
    }

    @Test func somethingElseAtThatAddressIsSaidSo() async {
        let (model, _, probe) = bench()
        probe.answers["good"] = .notChamber("unexpected page")
        model.urlText = "example.com"
        model.tokenText = "good"
        await model.connect()
        #expect(model.state == .failed("That address is not a go-chamber server: unexpected page"))
    }

    @Test func aTokenThatCannotBeStoredStillConnects() async {
        let (model, keeper, _) = bench()
        keeper.refusesToSave = true
        model.urlText = "mini.local:7777"
        model.tokenText = "good"
        await model.connect()
        #expect(model.state == .connected(address("http://mini.local:7777", "good")))
        #expect(model.notice == "The token was not saved: keychain is locked")
    }
}

@MainActor @Suite struct Returning {
    @Test func reconnectsToTheRememberedServer() async {
        let (model, keeper, _) = bench()
        keeper.url = "http://mini.local:7777"
        keeper.tokens["http://mini.local:7777"] = "good"
        await model.start()
        #expect(model.state == .connected(address("http://mini.local:7777", "good")))
    }

    @Test func aRememberedServerThatIsDownStillOpensItsWindow() async {
        let (model, keeper, _) = bench()
        keeper.url = "http://mini.local:7777"
        keeper.tokens["http://mini.local:7777"] = "kept"
        await model.start()
        // The sidebar shows it offline and keeps trying; the form would hide
        // a server that is only restarting.
        #expect(model.state == .connected(address("http://mini.local:7777", "kept")))
    }

    @Test func aRememberedServerThatNowRefusesTheTokenAsksAgain() async {
        let (model, keeper, probe) = bench()
        keeper.url = "http://mini.local:7777"
        keeper.tokens["http://mini.local:7777"] = "revoked"
        probe.answers["revoked"] = .unauthorized
        await model.start()
        #expect(model.state == .failed("The server refuses this token."))
        #expect(model.urlText == "http://mini.local:7777")
    }

    @Test func leavingAServerReturnsToTheForm() async {
        let (model, keeper, _) = bench()
        keeper.url = "http://mini.local:7777"
        keeper.tokens["http://mini.local:7777"] = "good"
        await model.start()
        model.disconnect()
        #expect(model.state == .editing)
        #expect(model.urlText == "http://mini.local:7777")
        #expect(model.tokenText == "")
    }
}
