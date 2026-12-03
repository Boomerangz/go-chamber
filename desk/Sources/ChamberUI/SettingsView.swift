import AppKit
import ChamberCore
import ChamberVM
import SwiftUI

/// What of the reading setup the views draw by.
struct Look: Equatable, Sendable {
    /// The size the transcript is read at.
    var readSize: CGFloat = 15
    /// The transcript runs past the reading measure.
    var wide = false
    /// The agents' marks take their hues.
    var agentHues = false
    /// The scheme worn: what is drawn in another one is drawn afresh.
    var scheme = Schemes.chamber.id

    init() {}

    init(_ appearance: Appearance) {
        readSize = appearance.text.points
        wide = appearance.wide
        agentHues = appearance.agentIcons == .color
        scheme = appearance.colours.id
    }
}

private struct LookKey: EnvironmentKey {
    static let defaultValue = Look()
}

extension EnvironmentValues {
    var look: Look {
        get { self[LookKey.self] }
        set { self[LookKey.self] = newValue }
    }
}

/// Dresses the app in the owner's reading setup.
public enum Dress {
    /// Every colour is read from the setup's scheme from now on, and every
    /// window is on its sheet. Views are told with dressed(_:).
    @MainActor public static func wear(_ appearance: Appearance) {
        Theme.scheme.current = appearance.colours
        let sheet: NSAppearance? =
            switch appearance.sheet {
            case .system: nil
            case .light: NSAppearance(named: .aqua)
            case .dark: NSAppearance(named: .darkAqua)
            }
        NSApp?.appearance = sheet
    }
}

/// Draws its content by the reading setup, and anew when it changes: the
/// type size, the measure, the marks.
public struct Dressed<Content: View>: View {
    private let model: AppearanceModel
    private let titleBar: Bool
    private let content: Content

    /// - Parameter titleBar: the window's title bar is of the paper too. Not
    ///   for a settings window: given a background of its own it shows
    ///   neither its title nor its buttons.
    public init(by model: AppearanceModel, titleBar: Bool = true, @ViewBuilder content: () -> Content) {
        self.model = model
        self.titleBar = titleBar
        self.content = content()
    }

    public var body: some View {
        let look = Look(model.appearance)
        content
            .environment(\.look, look)
            .modifier(WindowPaper(scheme: model.appearance.colours, titleBar: titleBar))
            // The app is up by now: the sheet can be put on its windows.
            .onAppear { Dress.wear(model.appearance) }
    }
}

/// Makes the window one sheet of paper: the title bar takes the paper of
/// the scheme worn instead of the system's grey.
struct WindowPaper: ViewModifier {
    let scheme: Scheme
    let titleBar: Bool
    @Environment(\.colorScheme) private var sheet

    func body(content: Content) -> some View {
        // Named outright: a window keeps the colour it was given, whatever
        // the scheme has become since.
        let paper = Color(nsColor: NSColor(hex: scheme.palette(dark: sheet == .dark).paper))
        if #available(macOS 15, *), titleBar {
            content
                .containerBackground(paper, for: .window)
                .toolbarBackgroundVisibility(.hidden, for: .windowToolbar)
        } else {
            content
        }
    }
}

/// The owner's setup: how the app looks and how the transcript reads.
public struct SettingsView: View {
    private let model: AppearanceModel

    public init(model: AppearanceModel) {
        self.model = model
    }

    public var body: some View {
        let setup = model.appearance
        VStack(alignment: .leading, spacing: 16) {
            Text("Appearance").font(Theme.sans(Theme.Size.small, .semibold)).foregroundStyle(Theme.ink)
            row("Sheet") {
                Segments(
                    name: "Sheet", segments: Appearance.Sheet.allCases.map { Segment(id: $0, label: $0.word) },
                    chosen: setup.sheet
                ) { model.appearance.sheet = $0 }
                .frame(width: 240)
            }
            row("Color scheme", top: true) {
                SchemeGrid(schemes: model.schemes, chosen: setup.colours.id) { model.appearance.scheme = $0 }
            }
            row("Agent icons") {
                Segments(
                    name: "Agent icons",
                    segments: Appearance.AgentIcons.allCases.map { Segment(id: $0, label: $0.word) },
                    chosen: setup.agentIcons
                ) { model.appearance.agentIcons = $0 }
                .frame(width: 240)
            }
            row("Text") {
                Segments(
                    name: "Text", segments: Appearance.TextSize.allCases.map { Segment(id: $0, label: $0.word) },
                    chosen: setup.text
                ) { model.appearance.text = $0 }
                .frame(width: 240)
            }
            row("") {
                Button {
                    model.appearance.wide.toggle()
                } label: {
                    HStack(spacing: 8) {
                        ChoiceMark(checked: setup.wide, multi: true)
                        Text("Wide transcript").font(Theme.sans(Theme.Size.small)).foregroundStyle(Theme.ink)
                    }
                    .contentShape(Rectangle())
                }
                .buttonStyle(.plain)
                .accessibilityAddTraits(setup.wide ? .isSelected : [])
                .help("Let the transcript run past the reading measure")
            }
        }
        .padding(22)
        .frame(width: 560, alignment: .leading)
        .background(Theme.paper)
        // Another scheme is drawn afresh: colours are read when a view is
        // made.
        .id(setup.colours.id)
    }

    private func row(_ label: String, top: Bool = false, @ViewBuilder _ content: () -> some View) -> some View {
        HStack(alignment: top ? .top : .center, spacing: 14) {
            Text(label)
                .font(Theme.sans(Theme.Size.small))
                .foregroundStyle(Theme.ink2)
                .frame(width: 104, alignment: .leading)
                .padding(.top, top ? 4 : 0)
            content()
            Spacer(minLength: 0)
        }
    }
}

/// The schemes as cards: each shows its own paper, ink and three hues on
/// the sheet in use.
private struct SchemeGrid: View {
    let schemes: [Scheme]
    let chosen: String
    let pick: (String) -> Void
    @Environment(\.colorScheme) private var sheet

    var body: some View {
        LazyVGrid(
            columns: Array(repeating: GridItem(.fixed(92), spacing: 10), count: 4), alignment: .leading, spacing: 12
        ) {
            ForEach(schemes) { scheme in
                let taken = scheme.id == chosen
                Button {
                    pick(scheme.id)
                } label: {
                    VStack(alignment: .leading, spacing: 5) {
                        swatch(scheme.palette(dark: sheet == .dark), taken: taken)
                        Text(scheme.name)
                            .font(Theme.sans(Theme.Size.meta, taken ? .semibold : .regular))
                            .foregroundStyle(taken ? Theme.ink : Theme.ink2)
                            .lineLimit(1)
                    }
                    .contentShape(Rectangle())
                }
                .buttonStyle(.plain)
                .accessibilityLabel(scheme.name)
                .accessibilityAddTraits(taken ? .isSelected : [])
            }
        }
        .accessibilityElement(children: .contain)
        .accessibilityLabel("Color scheme")
    }

    private func swatch(_ palette: Palette, taken: Bool) -> some View {
        HStack(spacing: 4) {
            Text("Aa").font(Theme.sans(Theme.Size.small, .medium)).foregroundStyle(colour(palette.ink))
            Spacer(minLength: 0)
            ForEach([palette.act, palette.req, palette.bad], id: \.self) { hue in
                RoundedRectangle(cornerRadius: 1).fill(colour(hue)).frame(width: 7, height: 7)
            }
        }
        .padding(.horizontal, 9)
        .frame(width: 92, height: 40)
        .background(RoundedRectangle(cornerRadius: Theme.corner).fill(colour(palette.paper)))
        .overlay(
            RoundedRectangle(cornerRadius: Theme.corner)
                .strokeBorder(taken ? Theme.ink : colour(palette.ruleStrong), lineWidth: taken ? 2 : 1)
        )
    }

    private func colour(_ hex: UInt32) -> Color {
        Color(nsColor: NSColor(hex: hex))
    }
}
