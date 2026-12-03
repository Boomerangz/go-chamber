import AppKit
import ChamberCore

extension Theme.Paint {
    // The colours of code are the web client's: GitHub's two themes, with
    // the red of keywords taken down to a quiet ink so that a block of code
    // does not shout from the page.
    private static let codeComment = NSColor(light: 0x6a737d, dark: 0x6a737d)
    private static let codeString = NSColor(light: 0x032f62, dark: 0x9ecbff)
    private static let codeConstant = NSColor(light: 0x005cc5, dark: 0x79b8ff)
    private static let codeKeyword = NSColor(light: 0x45474d, dark: 0xb3b1ab)
    private static let codeEntity = NSColor(light: 0x6f42c1, dark: 0xb392f0)
    private static let codeTag = NSColor(light: 0x22863a, dark: 0x85e89d)
    private static let codeVariable = NSColor(light: 0xe36209, dark: 0xffab70)
    private static let codeRemoved = NSColor(light: 0xb31d28, dark: 0xfdaeb7)

    static func colour(of tone: CodeTone) -> NSColor {
        switch tone {
        case .comment: codeComment
        case .string: codeString
        case .constant, .heading: codeConstant
        case .keyword: codeKeyword
        case .entity: codeEntity
        case .tag, .added: codeTag
        case .variable: codeVariable
        case .removed: codeRemoved
        }
    }

    /// Lays the colours of code over a text that is already set. A run that
    /// leaves the text is cut to it.
    static func colour(_ text: NSMutableAttributedString, by spans: [CodeSpan], offset: Int = 0) {
        for span in spans {
            let range = NSRange(
                ((offset + span.range.lowerBound)..<(offset + span.range.upperBound)).clamped(to: 0..<text.length))
            guard range.length > 0 else { continue }
            text.addAttribute(.foregroundColor, value: colour(of: span.tone), range: range)
            guard span.tone == .heading,
                let font = text.attribute(.font, at: range.location, effectiveRange: nil) as? NSFont
            else { continue }
            let bold = NSFontManager.shared.convert(font, toHaveTrait: .boldFontMask)
            text.addAttribute(.font, value: bold, range: range)
        }
    }
}
