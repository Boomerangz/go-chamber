import AppKit
import SwiftUI

/// What Find looks in. The keyboard is nearly always in the composer, and
/// nobody searches the message they are writing: Find goes to what is read,
/// the open file if there is one and the talk otherwise.
@MainActor
public final class FindTargets {
    weak var talk: NSTextView?
    weak var file: NSTextView?

    public init() {}

    var target: NSTextView? { file ?? talk }

    /// A view left the window. One that is not held is not missed: the view
    /// that took its place may have been set before this one went.
    func forget(_ view: NSTextView) {
        if file === view { file = nil }
        if talk === view { talk = nil }
    }

    func perform(_ action: NSTextFinder.Action) {
        guard let target else { return }
        // A text view reads what to do from the tag of who asks.
        let asker = NSMenuItem()
        asker.tag = action.rawValue
        target.performTextFinderAction(asker)
    }
}

/// Keeps a text view among the targets for as long as SwiftUI shows it.
@MainActor
final class FindHold {
    private weak var finds: FindTargets?
    private weak var view: NSTextView?

    func hold(_ view: NSTextView, in finds: FindTargets?, asFile: Bool) {
        self.finds = finds
        self.view = view
        if asFile { finds?.file = view } else { finds?.talk = view }
    }

    func letGo() {
        if let view { finds?.forget(view) }
    }
}

private struct FindTargetsKey: EnvironmentKey {
    static let defaultValue: FindTargets? = nil
}

extension EnvironmentValues {
    /// Where the views of a window say what Find may look in.
    var findTargets: FindTargets? {
        get { self[FindTargetsKey.self] }
        set { self[FindTargetsKey.self] = newValue }
    }
}

/// The targets of the window in front, for the menu's Find.
public struct FindTargetsFocus: FocusedValueKey {
    public typealias Value = FindTargets
}

extension FocusedValues {
    public var findTargets: FindTargets? {
        get { self[FindTargetsFocus.self] }
        set { self[FindTargetsFocus.self] = newValue }
    }
}

enum TranscriptAction: String, CaseIterable {
    case nextTurn = "Next Turn"
    case previousTurn = "Previous Turn"
    case nextHeading = "Next Heading"
    case previousHeading = "Previous Heading"
    case nextReply = "Next Reply"
    case previousReply = "Previous Reply"
    case copyReply = "Copy Reply"

    var shortcut: KeyEquivalent {
        switch self {
        case .nextTurn: .downArrow
        case .previousTurn: .upArrow
        case .nextHeading: "]"
        case .previousHeading: "["
        case .nextReply: .rightArrow
        case .previousReply: .leftArrow
        case .copyReply: "c"
        }
    }
}

/// The Edit menu's Find, as every Mac app has it.
public struct FindCommands: Commands {
    struct Command {
        var title: String
        var key: Character
        var shift = false
        var action: NSTextFinder.Action
    }

    static let all = [
        Command(title: "Find…", key: "f", action: .showFindInterface),
        Command(title: "Find Next", key: "g", action: .nextMatch),
        Command(title: "Find Previous", key: "g", shift: true, action: .previousMatch),
        Command(title: "Use Selection for Find", key: "e", action: .setSearchString),
    ]

    @FocusedValue(\.findTargets) private var finds

    /// A window with a talk in it can be walked. The talk's view comes and
    /// goes without the menu hearing of it, so the menu does not ask for
    /// one: with none there the command does nothing.
    static func canNavigate(_ finds: FindTargets?) -> Bool { finds != nil }

    public init() {}

    public var body: some Commands {
        CommandMenu("Transcript") {
            ForEach(TranscriptAction.allCases, id: \.self) { action in
                Button(action.rawValue) { (finds?.talk as? TranscriptTextView)?.navigate(action) }
                    .keyboardShortcut(action.shortcut, modifiers: [.control, .command])
                    .disabled(!Self.canNavigate(finds))
            }
        }
        CommandGroup(replacing: .textEditing) {
            ForEach(Self.all, id: \.title) { command in
                Button(command.title) { finds?.perform(command.action) }
                    .keyboardShortcut(
                        KeyEquivalent(command.key), modifiers: command.shift ? [.command, .shift] : .command
                    )
                    .disabled(finds == nil)
            }
        }
    }
}
