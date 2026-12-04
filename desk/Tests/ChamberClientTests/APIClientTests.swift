import ChamberCore
import ChamberVM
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
    private let headers: [String: String]?

    init(status: Int = 200, body: String = "{}", headers: [String: String]? = nil, failure: (any Error)? = nil) {
        self.status = status
        self.body = Data(body.utf8)
        self.headers = headers
        self.failure = failure
    }

    var requests: [URLRequest] { lock.withLock { seen } }

    func send(_ request: URLRequest) async throws -> (Data, HTTPURLResponse) {
        lock.withLock { seen.append(request) }
        if let failure { throw failure }
        return (body, HTTPURLResponse(url: request.url!, statusCode: status, httpVersion: nil, headerFields: headers)!)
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

@Test func whatTheComposerSendsStartsATurn() async throws {
    let transport = Canned(status: 202, body: "")
    let actions: any SessionActions = client(transport)
    try await actions.send("hi", images: [], to: "s1")
    try await actions.send("", images: ["i1"], to: "s1")
    let sent = try transport.requests.map {
        try WireCoding.decoder.decode(SendMessage.self, from: try #require($0.httpBody))
    }
    #expect(sent == [SendMessage(text: "hi"), SendMessage(text: "", images: ["i1"])])
    #expect(
        transport.requests.map { $0.url?.absoluteString ?? "" }
            == Array(repeating: "http://chamber.test:7777/api/sessions/s1/messages", count: 2))
}

@Test func aWordToARunningTurnIsSteered() async throws {
    let transport = Canned(status: 202, body: "")
    try await client(transport).steer("сначала тесты", in: "s1")
    let request = try #require(transport.requests.first)
    #expect(request.httpMethod == "POST")
    #expect(request.url?.absoluteString == "http://chamber.test:7777/api/sessions/s1/steer")
    let sent = try WireCoding.decoder.decode(Steer.self, from: try #require(request.httpBody))
    #expect(sent == Steer(text: "сначала тесты"))
}

@Test func stoppingAndGoingOnAreBareCalls() async throws {
    let transport = Canned(status: 202, body: "")
    try await client(transport).interrupt("s1")
    try await client(transport).resume("s1")
    try await client(transport).stopTask("task 7", in: "s1")
    #expect(
        transport.requests.map { $0.url?.absoluteString ?? "" } == [
            "http://chamber.test:7777/api/sessions/s1/interrupt",
            "http://chamber.test:7777/api/sessions/s1/continue",
            "http://chamber.test:7777/api/sessions/s1/tasks/task%207/stop",
        ])
    #expect(transport.requests.allSatisfy { $0.httpMethod == "POST" && $0.httpBody == nil })
}

@Test func anAnswerToARequestGoesToThatRequest() async throws {
    let transport = Canned(status: 202, body: "")
    let answer = RespondRequest(
        behavior: Wire.behaviorAllow, message: "", allowForSession: true, answers: ["Which?": ["a", "b"]])
    try await client(transport).respond(answer, to: "r 1", in: "s1")
    let request = try #require(transport.requests.first)
    #expect(request.httpMethod == "POST")
    #expect(request.url?.absoluteString == "http://chamber.test:7777/api/sessions/s1/requests/r%201")
    let sent = try WireCoding.decoder.decode(RespondRequest.self, from: try #require(request.httpBody))
    #expect(sent == answer)
}

@Test func theOpenRequestsOfEverySessionComeInOneList() async throws {
    let transport = Canned(body: #"[{"id":"r1","sessionId":"s1","kind":"permission","state":"open"}]"#)
    let requests = try await client(transport).requests()
    #expect(requests.map(\.id) == ["r1"])
    #expect(transport.requests.first?.url?.absoluteString == "http://chamber.test:7777/api/requests")
}

@Test func theLatestPageOfATranscriptIsAskedByLimitAlone() async throws {
    let transport = Canned(
        body: #"{"events":[{"seq":7,"sessionId":"s1","type":"turn.started"}],"before":7,"hasMore":true,"lastSeq":9}"#)
    let page = try await client(transport).history(of: "s 1")
    #expect(page.events?.map(\.seq) == [7])
    #expect(page.before == 7)
    #expect(page.hasMore)
    #expect(page.lastSeq == 9)
    #expect(
        transport.requests.first?.url?.absoluteString == "http://chamber.test:7777/api/sessions/s%201/events?limit=200")
}

@Test func anOlderPageIsAskedByItsCursor() async throws {
    let transport = Canned(body: #"{"events":[],"before":0,"hasMore":false,"lastSeq":9}"#)
    _ = try await client(transport, base: "https://host.test/chamber/").history(of: "s1", before: 41, limit: 50)
    #expect(
        transport.requests.first?.url?.absoluteString
            == "https://host.test/chamber/api/sessions/s1/events?limit=50&before=41")
}

@Test func theEventsAfterASequenceNumberComeAsAList() async throws {
    let transport = Canned(body: #"[{"seq":8,"sessionId":"s1","type":"turn.started"}]"#)
    let events = try await client(transport).events(of: "s1", since: 7)
    #expect(events.map(\.seq) == [8])
    #expect(transport.requests.first?.url?.absoluteString == "http://chamber.test:7777/api/sessions/s1/events?since=7")
}

@Test func aSessionTheServerDoesNotKnowIsSaidSoToTheTranscript() async {
    let transport = Canned(status: 404, body: #"{"error":"session not found"}"#)
    let source: any HistorySource = client(transport)
    await #expect(throws: HistoryUnavailable(reason: "session not found", notFound: true)) {
        _ = try await source.events(of: "gone", after: 3)
    }
    await #expect(throws: HistoryUnavailable(reason: "session not found", notFound: true)) {
        _ = try await source.latest(of: "gone")
    }
}

@Test func aFailedHistoryFetchSaysWhyInWords() async {
    let transport = Canned(failure: URLError(.cannotConnectToHost))
    let source: any HistorySource = client(transport)
    do {
        _ = try await source.older(of: "s1", before: 5)
        Issue.record("expected a failure")
    } catch let failure as HistoryUnavailable {
        #expect(!failure.notFound)
        #expect(failure.reason.hasPrefix("the server does not answer"))
    } catch {
        Issue.record("unexpected \(error)")
    }
}

@Test func aCancelledHistoryFetchStaysACancellation() async {
    let transport = Canned(failure: URLError(.cancelled))
    let source: any HistorySource = client(transport)
    await #expect(throws: CancellationError.self) {
        _ = try await source.events(of: "s1", after: 0)
    }
}

@Test func everyAPIErrorReadsAsASentence() {
    #expect(APIError.unauthorized.description == "the server refuses this token")
    #expect(APIError.refused(status: 409, message: "turn in progress", code: nil).description == "turn in progress")
    #expect(APIError.refused(status: 502, message: "", code: nil).description == "the server answers HTTP 502")
    #expect(APIError.unreachable("timed out").description == "the server does not answer: timed out")
    #expect(APIError.malformed("x").description == "the answer is not the API's: x")
}

@Test func aRefusalWithABodyKeepsTheMessageAndCode() async {
    let transport = Canned(status: 409, body: #"{"error":"branch exists","code":"branch_exists"}"#)
    await #expect(throws: APIError.refused(status: 409, message: "branch exists", code: "branch_exists")) {
        try await client(transport).sessions()
    }
}

@Test func aWorktreeStartIsRefusedInTheStartFormsWords() async {
    let gone = Canned(status: 404, body: #"{"error":"folder not found: /gone","code":"folder_gone"}"#)
    await #expect(throws: StartRefusal.folder("folder not found: /gone")) {
        try await client(gone).startWorktree(.claude, in: "/gone", branch: "fix", continuing: false)
    }
    let taken = Canned(status: 409, body: #"{"error":"branch exists","code":"branch_exists"}"#)
    await #expect(throws: StartRefusal.existingBranch("branch exists")) {
        try await client(taken).startWorktree(.claude, in: "/p", branch: "fix", continuing: false)
    }
    let other = Canned(status: 400, body: #"{"error":"not a git repository"}"#)
    await #expect(throws: StartRefusal.other("not a git repository")) {
        try await client(other).startWorktree(.claude, in: "/p", branch: "fix", continuing: false)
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

@Test func theFilesAMentionFindsAreAskedByWhatIsTyped() async throws {
    let transport = Canned(body: #"[{"path":"src/","dir":true},{"path":"src/main.go"}]"#)
    let source: any CompletionSource = client(transport)
    let files = try await source.files(matching: "src/m a", in: "s1")
    #expect(files == [FileMatch(path: "src/", dir: true), FileMatch(path: "src/main.go")])
    #expect(
        transport.requests.first?.url?.absoluteString
            == "http://chamber.test:7777/api/sessions/s1/complete/files?q=src/m%20a")
}

@Test func theCommandsOfASessionsAgentComeAsAList() async throws {
    let transport = Canned(
        body: #"[{"name":"review","description":"Review a PR","argumentHint":"[pr]","insert":"/review"}]"#)
    let source: any CompletionSource = client(transport)
    let commands = try await source.commands(of: "s1")
    #expect(
        commands == [Command(name: "review", description: "Review a PR", argumentHint: "[pr]", insert: "/review")])
    #expect(transport.requests.first?.url?.absoluteString == "http://chamber.test:7777/api/sessions/s1/commands")
}

@Test func aServerWithNothingToOfferAnswersNull() async throws {
    let source: any CompletionSource = client(Canned(body: "null"))
    #expect(try await source.files(matching: "zz", in: "s1").isEmpty)
    #expect(try await source.commands(of: "s1").isEmpty)
}

@Test func aRefusedCompletionSaysWhyInWords() async {
    let source: any CompletionSource = client(Canned(status: 404, body: #"{"error":"session not found"}"#))
    do {
        _ = try await source.files(matching: "a", in: "gone")
        Issue.record("the lookup went through")
    } catch {
        #expect("\(error)" == "session not found")
    }
}

@Test func aPictureIsUploadedAsItsBytesAndAnsweredWithItsID() async throws {
    let transport = Canned(status: 201, body: #"{"id":"0123abcd.png","mimeType":"image/png"}"#)
    let actions: any SessionActions = client(transport)
    let id = try await actions.attach(Data([0x89, 0x50, 0x4E, 0x47]), to: "s1")
    #expect(id == "0123abcd.png")
    let request = try #require(transport.requests.first)
    #expect(request.httpMethod == "POST")
    #expect(request.url?.absoluteString == "http://chamber.test:7777/api/sessions/s1/images")
    #expect(request.httpBody == Data([0x89, 0x50, 0x4E, 0x47]))
    #expect(request.value(forHTTPHeaderField: "Content-Type") == "application/octet-stream")
}

@Test func aPictureTheServerDoesNotTakeSaysWhy() async {
    let transport = Canned(status: 415, body: #"{"error":"only png, jpeg, gif and webp images are accepted"}"#)
    let actions: any SessionActions = client(transport)
    do {
        _ = try await actions.attach(Data([1, 2, 3]), to: "s1")
        Issue.record("the upload went through")
    } catch {
        #expect("\(error)" == "only png, jpeg, gif and webp images are accepted")
    }
}

@Test func whatIsAskedInAQueryKeepsItsPlusSigns() async throws {
    // The server reads a bare "+" in a query as a space.
    let transport = Canned(body: "[]")
    let source: any CompletionSource = client(transport)
    _ = try await source.files(matching: "c++/a&b", in: "s1")
    #expect(
        transport.requests.first?.url?.absoluteString
            == "http://chamber.test:7777/api/sessions/s1/complete/files?q=c%2B%2B/a%26b")
}

@Test func messagesAreSearchedByTheWordsTyped() async throws {
    let transport = Canned(
        body: #"[{"sessionId":"s1","itemId":"i7","snippet":"a [[heron]] lands","matches":2}]"#)
    let search: any MessageSearch = client(transport)
    let hits = try await search.search("heron & c++")
    #expect(hits == [SearchHit(sessionId: "s1", itemId: "i7", snippet: "a [[heron]] lands", matches: 2)])
    let request = try #require(transport.requests.first)
    #expect(request.httpMethod == "GET")
    #expect(request.url?.absoluteString == "http://chamber.test:7777/api/search?q=heron%20%26%20c%2B%2B")
}

@Test func theQuotasAreReadAndAnAgentIsAskedForFreshOnes() async throws {
    let listed = Canned(
        body: #"[{"agent":"codex","windows":[{"name":"primary","usedPct":25,"status":"300m"}],"plan":"plus"}]"#)
    var quotas: any QuotaSource = client(listed)
    #expect(
        try await quotas.quotas() == [
            QuotaSnapshot(
                agent: .codex, windows: [QuotaWindow(name: "primary", usedPct: 25, status: "300m")], plan: "plus")
        ])
    #expect(listed.requests.first?.httpMethod == "GET")
    #expect(listed.requests.first?.url?.absoluteString == "http://chamber.test:7777/api/quotas")

    // A server with nothing reported answers null.
    quotas = client(Canned(body: "null"))
    #expect(try await quotas.quotas().isEmpty)

    let asked = Canned(body: #"{"agent":"codex","plan":"plus"}"#)
    quotas = client(asked)
    #expect(try await quotas.refreshQuota(of: .codex) == QuotaSnapshot(agent: .codex, plan: "plus"))
    #expect(asked.requests.first?.httpMethod == "POST")
    #expect(asked.requests.first?.url?.absoluteString == "http://chamber.test:7777/api/quotas/codex/refresh")
}

@Test func anAccountIsReadAndASignInIsStarted() async throws {
    let read = Canned(body: #"{"agent":"codex","loggedIn":true,"email":"dev@example.com","plan":"plus"}"#)
    var accounts: any AccountSource = client(read)
    #expect(
        try await accounts.account(of: .codex)
            == AccountInfo(agent: .codex, loggedIn: true, email: "dev@example.com", plan: "plus"))
    #expect(read.requests.first?.httpMethod == "GET")
    #expect(read.requests.first?.url?.absoluteString == "http://chamber.test:7777/api/account?agent=codex")

    let started = Canned(body: #"{"loginId":"l1","userCode":"ABCD","url":"https://example.com/device"}"#)
    accounts = client(started)
    #expect(
        try await accounts.startLogin(of: .codex)
            == LoginChallenge(loginId: "l1", userCode: "ABCD", url: "https://example.com/device"))
    #expect(started.requests.first?.httpMethod == "POST")
    #expect(started.requests.first?.url?.absoluteString == "http://chamber.test:7777/api/agents/codex/login")
}

@Test func theHeadOfAFileIsAskedByItsPathAndARange() async throws {
    let transport = Canned(status: 206, body: "package", headers: ["Content-Range": "bytes 0-6/9000"])
    let files: any FileSource = client(transport)
    let head = try await files.file("src/a+b c.go", in: "s1", upTo: 4096)
    #expect(head == FileHead(bytes: Data("package".utf8), size: 9000))
    let request = try #require(transport.requests.first)
    #expect(request.httpMethod == "GET")
    #expect(request.url?.absoluteString == "http://chamber.test:7777/api/sessions/s1/file?path=src/a%2Bb%20c.go")
    #expect(request.value(forHTTPHeaderField: "Range") == "bytes=0-4095")
    #expect(request.value(forHTTPHeaderField: "Authorization") == "Bearer secret")
}

@Test func aSentPictureIsAskedByItsName() async throws {
    let transport = Canned(body: "PNG")
    let pictures: any PictureSource = client(transport)
    #expect(try await pictures.picture("0a1b.png", of: "s1") == Data("PNG".utf8))
    let request = try #require(transport.requests.first)
    #expect(request.httpMethod == "GET")
    #expect(request.url?.absoluteString == "http://chamber.test:7777/api/sessions/s1/images/0a1b.png")
}

@Test func aFileSentWholeIsAsLongAsWhatCame() async throws {
    let files: any FileSource = client(Canned(body: "short"))
    #expect(try await files.file("a.txt", in: "s1", upTo: 4096) == FileHead(bytes: Data("short".utf8), size: 5))
}

@Test func aPartOfAFileOfUnknownLengthLeavesItsSizeUnsaid() async throws {
    for range in ["bytes 0-6/*", "bytes 0-6", "items 0-6/9", "bytes 0-6/many"] {
        let files: any FileSource = client(Canned(status: 206, body: "package", headers: ["Content-Range": range]))
        #expect(
            try await files.file("a.txt", in: "s1", upTo: 7) == FileHead(bytes: Data("package".utf8), size: nil),
            "\(range)")
    }
    let files: any FileSource = client(Canned(status: 206, body: "package"))
    #expect(try await files.file("a.txt", in: "s1", upTo: 7).size == nil)
}

@Test func aFileTheServerKeepsBackSaysWhy() async {
    let refusals: [(Int, String, String)] = [
        (403, #"{"error":"file is outside the session folder"}"#, "this file is outside the session's folder"),
        (404, #"{"error":"file not found"}"#, "there is no such file"),
        (500, #"{"error":"disk on fire"}"#, "disk on fire"),
        (401, "", "the server refuses this token"),
    ]
    for (status, body, words) in refusals {
        let files: any FileSource = client(Canned(status: status, body: body))
        do {
            _ = try await files.file("a.txt", in: "s1", upTo: 10)
            Issue.record("the file was given")
        } catch {
            #expect(error as? FileUnavailable == FileUnavailable(reason: words))
        }
    }
}

@Test func aCancelledReadOfAFileStaysACancellation() async {
    let files: any FileSource = client(Canned(failure: URLError(.cancelled)))
    await #expect(throws: CancellationError.self) { _ = try await files.file("a.txt", in: "s1", upTo: 10) }
}

@Test func aSessionIsNamedPinnedAndPutAwayEachByItsOwnCall() async throws {
    let transport = Canned(body: #"{"id":"s1","agent":"claude","cwd":"/p","status":"idle","title":"The plan"}"#)
    let api = client(transport)
    #expect(try await api.rename("s1", to: "The plan").title == "The plan")
    #expect(try await api.setPinned(true, of: "s1").id == "s1")
    #expect(try await api.setPinned(false, of: "s1").id == "s1")
    #expect(try await api.archive("s1").id == "s1")
    #expect(try await api.unarchive("s1").id == "s1")
    let sent = transport.requests
    #expect(
        sent.map { "\($0.httpMethod ?? "") \($0.url?.path ?? "")" } == [
            "POST /api/sessions/s1/title", "POST /api/sessions/s1/pin", "POST /api/sessions/s1/pin",
            "POST /api/sessions/s1/archive", "POST /api/sessions/s1/unarchive",
        ])
    #expect(
        try WireCoding.decoder.decode(SetTitle.self, from: try #require(sent[0].httpBody))
            == SetTitle(title: "The plan"))
    #expect(
        try WireCoding.decoder.decode(SetPinned.self, from: try #require(sent[1].httpBody)) == SetPinned(pinned: true))
    // Unpinning says so: the server refuses a body that leaves it out.
    #expect(String(decoding: try #require(sent[2].httpBody), as: UTF8.self) == #"{"pinned":false}"#)
    #expect(sent[3].httpBody == nil)
    #expect(sent[4].httpBody == nil)
}

@Test func aSessionIsDeletedAtItsAddressAndNothingIsRead() async throws {
    let transport = Canned(status: 204, body: "")
    try await client(transport).delete("s1")
    let request = try #require(transport.requests.first)
    #expect(request.httpMethod == "DELETE")
    #expect(request.url?.path == "/api/sessions/s1")
}

@Test func aSessionThatMayNotBeDeletedSaysWhy() async {
    let transport = Canned(status: 409, body: #"{"error":"session is busy"}"#)
    await #expect(throws: APIError.refused(status: 409, message: "session is busy", code: nil)) {
        try await client(transport).delete("s1")
    }
}

@Test func theServerIsToldWhereTheOwnerLooks() async throws {
    let transport = Canned(body: #"{"id":"s1","agent":"claude","cwd":"/p","status":"idle","seen":{"item":"i7"}}"#)
    let api = client(transport)
    #expect(try await api.markSeen("s1", upTo: "i7").seen?.item == "i7")
    // A look that is not at the end names no item: the server keeps the one it has.
    _ = try await api.markSeen("s1", upTo: nil)
    let sent = transport.requests
    #expect(
        sent.map { "\($0.httpMethod ?? "") \($0.url?.path ?? "")" } == [
            "POST /api/sessions/s1/seen", "POST /api/sessions/s1/seen",
        ])
    #expect(try WireCoding.decoder.decode(MarkSeen.self, from: try #require(sent[0].httpBody)) == MarkSeen(item: "i7"))
    #expect(try WireCoding.decoder.decode(MarkSeen.self, from: try #require(sent[1].httpBody)) == MarkSeen(item: ""))
}

@Test func aSessionIsForkedWithItsOwnAgentOrAnother() async throws {
    let transport = Canned(body: #"{"id":"s2","agent":"codex","cwd":"/p","status":"idle","forkOf":"s1"}"#)
    let api = client(transport)
    #expect(try await api.fork("s1", as: nil).forkOf == "s1")
    #expect(try await api.fork("s1", as: .codex).id == "s2")
    let sent = transport.requests
    #expect(
        sent.map { "\($0.httpMethod ?? "") \($0.url?.path ?? "")" } == [
            "POST /api/sessions/s1/fork", "POST /api/sessions/s1/fork",
        ])
    // Its own agent is not named: the server forks with it.
    #expect(sent[0].httpBody == nil)
    #expect(try WireCoding.decoder.decode(Fork.self, from: try #require(sent[1].httpBody)) == Fork(agent: .codex))
}
