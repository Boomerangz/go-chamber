import AppKit
import ChamberCore
import ChamberWire
import SwiftUI
import os

/// The colours and sizes of DESIGN.md. One warm sheet, one soft ink, three
/// signal colours with one job each; light and dark keep the same roles.
enum Theme {
    /// The one sheet.
    static let paper = Color(nsColor: Paint.paper)
    /// Under a hovered row and behind output; never a panel.
    static let paper2 = Color(nsColor: Paint.paper2)
    /// Under the open row.
    static let paper3 = Color(nsColor: Paint.paper3)
    static let ink = Color(nsColor: Paint.ink)
    static let ink2 = Color(nsColor: Paint.ink2)
    static let ink3 = Color(nsColor: Paint.ink3)
    /// Hairlines between regions.
    static let rule = Color(nsColor: Paint.rule)
    /// The edge of a field; holds 3:1 on the sheet.
    static let ruleStrong = Color(nsColor: Paint.ruleStrong)
    /// Only what can be pressed, and focus.
    static let act = Color(nsColor: Paint.act)
    static let actInk = Color(nsColor: Paint.actInk)
    /// What needs the owner: the tone small paper figures are printed on.
    static let req = Color(nsColor: Paint.req)
    static let reqMark = Color(nsColor: Paint.reqMark)
    /// Behind what needs the owner.
    static let reqWash = reqMark.opacity(0.1)
    /// Under a chosen option.
    static let actWash = act.opacity(0.1)
    /// Under a destructive button the pointer is on.
    static let badWash = bad.opacity(0.08)
    /// Failure and destruction only.
    static let bad = Color(nsColor: Paint.bad)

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

extension Theme {
    /// The same colours and faces for what AppKit draws: the transcript is
    /// a text document, not a SwiftUI view.
    enum Paint {
        static let paper = NSColor(token: { $0.paper })
        static let paper2 = NSColor(token: { $0.paper2 })
        static let paper3 = NSColor(token: { $0.paper3 })
        static let ink = NSColor(token: { $0.ink })
        static let ink2 = NSColor(token: { $0.ink2 })
        static let ink3 = NSColor(token: { $0.ink3 })
        static let rule = NSColor(token: { $0.rule })
        static let ruleStrong = NSColor(token: { $0.ruleStrong })
        static let act = NSColor(token: { $0.act })
        static let bad = NSColor(token: { $0.bad })
        static let actInk = NSColor(token: { $0.actInk })
        static let req = NSColor(token: { $0.req })
        /// The mark of what needs the owner has its own tone on Chamber's
        /// light sheet.
        static let reqMark = NSColor(name: nil) { appearance in
            NSColor(hex: Theme.scheme.current.reqMark(dark: appearance.isDark))
        }

        static func sans(_ size: CGFloat, _ weight: NSFont.Weight = .regular) -> NSFont {
            .monospacedDigitSystemFont(ofSize: size, weight: weight)
        }

        @MainActor static func readingFont(_ family: String, size: CGFloat, bold: Bool = false) -> NSFont {
            if !family.isEmpty,
                let font = NSFontManager.shared.font(
                    withFamily: family,
                    traits: bold ? .boldFontMask : [], weight: bold ? 9 : 5, size: size)
            {
                return font
            }
            return sans(size, bold ? .semibold : .regular)
        }

        static func mono(_ size: CGFloat = 12) -> NSFont {
            NSFont(name: "PTMono-Regular", size: size) ?? .monospacedSystemFont(ofSize: size, weight: .regular)
        }
    }
}

/// The colour scheme every window reads its colours from. A colour asks
/// for it each time it is drawn, on whatever thread draws.
final class SchemeBox: Sendable {
    private let held = OSAllocatedUnfairLock(initialState: Schemes.chamber)

    var current: Scheme {
        get { held.withLock { $0 } }
        set { held.withLock { $0 = newValue } }
    }
}

extension Theme {
    static let scheme = SchemeBox()

    /// The hue an agent's mark takes when the owner asked for colour.
    static func hue(of agent: AgentKind) -> Color? {
        switch agent {
        case .claude: Color(nsColor: NSColor(hex: 0xc15f3c))
        case .codex: Color(nsColor: NSColor(hex: 0x16866d))
        case .opencode: Color(nsColor: NSColor(hex: 0x6977c9))
        case .native: Color(nsColor: NSColor(hex: 0xa36a20))
        case .unknown: nil
        }
    }
}

extension NSAppearance {
    var isDark: Bool { bestMatch(from: [.aqua, .darkAqua]) == .darkAqua }
}

extension NSColor {
    /// A colour of the scheme worn, on the sheet it is drawn on.
    convenience init(token: @escaping @Sendable (Palette) -> UInt32) {
        self.init(name: nil) { appearance in
            NSColor(hex: token(Theme.scheme.current.palette(dark: appearance.isDark)))
        }
    }

    /// A colour that follows the sheet it is drawn on, whatever the scheme.
    convenience init(light: UInt32, dark: UInt32) {
        self.init(name: nil) { appearance in
            NSColor(hex: appearance.isDark ? dark : light)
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
