import ChamberClient
import ChamberCore
import Foundation

/// A real go-chamber on a free port with a throwaway data folder. The agent
/// CLIs are the fakes from testutil/, so a scenario is deterministic and
/// spends no subscription quota.
final class ChamberServer: Sendable {
    let address: ServerAddress
    /// A scratch folder that goes away with the server.
    let scratch: URL
    /// The server's data folder; its token file is in it.
    var data: URL { scratch.appending(path: "data") }
    private let process: Process

    enum Failure: Error, CustomStringConvertible {
        case build(String)
        case noStartupLine(String)

        var description: String {
            switch self {
            case .build(let output): "building the server or a fake CLI failed:\n\(output)"
            case .noStartupLine(let output): "go-chamber printed no address: \(output)"
            }
        }
    }

    private static let repository = URL(filePath: #filePath)
        .deletingLastPathComponent()  // ScenarioTests
        .deletingLastPathComponent()  // Tests
        .deletingLastPathComponent()  // desk
        .deletingLastPathComponent()  // repository root

    /// The server and the fakes, built once per test run. The Go build cache
    /// makes a rebuild with nothing changed take about a second.
    private static let binaries: Result<URL, Failure> = {
        let out = repository.appending(path: "desk/.build/scenario")
        let targets = [
            ("go-chamber", "./cmd/go-chamber"),
            ("fakes/claude", "./testutil/fakeclaude"),
            ("fakes/codex", "./testutil/fakecodex"),
            ("fakes/opencode", "./testutil/fakeopencode"),
        ]
        for (name, package) in targets {
            let build = Process()
            build.executableURL = URL(filePath: "/usr/bin/env")
            build.arguments = ["go", "build", "-o", out.appending(path: name).path(), package]
            build.currentDirectoryURL = repository
            let pipe = Pipe()
            build.standardOutput = pipe
            build.standardError = pipe
            do {
                try build.run()
            } catch {
                return .failure(.build("\(error)"))
            }
            let output = pipe.fileHandleForReading.readDataToEndOfFile()
            build.waitUntilExit()
            if build.terminationStatus != 0 {
                return .failure(.build(String(decoding: output, as: UTF8.self)))
            }
        }
        return .success(out)
    }()

    static func start(terminalV2: Bool = false) async throws -> ChamberServer {
        let bin = try binaries.get()
        let scratch = FileManager.default.temporaryDirectory.appending(path: "chamber-desk-\(UUID().uuidString)")
        let data = scratch.appending(path: "data")
        try FileManager.default.createDirectory(at: data, withIntermediateDirectories: true)
        let token = "desk-scenario-token"
        try Data(token.utf8).write(to: data.appending(path: "token"))

        let process = Process()
        process.executableURL = bin.appending(path: "go-chamber")
        process.arguments = ["-addr", "127.0.0.1:0", "-data", data.path(), "-tmux=false", "-rtc-ice", "[]"]
        if terminalV2 { process.arguments?.append("-terminal-v2") }
        var environment = ProcessInfo.processInfo.environment
        environment["PATH"] = bin.appending(path: "fakes").path() + ":" + (environment["PATH"] ?? "/usr/bin:/bin")
        environment["CLAUDE_CONFIG_DIR"] = scratch.appending(path: "claude").path()
        environment["SHELL"] = "/bin/sh"
        process.environment = environment
        let stdout = Pipe()
        process.standardOutput = stdout
        process.standardError = FileHandle.nullDevice
        try process.run()

        // "go-chamber listening on http://127.0.0.1:PORT/ ..."
        var printed = ""
        for try await line in stdout.fileHandleForReading.bytes.lines {
            printed += line + "\n"
            guard let match = line.firstMatch(of: #/http://([^/\s]+)//#), let url = URL(string: "http://\(match.1)")
            else { continue }
            let address = ServerAddress(baseURL: url, token: token)
            return ChamberServer(address: address, scratch: scratch, process: process)
        }
        process.terminate()
        throw Failure.noStartupLine(printed)
    }

    private init(address: ServerAddress, scratch: URL, process: Process) {
        self.address = address
        self.scratch = scratch
        self.process = process
    }

    /// Makes a project folder for a session to start in.
    func folder(_ name: String) throws -> String {
        let url = scratch.appending(path: "projects/\(name)")
        try FileManager.default.createDirectory(at: url, withIntermediateDirectories: true)
        return url.path(percentEncoded: false)
    }

    func stop() {
        process.terminate()
        process.waitUntilExit()
        try? FileManager.default.removeItem(at: scratch)
    }
}

/// Runs body against a fresh server and stops it afterwards, pass or fail.
/// The body runs where the test does, on the main actor for a view model's.
func withServer<T: Sendable>(
    terminalV2: Bool = false, isolation: isolated (any Actor)? = #isolation, _ body: (ChamberServer) async throws -> T
) async throws -> T {
    let server = try await ChamberServer.start(terminalV2: terminalV2)
    do {
        let result = try await body(server)
        server.stop()
        return result
    } catch {
        server.stop()
        throw error
    }
}
