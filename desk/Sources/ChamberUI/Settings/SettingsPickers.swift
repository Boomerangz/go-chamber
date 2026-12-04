import ChamberCore
import ChamberVM
import ChamberWire
import SwiftUI

/// The open session's model and mode, in its heading: words with a chevron
/// until pointed at, each opening its choices.
struct SettingsPickers: View {
    let settings: SettingsModel
    @State private var showsModels = false
    @State private var showsModes = false

    var body: some View {
        HStack(spacing: 2) {
            if settings.isUnguarded {
                Unguarded(word: settings.unguardedWord).padding(.trailing, 6)
            }
            HeadingPicker(
                name: "Model", label: settings.modelLabel, unsettled: settings.isChoosingModel, open: showsModels
            ) {
                showsModels.toggle()
            }
            .popover(isPresented: $showsModels, arrowEdge: .bottom) {
                ModelMenu(settings: settings).popoverRoom()
            }
            if !settings.modes.isEmpty {
                HeadingPicker(
                    name: "Permission mode", label: settings.modeLabel, unsettled: settings.isChoosingMode,
                    open: showsModes
                ) {
                    showsModes.toggle()
                }
                .popover(isPresented: $showsModes, arrowEdge: .bottom) {
                    ModeMenu(settings: settings) { showsModes = false }.popoverRoom()
                }
            }
        }
        // A list that failed is asked for again when its menu opens.
        .onChange(of: showsModels) { _, shown in
            if shown { Task { await settings.loadModels() } }
        }
        // A question left unanswered is a no.
        .onChange(of: showsModes) { _, shown in
            if !shown { settings.dismiss() }
        }
    }
}

/// The mark of a session whose agent acts without asking.
struct Unguarded: View {
    let word: String

    var body: some View {
        HStack(spacing: 4) {
            Image(systemName: "shield.slash").font(.system(size: 11))
            Text(word).font(Theme.sans(Theme.Size.meta))
        }
        .foregroundStyle(Theme.req)
        .fixedSize()
        .help("The agent won't ask before running commands or editing files")
        .accessibilityElement(children: .combine)
    }
}

/// A choice in the heading that reads as text until pointed at. One the
/// server has not agreed to yet is quieter, over a dashed line.
struct HeadingPicker: View {
    let name: String
    let label: String
    var unsettled = false
    var open = false
    let action: () -> Void

    var body: some View {
        Button(action: action) {
            Hovering { hovered in
                HStack(spacing: 5) {
                    Text(label)
                        .font(Theme.sans(Theme.Size.meta))
                        .foregroundStyle(unsettled ? Theme.ink3 : hovered || open ? Theme.ink : Theme.ink2)
                        .lineLimit(1)
                        .overlay(alignment: .bottom) {
                            if unsettled {
                                Dashes().stroke(Theme.ink3, style: StrokeStyle(lineWidth: 1, dash: [3, 2]))
                                    .frame(height: 1)
                                    .offset(y: 2)
                            }
                        }
                    Image(systemName: "chevron.down")
                        .font(.system(size: 8, weight: .semibold))
                        .foregroundStyle(Theme.ink3)
                }
                .padding(.horizontal, 7)
                .frame(height: 24)
                .overlay(
                    RoundedRectangle(cornerRadius: Theme.corner)
                        .strokeBorder(hovered || open ? Theme.ruleStrong : Color.clear, lineWidth: 1)
                )
                .contentShape(Rectangle())
            }
        }
        .buttonStyle(.plain)
        .fixedSize()
        .help(unsettled ? "Changing…" : name)
        .accessibilityLabel("\(name): \(label)")
    }
}

/// A line along the middle of its box.
private struct Dashes: Shape {
    func path(in rect: CGRect) -> Path {
        var path = Path()
        path.move(to: CGPoint(x: rect.minX, y: rect.midY))
        path.addLine(to: CGPoint(x: rect.maxX, y: rect.midY))
        return path
    }
}

/// The agent's models and the efforts the chosen one takes. It stays open
/// while the owner chooses: a model first, then how hard it thinks.
struct ModelMenu: View {
    let settings: SettingsModel

    var body: some View {
        @Bindable var settings = settings
        let shelf = settings.shelf
        VStack(alignment: .leading, spacing: 0) {
            if settings.isSearched {
                HStack(spacing: 6) {
                    BareField(label: "Search models", text: $settings.search, prompt: "Model or provider…")
                    Button(shelf.isLoading ? "Refreshing…" : "Refresh") {
                        Task { await settings.loadModels(anew: true) }
                    }
                    .buttonStyle(ChamberButton(.plain))
                    .disabled(shelf.isLoading)
                    .help("Ask the providers for their models again")
                }
                .padding(10)
                Hairline()
            }
            if settings.isStale {
                Text("A list kept from before: the providers could not be asked. Try Refresh.")
                    .font(Theme.sans(Theme.Size.meta))
                    .foregroundStyle(Theme.ink2)
                    .fixedSize(horizontal: false, vertical: true)
                    .padding(.horizontal, 12)
                    .padding(.vertical, 8)
                Hairline()
            }
            Capped(height: 300) {
                VStack(alignment: .leading, spacing: 0) {
                    ChoiceRow(
                        name: "Default", note: settings.defaultNote, checked: settings.choice.model.isEmpty
                    ) { settings.choose(model: "") }
                    ForEach(settings.options) { option in
                        if let heading = option.heading {
                            Text(heading)
                                .font(Theme.sans(Theme.Size.label))
                                .foregroundStyle(Theme.ink3)
                                .padding(.horizontal, 12)
                                .padding(.top, 10)
                                .padding(.bottom, 2)
                        }
                        ChoiceRow(name: option.name, note: option.note, checked: settings.choice.model == option.id) {
                            settings.choose(model: option.id)
                        }
                    }
                    if shelf.models == nil, shelf.failure == nil {
                        LoadingLine(text: "loading models…").padding(.horizontal, 12)
                    } else if shelf.models?.isEmpty == true {
                        Text("This agent doesn't list its models")
                            .font(Theme.sans(Theme.Size.small))
                            .foregroundStyle(Theme.ink3)
                            .padding(.horizontal, 12)
                            .padding(.vertical, 8)
                    }
                    if let failure = shelf.failure {
                        VStack(alignment: .leading, spacing: 6) {
                            Text(failure)
                                .font(Theme.sans(Theme.Size.small))
                                .foregroundStyle(Theme.bad)
                                .fixedSize(horizontal: false, vertical: true)
                            Button("Retry") { Task { await settings.loadModels() } }
                                .buttonStyle(ChamberButton(.plain, small: true))
                        }
                        .padding(.horizontal, 12)
                        .padding(.vertical, 8)
                    }
                }
                .padding(.vertical, 4)
                .frame(maxWidth: .infinity, alignment: .leading)
            }
            if !settings.efforts.isEmpty {
                Hairline()
                VStack(alignment: .leading, spacing: 6) {
                    Text(settings.effortWord).font(Theme.sans(Theme.Size.label)).foregroundStyle(Theme.ink3)
                    Segments(
                        name: settings.effortWord,
                        segments: [Segment(id: "", label: "auto")]
                            + settings.efforts.map { Segment(id: $0, label: $0) },
                        chosen: settings.choice.effort
                    ) { settings.choose(effort: $0) }
                }
                .padding(.horizontal, 12)
                .padding(.vertical, 10)
            }
            Hairline()
            Text("Applies to the next message.")
                .font(Theme.sans(Theme.Size.meta))
                .foregroundStyle(Theme.ink3)
                .padding(.horizontal, 12)
                .padding(.vertical, 8)
        }
        .frame(width: 340)
        .background(Theme.paper)
    }
}

/// How the agent asks before acting. A mode that never asks is asked about
/// here before it is set.
struct ModeMenu: View {
    static let unguarded = "The agent won't ask before running commands or editing files"

    let settings: SettingsModel
    let close: () -> Void

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            if let warning = settings.warning {
                VStack(alignment: .leading, spacing: 12) {
                    Text(warning)
                        .font(Theme.sans(Theme.Size.small))
                        .foregroundStyle(Theme.ink)
                        .fixedSize(horizontal: false, vertical: true)
                    HStack(spacing: 8) {
                        Button("Switch") {
                            settings.confirm()
                            close()
                        }
                        .buttonStyle(ChamberButton(.danger))
                        // The safe answer is the one Return gives.
                        Button("Cancel") { settings.dismiss() }
                            .buttonStyle(ChamberButton(.plain))
                            .keyboardShortcut(.defaultAction)
                    }
                }
                .padding(12)
            } else {
                VStack(alignment: .leading, spacing: 0) {
                    ChoiceRow(
                        name: "Default mode", note: "As the agent's own config sets it", checked: settings.mode.isEmpty
                    ) { pick("") }
                    ForEach(settings.modes) { mode in
                        ChoiceRow(
                            name: mode.label, note: PermissionModes.neverAsks(mode.id) ? Self.unguarded : nil,
                            checked: settings.mode == mode.id
                        ) { pick(mode.id) }
                    }
                }
                .padding(.vertical, 4)
            }
        }
        .frame(width: 280)
        .background(Theme.paper)
    }

    private func pick(_ mode: String) {
        settings.pick(mode: mode)
        if settings.confirming == nil { close() }
    }
}

/// One of several to take: a radio, a name and what it means. The one taken
/// stands on a wash of ink-blue.
struct ChoiceRow: View {
    let name: String
    var note: String?
    let checked: Bool
    let take: () -> Void

    var body: some View {
        Button(action: take) {
            Hovering { hovered in
                HStack(alignment: .firstTextBaseline, spacing: 9) {
                    ChoiceMark(checked: checked, multi: false)
                        .alignmentGuide(.firstTextBaseline) { $0[.bottom] - 1 }
                    VStack(alignment: .leading, spacing: 1) {
                        Text(name)
                            .font(Theme.sans(Theme.Size.small))
                            .foregroundStyle(Theme.ink)
                            .lineLimit(1)
                        if let note, !note.isEmpty {
                            Text(note)
                                .font(Theme.sans(Theme.Size.label))
                                .foregroundStyle(Theme.ink3)
                                .fixedSize(horizontal: false, vertical: true)
                        }
                    }
                    Spacer(minLength: 0)
                }
                .padding(.horizontal, 12)
                .padding(.vertical, 6)
                .background(checked ? Theme.actWash : hovered ? Theme.paper2 : Theme.paper)
                .contentShape(Rectangle())
            }
        }
        .buttonStyle(.plain)
        .accessibilityAddTraits(checked ? .isSelected : [])
    }
}
