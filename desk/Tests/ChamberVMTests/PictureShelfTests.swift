import ChamberCore
import ChamberWire
import Foundation
import Testing

@testable import ChamberVM

/// A server's pictures, answered by the test.
@MainActor
final class ScriptedPictures: PictureSource {
    struct Call: Equatable {
        var id: String
        var session: SessionID
    }

    struct Refusal: Error {}

    private(set) var calls: [Call] = []
    private var waits: [CheckedContinuation<Data, any Error>] = []

    func picture(_ id: String, of session: SessionID) async throws -> Data {
        calls.append(Call(id: id, session: session))
        return try await withCheckedThrowingContinuation { waits.append($0) }
    }

    func give(_ bytes: String) {
        waits.removeFirst().resume(returning: Data(bytes.utf8))
    }

    func refuse() {
        waits.removeFirst().resume(throwing: Refusal())
    }
}

@MainActor @Suite struct ThePicturesOfATalk {
    let source = ScriptedPictures()

    private func call(_ id: String, _ session: SessionID = "s1") -> ScriptedPictures.Call {
        ScriptedPictures.Call(id: id, session: session)
    }

    /// The end of a talk is what is read.
    @Test func picturesComeOneAtATimeTheLatestFirst() async throws {
        let shelf = PictureShelf(source: source)
        #expect(shelf.states.isEmpty)
        shelf.want(["a", "b"], of: "s1")
        #expect(shelf.states == ["a": .waiting, "b": .waiting])
        try await eventually("the last is asked for") { source.calls == [call("b")] }
        source.give("B")
        try await eventually("the last is here") { shelf.states["b"] == .ready }
        #expect(shelf.thumb("b") == Data("B".utf8))
        #expect(shelf.thumb("a") == nil)
        try await eventually("the first is asked for") { source.calls == [call("b"), call("a")] }
        source.refuse()
        try await eventually("the first failed") { shelf.states["a"] == .failed }
        #expect(shelf.thumb("a") == nil)
    }

    @Test func aPictureIsAskedForOnce() async throws {
        let shelf = PictureShelf(source: source)
        shelf.want(["a"], of: "s1")
        shelf.want(["a"], of: "s1")
        try await eventually("asked") { source.calls.count == 1 }
        source.give("A")
        try await eventually("here") { shelf.states["a"] == .ready }
        shelf.want(["a"], of: "s1")
        shelf.want([], of: "s1")
        for _ in 0..<20 { await Task.yield() }
        #expect(source.calls == [call("a")])
    }

    @Test func whatIsWantedMeanwhileJoinsTheQueue() async throws {
        let shelf = PictureShelf(source: source)
        shelf.want(["a"], of: "s1")
        try await eventually("asked") { source.calls == [call("a")] }
        shelf.want(["b", "c"], of: "s2")
        source.give("A")
        try await eventually("the latest next") { source.calls == [call("a"), call("c", "s2")] }
        source.give("C")
        try await eventually("then the one before") { source.calls.last == call("b", "s2") }
        source.give("B")
        try await eventually("all here") { shelf.states == ["a": .ready, "b": .ready, "c": .ready] }
        // The queue was emptied: the next one starts it again.
        shelf.want(["d"], of: "s1")
        try await eventually("asked again") { source.calls.last == call("d") }
    }

    /// The window keeps a small picture, not the megabytes that were sent.
    @Test func whatIsKeptIsTheSmallPicture() async throws {
        let shelf = PictureShelf(source: source) { whole in
            whole == Data("no picture".utf8) ? nil : Data("small ".utf8) + whole
        }
        shelf.want(["a", "b"], of: "s1")
        try await eventually("asked") { source.calls.count == 1 }
        source.give("B")
        try await eventually("here") { shelf.states["b"] == .ready }
        #expect(shelf.thumb("b") == Data("small B".utf8))
        try await eventually("asked") { source.calls.count == 2 }
        source.give("no picture")
        try await eventually("what cannot be read has failed") { shelf.states["a"] == .failed }
    }

    @Test func aFailedPictureIsTriedAgainWhenToldTo() async throws {
        let shelf = PictureShelf(source: source)
        shelf.want(["a", "b"], of: "s1")
        try await eventually("asked") { source.calls.count == 1 }
        source.give("B")
        try await eventually("asked") { source.calls.count == 2 }
        source.refuse()
        try await eventually("failed") { shelf.states["a"] == .failed }
        shelf.want(["a"], of: "s1")
        shelf.tryAgain()
        // What is here stays; what failed is as if never asked for.
        #expect(shelf.states == ["b": .ready])
        shelf.want(["a", "b"], of: "s1")
        try await eventually("asked anew") { source.calls == [call("b"), call("a"), call("a")] }
        source.give("A")
        try await eventually("here") { shelf.states["a"] == .ready }
    }

    @Test func aWindowWithoutPicturesFailsThem() async throws {
        let shelf = PictureShelf(source: NoPictures())
        shelf.want(["a"], of: "s1")
        try await eventually("failed") { shelf.states["a"] == .failed }
    }
}

@MainActor @Suite struct LookingAtASentPicture {
    let source = ScriptedPictures()

    @Test func itIsShownWholeUnderWhatItIs() async throws {
        let viewer = FileViewerModel(picture: "p1.png", session: "s1", pictures: source)
        #expect(viewer.title == "attached image")
        #expect(viewer.kind == .image)
        #expect(viewer.attached)
        #expect(viewer.line == nil)
        #expect(viewer.phase == .loading)
        let loading = Task { await viewer.load() }
        try await eventually("asked") { source.calls == [ScriptedPictures.Call(id: "p1.png", session: "s1")] }
        source.give("PNG")
        await loading.value
        #expect(viewer.phase == .image(Data("PNG".utf8)))
    }

    @Test func aPictureThatDoesNotComeSaysSo() async throws {
        let viewer = FileViewerModel(picture: "p1.png", session: "s1", pictures: source)
        let loading = Task { await viewer.load() }
        try await eventually("asked") { source.calls.count == 1 }
        source.refuse()
        await loading.value
        guard case .failed = viewer.phase else {
            Issue.record("\(viewer.phase)")
            return
        }
    }

    @Test func aFileOfTheFolderIsNotAttached() throws {
        let file = try #require(FileViewerModel(link: "a.png", session: "s1", folder: nil, files: NoFiles()))
        #expect(!file.attached)
    }
}
