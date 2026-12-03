import ChamberWire
import Foundation
import Testing

@testable import ChamberCore

// The pictures the owner sent with a message: .item-images of the web client.

private func said(_ id: String, _ kind: ItemKind = .userMessage, images: [String]? = nil) -> Item {
    Item(id: id, sessionId: "s1", turnId: "t1", kind: kind, status: .completed, text: id, images: images)
}

private func chat(_ items: Item...) -> ChatState {
    var state = ChatState()
    for (index, item) in items.enumerated() {
        state.apply(Event(seq: index + 1, sessionId: "s1", type: .itemUpdated, item: item))
    }
    return state
}

@Suite struct PicturesOfAMessage {
    @Test func aPictureIsSetNoWiderOrTallerThanItsBox() {
        // A screenshot keeps its shape.
        #expect(PictureFrame.thumb(width: 1440, height: 900) == PictureSize(width: 120, height: 75))
        // A tall one is cut to the box.
        #expect(PictureFrame.thumb(width: 900, height: 1440) == PictureSize(width: 120, height: 120))
        // A small one is not blown up,
        #expect(PictureFrame.thumb(width: 40, height: 30) == PictureSize(width: 40, height: 30))
        // but stays large enough to press.
        #expect(PictureFrame.thumb(width: 1, height: 1) == PictureSize(width: 24, height: 24))
        #expect(PictureFrame.thumb(width: 2000, height: 20) == PictureSize(width: 120, height: 24))
    }

    @Test func aPictureOfNoSizeTakesTheBoxOfOneNotHereYet() {
        #expect(PictureFrame.waiting == PictureSize(width: 120, height: 90))
        #expect(PictureFrame.thumb(width: 0, height: 10) == PictureFrame.waiting)
        #expect(PictureFrame.thumb(width: 10, height: 0) == PictureFrame.waiting)
    }

    @Test func theOwnersPicturesAreListedAsTheyWereSent() {
        let talk = chat(
            said("u1", images: ["a", "b"]), said("a1", .assistantMessage), said("u2"), said("u3", images: ["c"]),
            // Sent again, a picture is the same picture.
            said("u4", images: ["a"]))
        #expect(talk.pictures == ["a", "b", "c"])
        #expect(ChatState().pictures.isEmpty)
    }

    @Test func aRowSaysHowFarEachPictureGot() {
        let talk = chat(said("u1", images: ["a", "b", "c"]))
        let rows = TranscriptRows.rows(of: talk, options: .init(pictures: ["a": .ready, "b": .failed]))
        #expect(
            rows[0].content
                == .user(
                    text: "u1",
                    images: [
                        TranscriptPicture(id: "a", state: .ready), TranscriptPicture(id: "b", state: .failed),
                        // Nobody has asked for it yet: it is on its way.
                        TranscriptPicture(id: "c", state: .waiting),
                    ], viaMCP: false, folded: nil))
    }
}
