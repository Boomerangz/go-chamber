import Foundation

/// A coarse age of an activity time, for the dividers of a session list.
public enum ActivityBucket: Sendable, Equatable {
    case today, yesterday, thisWeek, thisMonth, older

    public init(_ date: Date?, now: Date, calendar: Calendar = .current) {
        let time = stamp(date)
        guard time > 0 else {
            self = .older
            return
        }
        let start = calendar.startOfDay(for: now).timeIntervalSince1970
        let day: TimeInterval = 86_400
        self =
            switch time {
            case start...: .today
            case (start - day)...: .yesterday
            case (start - 6 * day)...: .thisWeek
            case (start - 30 * day)...: .thisMonth
            default: .older
            }
    }
}

/// How long ago something happened, in a few characters.
public enum RelativeTime {
    public static func text(_ date: Date?, now: Date, calendar: Calendar = .current, locale: Locale = .current)
        -> String
    {
        let time = stamp(date)
        guard time > 0, let date else { return "" }
        let minutes = Int(((now.timeIntervalSince1970 - time) / 60).rounded(.down))
        if minutes < 1 { return "just now" }
        if minutes < 60 { return "\(minutes)m ago" }
        let hours = minutes / 60
        if hours < 24 { return "\(hours)h ago" }
        let days = hours / 24
        if days < 7 { return "\(days)d ago" }
        var style = Date.FormatStyle(locale: locale, calendar: calendar, timeZone: calendar.timeZone)
            .month(.abbreviated).day()
        if calendar.component(.year, from: date) != calendar.component(.year, from: now) { style = style.year() }
        return date.formatted(style)
    }
}

/// A piece of a search snippet: plain text or a match.
public struct SnippetPart: Equatable, Sendable {
    public var text: String
    public var match: Bool

    public init(text: String, match: Bool) {
        self.text = text
        self.match = match
    }
}

public enum SearchSnippet {
    /// Splits a snippet into plain and matched text; the server marks
    /// matches with [[ and ]].
    public static func parts(_ snippet: String) -> [SnippetPart] {
        var parts: [SnippetPart] = []
        var rest = snippet[...]
        while let open = rest.range(of: "[["), let close = rest.range(of: "]]", range: open.upperBound..<rest.endIndex)
        {
            if open.lowerBound > rest.startIndex {
                parts.append(SnippetPart(text: String(rest[..<open.lowerBound]), match: false))
            }
            parts.append(SnippetPart(text: String(rest[open.upperBound..<close.lowerBound]), match: true))
            rest = rest[close.upperBound...]
        }
        if !rest.isEmpty { parts.append(SnippetPart(text: String(rest), match: false)) }
        return parts
    }
}
