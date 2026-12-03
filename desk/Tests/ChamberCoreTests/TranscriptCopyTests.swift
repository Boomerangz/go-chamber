import Testing

@testable import ChamberCore

// What the web client's Copy buttons take: a message, a reply, a command,
// what a tool was given and what it printed.

@Suite struct TakingARowToThePasteboard {
    private func offer(_ content: TranscriptRow.Content) -> CopyOffer? {
        TranscriptRow(id: "r", content: content).copy
    }

    @Test func whatWasSaidIsTakenAsItWasWritten() {
        #expect(
            offer(.user(text: "do **it**", images: [], viaMCP: false, folded: true))
                == CopyOffer(title: "Copy Message", text: "do **it**"))
        #expect(
            offer(.outgoing(text: "on its way", note: "sending"))
                == CopyOffer(title: "Copy Message", text: "on its way"))
        #expect(
            offer(.assistant(text: "# Done\n\n- one", streaming: false))
                == CopyOffer(title: "Copy Reply", text: "# Done\n\n- one"))
        #expect(offer(.plan(text: "1. first")) == CopyOffer(title: "Copy Plan", text: "1. first"))
        #expect(offer(.thinking(text: "so then")) == CopyOffer(title: "Copy Thinking", text: "so then"))
        #expect(offer(.error(keyword: "error", text: "boom")) == CopyOffer(title: "Copy Error", text: "boom"))
        #expect(offer(.question("Which one?")) == CopyOffer(title: "Copy Question", text: "Which one?"))
    }

    /// A reply still being written is half of what it will be.
    @Test func aReplyBeingWrittenIsNotOffered() {
        #expect(offer(.assistant(text: "so f", streaming: true)) == nil)
    }

    @Test func nothingIsOfferedWhereThereAreNoWords() {
        #expect(offer(.assistant(text: " \n", streaming: false)) == nil)
        let picture = TranscriptPicture(id: "a.png", state: .ready)
        #expect(offer(.user(text: "", images: [picture], viaMCP: false, folded: nil)) == nil)
        #expect(offer(.foot(keyword: nil, text: "$0.42")) == nil)
        #expect(offer(.thought(label: "Thought", preview: "so", streaming: false, open: false)) == nil)
        #expect(offer(.decision(keyword: "allowed", name: "Bash", denied: false, viaMCP: false, text: nil)) == nil)
    }

    @Test func aLineGivesWhatAMachineReads() {
        #expect(
            offer(.line(TranscriptLine(icon: .command, code: "make check")))
                == CopyOffer(title: "Copy Command", text: "make check"))
        #expect(
            offer(.line(TranscriptLine(icon: .file, code: "src/app.go")))
                == CopyOffer(title: "Copy Path", text: "src/app.go"))
        // A tool's name and a fold's count are not worth taking.
        #expect(offer(.line(TranscriptLine(icon: .tool, code: "Read"))) == nil)
        #expect(offer(.line(TranscriptLine(icon: .fold, words: "3 steps"))) == nil)
        #expect(offer(.line(TranscriptLine(icon: .command))) == nil)
    }

    @Test func aBlockIsCalledByWhatItHolds() {
        #expect(offer(.block(label: "Input", text: "{}", earlier: nil)) == CopyOffer(title: "Copy Input", text: "{}"))
        #expect(
            offer(.block(label: "Output", text: "ok", earlier: nil)) == CopyOffer(title: "Copy Output", text: "ok"))
        #expect(offer(.block(label: nil, text: "ok", earlier: nil)) == CopyOffer(title: "Copy Text", text: "ok"))
        // Opened whole, it is the whole.
        #expect(offer(.block(label: nil, text: "all", earlier: 0)) == CopyOffer(title: "Copy Text", text: "all"))
        // Cut to its end, it says that only what shows is taken.
        #expect(
            offer(.block(label: "Output", text: "tail", earlier: 12))
                == CopyOffer(title: "Copy Shown Lines", text: "tail"))
    }
}
