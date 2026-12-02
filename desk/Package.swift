// swift-tools-version: 6.0
// The native macOS client of go-chamber. A plain SwiftPM package: built and
// tested from the command line, no Xcode project.
import PackageDescription

let package = Package(
    name: "ChamberDesk",
    platforms: [.macOS(.v14)],
    products: [
        .library(name: "ChamberWire", targets: ["ChamberWire"]),
        .library(name: "ChamberCore", targets: ["ChamberCore"]),
        .library(name: "ChamberClient", targets: ["ChamberClient"]),
        .library(name: "ChamberVM", targets: ["ChamberVM"]),
    ],
    targets: [
        // The API's types, generated from the Go server (internal/wire).
        .target(name: "ChamberWire"),
        // Pure logic: no network, no UI, the clock is passed in.
        .target(name: "ChamberCore", dependencies: ["ChamberWire"]),
        // View models: what a window shows and does, with the server behind
        // protocols declared here.
        .target(name: "ChamberVM", dependencies: ["ChamberCore", "ChamberWire"]),
        // REST and sockets of one server, by URL and token; implements the
        // view models' protocols.
        .target(name: "ChamberClient", dependencies: ["ChamberCore", "ChamberVM", "ChamberWire"]),

        .testTarget(name: "ChamberWireTests", dependencies: ["ChamberWire"]),
        .testTarget(name: "ChamberCoreTests", dependencies: ["ChamberCore"]),
        .testTarget(name: "ChamberClientTests", dependencies: ["ChamberClient"]),
        .testTarget(name: "ChamberVMTests", dependencies: ["ChamberVM"]),
        // A real go-chamber with fake agent CLIs against the real client.
        .testTarget(name: "ScenarioTests", dependencies: ["ChamberClient", "ChamberCore", "ChamberVM", "ChamberWire"]),
    ]
)
