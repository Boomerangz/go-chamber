import ChamberCore
import ChamberVM
import ChamberWire
import SwiftUI

/// The start form over the sessions. It folds to one mono line until asked
/// for, and folds again once a session starts, so the sessions own the
/// column.
struct StartPanel: View {
    let model: StartModel
    @State private var browsing = false

    var body: some View {
        @Bindable var model = model
        VStack(alignment: .leading, spacing: 8) {
            Button {
                model.isOpen.toggle()
            } label: {
                HStack(spacing: 7) {
                    Image(systemName: "chevron.down")
                        .font(.system(size: 9, weight: .medium))
                        .foregroundStyle(Theme.ink3)
                        .rotationEffect(.degrees(model.isOpen ? 0 : -90))
                        .frame(width: 14)
                    Text("Start a session").font(Theme.mono()).foregroundStyle(Theme.ink)
                    Spacer(minLength: 0)
                    Text("⌘N").font(Theme.mono(11)).foregroundStyle(Theme.ink3)
                }
                .frame(height: 26)
                .padding(.horizontal, 2)
                .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .accessibilityValue(model.isOpen ? "expanded" : "collapsed")

            if model.isOpen {
                AgentPicker(choices: model.form.choices, chosen: model.agent) { model.pick($0) }
                HStack(spacing: 6) {
                    BareField(
                        label: "Working directory", text: $model.folder, prompt: "Project folder", mono: true,
                        invalid: model.folderProblem != nil, focusOnAppear: true
                    ) { model.submit() }
                    Button {
                        model.browse()
                        browsing = true
                    } label: {
                        Image(systemName: "folder").font(.system(size: 12))
                    }
                    .buttonStyle(ChamberButton(.plain))
                    .help("Browse the server's folders")
                    .accessibilityLabel("Browse folders")
                    .popover(isPresented: $browsing, arrowEdge: .trailing) {
                        FolderBrowserView(browser: model.browser) {
                            model.take(model.browser)
                            browsing = false
                        }
                    }
                }
                if let problem = model.folderProblem {
                    Text(problem)
                        .font(Theme.sans(Theme.Size.meta))
                        .foregroundStyle(Theme.bad)
                        .fixedSize(horizontal: false, vertical: true)
                }
                if !model.recent.isEmpty {
                    RecentFolders(projects: model.recent, chosen: model.folder) { model.folder = $0 }
                }
                Button(model.isStarting && model.startingIn == nil ? "Starting…" : "New session") { model.submit() }
                    .buttonStyle(ChamberButton(.primary))
                    .disabled(model.isStarting)
                    .padding(.top, 2)
            }
            if let failure = model.failure {
                Text(failure)
                    .font(Theme.sans(Theme.Size.meta))
                    .foregroundStyle(Theme.bad)
                    .fixedSize(horizontal: false, vertical: true)
                    .textSelection(.enabled)
            }
        }
        .padding(.horizontal, 14)
        .padding(.top, 6)
        .padding(.bottom, model.isOpen || model.failure != nil ? 12 : 6)
        .frame(maxWidth: .infinity, alignment: .leading)
    }
}

/// One agent of several, as joined segments: the taken one is pressed
/// into the paper, one without its CLI cannot be taken and says why.
private struct AgentPicker: View {
    let choices: [StartForm.Choice]
    let chosen: AgentKind
    let pick: (AgentKind) -> Void

    var body: some View {
        HStack(spacing: 0) {
            ForEach(Array(choices.enumerated()), id: \.offset) { index, choice in
                if index > 0 { Rectangle().fill(Theme.rule).frame(width: 1) }
                Button {
                    pick(choice.agent)
                } label: {
                    Text(choice.name)
                        .font(Theme.sans(Theme.Size.meta, choice.agent == chosen ? .semibold : .regular))
                        .foregroundStyle(
                            choice.missing != nil ? Theme.ink3 : choice.agent == chosen ? Theme.ink : Theme.ink2
                        )
                        .fixedSize()
                        .padding(.horizontal, 7)
                        .frame(maxWidth: .infinity, minHeight: 26)
                        .background(choice.agent == chosen ? Theme.paper3 : Theme.paper)
                        .contentShape(Rectangle())
                }
                .buttonStyle(.plain)
                .disabled(choice.missing != nil)
                .help(choice.missing ?? "")
                .accessibilityAddTraits(choice.agent == chosen ? .isSelected : [])
            }
        }
        .frame(height: 26)
        .clipShape(RoundedRectangle(cornerRadius: Theme.corner))
        .overlay(RoundedRectangle(cornerRadius: Theme.corner).strokeBorder(Theme.ruleStrong, lineWidth: 1))
        .accessibilityElement(children: .contain)
        .accessibilityLabel("Agent")
    }
}

/// The folders sessions were last started in, to take with one press.
private struct RecentFolders: View {
    let projects: [Project]
    let chosen: String
    let choose: (String) -> Void

    var body: some View {
        Flow(spacing: 5) {
            // Captioned beside the chips: a lone chip under the field must
            // not read as a second field with the same path.
            Text("Recent").font(Theme.sans(Theme.Size.label)).foregroundStyle(Theme.ink3)
                .frame(height: 22)
            ForEach(projects, id: \.cwd) { project in
                let taken = project.cwd == chosen
                Button {
                    choose(project.cwd)
                } label: {
                    Text(project.name)
                        .font(Theme.sans(Theme.Size.label))
                        .foregroundStyle(Theme.ink)
                        .lineLimit(1)
                        .truncationMode(.middle)
                        .padding(.horizontal, 8)
                        .frame(height: 22)
                        .background(
                            RoundedRectangle(cornerRadius: Theme.corner).fill(taken ? Theme.actWash : Theme.paper)
                        )
                        .overlay(
                            RoundedRectangle(cornerRadius: Theme.corner)
                                .strokeBorder(taken ? Theme.act : Theme.rule, lineWidth: 1)
                        )
                        .contentShape(Rectangle())
                }
                .buttonStyle(.plain)
                .help(project.cwd)
                .accessibilityAddTraits(taken ? .isSelected : [])
            }
        }
    }
}

/// Sets views left to right and goes on below when a row is full.
struct Flow: Layout {
    var spacing: CGFloat = 6

    func sizeThatFits(proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) -> CGSize {
        let width = proposal.width ?? .infinity
        let rows = rows(of: subviews, in: width)
        let height = rows.reduce(0) { $0 + $1.height } + spacing * CGFloat(max(rows.count - 1, 0))
        return CGSize(width: width.isFinite ? width : rows.map(\.width).max() ?? 0, height: height)
    }

    func placeSubviews(in bounds: CGRect, proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) {
        var y = bounds.minY
        for row in rows(of: subviews, in: bounds.width) {
            var x = bounds.minX
            for index in row.items {
                let size = subviews[index].sizeThatFits(ProposedViewSize(width: bounds.width, height: nil))
                subviews[index].place(
                    at: CGPoint(x: x, y: y + (row.height - size.height) / 2),
                    proposal: ProposedViewSize(size))
                x += size.width + spacing
            }
            y += row.height + spacing
        }
    }

    private struct Row {
        var items: [Int] = []
        var width: CGFloat = 0
        var height: CGFloat = 0
    }

    private func rows(of subviews: Subviews, in width: CGFloat) -> [Row] {
        var rows = [Row()]
        for index in subviews.indices {
            let size = subviews[index].sizeThatFits(ProposedViewSize(width: width, height: nil))
            let needed =
                rows[rows.count - 1].items.isEmpty ? size.width : rows[rows.count - 1].width + spacing + size.width
            if needed > width, !rows[rows.count - 1].items.isEmpty {
                rows.append(Row())
                rows[rows.count - 1].width = size.width
            } else {
                rows[rows.count - 1].width = needed
            }
            rows[rows.count - 1].items.append(index)
            rows[rows.count - 1].height = max(rows[rows.count - 1].height, size.height)
        }
        return rows
    }
}

/// The server's folders, walked to where a session should start.
struct FolderBrowserView: View {
    let browser: FolderBrowser
    let choose: () -> Void

    var body: some View {
        @Bindable var browser = browser
        VStack(alignment: .leading, spacing: 0) {
            HStack(spacing: 6) {
                Button {
                    browser.up()
                } label: {
                    Image(systemName: "arrow.up").font(.system(size: 11, weight: .medium))
                }
                .buttonStyle(ChamberButton(.plain, small: true))
                .disabled((browser.listing?.parent ?? "").isEmpty)
                .help("The folder above")
                .accessibilityLabel("Up")
                Button {
                    browser.home()
                } label: {
                    Image(systemName: "house").font(.system(size: 11))
                }
                .buttonStyle(ChamberButton(.plain, small: true))
                .help("The home folder")
                .accessibilityLabel("Home")
                Text(browser.listing?.path ?? "")
                    .font(Theme.mono())
                    .foregroundStyle(Theme.ink)
                    .lineLimit(1)
                    .truncationMode(.head)
                    .textSelection(.enabled)
                Spacer(minLength: 0)
            }
            .padding(10)
            Hairline()
            ScrollView {
                LazyVStack(alignment: .leading, spacing: 0) {
                    let folders = browser.listing?.folders ?? []
                    if browser.listing == nil, browser.failure == nil {
                        LoadingLine(text: "listing folders…")
                    } else if folders.isEmpty, browser.listing != nil {
                        Text("No folders here").font(Theme.sans(Theme.Size.small)).foregroundStyle(Theme.ink3)
                            .padding(.vertical, 14)
                            .frame(maxWidth: .infinity)
                    }
                    ForEach(folders, id: \.path) { folder in
                        FolderRow(folder: folder) { browser.enter(folder) }
                    }
                }
                .padding(.vertical, 4)
            }
            .opacity(browser.isLoading && browser.listing != nil ? 0.5 : 1)
            if let failure = browser.failure {
                Hairline()
                Text(failure)
                    .font(Theme.sans(Theme.Size.meta))
                    .foregroundStyle(Theme.bad)
                    .fixedSize(horizontal: false, vertical: true)
                    .padding(.horizontal, 10)
                    .padding(.vertical, 6)
            }
            Hairline()
            HStack(spacing: 8) {
                Button {
                    browser.showsHidden.toggle()
                } label: {
                    HStack(spacing: 6) {
                        ChoiceMark(checked: browser.showsHidden, multi: true)
                        Text("Hidden folders").font(Theme.sans(Theme.Size.meta)).foregroundStyle(Theme.ink2)
                    }
                    .contentShape(Rectangle())
                }
                .buttonStyle(.plain)
                Spacer(minLength: 0)
                Button("Use this folder", action: choose)
                    .buttonStyle(ChamberButton(.primary))
                    .disabled(browser.listing == nil)
            }
            .padding(10)
        }
        .frame(width: 340, height: 380)
        .background(Theme.paper)
    }
}

private struct FolderRow: View {
    let folder: Folder
    let enter: () -> Void

    var body: some View {
        Button(action: enter) {
            Hovering { hovered in
                HStack(spacing: 8) {
                    Image(systemName: "folder").font(.system(size: 11)).foregroundStyle(Theme.ink3).frame(width: 16)
                    Text(folder.name).font(Theme.sans(Theme.Size.small)).foregroundStyle(Theme.ink).lineLimit(1)
                        .truncationMode(.middle)
                    Spacer(minLength: 0)
                    if folder.repo == true {
                        Text("git").font(Theme.mono(11)).foregroundStyle(Theme.ink3)
                    }
                }
                .padding(.horizontal, 10)
                .frame(height: 26)
                .background(hovered ? Theme.paper2 : Theme.paper)
                .contentShape(Rectangle())
            }
        }
        .buttonStyle(.plain)
    }
}

/// The start form of the window in front, for the menu's New Session.
public struct StartSessionKey: FocusedValueKey {
    public typealias Value = StartModel
}

extension FocusedValues {
    public var startSession: StartModel? {
        get { self[StartSessionKey.self] }
        set { self[StartSessionKey.self] = newValue }
    }
}

/// The File menu's New Session: unfolds the start form of the window in front.
public struct StartCommands: Commands {
    @FocusedValue(\.startSession) private var start

    public init() {}

    public var body: some Commands {
        CommandGroup(replacing: .newItem) {
            Button("New Session") { start?.isOpen = true }
                .keyboardShortcut("n", modifiers: .command)
                .disabled(start == nil)
        }
    }
}
