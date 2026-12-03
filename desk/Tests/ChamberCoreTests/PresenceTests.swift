import ChamberWire
import Testing

@testable import ChamberCore

@Suite struct WhereTheOwnerIs {
    @Test func aWindowSaysWhatItShowsAndWhetherTheOwnerIsAtIt() {
        var presence = Presence(client: "desk-1")
        #expect(presence.frame == PresenceFrame(type: "presence", client: "desk-1", visible: false, focused: false))
        presence.session = "s1"
        presence.attention = Attention(visible: true, focused: true)
        #expect(
            presence.frame
                == PresenceFrame(type: "presence", client: "desk-1", session: "s1", visible: true, focused: true))
    }

    @Test func aSessionIsWatchedOnlyInAWindowTheOwnerLooksAt() {
        var presence = Presence(client: "desk-1")
        presence.session = "s1"
        #expect(!presence.isWatching("s1"))
        presence.attention = Attention(visible: true, focused: false)
        #expect(!presence.isWatching("s1"))
        presence.attention = Attention(visible: true, focused: true)
        #expect(presence.isWatching("s1"))
        #expect(!presence.isWatching("s2"))
        // A key window nobody can see is not looked at.
        presence.attention = Attention(visible: false, focused: true)
        #expect(!presence.isWatching("s1"))
    }

    @Test func untilTheServerSaysTheOwnerMayBeAnywhere() {
        var presence = Presence(client: "desk-1")
        #expect(presence.isOwnersLast)
        presence.hear(PresenceFrame(type: "presence", active: ""))
        #expect(presence.isOwnersLast)
        presence.hear(PresenceFrame(type: "presence", active: "phone"))
        #expect(!presence.isOwnersLast)
        presence.hear(PresenceFrame(type: "presence", active: "desk-1"))
        #expect(presence.isOwnersLast)
        // A frame that names nobody changes nothing.
        presence.hear(PresenceFrame(type: "presence"))
        #expect(presence.isOwnersLast)
    }

    @Test func everyRunOfTheAppIsAClientOfItsOwn() {
        #expect(Presence().client != Presence().client)
        #expect(!Presence().client.isEmpty)
    }
}
