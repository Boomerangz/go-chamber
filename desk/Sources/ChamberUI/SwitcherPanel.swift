import ChamberCore
import ChamberVM
import ChamberWire
import SwiftUI

/// The quick switcher over the window: a field, what there is to go to,
/// and the keys that work in it. A press beside it puts it away.
struct SwitcherOverlay: View {
    let model: SwitcherModel
    var now: Date?

    var body: some View {
        GeometryReader { room in
            ZStack(alignment: .top) {
                Theme.paper.opacity(0.55)
                    .contentShape(Rectangle())
                    .onTapGesture { model.close() }
                    .accessibilityHidden(true)
                SwitcherPanel(model: model, now: now)
                    .frame(width: min(560, room.size.width - 32))
                    .frame(maxHeight: min(520, room.size.height * 0.76), alignment: .top)
                    .padding(.top, (room.size.height * 0.12).rounded())
            }
            .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .top)
        }
    }
}

struct SwitcherPanel: View {
    let model: SwitcherModel
    var now: Date?
    @Environment(\.calendar) private var calendar
    @State private var focused = false

    var body: some View {
        let entries = model.entries
        let current = model.current
        VStack(spacing: 0) {
            field
            // A list that fits stands as it is; a longer one scrolls.
            ViewThatFits(in: .vertical) {
                lines(entries, current: current)
                ScrollViewReader { reader in
                    ScrollView { lines(entries, current: current) }
                        .onChange(of: current) { _, line in
                            if let line, entries.indices.contains(line) { reader.scrollTo(entries[line].id) }
                        }
                }
            }
            Hairline()
            foot
        }
        .background(RoundedRectangle(cornerRadius: Theme.corner).fill(Theme.paper))
        .overlay(RoundedRectangle(cornerRadius: Theme.corner).strokeBorder(Theme.ink, lineWidth: 1))
        .accessibilityElement(children: .contain)
        .accessibilityLabel("Go to session")
    }

    private var field: some View {
        LineField(
            label: "Go to",
            text: Binding(get: { model.query }, set: { model.query = $0 }),
            prompt: "Go to a session…",
            font: Theme.Paint.sans(Theme.Size.body),
            focusOnAppear: true,
            submit: { model.choose() },
            focus: { focused = $0 },
            cancel: { model.close() },
            move: { model.move($0) }
        )
        .sharp()
        .padding(.horizontal, 10)
        .frame(height: 36)
        .background(RoundedRectangle(cornerRadius: Theme.corner).fill(Theme.paper))
        .overlay(
            RoundedRectangle(cornerRadius: Theme.corner)
                .strokeBorder(focused ? Theme.ink : Theme.ruleStrong, lineWidth: 1)
        )
        .padding(12)
    }

    private func lines(_ entries: [SwitcherEntry], current: Int?) -> some View {
        VStack(alignment: .leading, spacing: 0) {
            ForEach(Array(entries.enumerated()), id: \.element.id) { index, entry in
                // What was put away comes last, under its heading.
                if entry.archived, index == 0 || !entries[index - 1].archived {
                    VStack(alignment: .leading, spacing: 0) {
                        Hairline()
                        Text("Archived").font(Theme.sans(Theme.Size.meta)).foregroundStyle(Theme.ink)
                            .padding(EdgeInsets(top: 8, leading: 8, bottom: 4, trailing: 8))
                    }
                    .padding(.top, 6)
                }
                SwitcherRow(
                    entry: entry, picked: index == current,
                    age: now.map { RelativeTime.text(entry.at, now: $0, calendar: calendar) }
                ) {
                    model.open(entry)
                }
                .onHover { if $0 { model.point(index) } }
                .id(entry.id)
            }
            if model.isLoading {
                LoadingLine(text: "loading sessions…").padding(.horizontal, 8)
            } else if let word = model.emptyWord {
                Text(word).font(Theme.sans(Theme.Size.small)).foregroundStyle(Theme.ink3)
                    .padding(.horizontal, 8).padding(.vertical, 12)
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .padding(.horizontal, 6)
        .padding(.bottom, 6)
    }

    private var foot: some View {
        HStack(spacing: 16) {
            key("↑ ↓", "move")
            key("↵", "open")
            key("Esc", "close")
            Spacer(minLength: 0)
        }
        .padding(.horizontal, 14)
        .padding(.vertical, 8)
    }

    private func key(_ keys: String, _ does: String) -> some View {
        HStack(spacing: 5) {
            Text(keys).foregroundStyle(Theme.ink2)
            Text(does).foregroundStyle(Theme.ink3)
        }
        .font(Theme.sans(Theme.Size.label))
    }
}

/// One thing to go to: its state, its name with the letters that matched
/// under a rule, where it is and when it was last active.
private struct SwitcherRow: View {
    let entry: SwitcherEntry
    let picked: Bool
    /// nil follows the clock.
    let age: String?
    let open: () -> Void
    @Environment(\.calendar) private var calendar

    var body: some View {
        Button(action: open) {
            HStack(spacing: 10) {
                mark.frame(width: 16)
                HStack(spacing: 8) {
                    Text(Self.marked(entry.title, entry.titleHits))
                        .font(Theme.sans(Theme.Size.small))
                        .lineLimit(1)
                        .truncationMode(.tail)
                    if entry.current {
                        Text("[current]").font(Theme.sans(Theme.Size.label)).foregroundStyle(Theme.ink3)
                            .fixedSize()
                    }
                }
                .layoutPriority(1)
                Spacer(minLength: 0)
                detail
                if entry.waiting > 0 { WaitingCount(count: entry.waiting) }
            }
            .foregroundStyle(picked ? Theme.ink : Theme.ink2)
            .padding(.horizontal, 8)
            .padding(.vertical, 7)
            .background(RoundedRectangle(cornerRadius: Theme.corner).fill(picked ? Theme.paper2 : .clear))
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .help(help)
        .accessibilityLabel(entry.title)
        .accessibilityValue(entry.status?.word ?? "")
        .accessibilityAddTraits(picked ? .isSelected : [])
    }

    @ViewBuilder private var mark: some View {
        if let status = entry.status {
            StateMark(status: status)
        } else {
            Image(systemName: "plus").font(.system(size: 10, weight: .medium)).foregroundStyle(Theme.ink3)
        }
    }

    /// A session tells its folder and its age; a new one says both in
    /// its name already.
    @ViewBuilder private var detail: some View {
        if case .session = entry.kind {
            HStack(spacing: 8) {
                Text(Self.marked(entry.detail, entry.detailHits)).lineLimit(1).truncationMode(.middle)
                if let age {
                    Text(age).fixedSize()
                } else {
                    TimelineView(.periodic(from: .now, by: 60)) { tick in
                        Text(RelativeTime.text(entry.at, now: tick.date, calendar: calendar)).fixedSize()
                    }
                }
            }
            .font(Theme.sans(Theme.Size.meta))
            .foregroundStyle(Theme.ink3)
        }
    }

    private var help: String {
        if case .new(_, let cwd) = entry.kind { return cwd }
        return entry.title
    }

    /// The text with the characters at the given places in ink over a rule.
    static func marked(_ text: String, _ hits: [Int]) -> AttributedString {
        guard !hits.isEmpty else { return AttributedString(text) }
        let places = Set(hits)
        var out = AttributedString()
        for (place, character) in text.enumerated() {
            var piece = AttributedString(String(character))
            if places.contains(place) {
                piece.foregroundColor = Theme.ink
                piece.underlineStyle = .single
            }
            out += piece
        }
        return out
    }
}

/// The window in front, for the menus that move about in it.
public struct WorkspaceKey: FocusedValueKey {
    public typealias Value = WorkspaceModel
}

extension FocusedValues {
    public var workspace: WorkspaceModel? {
        get { self[WorkspaceKey.self] }
        set { self[WorkspaceKey.self] = newValue }
    }
}

/// The Go menu, and the View menu's line for the list: the ways about the
/// window in front by the keyboard.
public struct GoCommands: Commands {
    @Environment(\.openWindow) private var openWindow
    @FocusedValue(\.workspace) private var workspace

    public init() {}

    public var body: some Commands {
        CommandGroup(before: .sidebar) {
            Button(workspace?.showsSidebar == false ? "Show Sessions List" : "Hide Sessions List") {
                workspace?.toggleSidebar()
            }
            .keyboardShortcut("s", modifiers: [.command, .control])
            .disabled(workspace == nil)
        }
        CommandMenu("Server") {
            Toggle(
                "Session Sounds",
                isOn: Binding(get: { workspace?.chimes?.enabled ?? false }, set: { workspace?.chimes?.enabled = $0 })
            )
            .disabled(workspace?.chimes == nil)
            Divider()
            Button("Diagnostics…") { workspace?.reports?.presented = .diagnostics }
                .disabled(workspace?.reports == nil)
            Button("Server Monitor…") { workspace?.reports?.presented = .monitor }
                .disabled(workspace?.reports == nil)
        }
        CommandMenu("Terminal") {
            Button("Show Terminal Panel") {
                workspace?.reports?.presented = nil
                workspace?.terminals?.place = .dock
            }
            .keyboardShortcut("`", modifiers: .control)
            .disabled(workspace?.terminals == nil)
            Button("Show Terminal Workspace") {
                workspace?.reports?.presented = nil
                workspace?.terminals?.place = .workspace
            }
            .disabled(workspace?.terminals == nil)
            Button("Hide Terminal") { workspace?.terminals?.place = nil }
                .disabled(workspace?.terminals?.place == nil)
        }
        CommandMenu("Go") {
            Group {
                Button("Session Overview") { openWindow(id: "overview") }
                Button("Go to Session…") { workspace?.switcher.toggle() }
                    .keyboardShortcut("k", modifiers: .command)
                Button("Import CLI History…") { workspace?.showsImports = true }
                    .disabled(workspace?.imports == nil)
                Button("Search Sessions") { workspace?.searchSessions() }
                    .keyboardShortcut("f", modifiers: [.command, .shift])
                Divider()
                Button("Next Session") { workspace?.step(1) }
                    .keyboardShortcut(.downArrow, modifiers: [.command, .option])
                Button("Previous Session") { workspace?.step(-1) }
                    .keyboardShortcut(.upArrow, modifiers: [.command, .option])
                Button("Next Session That Needs You") { workspace?.goToNextWaiting() }
                    .keyboardShortcut(.downArrow, modifiers: [.command, .option, .shift])
                    .disabled(workspace?.sidebar.waitingSessions.isEmpty != false)
            }
            .disabled(workspace == nil)
        }
    }
}
