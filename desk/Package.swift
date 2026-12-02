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
    ],
    targets: [
        // The API's types, generated from the Go server (internal/wire).
        .target(name: "ChamberWire"),
        // Pure logic: no network, no UI, the clock is passed in.
        .target(name: "ChamberCore", dependencies: ["ChamberWire"]),
        // REST and sockets of one server, by URL and token.
        .target(name: "ChamberClient", dependencies: ["ChamberWire"]),

        .testTarget(name: "ChamberWireTests", dependencies: ["ChamberWire"]),
        .testTarget(name: "ChamberCoreTests", dependencies: ["ChamberCore"]),
        .testTarget(name: "ChamberClientTests", dependencies: ["ChamberClient"]),
        // A real go-chamber with fake agent CLIs against the real client.
        .testTarget(name: "ScenarioTests", dependencies: ["ChamberClient", "ChamberCore", "ChamberWire"]),
    ]
)
