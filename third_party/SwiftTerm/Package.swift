// swift-tools-version:6.2
// macOS library from migueldeicaza/SwiftTerm 1.99.5 (ec2cb009ad72ff56ef7046c5977278ea674f4f85).
import PackageDescription

let package = Package(
    name: "SwiftTerm",
    platforms: [.macOS(.v14)],
    products: [.library(name: "SwiftTerm", targets: ["SwiftTerm"])],
    targets: [
        .target(
            name: "SwiftTerm", exclude: ["Mac/README.md", "Apple/Metal/Shaders.metal", "iOS"],
            plugins: [.plugin(name: "SwiftTermBuildInfoPlugin")]),
        .executableTarget(name: "SwiftTermBuildInfoGenerator"),
        .plugin(name: "SwiftTermBuildInfoPlugin", capability: .buildTool(), dependencies: ["SwiftTermBuildInfoGenerator"]),
    ])
