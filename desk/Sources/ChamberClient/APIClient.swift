import ChamberWire
import Foundation

/// Where a go-chamber server is and the token that opens it. The server may
/// be on this machine or anywhere the URL reaches.
public struct ServerAddress: Sendable, Equatable {
    public var baseURL: URL
    public var token: String

    public init(baseURL: URL, token: String) {
        self.baseURL = baseURL
        self.token = token
    }
}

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

    public func sessions() async throws -> [SessionSnapshot] {
        try await call("GET", "api/sessions")
    }

    /// The requests waiting for the owner, in every session.
    public func requests() async throws -> [Request] {
        try await call("GET", "api/requests")
    }

    public func createSession(
        agent: AgentKind, cwd: String, model: String = "", effort: String = "", permissionMode: String = ""
    ) async throws -> SessionSnapshot {
        let body = CreateSession(agent: agent, cwd: cwd, model: model, effort: effort, permissionMode: permissionMode)
        return try await decode(post("api/sessions", body))
    }

    /// Starts a turn with the message; what the agent does with it arrives
    /// on the event socket.
    public func sendMessage(_ text: String, images: [String]? = nil, to session: SessionID) async throws {
        _ = try await post("api/sessions/\(session)/messages", SendMessage(text: text, images: images))
    }

    // MARK: - Plumbing

    private func call<Answer: Decodable>(_ method: String, _ path: String) async throws -> Answer {
        try await decode(send(request(method, path)))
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
            return data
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
