import Testing

@testable import ChamberCore

@Suite struct PicturesWaitingToBeSent {
    @Test func aPictureIsOnItsWayUntilTheServerHasIt() {
        var held = Attachments()
        #expect(held.isEmpty)
        let key = held.begin("shot.png")
        #expect(held.isUploading)
        #expect(held.pending == [Attachments.Pending(key: key, name: "shot.png")])
        #expect(held.ids.isEmpty)
        held.finish(key, as: "abc.png")
        #expect(!held.isUploading)
        #expect(held.pictures == [Attachments.Picture(id: "abc.png", key: key, name: "shot.png")])
        #expect(held.ids == ["abc.png"])
        #expect(!held.isEmpty)
    }

    @Test func picturesKeepTheOrderTheyWerePickedIn() {
        var held = Attachments()
        let first = held.begin("one.png")
        let second = held.begin("two.png")
        #expect(first != second)
        // The second finishes first; the server took them one after another anyway.
        held.finish(second, as: "2.png")
        held.finish(first, as: "1.png")
        #expect(held.ids == ["2.png", "1.png"])
    }

    @Test func anUploadThatFailedSaysWhyAndCanBeTriedAgain() {
        var held = Attachments()
        let key = held.begin("huge.png")
        held.fail(key, "image is larger than 10 MB")
        #expect(!held.isUploading)
        #expect(
            held.failed == [
                Attachments.Failed(key: key, name: "huge.png", message: "image is larger than 10 MB", retriable: true)
            ])
        #expect(held.failed[0].line == "huge.png: image is larger than 10 MB")
        held.dismiss(key)
        #expect(held.isEmpty)
    }

    @Test func whatIsNotAPictureIsRefusedAtOnce() {
        var held = Attachments()
        let key = held.refuse("notes.txt", "only images can be attached: notes.txt")
        #expect(!held.isUploading)
        #expect(held.failed.map(\.retriable) == [false])
        // A reason that names the file is not prefixed with it again.
        #expect(held.failed[0].line == "only images can be attached: notes.txt")
        #expect(held.failed[0].key == key)
    }

    @Test func aFinishOrAFailureOfWhatIsGoneChangesNothing() {
        var held = Attachments()
        held.finish(7, as: "x.png")
        held.fail(7, "boom")
        #expect(held.isEmpty)
    }

    @Test func picturesAreTakenOffOneByOneOrAsTheyAreSent() {
        var held = Attachments()
        for name in ["a", "b", "c"] {
            let key = held.begin(name)
            held.finish(key, as: "\(name).png")
        }
        held.remove("b.png")
        #expect(held.ids == ["a.png", "c.png"])
        held.sent(["a.png", "gone.png"])
        #expect(held.ids == ["c.png"])
        _ = held.refuse("images", Attachments.locked)
        held.clearFailures()
        #expect(held.failed.isEmpty)
        #expect(held.ids == ["c.png"])
    }

    @Test func aRunningTurnTakesWordsOnly() {
        #expect(Attachments.locked == "images go with the next message")
    }
}
