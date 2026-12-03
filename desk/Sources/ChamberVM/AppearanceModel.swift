import ChamberCore
import Foundation
import Observation

/// Where the reading setup is kept between launches.
@MainActor
public protocol AppearanceKeeper: AnyObject {
    var appearance: Appearance { get set }
}

/// Remembers for as long as the app runs.
@MainActor
public final class MemoryAppearance: AppearanceKeeper {
    public var appearance = Appearance()

    public init() {}
}

/// The owner's reading setup for every window: what is chosen is kept at
/// once and told to whoever dresses the app.
@MainActor @Observable
public final class AppearanceModel {
    public var appearance: Appearance {
        didSet {
            guard appearance != oldValue else { return }
            keeper.appearance = appearance
            changed?(appearance)
        }
    }

    /// Called with every new setup.
    @ObservationIgnored public var changed: (@MainActor (Appearance) -> Void)?
    @ObservationIgnored private let keeper: any AppearanceKeeper

    public init(keeper: any AppearanceKeeper = MemoryAppearance()) {
        self.keeper = keeper
        appearance = keeper.appearance
    }

    /// The colour schemes on offer, Chamber first.
    public var schemes: [Scheme] { Schemes.all }
}
