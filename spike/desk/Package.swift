// swift-tools-version: 6.0
// Throwaway prototype of the native client (phase 0b). It answers the open
// questions in docs/desktop-spike.md; it is not the product. The product
// lives in desk/.
import PackageDescription

let package = Package(
    name: "DeskSpike",
    platforms: [.macOS(.v14)],
    products: [
        .executable(name: "DeskSpike", targets: ["DeskSpike"]),
        // For SnapshotLib/, the swift-snapshot-testing variant of question 4.
        .library(name: "SpikeMarkdown", targets: ["SpikeMarkdown"]),
        .library(name: "SpikeTranscript", targets: ["SpikeTranscript"]),
    ],
    dependencies: [
        // spike/desk and desk/ would share the identity "desk": reach desk/ via a symlink.
        .package(path: "Deps/ChamberDesk"),
        .package(url: "https://github.com/apple/swift-markdown", exact: "0.9.0"),
        .package(url: "https://github.com/migueldeicaza/SwiftTerm", exact: "1.99.5"),
        // HighlightSwift 1.2.0 minus its SwiftUI views (see Vendor/HighlightSwiftCore/Package.swift).
        .package(path: "Vendor/HighlightSwiftCore"),
    ],
    targets: [
        // WebSocket clients: URLSessionWebSocketTask and NWProtocolWebSocket.
        .target(name: "SpikeNet", dependencies: [.product(name: "ChamberWire", package: "ChamberDesk")]),
        // Block model + incremental markdown renderer to NSAttributedString.
        .target(
            name: "SpikeMarkdown",
            dependencies: [
                .product(name: "Markdown", package: "swift-markdown"),
                .product(name: "HighlightSwift", package: "HighlightSwiftCore"),
            ]),
        // Transcript variants: (A) NSTableView rows, (B) one TextKit 2 document.
        .target(name: "SpikeTranscript", dependencies: ["SpikeMarkdown"]),
        // Offscreen snapshot helper.
        .target(name: "SpikeSnapshot"),
        .executableTarget(
            name: "DeskSpike",
            dependencies: [
                "SpikeNet", "SpikeMarkdown", "SpikeTranscript",
                .product(name: "SwiftTerm", package: "SwiftTerm"),
            ]),
        .testTarget(
            name: "SpikeTests",
            dependencies: [
                "SpikeNet", "SpikeMarkdown", "SpikeTranscript", "SpikeSnapshot",
                .product(name: "SwiftTerm", package: "SwiftTerm"),
            ],
            exclude: ["Snapshots"]),
    ]
)
