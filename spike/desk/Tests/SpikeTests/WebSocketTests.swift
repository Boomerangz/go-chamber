import ChamberWire
import Foundation
import SpikeNet
import Testing

/// Question 1: does URLSessionWebSocketTask (and the NWProtocolWebSocket
/// fallback) meet the events socket's needs against a real go-chamber?
@Suite(.serialized) struct WebSocketTests {
    enum Client: String, CaseIterable, Sendable { case urlSession, network }

    /// A connected client of either kind, read through one interface.
    struct Conn: Sendable {
        let box = Mailbox()
        let read: @Sendable () -> Void
        let close: @Sendable () -> Void

        init(events: AsyncStream<SocketEvent>, read: @escaping @Sendable () -> Void, close: @escaping @Sendable () -> Void) {
            self.read = read
            self.close = close
            let box = box
            Task.detached { for await e in events { await box.add(e) } }
        }

        static func open(_ client: Client, url: URL, token: String, headers: [String: String] = [:], read: Bool = true)
            -> Conn
        {
            switch client {
            case .urlSession:
                let s = URLSessionSocket(url: url, token: token, extraHeaders: headers)
                s.connect()
                if read { s.read() }
                return Conn(events: s.events, read: { s.read() }, close: { s.close() })
            case .network:
                let s = NWSocket(url: url, token: token, extraHeaders: headers.map { ($0.key, $0.value) })
                s.connect()
                if read { s.read() }
                return Conn(events: s.events, read: { s.read() }, close: { s.close() })
            }
        }
    }

    /// Buffers everything a stream yields, read by one long-lived task:
    /// cancelling an AsyncStream's iterator would end the stream itself.
    actor Mailbox {
        var seen: [SocketEvent] = []
        var cursor = 0
        func add(_ e: SocketEvent) { seen.append(e) }
        func take() -> [SocketEvent] {
            defer { cursor = seen.count }
            return Array(seen[cursor...])
        }
    }

    /// Collects new events until `done` says so or the timeout passes.
    static func collect(
        _ conn: Conn, timeout: Double, until done: @escaping @Sendable ([SocketEvent]) -> Bool
    ) async -> [SocketEvent] {
        let box = conn.box
        var got: [SocketEvent] = []
        let deadline = Date().addingTimeInterval(timeout)
        while Date() < deadline {
            got += await box.take()
            if done(got) { break }
            try? await Task.sleep(for: .milliseconds(50))
        }
        return got
    }

    @Test(arguments: Client.allCases)
    func upgradeRequestHeaders(client: Client) async throws {
        let probe = try await HeaderProbe()
        defer { probe.cancel() }
        let conn = Conn.open(client, url: URL(string: "ws://127.0.0.1:\(probe.port)/api/ws")!, token: "t0ken")
        defer { conn.close() }
        var it = probe.request.makeAsyncIterator()
        let request = await it.next() ?? ""
        print("[Q1] \(client) upgrade request:\n\(request)")
        let lower = request.lowercased()
        #expect(lower.contains("authorization: bearer t0ken"))
        #expect(!lower.contains("\norigin:"), "\(client) sent an Origin header")
    }

    @Test(arguments: Client.allCases)
    func decodesHelloPresenceAndEvents(client: Client) async throws {
        let server = try await ChamberServer.start()
        defer { server.stop() }
        let conn = Conn.open(client, url: server.wsURL("/api/ws"), token: server.token)
        defer { conn.close() }
        let opened = await Self.collect(conn, timeout: 10) { seen in
            seen.contains { if case .frame(.presence) = $0 { true } else { false } }
        }
        print("[Q1] \(client) first frames: \(opened)")
        #expect(opened.contains { if case .frame(.version(let v)) = $0 { v.protocol >= 1 } else { false } })

        // A session and a turn produce domain events, all decodable.
        let cwd = FileManager.default.temporaryDirectory.path
        let body = try JSONEncoder().encode(CreateSession(agent: .claude, cwd: cwd, model: "", effort: "", permissionMode: ""))
        let created = try WireCoding.decoder.decode(
            SessionSnapshot.self, from: try await server.call("POST", "/api/sessions", json: String(decoding: body, as: UTF8.self)))
        try await server.call("POST", "/api/sessions/\(created.id)/messages", json: #"{"text":"Привет, spike"}"#)
        let rest = await Self.collect(conn, timeout: 15) { seen in
            seen.contains { if case .frame(.event(let e)) = $0 { e.type == .turnEnded } else { false } }
        }
        let events = rest.compactMap { if case .frame(.event(let e)) = $0 { e } else { nil } }
        let bad = rest.filter { if case .frame(.undecodable) = $0 { true } else { false } }
        print("[Q1] \(client) decoded \(events.count) events: \(Set(events.map { "\($0.type)" }).sorted())")
        #expect(bad.isEmpty, "undecodable: \(bad)")
        #expect(events.contains { $0.type == .turnEnded })
    }

    @Test(arguments: Client.allCases)
    func foreignOriginIsRejected(client: Client) async throws {
        let server = try await ChamberServer.start()
        defer { server.stop() }
        let conn = Conn.open(client, url: server.wsURL("/api/ws"), token: server.token, headers: ["Origin": "http://evil.example"])
        defer { conn.close() }
        let seen = await Self.collect(conn, timeout: 5) { seen in
            seen.contains { if case .failed = $0 { true } else if case .closed = $0 { true } else { false } }
        }
        print("[Q1] \(client) with a foreign Origin: \(seen)")
        #expect(!seen.contains { if case .frame = $0 { true } else { false } })
    }

    /// The server pings every 30 s and drops a peer that does not pong
    /// within 15 s; 70 s idle covers two pings. Set SPIKE_LONG=1.
    @Test(.enabled(if: ProcessInfo.processInfo.environment["SPIKE_LONG"] == "1"), arguments: Client.allCases)
    func survivesSeventySecondsIdle(client: Client) async throws {
        let server = try await ChamberServer.start()
        defer { server.stop() }
        let conn = Conn.open(client, url: server.wsURL("/api/ws"), token: server.token)
        defer { conn.close() }
        let start = Date()
        let idle = await Self.collect(conn, timeout: 70) { seen in
            seen.contains { if case .closed = $0 { true } else if case .failed = $0 { true } else { false } }
        }
        #expect(!idle.contains { if case .closed = $0 { true } else if case .failed = $0 { true } else { false } }, "\(idle)")
        let cwd = FileManager.default.temporaryDirectory.path
        let created = try WireCoding.decoder.decode(
            SessionSnapshot.self,
            from: try await server.call(
                "POST", "/api/sessions", json: #"{"agent":"claude","cwd":"\#(cwd)","model":"","effort":"","permissionMode":""}"#))
        try await server.call("POST", "/api/sessions/\(created.id)/messages", json: #"{"text":"after idle"}"#)
        let after = await Self.collect(conn, timeout: 15) { seen in
            seen.contains { if case .frame(.event(let e)) = $0 { e.type == .turnEnded } else { false } }
        }
        print("[Q1] \(client) after \(Int(Date().timeIntervalSince(start))) s idle: \(after.prefix(2))")
        #expect(after.contains { if case .frame(.event) = $0 { true } else { false } })
    }

    /// A subscriber that does not read while the server floods events is
    /// closed with 4001; the client must see that exact code.
    @Test(arguments: Client.allCases)
    func laggingReaderSees4001(client: Client) async throws {
        let server = try await ChamberServer.start()
        defer { server.stop() }
        let conn = Conn.open(client, url: server.wsURL("/api/ws"), token: server.token, read: false)
        defer { conn.close() }
        try await Task.sleep(for: .milliseconds(300))
        let cwd = FileManager.default.temporaryDirectory.path
        // Each turn echoes its prompt back in 3-character deltas.
        let prompt = String(repeating: "flood ", count: 20_000)
        let message = String(decoding: try JSONEncoder().encode(SendMessage(text: prompt)), as: UTF8.self)
        for _ in 0..<4 {
            let created = try WireCoding.decoder.decode(
                SessionSnapshot.self,
                from: try await server.call(
                    "POST", "/api/sessions", json: #"{"agent":"claude","cwd":"\#(cwd)","model":"","effort":"","permissionMode":""}"#))
            try await server.call("POST", "/api/sessions/\(created.id)/messages", json: message)
        }
        try await Task.sleep(for: .seconds(5))
        conn.read()
        let seen = await Self.collect(conn, timeout: 60) { seen in
            seen.contains { if case .closed = $0 { true } else if case .failed = $0 { true } else { false } }
        }
        let frames = seen.filter { if case .frame = $0 { true } else { false } }.count
        let end = seen.last { if case .closed = $0 { true } else if case .failed = $0 { true } else { false } }
        print("[Q1] \(client) lagging reader: \(frames) frames, then \(String(describing: end))")
        if client == .network {
            // NW does not read ahead: with the reader paused the server's
            // close handshake times out and the socket is torn down, so the
            // code is lost. URLSession reads ahead and sees it.
            withKnownIssue { #expect(end == .closed(code: 4001, reason: "missed events; reconnect")) }
        } else {
            #expect(end == .closed(code: 4001, reason: "missed events; reconnect"))
        }
    }
}
