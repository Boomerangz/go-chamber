import AppKit
import ChamberCore
import Testing

@testable import ChamberUI

// Find looks in what is read, wherever the keyboard is: the composer has it
// nearly always, and nobody searches a message they are writing.

@MainActor @Suite struct FindingInWhatIsRead {
    private func talk() -> TranscriptDocumentView {
        let view = TranscriptDocumentView(frame: NSRect(x: 0, y: 0, width: 800, height: 400))
        view.show([TranscriptRow(id: "a", content: .assistant(text: "The pty is closed first.", streaming: false))])
        view.layoutSubtreeIfNeeded()
        return view
    }

    private func file() -> CodeSheetView {
        let view = CodeSheetView(frame: NSRect(x: 0, y: 0, width: 600, height: 300))
        view.show("package pty\n", marked: nil)
        view.layoutSubtreeIfNeeded()
        return view
    }

    @Test func withNothingToReadThereIsNowhereToLook() {
        let finds = FindTargets()
        #expect(finds.target == nil)
        // Asked anyway, it does nothing.
        finds.perform(.showFindInterface)
    }

    @Test func anOpenFileIsSearchedBeforeTheTalk() {
        let finds = FindTargets()
        let talk = talk()
        let file = file()
        finds.talk = talk.textView
        #expect(finds.target === talk.textView)
        finds.file = file.textView
        #expect(finds.target === file.textView)
        // The file was closed: the talk again.
        finds.forget(file.textView)
        #expect(finds.target === talk.textView)
        // Forgetting what is not held changes nothing.
        finds.forget(file.textView)
        #expect(finds.target === talk.textView)
        finds.forget(talk.textView)
        #expect(finds.target == nil)
    }

    /// SwiftUI may set the next view before it takes the last one away.
    @Test func aViewIsATargetWhileItIsShown() {
        let finds = FindTargets()
        let talk = talk()
        let next = self.talk()
        let file = file()
        let first = FindHold()
        let second = FindHold()
        let third = FindHold()
        first.hold(talk.textView, in: finds, asFile: false)
        second.hold(file.textView, in: finds, asFile: true)
        #expect(finds.target === file.textView)
        second.letGo()
        #expect(finds.target === talk.textView)
        third.hold(next.textView, in: finds, asFile: false)
        first.letGo()
        #expect(finds.target === next.textView)
        third.letGo()
        #expect(finds.target == nil)
        // A view outside a workspace is held by nobody.
        FindHold().hold(talk.textView, in: nil, asFile: false)
        FindHold().letGo()
        #expect(finds.target == nil)
    }

    @Test func findOpensTheBarOverWhatIsSearched() {
        let finds = FindTargets()
        let talk = talk()
        let file = file()
        finds.talk = talk.textView
        finds.perform(.showFindInterface)
        #expect(talk.scrollView.isFindBarVisible)
        finds.perform(.hideFindInterface)
        #expect(!talk.scrollView.isFindBarVisible)

        finds.file = file.textView
        finds.perform(.showFindInterface)
        #expect(file.scrollView.isFindBarVisible)
        #expect(!talk.scrollView.isFindBarVisible)
    }

    /// The four of the Edit menu's Find, with the keys every Mac app gives
    /// them.
    @Test func theMenuHasTheSystemsFourCommands() {
        #expect(FindCommands.all.map(\.title) == ["Find…", "Find Next", "Find Previous", "Use Selection for Find"])
        #expect(FindCommands.all.map(\.key) == ["f", "g", "g", "e"])
        #expect(FindCommands.all.map(\.shift) == [false, false, true, false])
        #expect(
            FindCommands.all.map(\.action) == [.showFindInterface, .nextMatch, .previousMatch, .setSearchString])
    }
}
