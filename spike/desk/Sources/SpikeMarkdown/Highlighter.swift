import AppKit
import HighlightSwift

/// Syntax colours for a finished code block, as ranges over the code.
public struct ColorSpan: Sendable, Equatable {
    public var location: Int
    public var length: Int
    public var red, green, blue, alpha: Double

    public var color: NSColor { NSColor(srgbRed: red, green: green, blue: blue, alpha: alpha) }
    public var range: NSRange { NSRange(location: location, length: length) }
}

/// HighlightSwift on finished blocks. Note: HighlightSwift 1.2.0 runs
/// highlight.js off the main thread but imports its HTML into an
/// attributed string on the main actor.
public final class CodeHighlighter: Sendable {
    let highlight = Highlight()

    public init() {}

    public func spans(code: String, language: String?, dark: Bool) async -> [ColorSpan] {
        let colors: HighlightColors = dark ? .dark(.xcode) : .light(.xcode)
        let text: AttributedString
        do {
            if let language, !language.isEmpty {
                text = try await highlight.attributedText(code, language: language, colors: colors)
            } else {
                text = try await highlight.attributedText(code, colors: colors)
            }
        } catch {
            return []
        }
        var spans: [ColorSpan] = []
        for run in text.runs {
            guard let color = run.appKit.foregroundColor?.usingColorSpace(.sRGB) else { continue }
            let range = NSRange(run.range, in: text)
            spans.append(
                ColorSpan(
                    location: range.location, length: range.length, red: color.redComponent, green: color.greenComponent,
                    blue: color.blueComponent, alpha: color.alphaComponent))
        }
        return spans
    }
}
