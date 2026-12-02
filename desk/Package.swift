// swift-tools-version: 6.0
// The native macOS client of go-chamber. Builds with the Command Line Tools
// alone: no Xcode project, no XCTest (tests use Swift Testing).
import PackageDescription

let package = Package(
    name: "ChamberDesk",
    platforms: [.macOS(.v14)],
    products: [
        .library(name: "ChamberWire", targets: ["ChamberWire"])
    ],
    targets: [
        // The API's types, generated from the Go server (internal/wire).
        .target(name: "ChamberWire"),
        .testTarget(name: "ChamberWireTests", dependencies: ["ChamberWire"]),
    ]
)
