import ChamberPlatform
import Testing

@MainActor @Test func badgeClearsWhenNothingWaits() {
    var labels: [String?] = []
    let badge = DockBadge { labels.append($0) }
    badge.show(waiting: 0)
    badge.show(waiting: 3)
    badge.show(waiting: 1)
    badge.show(waiting: 0)
    #expect(labels == [nil, "3", "1", nil])
}
