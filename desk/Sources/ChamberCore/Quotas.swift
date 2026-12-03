import ChamberWire
import Foundation

/// How full a quota is, for the colour of its bar.
public enum QuotaLevel: Equatable, Sendable {
    case low, mid, high

    public init(percent: Double) {
        self = percent >= 90 ? .high : percent >= 70 ? .mid : .low
    }
}

/// One agent's quota in a line: its fullest window that still runs.
public struct QuotaBrief: Equatable, Sendable, Identifiable {
    public var agent: AgentKind
    public var name: String
    /// "25%", or a dash when no window's number is current.
    public var percent: String
    /// How much of the bar is filled, 0 to 1; nil leaves it empty.
    public var fill: Double?
    public var level: QuotaLevel
    /// The window and its reset: "5h · resets in 1h 20m".
    public var when: String

    public var id: String { agent.rawValue }
}

/// One window of a quota as the unfolded list shows it.
public struct QuotaWindowLine: Equatable, Sendable, Identifiable {
    public var id: String
    public var label: String
    public var percent: String
    public var fill: Double?
    public var level: QuotaLevel
    /// When it resets or did, if the agent says.
    public var note: String?
    /// Its reset has passed: the number is from the period before.
    public var stale: Bool

    public init(
        id: String, label: String, percent: String, fill: Double?, level: QuotaLevel, note: String?, stale: Bool
    ) {
        self.id = id
        self.label = label
        self.percent = percent
        self.fill = fill
        self.level = level
        self.note = note
        self.stale = stale
    }
}

/// One agent's quota in full.
public struct QuotaCard: Equatable, Sendable, Identifiable {
    public var agent: AgentKind
    public var name: String
    public var plan: String?
    /// "updated 4m ago".
    public var age: String?
    public var windows: [QuotaWindowLine]
    /// What its refresh button is called.
    public var refresh: String

    public var id: String { agent.rawValue }
}

/// The subscription limits the agents report, in the words the window shows.
public enum Quotas {
    /// Said for a number that is no longer true.
    public static let unknown = "—"
    public static let staleHelp = "Usage from before the reset; awaiting a new report"
    public static let awaiting = "awaiting update"

    private static let claudeWindows = [
        "five_hour": "5h window",
        "seven_day": "7d window",
        "seven_day_opus": "7d Opus",
        "seven_day_sonnet": "7d Sonnet",
    ]

    /// The name of a window: by its length when the agent tells it in
    /// minutes ("300m"), by Claude's names, or its own name in words.
    public static func windowLabel(_ window: QuotaWindow) -> String {
        if let status = window.status, status.hasSuffix("m") {
            let count = status.dropLast()
            if count.allSatisfy({ $0.isASCII && $0.isNumber }), let minutes = Int(count) {
                return "\(length(minutes)) window"
            }
        }
        return claudeWindows[window.name] ?? window.name.replacingOccurrences(of: "_", with: " ")
    }

    private static func length(_ minutes: Int) -> String {
        if minutes % 1440 == 0 { return "\(minutes / 1440)d" }
        if minutes % 60 == 0 { return "\(minutes / 60)h" }
        return "\(minutes)m"
    }

    /// The reset time has passed: the usage reported before it is old until
    /// fresh numbers arrive.
    public static func hasReset(_ resetsAt: Date?, now: Date) -> Bool {
        let time = stamp(resetsAt)
        return time > 0 && time <= now.timeIntervalSince1970
    }

    /// When a window resets, or how long ago it did.
    public static func resetLabel(_ resetsAt: Date?, now: Date) -> String? {
        let time = stamp(resetsAt)
        guard time > 0 else { return nil }
        let left = time - now.timeIntervalSince1970
        if left <= 0 {
            let ago = Int((-left / 60).rounded(.down))
            if ago < 1 { return "reset just now" }
            if ago < 60 { return "reset \(ago)m ago" }
            if ago < 1440 { return "reset \(ago / 60)h ago" }
            return "reset \(ago / 1440)d ago"
        }
        let minutes = max(1, Int((left / 60).rounded(.down)))
        let days = minutes / 1440
        let hours = minutes % 1440 / 60
        let rest = minutes % 60
        if days > 0 { return "resets in \(days)d" + (hours > 0 ? " \(hours)h" : "") }
        if hours > 0 { return "resets in \(hours)h" + (rest > 0 ? " \(rest)m" : "") }
        return "resets in \(rest)m"
    }

    public static func brief(of snapshot: QuotaSnapshot, now: Date) -> QuotaBrief {
        // Usage from an expired window cannot describe the new period.
        let current = (snapshot.windows ?? []).filter { !hasReset($0.resetsAt, now: now) }
        var fullest: QuotaWindow?
        for window in current where fullest.map({ window.usedPct > $0.usedPct }) ?? true { fullest = window }
        guard let fullest else {
            return QuotaBrief(
                agent: snapshot.agent, name: SessionList.agentName(snapshot.agent), percent: unknown, fill: nil,
                level: .low, when: awaiting)
        }
        let top = min(100, max(0, fullest.usedPct))
        var when = windowLabel(fullest)
        if when.hasSuffix(" window") { when.removeLast(" window".count) }
        if let reset = resetLabel(fullest.resetsAt, now: now) { when += " · \(reset)" }
        return QuotaBrief(
            agent: snapshot.agent, name: SessionList.agentName(snapshot.agent), percent: percent(top),
            fill: top / 100, level: QuotaLevel(percent: top), when: when)
    }

    public static func card(of snapshot: QuotaSnapshot, now: Date, calendar: Calendar = .current) -> QuotaCard {
        let name = SessionList.agentName(snapshot.agent)
        let age = RelativeTime.text(snapshot.updatedAt, now: now, calendar: calendar)
        let windows = (snapshot.windows ?? []).map { window in
            let stale = hasReset(window.resetsAt, now: now)
            let clipped = min(100, max(0, window.usedPct))
            let reset = resetLabel(window.resetsAt, now: now)
            return QuotaWindowLine(
                id: window.name, label: windowLabel(window), percent: stale ? unknown : percent(window.usedPct),
                fill: stale ? nil : clipped / 100, level: QuotaLevel(percent: stale ? 0 : clipped),
                note: reset.map { stale ? "\($0) · \(awaiting)" : $0 }, stale: stale)
        }
        return QuotaCard(
            agent: snapshot.agent, name: name, plan: snapshot.plan.flatMap { $0.isEmpty ? nil : $0 },
            age: age.isEmpty ? nil : "updated \(age)", windows: windows, refresh: "Refresh \(name) quotas")
    }

    private static func percent(_ value: Double) -> String {
        "\(Int(value.rounded()))%"
    }

    /// The list with a fresh report in the place of its agent's, or added.
    /// What the report leaves out stays as it was.
    public static func merged(_ list: [QuotaSnapshot], with report: QuotaSnapshot) -> [QuotaSnapshot] {
        guard let at = list.firstIndex(where: { $0.agent == report.agent }) else { return list + [report] }
        var next = list
        let old = list[at]
        next[at] = QuotaSnapshot(
            agent: report.agent, windows: report.windows ?? old.windows, plan: report.plan ?? old.plan,
            reached: report.reached ?? old.reached, updatedAt: report.updatedAt ?? old.updatedAt)
        return next
    }
}
