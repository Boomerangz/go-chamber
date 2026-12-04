// swift-tools-version: 5.10
// HighlightSwift 1.2.0 (https://github.com/appstefan/HighlightSwift, MIT),
// vendored without its SwiftUI views: CodeText uses #Preview and @State,
// whose macro plugins ship only with Xcode, so the upstream package does
// not compile with the Command Line Tools. Files are unchanged otherwise;
// HighlightEntry.swift (an EnvironmentKey for CodeText) is dropped.
import PackageDescription

let package = Package(
    name: "HighlightSwiftCore",
    platforms: [.macOS(.v13)],
    products: [.library(name: "HighlightSwift", targets: ["HighlightSwift"])],
    targets: [
        .target(
            name: "HighlightSwift",
            resources: [.process("HighlightJS")],
            swiftSettings: [.enableExperimentalFeature("StrictConcurrency")])
    ]
)
