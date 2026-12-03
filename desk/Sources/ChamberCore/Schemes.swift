import Foundation

/// The colours of one sheet: paper, ink, rules, and the three hues that mean
/// something.
public struct Palette: Equatable, Sendable {
    public var paper, paper2, paper3: UInt32
    public var ink, ink2, ink3: UInt32
    public var rule, ruleStrong: UInt32
    public var act, actInk: UInt32
    public var req, bad: UInt32

    public init(
        paper: UInt32, paper2: UInt32, paper3: UInt32, ink: UInt32, ink2: UInt32, ink3: UInt32, rule: UInt32,
        ruleStrong: UInt32, act: UInt32, actInk: UInt32, req: UInt32, bad: UInt32
    ) {
        self.paper = paper
        self.paper2 = paper2
        self.paper3 = paper3
        self.ink = ink
        self.ink2 = ink2
        self.ink3 = ink3
        self.rule = rule
        self.ruleStrong = ruleStrong
        self.act = act
        self.actInk = actInk
        self.req = req
        self.bad = bad
    }
}

/// A colour scheme: a pair of palettes, one for each sheet.
public struct Scheme: Equatable, Sendable, Identifiable {
    public var id: String
    public var name: String
    public var light: Palette
    public var dark: Palette

    public func palette(dark isDark: Bool) -> Palette {
        isDark ? dark : light
    }
}

/// The schemes on offer. Chamber is the client's own and comes first; the
/// others are the web client's, colour for colour.
public enum Schemes {
    public static let chamber = Scheme(
        id: "chamber", name: "Chamber",
        light: Palette(
            paper: 0xfaf9f6, paper2: 0xf1efea, paper3: 0xe7e4dd, ink: 0x2c2b27, ink2: 0x57554e, ink3: 0x68655e,
            rule: 0xe4e0d9, ruleStrong: 0x8c8780, act: 0x3550b8, actInk: 0xffffff, req: 0x8f5200, bad: 0xb3261e),
        dark: Palette(
            paper: 0x151412, paper2: 0x1b1a17, paper3: 0x23211e, ink: 0xd4cfc4, ink2: 0xa7a297, ink3: 0x8d887e,
            rule: 0x2a2825, ruleStrong: 0x6b665e, act: 0x9aa8e6, actInk: 0x151412, req: 0xe3a33a, bad: 0xf07a6a))

    public static let all: [Scheme] = [
        chamber,
        Scheme(
            id: "nord", name: "Nord",
            light: Palette(
                paper: 0xeceff4, paper2: 0xe5e9f0, paper3: 0xd8dee9, ink: 0x2e3440, ink2: 0x434c5e, ink3: 0x586378,
                rule: 0xd8dee9, ruleStrong: 0x8892a6, act: 0x3e6389, actInk: 0xeceff4, req: 0x8a5a00, bad: 0xa8343f),
            dark: Palette(
                paper: 0x2e3440, paper2: 0x343b49, paper3: 0x3b4252, ink: 0xd8dee9, ink2: 0xb4bccb, ink3: 0x97a2b7,
                rule: 0x434c5e, ruleStrong: 0x6b7790, act: 0x88c0d0, actInk: 0x2e3440, req: 0xebcb8b, bad: 0xe58791)),
        Scheme(
            id: "gruvbox", name: "Gruvbox",
            light: Palette(
                paper: 0xfbf1c7, paper2: 0xf2e5bc, paper3: 0xebdbb2, ink: 0x3c3836, ink2: 0x504945, ink3: 0x665c54,
                rule: 0xd5c4a1, ruleStrong: 0x928374, act: 0x076678, actInk: 0xfbf1c7, req: 0x8a5000, bad: 0x9d0006),
            dark: Palette(
                paper: 0x282828, paper2: 0x32302f, paper3: 0x3c3836, ink: 0xebdbb2, ink2: 0xbdae93, ink3: 0xa89984,
                rule: 0x45403d, ruleStrong: 0x7c6f64, act: 0x83a598, actInk: 0x282828, req: 0xfabd2f, bad: 0xff6650)),
        Scheme(
            id: "solarized", name: "Solarized",
            light: Palette(
                paper: 0xfdf6e3, paper2: 0xeee8d5, paper3: 0xe3dcc6, ink: 0x073642, ink2: 0x42585f, ink3: 0x586d74,
                rule: 0xe6dfc8, ruleStrong: 0x93a1a1, act: 0x1d6aa5, actInk: 0xfdf6e3, req: 0x7d5a00, bad: 0xbd2f2a),
            dark: Palette(
                paper: 0x002b36, paper2: 0x073642, paper3: 0x0d4250, ink: 0x9fb0b0, ink2: 0x93a1a1, ink3: 0x7e9296,
                rule: 0x124855, ruleStrong: 0x586e75, act: 0x4aa3e0, actInk: 0x002b36, req: 0xd4a017, bad: 0xee7570)),
        Scheme(
            id: "catppuccin", name: "Catppuccin",
            light: Palette(
                paper: 0xeff1f5, paper2: 0xe6e9ef, paper3: 0xccd0da, ink: 0x4c4f69, ink2: 0x5c5f77, ink3: 0x656880,
                rule: 0xdce0e8, ruleStrong: 0x9ca0b0, act: 0x1a5ae0, actInk: 0xeff1f5, req: 0x8f5400, bad: 0xc40d35),
            dark: Palette(
                paper: 0x1e1e2e, paper2: 0x181825, paper3: 0x313244, ink: 0xcdd6f4, ink2: 0xbac2de, ink3: 0x9399b2,
                rule: 0x2a2b3c, ruleStrong: 0x6c7086, act: 0x89b4fa, actInk: 0x1e1e2e, req: 0xf9e2af, bad: 0xf38ba8)),
        Scheme(
            id: "tokyo-night", name: "Tokyo Night",
            light: Palette(
                paper: 0xe1e2e7, paper2: 0xd5d6db, paper3: 0xc4c8da, ink: 0x343b58, ink2: 0x40476a, ink3: 0x4d5578,
                rule: 0xc8cad3, ruleStrong: 0x8990b3, act: 0x1f58c8, actInk: 0xe1e2e7, req: 0x7d5210, bad: 0xb53048),
            dark: Palette(
                paper: 0x1a1b26, paper2: 0x16161e, paper3: 0x292e42, ink: 0xc0caf5, ink2: 0xa9b1d6, ink3: 0x8089b3,
                rule: 0x24283b, ruleStrong: 0x565f89, act: 0x7aa2f7, actInk: 0x1a1b26, req: 0xe0af68, bad: 0xf7768e)),
        Scheme(
            id: "dracula", name: "Dracula",
            light: Palette(
                paper: 0xfffbeb, paper2: 0xf5f0dc, paper3: 0xebe5cc, ink: 0x1f1f1f, ink2: 0x3d3d3a, ink3: 0x5c5744,
                rule: 0xe3dcc2, ruleStrong: 0x9a9376, act: 0x644ac9, actInk: 0xfffbeb, req: 0x7a5300, bad: 0xcb3a2a),
            dark: Palette(
                paper: 0x282a36, paper2: 0x21222c, paper3: 0x343746, ink: 0xf8f8f2, ink2: 0xc9cad6, ink3: 0x9ea3c0,
                rule: 0x3a3d4f, ruleStrong: 0x6272a4, act: 0xbd93f9, actInk: 0x282a36, req: 0xffb86c, bad: 0xff7b7b)),
        Scheme(
            id: "rose-pine", name: "Rosé Pine",
            light: Palette(
                paper: 0xfaf4ed, paper2: 0xf2e9e1, paper3: 0xe8dfd6, ink: 0x575279, ink2: 0x5d5880, ink3: 0x6e6a86,
                rule: 0xe6dcd2, ruleStrong: 0x9893a5, act: 0x6b4f9a, actInk: 0xfaf4ed, req: 0x8f5509, bad: 0xa8405f),
            dark: Palette(
                paper: 0x191724, paper2: 0x1f1d2e, paper3: 0x26233a, ink: 0xe0def4, ink2: 0xc4c1da, ink3: 0x908caa,
                rule: 0x2a2740, ruleStrong: 0x6e6a86, act: 0xc4a7e7, actInk: 0x191724, req: 0xf6c177, bad: 0xeb6f92)),
    ]

    /// The scheme of that name, or Chamber for one this client does not have.
    public static func find(_ id: String) -> Scheme {
        all.first { $0.id == id } ?? chamber
    }
}
