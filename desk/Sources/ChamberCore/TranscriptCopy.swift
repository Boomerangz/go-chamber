/// Something of the transcript the reader can take whole to the pasteboard,
/// and what a menu calls it.
public struct CopyOffer: Equatable, Sendable {
    public var title: String
    public var text: String

    public init(title: String, text: String) {
        self.title = title
        self.text = text
    }
}

extension TranscriptRow {
    /// What the row gives whole: a message or a reply as it was written, a
    /// command, what a tool was given or printed. A selection takes what is
    /// set on the page; this takes the source.
    public var copy: CopyOffer? {
        switch content {
        case .user(let text, _, _, _), .outgoing(let text, _):
            offer("Copy Message", text)
        case .assistant(let text, let streaming):
            // Half a reply is not the reply.
            streaming ? nil : offer("Copy Reply", text)
        case .plan(let text):
            offer("Copy Plan", text)
        case .thinking(let text):
            offer("Copy Thinking", text)
        case .error(_, let text):
            offer("Copy Error", text)
        case .question(let text):
            offer("Copy Question", text)
        case .line(let line):
            switch line.icon {
            case .command: offer("Copy Command", line.code)
            case .file: offer("Copy Path", line.code)
            default: nil
            }
        case .block(let label, let text, let earlier):
            // Cut to its end, a block gives only the lines it shows.
            offer((earlier ?? 0) > 0 ? "Copy Shown Lines" : "Copy \(label ?? "Text")", text)
        case .thought, .decision, .foot, .newMark:
            nil
        }
    }

    private func offer(_ title: String, _ text: String?) -> CopyOffer? {
        guard let text, text.contains(where: { !$0.isWhitespace }) else { return nil }
        return CopyOffer(title: title, text: text)
    }
}
