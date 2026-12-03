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
        .library(name: "ChamberPlatform", targets: ["ChamberPlatform"]),
    ],
    dependencies: [
        .package(path: "../third_party/SwiftTerm"),
        // The CommonMark parser; what it reads is drawn by our own renderer.
        .package(url: "https://github.com/apple/swift-markdown", exact: "0.9.0"),
    ],
    targets: [
        // The API's types, generated from the Go server (internal/wire).
        .target(name: "ChamberWire"),
        // Pure logic: no network, no UI, the clock is passed in.
        .target(name: "ChamberCore", dependencies: ["ChamberWire"]),
        // Markdown as blocks of our own, so nothing above knows the parser.
        .target(name: "ChamberMarkdown", dependencies: [.product(name: "Markdown", package: "swift-markdown")]),
        // View models: what a window shows and does, with the server behind
        // protocols declared here.
        .target(name: "ChamberVM", dependencies: ["ChamberCore", "ChamberWire"]),
        // REST and sockets of one server, by URL and token; implements the
        // view models' protocols.
        .target(name: "ChamberClient", dependencies: ["ChamberCore", "ChamberVM", "ChamberWire"]),
        // What only this Mac gives: the settings, the Keychain, files of a
        // server on this machine.
        .target(name: "ChamberPlatform", dependencies: ["ChamberVM"]),
        // The views: SwiftUI chrome in the colours and sizes of DESIGN.md.
        .target(
            name: "ChamberUI",
            dependencies: [
                "ChamberCore", "ChamberMarkdown", "ChamberVM", "ChamberWire",
                .product(name: "SwiftTerm", package: "SwiftTerm"),
            ]),
        // The app: the one place where the modules are wired together.
        .executableTarget(
            name: "ChamberDesk",
            dependencies: ["ChamberClient", "ChamberCore", "ChamberPlatform", "ChamberUI", "ChamberVM"]),

        .testTarget(name: "TerminalScreenTests", dependencies: [.product(name: "SwiftTerm", package: "SwiftTerm")]),
        .testTarget(name: "ChamberWireTests", dependencies: ["ChamberWire"]),
        .testTarget(name: "ChamberCoreTests", dependencies: ["ChamberCore"]),
        .testTarget(name: "ChamberMarkdownTests", dependencies: ["ChamberMarkdown"]),
        .testTarget(name: "ChamberClientTests", dependencies: ["ChamberClient", "ChamberVM"]),
        .testTarget(name: "ChamberVMTests", dependencies: ["ChamberVM"]),
        .testTarget(name: "ChamberPlatformTests", dependencies: ["ChamberPlatform"]),
        // Pictures of the views against references kept beside the tests.
        .testTarget(
            name: "ChamberUITests", dependencies: ["ChamberCore", "ChamberUI", "ChamberVM", "ChamberWire"],
            exclude: ["__Snapshots__"]),
        // A real go-chamber with fake agent CLIs against the real client.
        .testTarget(
            name: "ScenarioTests",
            dependencies: ["ChamberClient", "ChamberCore", "ChamberPlatform", "ChamberVM", "ChamberWire"]),
    ]
)
