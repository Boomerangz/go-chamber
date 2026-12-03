import AppKit
import ChamberVM
import Foundation
import Testing

@testable import ChamberUI

/// What the composer makes of a pasteboard: the general one when pasting,
/// the drag's when dropping.
@MainActor @Suite struct WhatIsPastedOrDropped {
    private let png = Data(
        base64Encoded:
            "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNkYPhfDwAChwGA60e6kgAAAABJRU5ErkJggg==")!
    private let signature = Data([0x89, 0x50, 0x4E, 0x47])

    /// A pasteboard of the test's own, gone when it ends.
    private func board(_ fill: (NSPasteboard) -> Void) -> NSPasteboard {
        let board = NSPasteboard.withUniqueName()
        board.clearContents()
        fill(board)
        return board
    }

    private func folder() throws -> URL {
        let url = FileManager.default.temporaryDirectory.appending(path: "picked-\(UUID().uuidString)")
        try FileManager.default.createDirectory(at: url, withIntermediateDirectories: true)
        return url
    }

    @Test func aPictureByItselfIsTakenAsAPNG() throws {
        let copied = board { $0.setData(png, forType: .png) }
        defer { copied.releaseGlobally() }
        #expect(PickedFiles.has(copied))
        #expect(PickedFiles.read(copied) == [PickedFile(name: "pasted image", data: png, isImage: true)])

        // A screenshot comes as a TIFF, which the server does not take.
        let tiff = try #require(NSImage(data: png)?.tiffRepresentation)
        let shot = board { $0.setData(tiff, forType: .tiff) }
        defer { shot.releaseGlobally() }
        let read = PickedFiles.read(shot)
        #expect(read.count == 1)
        #expect(read.first?.data.prefix(4) == signature)
        #expect(read.first?.isImage == true)
    }

    @Test func wordsAloneAreNotFiles() {
        let copied = board { $0.setString("just words", forType: .string) }
        defer { copied.releaseGlobally() }
        #expect(!PickedFiles.has(copied))
        #expect(PickedFiles.read(copied).isEmpty)
    }

    @Test func filesAreReadByWhatTheyAre() throws {
        let folder = try folder()
        defer { try? FileManager.default.removeItem(at: folder) }
        let picture = folder.appending(path: "dot.png")
        let notes = folder.appending(path: "notes.txt")
        let scan = folder.appending(path: "scan.tiff")
        try png.write(to: picture)
        try Data("words".utf8).write(to: notes)
        try #require(NSImage(data: png)?.tiffRepresentation).write(to: scan)

        let copied = board { $0.writeObjects([picture as NSURL, notes as NSURL, scan as NSURL]) }
        defer { copied.releaseGlobally() }
        let read = PickedFiles.read(copied)
        #expect(read.map(\.name) == ["dot.png", "notes.txt", "scan.tiff"])
        #expect(read.map(\.isImage) == [true, false, true])
        #expect(read[0].data == png)
        // What is not a picture is not read at all.
        #expect(read[1].data.isEmpty)
        // A picture of another kind goes as a PNG.
        #expect(read[2].data.prefix(4) == signature)
    }

    @Test func aPictureThatCannotBeReadGoesAsItIsForTheServerToRefuse() throws {
        let folder = try folder()
        defer { try? FileManager.default.removeItem(at: folder) }
        let broken = folder.appending(path: "broken.heic")
        try Data("not a picture".utf8).write(to: broken)
        let read = PickedFiles.read(broken)
        #expect(read.isImage)
        #expect(read.data == Data("not a picture".utf8))
        // A file that is gone is an empty one.
        #expect(PickedFiles.read(folder.appending(path: "gone.png")).data.isEmpty)
    }
}
