import ChamberCore
import ChamberVM
import Foundation

/// The reading setup in the app's settings: one for every server, since it
/// is about the owner's eyes and not about what is read.
@MainActor
public final class AppearanceStore: AppearanceKeeper {
    private let defaults: UserDefaults
    private static let key = "appearance"

    public init(defaults: UserDefaults = .standard) {
        self.defaults = defaults
    }

    public var appearance: Appearance {
        get {
            guard let kept = defaults.data(forKey: Self.key),
                let setup = try? JSONDecoder().decode(Appearance.self, from: kept)
            else { return Appearance() }
            return setup
        }
        set {
            // The defaults leave nothing behind.
            guard newValue != Appearance(), let kept = try? JSONEncoder().encode(newValue) else {
                defaults.removeObject(forKey: Self.key)
                return
            }
            defaults.set(kept, forKey: Self.key)
        }
    }
}
