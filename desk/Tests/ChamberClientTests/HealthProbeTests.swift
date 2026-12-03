import ChamberCore
import ChamberVM
import Foundation
import Testing

@testable import ChamberClient

private let somewhere = ServerAddress(baseURL: URL(string: "http://chamber.test:7777")!, token: "secret")

private func probe(_ transport: Canned) async -> ProbeResult {
    await HealthProbe(transport: transport).probe(somewhere)
}

@Suite struct Probing {
    @Test func aChamberSaysWhichProtocolItSpeaks() async {
        let transport = Canned(body: #"{"status":"ok","protocol":7}"#)
        #expect(await probe(transport) == .ok(protocolVersion: 7))
        let request = transport.requests.first
        #expect(request?.url?.absoluteString == "http://chamber.test:7777/api/health")
        #expect(request?.value(forHTTPHeaderField: "Authorization") == "Bearer secret")
    }

    @Test func aRefusedTokenIsUnauthorized() async {
        #expect(await probe(Canned(status: 401, body: "unauthorized")) == .unauthorized)
    }

    @Test func noAnswerIsUnreachable() async {
        let result = await probe(Canned(failure: URLError(.cannotConnectToHost)))
        guard case .unreachable(let why) = result else {
            Issue.record("unexpected \(result)")
            return
        }
        #expect(!why.isEmpty)
    }

    @Test func aPageOfSomethingElseIsNotAChamber() async {
        #expect(await probe(Canned(body: "<html>router</html>")) == .notChamber("it does not answer as the API does"))
    }

    @Test func anotherServersRefusalIsNotAChamber() async {
        #expect(await probe(Canned(status: 404, body: "not found")) == .notChamber("it answers HTTP 404"))
    }

    @Test func aServerThatIsNotWellIsNotTaken() async {
        let transport = Canned(body: #"{"status":"starting","protocol":1}"#)
        #expect(await probe(transport) == .notChamber("its health is “starting”"))
    }

    @Test func aCancelledProbeIsUnreachable() async {
        #expect(await probe(Canned(failure: CancellationError())) == .unreachable("cancelled"))
    }
}

@Test func healthFromBeforeProtocolNumberingStillConnects() async {
    #expect(await probe(Canned(body: #"{"status":"ok"}"#)) == .ok(protocolVersion: 0))
    #expect(
        await probe(Canned(body: #"{"status":"ok","protocol":"bad"}"#))
            == .notChamber("it does not answer as the API does"))
}
