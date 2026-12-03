import ChamberVM
import ChamberWire
import Foundation
import Testing

@MainActor @Test func chimesRespectPreferencePresenceAndBursts() {
    var saved = false
    var played: [SessionChime] = []
    var now = ContinuousClock.now
    let sound = SessionChimes(enabled: false, save: { saved = $0 }, play: { played.append($0) }, now: { now })
    sound.hear(.turnEnded, audibleHere: true)
    #expect(played.isEmpty)
    sound.enabled = true
    #expect(saved && played == [.done])
    now += .seconds(1)
    sound.hear(.requestOpened, audibleHere: false)
    sound.hear(.itemUpdated, audibleHere: true)
    #expect(played == [.done])
    sound.hear(.requestOpened, audibleHere: true)
    sound.hear(.turnEnded, audibleHere: true)
    #expect(played == [.done, .request])
    now += .seconds(1)
    sound.hear(.turnEnded, audibleHere: true)
    sound.enabled = false
    now += .seconds(1)
    sound.hear(.requestOpened, audibleHere: true)
    #expect(!saved && played == [.done, .request, .done])
}
