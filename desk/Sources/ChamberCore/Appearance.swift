import Foundation

/// The owner's reading setup: the sheet, its colours, the transcript's type
/// size and its measure, and whether the agents' marks take a hue.
public struct Appearance: Equatable, Sendable, Codable {
    /// Light, dark, or whichever the system is on.
    public enum Sheet: String, Sendable, CaseIterable {
        case system, light, dark

        public var word: String {
            switch self {
            case .system: "System"
            case .light: "Light"
            case .dark: "Dark"
            }
        }
    }

    /// The size the transcript is read at.
    public enum TextSize: String, Sendable, CaseIterable {
        case small
        case standard = "default"
        case large

        public var word: String {
            switch self {
            case .small: "Small"
            case .standard: "Default"
            case .large: "Large"
            }
        }

        /// In points.
        public var points: Double {
            switch self {
            case .small: 14
            case .standard: 15
            case .large: 16
            }
        }
    }

    public enum AgentIcons: String, Sendable, CaseIterable {
        case mono, color

        public var word: String {
            switch self {
            case .mono: "Monochrome"
            case .color: "Color"
            }
        }
    }

    public var sheet: Sheet = .system
    /// The id of the colour scheme within the sheet.
    public var scheme: String = Schemes.chamber.id
    public var text: TextSize = .standard
    /// The transcript runs past the reading measure.
    public var wide = false
    public var pointSize: Int?
    public var readingPoints: Int { pointSize ?? Int(text.points) }
    public var fontFamily = ""
    public var lineSpacing = 0
    public var padding = 20
    public var interfaceZoom = 100

    public static let pointSizes = 10...64
    public static let lineSpacings = 0...32
    public static let paddings = 0...96
    public static let zooms = 75...200
    public var agentIcons: AgentIcons = .mono

    public init() {}

    /// The colours of the scheme chosen.
    public var colours: Scheme { Schemes.find(scheme) }

    /// The sheet is the dark one: by the owner's choice, or the system's
    /// when it is left to it.
    public func isDark(system: Bool) -> Bool {
        sheet == .system ? system : sheet == .dark
    }

    // The keys are the web client's, so the two setups read alike.
    private enum CodingKeys: String, CodingKey {
        case sheet = "theme"
        case scheme, text, wide, agentIcons, pointSize, fontFamily, lineSpacing, padding, interfaceZoom
    }

    /// Reads what was kept. A value this client does not know is left at
    /// its default: a setup kept by a newer client still opens.
    public init(from decoder: any Decoder) throws {
        let kept = try decoder.container(keyedBy: CodingKeys.self)
        func word(_ key: CodingKeys) -> String? { try? kept.decode(String.self, forKey: key) }
        sheet = word(.sheet).flatMap(Sheet.init) ?? .system
        scheme = Schemes.find(word(.scheme) ?? "").id
        text = word(.text).flatMap(TextSize.init) ?? .standard
        func number(_ key: CodingKeys, in bounds: ClosedRange<Int>) -> Int? {
            guard let n = try? kept.decode(Int.self, forKey: key) else { return nil }
            return min(bounds.upperBound, max(bounds.lowerBound, n))
        }
        pointSize = number(.pointSize, in: Self.pointSizes)
        fontFamily = word(.fontFamily) ?? ""
        lineSpacing = number(.lineSpacing, in: Self.lineSpacings) ?? 0
        padding = number(.padding, in: Self.paddings) ?? 20
        interfaceZoom = number(.interfaceZoom, in: Self.zooms) ?? 100
        wide = (try? kept.decode(Bool.self, forKey: .wide)) ?? false
        agentIcons = word(.agentIcons).flatMap(AgentIcons.init) ?? .mono
    }

    public func encode(to encoder: any Encoder) throws {
        var kept = encoder.container(keyedBy: CodingKeys.self)
        try kept.encode(sheet.rawValue, forKey: .sheet)
        try kept.encode(scheme, forKey: .scheme)
        try kept.encode(text.rawValue, forKey: .text)
        try kept.encodeIfPresent(pointSize, forKey: .pointSize)
        try kept.encode(fontFamily, forKey: .fontFamily)
        try kept.encode(lineSpacing, forKey: .lineSpacing)
        try kept.encode(padding, forKey: .padding)
        try kept.encode(interfaceZoom, forKey: .interfaceZoom)
        try kept.encode(wide, forKey: .wide)
        try kept.encode(agentIcons.rawValue, forKey: .agentIcons)
    }
}

extension Scheme {
    /// The tone of the mark of what needs the owner. Chamber prints it a
    /// step lighter than its amber words on the light sheet; the other
    /// schemes have one amber.
    public func reqMark(dark isDark: Bool) -> UInt32 {
        id == Schemes.chamber.id && !isDark ? 0xb86a00 : palette(dark: isDark).req
    }
}
