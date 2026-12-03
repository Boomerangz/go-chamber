import ChamberWire
import Foundation
import Observation

public enum SessionChime: Sendable { case request, done }

@MainActor @Observable public final class SessionChimes {
    public var enabled: Bool {
        didSet {
            guard oldValue != enabled else { return }
            save(enabled)
            if enabled { ring(.done) }
        }
    }
    @ObservationIgnored private let save: (Bool) -> Void
    @ObservationIgnored private let play: (SessionChime) -> Void
    @ObservationIgnored private let now: () -> ContinuousClock.Instant
    @ObservationIgnored private var last: ContinuousClock.Instant?

    public init(
        enabled: Bool, save: @escaping (Bool) -> Void, play: @escaping (SessionChime) -> Void,
        now: @escaping () -> ContinuousClock.Instant = { .now }
    ) {
        self.enabled = enabled
        self.save = save
        self.play = play
        self.now = now
    }

    public func hear(_ event: EventType, audibleHere: Bool) {
        guard enabled && audibleHere else { return }
        switch event {
        case .turnEnded: ring(.done)
        case .requestOpened: ring(.request)
        default: break
        }
    }

    private func ring(_ chime: SessionChime) {
        let instant = now()
        if let last, last.duration(to: instant) < .milliseconds(600) { return }
        self.last = instant
        play(chime)
    }
}
