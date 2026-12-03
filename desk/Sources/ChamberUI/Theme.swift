import AppKit
import SwiftUI

/// The colours and sizes of DESIGN.md. One warm sheet, one soft ink, three
/// signal colours with one job each; light and dark keep the same roles.
enum Theme {
    /// The one sheet.
    static let paper = Color(light: 0xfaf9f6, dark: 0x151412)
    /// Under a hovered row and behind output; never a panel.
    static let paper2 = Color(light: 0xf1efea, dark: 0x1b1a17)
    /// Under the open row.
    static let paper3 = Color(light: 0xe7e4dd, dark: 0x23211e)
    static let ink = Color(light: 0x2c2b27, dark: 0xd4cfc4)
    static let ink2 = Color(light: 0x57554e, dark: 0xa7a297)
    static let ink3 = Color(light: 0x68655e, dark: 0x8d887e)
    /// Hairlines between regions.
    static let rule = Color(light: 0xe4e0d9, dark: 0x2a2825)
    /// The edge of a field; holds 3:1 on the sheet.
    static let ruleStrong = Color(light: 0x8c8780, dark: 0x6b665e)
    /// Only what can be pressed, and focus.
    static let act = Color(light: 0x3550b8, dark: 0x9aa8e6)
    static let actInk = Color(light: 0xffffff, dark: 0x151412)
    /// What needs the owner: the tone small paper figures are printed on.
    static let req = Color(light: 0x8f5200, dark: 0xe3a33a)
    static let reqMark = Color(light: 0xb86a00, dark: 0xe3a33a)
    /// Behind what needs the owner.
    static let reqWash = reqMark.opacity(0.1)
    /// Under a chosen option.
    static let actWash = act.opacity(0.1)
    /// Under a destructive button the pointer is on.
    static let badWash = bad.opacity(0.08)
    /// Failure and destruction only.
    static let bad = Color(light: 0xb3261e, dark: 0xf07a6a)

    static let corner: CGFloat = 6

    /// The steps of the type scale the chrome uses.
    enum Size {
        static let display: CGFloat = 26
        static let title: CGFloat = 18
        static let body: CGFloat = 14
        static let small: CGFloat = 13
        static let meta: CGFloat = 12
        static let label: CGFloat = 11.5
        static let mark: CGFloat = 11
    }

    static func sans(_ size: CGFloat, _ weight: Font.Weight = .regular) -> Font {
        .system(size: size, weight: weight).monospacedDigit()
    }

    /// PT Mono is for what a machine reads: commands, paths, diffs.
    static func mono(_ size: CGFloat = 12) -> Font {
        NSFont(name: "PTMono-Regular", size: size) != nil
            ? .custom("PTMono-Regular", fixedSize: size) : .system(size: size, design: .monospaced)
    }
}

extension Color {
    init(light: UInt32, dark: UInt32) {
        self.init(nsColor: NSColor(light: light, dark: dark))
    }
}

extension Theme {
    /// The same colours and faces for what AppKit draws: the transcript is
    /// a text document, not a SwiftUI view.
    enum Paint {
        static let paper = NSColor(light: 0xfaf9f6, dark: 0x151412)
        static let paper2 = NSColor(light: 0xf1efea, dark: 0x1b1a17)
        static let paper3 = NSColor(light: 0xe7e4dd, dark: 0x23211e)
        static let ink = NSColor(light: 0x2c2b27, dark: 0xd4cfc4)
        static let ink2 = NSColor(light: 0x57554e, dark: 0xa7a297)
        static let ink3 = NSColor(light: 0x68655e, dark: 0x8d887e)
        static let rule = NSColor(light: 0xe4e0d9, dark: 0x2a2825)
        static let ruleStrong = NSColor(light: 0x8c8780, dark: 0x6b665e)
        static let act = NSColor(light: 0x3550b8, dark: 0x9aa8e6)
        static let bad = NSColor(light: 0xb3261e, dark: 0xf07a6a)

        static func sans(_ size: CGFloat, _ weight: NSFont.Weight = .regular) -> NSFont {
            .monospacedDigitSystemFont(ofSize: size, weight: weight)
        }

        static func mono(_ size: CGFloat = 12) -> NSFont {
            NSFont(name: "PTMono-Regular", size: size) ?? .monospacedSystemFont(ofSize: size, weight: .regular)
        }
    }
}

extension NSColor {
    /// A colour that follows the sheet it is drawn on.
    convenience init(light: UInt32, dark: UInt32) {
        self.init(name: nil) { appearance in
            NSColor(hex: appearance.bestMatch(from: [.aqua, .darkAqua]) == .darkAqua ? dark : light)
        }
    }

    convenience init(hex: UInt32) {
        self.init(
            srgbRed: CGFloat((hex >> 16) & 0xff) / 255, green: CGFloat((hex >> 8) & 0xff) / 255,
            blue: CGFloat(hex & 0xff) / 255, alpha: 1)
    }
}

private struct MarksHoldStill: EnvironmentKey {
    static let defaultValue = false
}

extension EnvironmentValues {
    /// Nothing breathes or turns: for a picture of a view, and for an owner
    /// who asked for less motion.
    var marksHoldStill: Bool {
        get { self[MarksHoldStill.self] }
        set { self[MarksHoldStill.self] = newValue }
    }
}
