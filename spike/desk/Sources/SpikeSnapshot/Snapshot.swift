import AppKit

/// Offscreen snapshots without XCTest: render a view into a bitmap at a
/// fixed scale and appearance, compare with a stored PNG.
@MainActor public enum Snapshot {
    public struct Result: CustomStringConvertible {
        public var matched: Bool
        public var differingPixels: Int
        public var maxChannelDelta: Int
        public var recorded: Bool
        public var description: String {
            recorded
                ? "recorded a new reference"
                : "\(matched ? "match" : "MISMATCH"): \(differingPixels) px differ, max channel delta \(maxChannelDelta)"
        }
    }

    /// Renders `view` at `size` and `scale` with the given appearance, as RGBA8.
    public static func render(
        _ view: NSView, size: NSSize, scale: CGFloat = 2, appearance: NSAppearance.Name = .aqua
    ) -> NSBitmapImageRep {
        view.appearance = NSAppearance(named: appearance)
        view.frame = NSRect(origin: .zero, size: size)
        view.layoutSubtreeIfNeeded()
        let rep = NSBitmapImageRep(
            bitmapDataPlanes: nil, pixelsWide: Int(size.width * scale), pixelsHigh: Int(size.height * scale),
            bitsPerSample: 8, samplesPerPixel: 4, hasAlpha: true, isPlanar: false, colorSpaceName: .deviceRGB,
            bytesPerRow: 0, bitsPerPixel: 32)!
        rep.size = size
        NSAppearance(named: appearance)!.performAsCurrentDrawingAppearance {
            let context = NSGraphicsContext(bitmapImageRep: rep)!
            NSGraphicsContext.saveGraphicsState()
            NSGraphicsContext.current = context
            NSColor.windowBackgroundColor.setFill()
            NSRect(origin: .zero, size: size).fill()
            NSGraphicsContext.restoreGraphicsState()
            view.cacheDisplay(in: view.bounds, to: rep)
        }
        return rep
    }

    /// Compares with `reference`; records it when missing or SNAPSHOT_RECORD=1.
    /// A pixel differs when any channel moves by more than `tolerance`.
    public static func verify(
        _ view: NSView, size: NSSize, reference: URL, tolerance: Int = 2, maxDifferingFraction: Double = 0.001
    ) throws -> Result {
        let actual = render(view, size: size)
        let png = actual.representation(using: .png, properties: [:])!
        let record = ProcessInfo.processInfo.environment["SNAPSHOT_RECORD"] == "1"
        if record || !FileManager.default.fileExists(atPath: reference.path) {
            try FileManager.default.createDirectory(at: reference.deletingLastPathComponent(), withIntermediateDirectories: true)
            try png.write(to: reference)
            return Result(matched: true, differingPixels: 0, maxChannelDelta: 0, recorded: true)
        }
        guard let expected = NSBitmapImageRep(data: try Data(contentsOf: reference)),
            expected.pixelsWide == actual.pixelsWide, expected.pixelsHigh == actual.pixelsHigh
        else {
            return Result(matched: false, differingPixels: -1, maxChannelDelta: 255, recorded: false)
        }
        var differing = 0
        var maxDelta = 0
        for y in 0..<actual.pixelsHigh {
            for x in 0..<actual.pixelsWide {
                let a = rgba(actual, x, y)
                let e = rgba(expected, x, y)
                let delta = zip(a, e).map { abs($0 - $1) }.max()!
                maxDelta = max(maxDelta, delta)
                if delta > tolerance { differing += 1 }
            }
        }
        let fraction = Double(differing) / Double(actual.pixelsWide * actual.pixelsHigh)
        let matched = fraction <= maxDifferingFraction
        if !matched {
            let failed = reference.deletingPathExtension().appendingPathExtension("failed.png")
            try? png.write(to: failed)
        }
        return Result(matched: matched, differingPixels: differing, maxChannelDelta: maxDelta, recorded: false)
    }

    static func rgba(_ rep: NSBitmapImageRep, _ x: Int, _ y: Int) -> [Int] {
        var pixel = [Int](repeating: 0, count: 4)
        rep.getPixel(&pixel, atX: x, y: y)
        return pixel
    }
}
