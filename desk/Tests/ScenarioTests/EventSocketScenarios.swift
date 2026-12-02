import ChamberClient
import ChamberCore
import ChamberWire
import Foundation
import Testing

// The event socket: one stream of everything that happens on the server.

/// Everything one connection delivered, for a test to wait on. A stream has
/// one reader, so the log is it.
actor FrameLog {
    private var frames: [SocketFrame] = []
    private var end: (any Error)?
    private var finished = false

    init(_ connection: EventConnection) {
        Task { [weak self] in
            do {
                for try await frame in connection.frames { await self?.add(frame) }
                await self?.finish(nil)
            } catch {
                await self?.finish(error)
            }
        }
    }

    private func add(_ frame: SocketFrame) { frames.append(frame) }

    private func finish(_ error: (any Error)?) {
        finished = true
        end = error
    }

    /// The first frame the test picks, waiting for it a few seconds.
    func first<T: Sendable>(within seconds: Double = 10, where pick: @Sendable (SocketFrame) -> T?) async throws -> T {
        let deadline = ContinuousClock.now + .seconds(seconds)
        var seen = 0
        while ContinuousClock.now < deadline {
            while seen < frames.count {
                if let found = pick(frames[seen]) { return found }
                seen += 1
            }
            if finished { throw end ?? SocketEnd.failed("the stream finished before the frame came") }
            try await Task.sleep(for: .milliseconds(10))
        }
        throw SocketEnd.failed("no matching frame within \(seconds) s")
    }

    /// How the stream ended, waiting for it to.
    func ending(within seconds: Double = 10) async throws -> (any Error)? {
        let deadline = ContinuousClock.now + .seconds(seconds)
        while !finished, ContinuousClock.now < deadline { try await Task.sleep(for: .milliseconds(10)) }
        guard finished else { throw SocketEnd.failed("the stream is still open after \(seconds) s") }
        return end
    }
}

@Test func theSocketGreetsThenStreamsATurn() async throws {
    try await withServer { server in
        let client = APIClient(address: server.address)
        let connection = EventSocket(address: server.address).connect()
        defer { connection.close() }
        let log = FrameLog(connection)

        let hello = try await log.first { frame -> ServerVersionFrame? in
            if case .serverVersion(let hello) = frame { hello } else { nil }
        }
        #expect(hello.protocol == Wire.protocolVersion)

        let session = try await client.createSession(agent: .claude, cwd: try server.folder("alpha"))
        try await client.sendMessage("hello there", to: session.id)

        let ended = try await log.first { frame -> Event? in
            if case .event(let event) = frame, event.type == .turnEnded, event.sessionId == session.id {
                event
            } else {
                nil
            }
        }
        #expect(ended.seq > 0)
    }
}

@Test func theSocketRefusesAWrongToken() async throws {
    try await withServer { server in
        let stranger = ServerAddress(baseURL: server.address.baseURL, token: "not-the-token")
        let connection = EventSocket(address: stranger).connect()
        defer { connection.close() }
        let end = try await FrameLog(connection).ending()
        #expect(end as? SocketEnd == .unauthorized)
    }
}

@Test func aServerThatStopsEndsTheStream() async throws {
    let (connection, log) = try await withServer { server in
        let connection = EventSocket(address: server.address).connect()
        let log = FrameLog(connection)
        _ = try await log.first { frame -> Bool? in
            if case .serverVersion = frame { true } else { nil }
        }
        return (connection, log)
    }
    defer { connection.close() }
    let end = try await log.ending()
    #expect(end is SocketEnd)
}
