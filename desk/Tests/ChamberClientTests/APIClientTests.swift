import ChamberCore
import ChamberWire
import Foundation
import Testing

@testable import ChamberClient

/// Answers every request with one canned response and remembers the request.
final class Canned: HTTPTransport, @unchecked Sendable {
    private let lock = NSLock()
    private var seen: [URLRequest] = []
    private let status: Int
    private let body: Data
    private let failure: (any Error)?

    init(status: Int = 200, body: String = "{}", failure: (any Error)? = nil) {
        self.status = status
        self.body = Data(body.utf8)
        self.failure = failure
    }

    var requests: [URLRequest] { lock.withLock { seen } }

    func send(_ request: URLRequest) async throws -> (Data, HTTPURLResponse) {
        lock.withLock { seen.append(request) }
        if let failure { throw failure }
        return (body, HTTPURLResponse(url: request.url!, statusCode: status, httpVersion: nil, headerFields: nil)!)
    }
}

private func client(_ transport: Canned, base: String = "http://chamber.test:7777") -> APIClient {
    APIClient(address: ServerAddress(baseURL: URL(string: base)!, token: "secret"), transport: transport)
}

@Test func everyRequestCarriesTheBearerTokenAndNoOrigin() async throws {
    let transport = Canned(body: #"{"status":"ok","protocol":1}"#)
    let health = try await client(transport).health()
    #expect(health == Health(status: "ok", protocol: 1))
    let request = try #require(transport.requests.first)
    #expect(request.url?.absoluteString == "http://chamber.test:7777/api/health")
    #expect(request.httpMethod == "GET")
    #expect(request.value(forHTTPHeaderField: "Authorization") == "Bearer secret")
    #expect(request.value(forHTTPHeaderField: "Origin") == nil)
}

@Test func aBaseURLWithAPathKeepsIt() async throws {
    let transport = Canned(body: "[]")
    _ = try await client(transport, base: "https://host.test/chamber/").sessions()
    #expect(transport.requests.first?.url?.absoluteString == "https://host.test/chamber/api/sessions")
}

@Test func aBodyIsSentAsJSON() async throws {
    let transport = Canned(status: 201, body: #"{"id":"s1","agent":"claude","cwd":"/p","status":"idle"}"#)
    let session = try await client(transport).createSession(agent: .claude, cwd: "/p", model: "opus")
    #expect(session.id == "s1")
    let request = try #require(transport.requests.first)
    #expect(request.httpMethod == "POST")
    #expect(request.value(forHTTPHeaderField: "Content-Type") == "application/json")
    let sent = try WireCoding.decoder.decode(CreateSession.self, from: try #require(request.httpBody))
    #expect(sent == CreateSession(agent: .claude, cwd: "/p", model: "opus", effort: "", permissionMode: ""))
}

@Test func aMessageGoesToItsSessionAndTheAnswerIsNotRead() async throws {
    let transport = Canned(status: 202, body: "")
    try await client(transport).sendMessage("привет", to: "s 1")
    let request = try #require(transport.requests.first)
    #expect(request.httpMethod == "POST")
    #expect(request.url?.absoluteString == "http://chamber.test:7777/api/sessions/s%201/messages")
    let sent = try WireCoding.decoder.decode(SendMessage.self, from: try #require(request.httpBody))
    #expect(sent == SendMessage(text: "привет"))
}

@Test func theOpenRequestsOfEverySessionComeInOneList() async throws {
    let transport = Canned(body: #"[{"id":"r1","sessionId":"s1","kind":"permission","state":"open"}]"#)
    let requests = try await client(transport).requests()
    #expect(requests.map(\.id) == ["r1"])
    #expect(transport.requests.first?.url?.absoluteString == "http://chamber.test:7777/api/requests")
}

@Test func aRefusalWithABodyKeepsTheMessageAndCode() async {
    let transport = Canned(status: 409, body: #"{"error":"branch exists","code":"branch_exists"}"#)
    await #expect(throws: APIError.refused(status: 409, message: "branch exists", code: "branch_exists")) {
        try await client(transport).sessions()
    }
}

@Test func aRefusalInPlainTextKeepsTheText() async {
    let transport = Canned(status: 500, body: "boom\n")
    await #expect(throws: APIError.refused(status: 500, message: "boom", code: nil)) {
        try await client(transport).sessions()
    }
}

@Test func status401IsUnauthorized() async {
    let transport = Canned(status: 401, body: "unauthorized")
    await #expect(throws: APIError.unauthorized) { try await client(transport).sessions() }
}

@Test func anAnswerThatIsNotTheExpectedJSONIsMalformed() async {
    let transport = Canned(body: "<html>a proxy's page</html>")
    do {
        _ = try await client(transport).health()
        Issue.record("a page was read as a health answer")
    } catch APIError.malformed {
    } catch {
        Issue.record("unexpected \(error)")
    }
}

@Test func aTransportFailureIsUnreachable() async {
    let transport = Canned(failure: URLError(.cannotConnectToHost))
    do {
        _ = try await client(transport).health()
        Issue.record("a failed connection answered")
    } catch APIError.unreachable {
    } catch {
        Issue.record("unexpected \(error)")
    }
}

@Test func cancellationIsNotReportedAsUnreachable() async {
    let transport = Canned(failure: CancellationError())
    await #expect(throws: CancellationError.self) { try await client(transport).health() }
}
