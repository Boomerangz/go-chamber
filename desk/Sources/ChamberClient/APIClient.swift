import ChamberCore
import ChamberWire
import Foundation

/// Why a call to the server did not return its answer.
public enum APIError: Error, Equatable, Sendable {
    /// The token is wrong or missing.
    case unauthorized
    /// The server answered with a refusal; code is one of Wire.code… when
    /// the status alone is ambiguous.
    case refused(status: Int, message: String, code: String?)
    /// No answer came: the server is down, the network is, or the URL is wrong.
    case unreachable(String)
    /// Something answered, but not in the API's language (a proxy's page, a
    /// server of another version).
    case malformed(String)
}

extension APIError: CustomStringConvertible {
    /// The failure in words the window can show.
    public var description: String {
        switch self {
        case .unauthorized: "the server refuses this token"
        case .refused(let status, let message, _): message.isEmpty ? "the server answers HTTP \(status)" : message
        case .unreachable(let why): "the server does not answer: \(why)"
        case .malformed(let why): "the answer is not the API's: \(why)"
        }
    }
}

/// Sends one HTTP request. URLSession in the app; a stub in tests.
public protocol HTTPTransport: Sendable {
    func send(_ request: URLRequest) async throws -> (Data, HTTPURLResponse)
}

extension URLSession: HTTPTransport {
    public func send(_ request: URLRequest) async throws -> (Data, HTTPURLResponse) {
        let (data, response) = try await data(for: request)
        guard let http = response as? HTTPURLResponse else { throw URLError(.badServerResponse) }
        return (data, http)
    }
}

/// The REST half of the API.
public struct APIClient: Sendable {
    public let address: ServerAddress
    private let transport: any HTTPTransport

    public init(address: ServerAddress, transport: any HTTPTransport = URLSession(configuration: .ephemeral)) {
        self.address = address
        self.transport = transport
    }

    public func health() async throws -> Health {
        try await call("GET", "api/health")
    }

    public func diagnostics() async throws -> Diagnostics {
        try await call("GET", "api/diagnostics")
    }

    public func serverMetrics() async throws -> ServerMetrics {
        try await call("GET", "api/server")
    }

    public func diagnosticsRoundTrip() async throws -> Duration {
        var request = URLRequest(url: EventSocket.url(for: address, path: "api/diagnostics/ws"))
        request.setValue("Bearer \(address.token)", forHTTPHeaderField: "Authorization")
        let socket = URLSession.shared.webSocketTask(with: request)
        socket.resume()
        // A receive can outlast the upgrade timeout. Closing the task also
        // releases it immediately when the diagnostics panel is dismissed.
        let deadline = Task {
            try await Task.sleep(for: .seconds(5))
            socket.cancel(with: .goingAway, reason: nil)
        }
        defer {
            deadline.cancel()
            socket.cancel(with: .normalClosure, reason: nil)
        }
        return try await withTaskCancellationHandler {
            func echo(_ text: String) async throws {
                try await socket.send(.string(text))
                guard case .string(let reply) = try await socket.receive(), reply == text else {
                    throw APIError.malformed("unexpected diagnostic echo")
                }
            }
            try await echo("ready")
            let start = ContinuousClock.now
            try await echo("sample")
            return start.duration(to: .now)
        } onCancel: {
            socket.cancel(with: .goingAway, reason: nil)
        }
    }

    public func externalSessions() async throws -> [ExternalSession] {
        try await call("GET", "api/history")
    }

    public func importSession(_ candidate: ExternalSession) async throws -> SessionSnapshot {
        try await decode(
            post("api/history/import", ImportHistory(agent: candidate.agent, nativeId: candidate.nativeId)))
    }

    public func sessions() async throws -> [SessionSnapshot] {
        try await call("GET", "api/sessions")
    }

    /// The requests waiting for the owner, in every session.
    public func requests() async throws -> [Request] {
        try await call("GET", "api/requests")
    }

    /// A page of a session's transcript: the latest, or the one that ends
    /// before the cursor an earlier page gave.
    public func history(of session: SessionID, before: Int? = nil, limit: Int = 200) async throws -> HistoryPage {
        var query = [URLQueryItem(name: "limit", value: "\(limit)")]
        if let before { query.append(URLQueryItem(name: "before", value: "\(before)")) }
        return try await call("GET", "api/sessions/\(session)/events", query)
    }

    /// A session's events after a sequence number.
    public func events(of session: SessionID, since: Int) async throws -> [Event] {
        try await call("GET", "api/sessions/\(session)/events", [URLQueryItem(name: "since", value: "\(since)")])
    }

    public func createSession(
        agent: AgentKind, cwd: String, model: String = "", effort: String = "", permissionMode: String = ""
    ) async throws -> SessionSnapshot {
        let body = CreateSession(agent: agent, cwd: cwd, model: model, effort: effort, permissionMode: permissionMode)
        return try await decode(post("api/sessions", body))
    }

    /// The agents the server has and whether their CLI is installed.
    public func agents() async throws -> [CLIStatus] {
        try await call("GET", "api/agents")
    }

    /// The folders under a path of the server's disk; "" is its home.
    public func folders(under path: String, hidden: Bool = false) async throws -> FolderListing {
        var query = [URLQueryItem(name: "path", value: path)]
        if hidden { query.append(URLQueryItem(name: "hidden", value: "1")) }
        return try await call("GET", "api/folders", query)
    }

    /// The sessions with messages that have the words, the best first.
    public func search(_ query: String) async throws -> [SearchHit] {
        try await call("GET", "api/search", [URLQueryItem(name: "q", value: query)])
    }

    /// What every agent last reported of its subscription limits.
    public func quotas() async throws -> [QuotaSnapshot] {
        // A server with nothing reported answers null.
        let list: [QuotaSnapshot]? = try await call("GET", "api/quotas")
        return list ?? []
    }

    /// Has an agent report its limits now.
    public func refreshQuota(of agent: AgentKind) async throws -> QuotaSnapshot {
        try await call("POST", "api/quotas/\(agent.rawValue)/refresh")
    }

    /// Who is signed in to an agent.
    public func account(of agent: AgentKind) async throws -> AccountInfo {
        try await call("GET", "api/account", [URLQueryItem(name: "agent", value: agent.rawValue)])
    }

    /// Begins an agent's sign-in by a code.
    public func startLogin(of agent: AgentKind) async throws -> LoginChallenge {
        try await call("POST", "api/agents/\(agent.rawValue)/login")
    }

    /// The models an agent offers. The folder is for an agent whose list
    /// depends on one; anew has the server ask the provider again.
    public func models(of agent: AgentKind, in folder: String? = nil, anew: Bool = false) async throws -> [ModelInfo] {
        var query: [URLQueryItem] = []
        if let folder { query.append(URLQueryItem(name: "cwd", value: folder)) }
        if anew { query.append(URLQueryItem(name: "refresh", value: "true")) }
        return try await call("GET", "api/agents/\(agent.rawValue)/models", query)
    }

    /// Sets a session's model and effort, "" for the agent's default; the
    /// session as it is afterwards.
    public func setModel(_ model: String, effort: String, of session: SessionID) async throws -> SessionSnapshot {
        try await decode(post("api/sessions/\(session)/model", SetModel(model: model, effort: effort)))
    }

    /// Sets how a session's agent asks before acting.
    public func setPermissionMode(_ mode: String, of session: SessionID) async throws -> SessionSnapshot {
        try await decode(post("api/sessions/\(session)/permission-mode", SetPermissionMode(mode: mode)))
    }

    /// The files and folders of a session's folder that a query finds.
    public func files(matching query: String, in session: SessionID) async throws -> [FileMatch] {
        let found: [FileMatch]? = try await call(
            "GET", "api/sessions/\(session)/complete/files", [URLQueryItem(name: "q", value: query)])
        return found ?? []
    }

    /// The commands and skills a session's agent takes.
    public func commands(of session: SessionID) async throws -> [Command] {
        let listed: [Command]? = try await call("GET", "api/sessions/\(session)/commands")
        return listed ?? []
    }

    /// Stores a picture for a session's next message. The server tells
    /// what kind it is from its bytes, and takes png, jpeg, gif and webp.
    public func uploadImage(_ image: Data, to session: SessionID) async throws -> ImageUpload {
        var request = request("POST", "api/sessions/\(session)/images")
        request.httpBody = image
        request.setValue("application/octet-stream", forHTTPHeaderField: "Content-Type")
        return try await decode(send(request))
    }

    /// A picture sent with a message of a session, whole.
    public func image(_ id: String, of session: SessionID) async throws -> Data {
        try await send(request("GET", "api/sessions/\(session)/images/\(id)"))
    }

    /// The first bytes of a file of a session's folder, limit of them at
    /// most, and the length of the whole file when the server says it.
    public func fileHead(_ path: String, in session: SessionID, upTo limit: Int) async throws -> FileHead {
        var request = asked(request("GET", "api/sessions/\(session)/file"), [URLQueryItem(name: "path", value: path)])
        request.setValue("bytes=0-\(max(limit, 1) - 1)", forHTTPHeaderField: "Range")
        let (bytes, response) = try await exchange(request)
        // A file sent whole is as long as what came; of a part, the server
        // says the length of the whole after the slash.
        guard response.statusCode == 206 else { return FileHead(bytes: bytes, size: bytes.count) }
        let said = response.value(forHTTPHeaderField: "Content-Range") ?? ""
        let whole = said.hasPrefix("bytes ") ? said.split(separator: "/").dropFirst().first.flatMap { Int($0) } : nil
        return FileHead(bytes: bytes, size: whole)
    }

    /// Starts a turn with the message; what the agent does with it arrives
    /// on the event socket.
    public func sendMessage(_ text: String, images: [String]? = nil, to session: SessionID) async throws {
        _ = try await post("api/sessions/\(session)/messages", SendMessage(text: text, images: images))
    }

    /// Says something to the turn that is running, without starting another.
    public func steer(_ text: String, in session: SessionID) async throws {
        _ = try await post("api/sessions/\(session)/steer", Steer(text: text))
    }

    /// Stops the running turn. A session with no agent has nothing to stop,
    /// and the server takes that as done.
    public func interrupt(_ session: SessionID) async throws {
        _ = try await send(request("POST", "api/sessions/\(session)/interrupt"))
    }

    /// Goes on with a turn that was cut short.
    public func resume(_ session: SessionID) async throws {
        _ = try await send(request("POST", "api/sessions/\(session)/continue"))
    }

    /// Stops one background task of a session.
    public func stopTask(_ task: String, in session: SessionID) async throws {
        _ = try await send(request("POST", "api/sessions/\(session)/tasks/\(task)/stop"))
    }

    /// Answers a request an agent is waiting on.
    public func respond(_ answer: RespondRequest, to request: RequestID, in session: SessionID) async throws {
        _ = try await post("api/sessions/\(session)/requests/\(request)", answer)
    }

    /// Names a session; an empty name takes its name away.
    public func rename(_ session: SessionID, to title: String) async throws -> SessionSnapshot {
        try await decode(post("api/sessions/\(session)/title", SetTitle(title: title)))
    }

    /// Pins a session to the top of the list, or lets it go.
    public func setPinned(_ on: Bool, of session: SessionID) async throws -> SessionSnapshot {
        try await decode(post("api/sessions/\(session)/pin", SetPinned(pinned: on)))
    }

    /// Says that the owner looks at a session, having read up to item;
    /// nil when its end is not what they look at.
    public func markSeen(_ session: SessionID, upTo item: ItemID?) async throws -> SessionSnapshot {
        try await decode(post("api/sessions/\(session)/seen", MarkSeen(item: item ?? "")))
    }

    /// Starts a separate session from what this one has said, with its own
    /// agent (nil) or another.
    public func fork(_ session: SessionID, as agent: AgentKind?) async throws -> SessionSnapshot {
        guard let agent else { return try await call("POST", "api/sessions/\(session)/fork") }
        return try await decode(post("api/sessions/\(session)/fork", Fork(agent: agent)))
    }

    /// Puts a session away from the list.
    public func archive(_ session: SessionID) async throws -> SessionSnapshot {
        try await call("POST", "api/sessions/\(session)/archive")
    }

    /// Brings a session back to the list.
    public func unarchive(_ session: SessionID) async throws -> SessionSnapshot {
        try await call("POST", "api/sessions/\(session)/unarchive")
    }

    /// Removes go-chamber's record of a session and of its subagents. A
    /// running turn is stopped first; the agent's own transcript stays.
    public func delete(_ session: SessionID) async throws {
        _ = try await send(request("DELETE", "api/sessions/\(session)"))
    }

    public func createWorktree(agent: AgentKind, cwd: String, branch: String, continuing: Bool = false) async throws
        -> SessionSnapshot
    {
        let body = CreateWorktree(
            agent: agent, cwd: cwd, branch: branch, model: "", effort: "", permissionMode: "", continue: continuing)
        return try await decode(post("api/worktrees", body))
    }

    public func removeWorktree(of session: SessionID, force: Bool = false) async throws -> SessionSnapshot {
        try await call(
            "DELETE", "api/sessions/\(session)/worktree", force ? [URLQueryItem(name: "force", value: "1")] : [])
    }

    public func changes(of session: SessionID) async throws -> Changes {
        try await call("GET", "api/sessions/\(session)/changes")
    }

    public func diff(of path: String, in session: SessionID) async throws -> String {
        let result: Diff = try await call(
            "GET", "api/sessions/\(session)/changes/diff", [URLQueryItem(name: "path", value: path)])
        return result.diff
    }

    public func unmerged(of session: SessionID) async throws -> Unmerged? {
        let result: UnmergedResponse = try await call("GET", "api/sessions/\(session)/unmerged")
        return result.unmerged
    }

    public func terminalHistory(_ id: TerminalID, before: UInt64?, limit: Int, query: String) async throws
        -> TerminalHistoryPage
    {
        var items = [URLQueryItem(name: "q", value: query), URLQueryItem(name: "limit", value: String(limit))]
        if let before { items.append(URLQueryItem(name: "before", value: String(before))) }
        return try await call("GET", "api/terminals/\(id)/history", items)
    }

    public func terminals() async throws -> (shells: [Terminal], run: String?, protocolVersion: Int) {
        let (data, response) = try await exchange(request("GET", "api/terminals"))
        let shells: [Terminal]? = try decode(data)
        return (
            shells ?? [], response.value(forHTTPHeaderField: Wire.headerRun),
            response.value(forHTTPHeaderField: Wire.headerTerminalProtocol) == "2" ? 2 : 1
        )
    }

    public func openTerminal(in folder: String, session: SessionID = "", cols: UInt16, rows: UInt16) async throws
        -> Terminal
    {
        try await decode(post("api/terminals", OpenTerminal(cwd: folder, sessionId: session, cols: cols, rows: rows)))
    }

    public func renameTerminal(_ id: TerminalID, to title: String) async throws -> Terminal {
        try await decode(post("api/terminals/\(id)/title", SetTitle(title: title)))
    }

    public func closeTerminal(_ id: TerminalID) async throws {
        _ = try await send(request("DELETE", "api/terminals/\(id)"))
    }

    // MARK: - Plumbing

    private func call<Answer: Decodable>(
        _ method: String, _ path: String, _ query: [URLQueryItem] = []
    ) async throws -> Answer {
        try await decode(send(asked(request(method, path), query)))
    }

    /// The request with a query. A "+" goes out encoded: the server reads
    /// a bare one as a space.
    private func asked(_ request: URLRequest, _ query: [URLQueryItem]) -> URLRequest {
        guard !query.isEmpty, let url = request.url,
            var parts = URLComponents(url: url, resolvingAgainstBaseURL: false)
        else { return request }
        parts.queryItems = query
        parts.percentEncodedQuery = parts.percentEncodedQuery?.replacingOccurrences(of: "+", with: "%2B")
        var request = request
        request.url = parts.url
        return request
    }

    private func post<Body: Encodable>(_ path: String, _ body: Body) async throws -> Data {
        var request = request("POST", path)
        request.httpBody = try WireCoding.encoder.encode(body)
        request.setValue("application/json", forHTTPHeaderField: "Content-Type")
        return try await send(request)
    }

    /// No Origin header: the server takes a request without one as its own,
    /// and refuses a foreign one.
    private func request(_ method: String, _ path: String) -> URLRequest {
        var request = URLRequest(url: address.baseURL.appending(path: path))
        request.httpMethod = method
        request.setValue("Bearer \(address.token)", forHTTPHeaderField: "Authorization")
        return request
    }

    private func send(_ request: URLRequest) async throws -> Data {
        try await exchange(request).0
    }

    /// The answer to a request with what the server said about it.
    private func exchange(_ request: URLRequest) async throws -> (Data, HTTPURLResponse) {
        let data: Data
        let response: HTTPURLResponse
        do {
            (data, response) = try await transport.send(request)
        } catch let error as CancellationError {
            throw error
        } catch let error as URLError where error.code == .cancelled {
            throw CancellationError()
        } catch {
            throw APIError.unreachable(error.localizedDescription)
        }
        switch response.statusCode {
        case 200..<300:
            return (data, response)
        case 401:
            throw APIError.unauthorized
        default:
            if let body = try? WireCoding.decoder.decode(ErrorBody.self, from: data) {
                throw APIError.refused(status: response.statusCode, message: body.error, code: body.code)
            }
            let text = String(decoding: data, as: UTF8.self).trimmingCharacters(in: .whitespacesAndNewlines)
            throw APIError.refused(status: response.statusCode, message: text, code: nil)
        }
    }

    private func decode<Answer: Decodable>(_ data: Data) throws -> Answer {
        do {
            return try WireCoding.decoder.decode(Answer.self, from: data)
        } catch {
            throw APIError.malformed("\(error)")
        }
    }
}
