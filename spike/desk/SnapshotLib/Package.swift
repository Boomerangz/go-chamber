// swift-tools-version: 6.0
// Question 4, second take: pointfreeco/swift-snapshot-testing instead of the
// hand-written SpikeSnapshot helper. It imports XCTest, so it needs Xcode;
// it lives in its own package so spike/desk still builds on the Command
// Line Tools alone.
import PackageDescription

let package = Package(
    name: "SnapshotLib",
    platforms: [.macOS(.v14)],
    dependencies: [
        .package(path: ".."),
        .package(url: "https://github.com/pointfreeco/swift-snapshot-testing", exact: "1.19.7"),
    ],
    targets: [
        .testTarget(
            name: "LibSnapshotTests",
            dependencies: [
                .product(name: "SpikeTranscript", package: "desk"),
                .product(name: "SpikeMarkdown", package: "desk"),
                .product(name: "SnapshotTesting", package: "swift-snapshot-testing"),
            ],
            exclude: ["__Snapshots__"]),
    ]
)
