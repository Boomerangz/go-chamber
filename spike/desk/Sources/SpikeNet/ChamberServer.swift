import Foundation

/// A real go-chamber process (plain `go build`, no embedded web) with the
/// fake CLIs first on PATH, as `cmd/go-chamber/history_test.go` starts it.
public final class ChamberServer: Sendable {
    public let base: URL
    public let token: String
    public let dataDir: URL
    private let process: Process

    init(base: URL, token: String, dataDir: URL, process: Process) {
        self.base = base
        self.token = token
        self.dataDir = dataDir
        self.process = process
    }

    /// The repository root: the first directory above this file with go.mod.
    public static let repoRoot: URL = {
        var dir = URL(fileURLWithPath: #filePath).deletingLastPathComponent()
        while dir.path != "/" {
            if FileManager.default.fileExists(atPath: dir.appendingPathComponent("go.mod").path) { return dir }
            dir.deleteLastPathComponent()
        }
        fatalError("no go.mod above \(#filePath)")
    }()

    /// Builds go-chamber and the fakes once per process into spike/desk/.build/go-bin.
    public static func binaries() throws -> URL {
        let bin = repoRoot.appendingPathComponent("spike/desk/.build/go-bin")
        try FileManager.default.createDirectory(at: bin, withIntermediateDirectories: true)
        for (out, pkg) in [("go-chamber", "./cmd/go-chamber"), ("claude", "./testutil/fakeclaude"), ("codex", "./testutil/fakecodex")] {
            try run("/usr/bin/env", ["go", "build", "-o", bin.appendingPathComponent(out).path, pkg], in: repoRoot)
        }
        return bin
    }

    public static func start(extraArgs: [String] = []) async throws -> ChamberServer {
        let bin = try buildOnce.get()
        let data = FileManager.default.temporaryDirectory.appendingPathComponent("spike-chamber-\(UUID().uuidString)")
        try FileManager.default.createDirectory(at: data, withIntermediateDirectories: true)
        let process = Process()
        process.executableURL = bin.appendingPathComponent("go-chamber")
        process.arguments = ["-addr", "127.0.0.1:0", "-data", data.path, "-tmux=false"] + extraArgs
        var env = ProcessInfo.processInfo.environment
        env["PATH"] = bin.path + ":" + (env["PATH"] ?? "/usr/bin:/bin")
        process.environment = env
        let out = Pipe()
        process.standardOutput = out
        process.standardError = out
        try process.run()
        let base = try await Task.detached { () throws -> URL in
            var seen = ""
            let deadline = Date().addingTimeInterval(15)
            while Date() < deadline {
                let chunk = out.fileHandleForReading.availableData
                if chunk.isEmpty { break }
                seen += String(decoding: chunk, as: UTF8.self)
                if let range = seen.range(of: #"http://127\.0\.0\.1:\d+"#, options: .regularExpression) {
                    return URL(string: String(seen[range]))!
                }
            }
            throw SpikeError("no startup URL in: \(seen)")
        }.value
        // Keep draining so the server never blocks on a full pipe.
        out.fileHandleForReading.readabilityHandler = { handle in _ = handle.availableData }
        let token = try String(contentsOf: data.appendingPathComponent("token"), encoding: .utf8)
            .trimmingCharacters(in: .whitespacesAndNewlines)
        return ChamberServer(base: base, token: token, dataDir: data, process: process)
    }

    public func stop() {
        process.terminate()
        process.waitUntilExit()
        try? FileManager.default.removeItem(at: dataDir)
    }

    public func wsURL(_ path: String) -> URL {
        var c = URLComponents(url: base, resolvingAgainstBaseURL: false)!
        c.scheme = "ws"
        c.path = path
        return c.url!
    }

    /// One authenticated REST call; returns the body, throws on >= 300.
    @discardableResult
    public func call(_ method: String, _ path: String, json: String? = nil) async throws -> Data {
        var request = URLRequest(url: base.appendingPathComponent(path))
        request.httpMethod = method
        request.setValue("Bearer \(token)", forHTTPHeaderField: "Authorization")
        if let json {
            request.setValue("application/json", forHTTPHeaderField: "Content-Type")
            request.httpBody = Data(json.utf8)
        }
        let (data, response) = try await URLSession.shared.data(for: request)
        let status = (response as? HTTPURLResponse)?.statusCode ?? 0
        if status >= 300 { throw SpikeError("\(method) \(path): \(status) \(String(decoding: data, as: UTF8.self))") }
        return data
    }

    private static let buildOnce = Result { try binaries() }

    @discardableResult
    static func run(_ tool: String, _ args: [String], in dir: URL) throws -> String {
        let p = Process()
        p.executableURL = URL(fileURLWithPath: tool)
        p.arguments = args
        p.currentDirectoryURL = dir
        let pipe = Pipe()
        p.standardOutput = pipe
        p.standardError = pipe
        try p.run()
        let out = pipe.fileHandleForReading.readDataToEndOfFile()
        p.waitUntilExit()
        let text = String(decoding: out, as: UTF8.self)
        if p.terminationStatus != 0 { throw SpikeError("\(args.joined(separator: " ")): \(text)") }
        return text
    }
}

public struct SpikeError: Error, CustomStringConvertible {
    public let description: String
    public init(_ description: String) { self.description = description }
}
