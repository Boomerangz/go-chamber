import AppKit
import Foundation

// DeskSpike modes:
//   demo [--term "htop"] [--snap out.png]   the review window (default)
//   bench A|B [blocks] [seconds] [--highlight] [--out file.json]
//   probe <log file> [seconds to wait for a grant]   notifications + Keychain
//   keys                                     Cmd+key mapping per layout
let args = Array(CommandLine.arguments.dropFirst())
let mode = args.first ?? "demo"

func option(_ name: String) -> String? {
    guard let i = args.firstIndex(of: name), i + 1 < args.count else { return nil }
    return args[i + 1]
}

if mode == "keys" {
    commandKeyMapping().forEach { print($0) }
    exit(0)
}

let app = NSApplication.shared
app.setActivationPolicy(.regular)

MainActor.assumeIsolated {
    switch mode {
    case "bench":
        let variant = args.count > 1 ? args[1] : "B"
        let blocks = args.count > 2 ? Int(args[2]) ?? 5000 : 5000
        let seconds = args.count > 3 ? Int(args[3]) ?? 20 : 20
        let bench = Bench(variant: variant, blocks: blocks, seconds: seconds, highlight: args.contains("--highlight"))
        Task { @MainActor in
            let result = await bench.run()
            let json = try! JSONSerialization.data(withJSONObject: result, options: [.prettyPrinted, .sortedKeys])
            if let out = option("--out") { try? json.write(to: URL(fileURLWithPath: out)) }
            print(String(decoding: json, as: UTF8.self))
            exit(0)
        }
    case "probe":
        let probe = Probe(log: args.count > 1 ? args[1] : NSTemporaryDirectory() + "deskspike-probe.log")
        let wait = args.count > 2 ? Double(args[2]) ?? 120 : 120
        Task { @MainActor in
            await probe.run(waitForGrant: wait)
            try? await Task.sleep(for: .seconds(8))
            exit(0)
        }
    default:
        let demo = Demo()
        Task { @MainActor in await demo.start(termCommand: option("--term"), snapshot: option("--snap")) }
        objc_setAssociatedObject(app, "demo", demo, .OBJC_ASSOCIATION_RETAIN)
    }
}
app.run()
