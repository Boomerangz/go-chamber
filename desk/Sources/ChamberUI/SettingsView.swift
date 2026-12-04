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
    var family = ""
    var lineSpacing: CGFloat = 0
    var padding: CGFloat = 20
    /// The agents' marks take their hues.
    var agentHues = false
    /// The scheme worn: what is drawn in another one is drawn afresh.
    var scheme = Schemes.chamber.id

    init() {}

    init(_ appearance: Appearance) {
        readSize = CGFloat(appearance.readingPoints)
        family = appearance.fontFamily
        lineSpacing = CGFloat(appearance.lineSpacing)
        padding = CGFloat(appearance.padding)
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

    /// The least size of a window on screen: its least room, as large as
    /// the zoom draws it, and no larger than the screen.
    static func least(_ room: CGSize, zoom: CGFloat, screen: CGSize?) -> CGSize {
        let asked = CGSize(width: (room.width * zoom).rounded(), height: (room.height * zoom).rounded())
        guard let screen else { return asked }
        return CGSize(width: min(asked.width, screen.width), height: min(asked.height, screen.height))
    }

    /// The zoom a window is drawn at. Enlarged, it is never laid out in
    /// less than its least room: on a screen too small for that the zoom
    /// gives way, down to the window's own size.
    static func zoom(_ asked: CGFloat, in window: CGSize, least: CGSize?) -> CGFloat {
        guard let least, asked > 1 else { return asked }
        return max(1, min(asked, window.width / least.width, window.height / least.height))
    }
}

/// Draws its content by the reading setup, and anew when it changes: the
/// type size, the measure, the marks.
public struct Dressed<Content: View>: View {
    private let model: AppearanceModel
    private let titleBar: Bool
    private let minimum: CGSize?
    private let content: Content

    /// - Parameter titleBar: the window's title bar is of the paper too. Not
    ///   for a settings window: given a background of its own it shows
    ///   neither its title nor its buttons.
    /// - Parameter minimum: the least room the content is laid out in, in
    ///   its own points. The window is kept large enough for it at the
    ///   zoom chosen.
    public init(
        by model: AppearanceModel, titleBar: Bool = true, minimum: CGSize? = nil, @ViewBuilder content: () -> Content
    ) {
        self.model = model
        self.titleBar = titleBar
        self.minimum = minimum
        self.content = content()
    }

    public var body: some View {
        let look = Look(model.appearance)
        Group {
            if titleBar {
                let asked = CGFloat(model.appearance.interfaceZoom) / 100
                let least = minimum.map { Dress.least($0, zoom: asked, screen: Self.screen) }
                GeometryReader { window in
                    let zoom = Dress.zoom(asked, in: window.size, least: minimum)
                    content
                        .frame(width: window.size.width / zoom, height: window.size.height / zoom)
                        .enlarged(zoom)
                }
                .frame(minWidth: least?.width, minHeight: least?.height)
            } else {
                content
            }
        }
        .environment(\.look, look)
        .modifier(WindowPaper(scheme: model.appearance.colours, titleBar: titleBar))
        // The app is up by now: the sheet can be put on its windows.
        .onAppear { Dress.wear(model.appearance) }
    }
}

extension Dressed {
    /// What the screen has for a window's content, under its title bar.
    private static var screen: CGSize? {
        guard let room = NSScreen.main?.visibleFrame.size else { return nil }
        return CGSize(width: room.width, height: room.height - 28)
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
        let zoom = CGFloat(setup.interfaceZoom) / 100
        let width = min(560 * zoom, (NSScreen.main?.visibleFrame.width ?? 900) - 40)
        ScrollView {
            VStack(alignment: .leading, spacing: 14) {
                Text("Appearance").font(Theme.sans(Theme.Size.small, .semibold)).foregroundStyle(Theme.ink)
                metric("Interface zoom", setup.interfaceZoom, Appearance.zooms, "%", step: 5) {
                    model.appearance.interfaceZoom = $0
                }
                row("Reading font") {
                    Picker(
                        "Reading font",
                        selection: Binding(get: { setup.fontFamily }, set: { model.appearance.fontFamily = $0 })
                    ) {
                        Text("System").tag("")
                        ForEach(Self.families, id: \.self) { Text($0).tag($0) }
                    }.labelsHidden().frame(width: 240)
                }
                metric("Text size", setup.readingPoints, Appearance.pointSizes, "pt") {
                    model.appearance.pointSize = $0
                }
                metric("Line spacing", setup.lineSpacing, Appearance.lineSpacings, "pt extra") {
                    model.appearance.lineSpacing = $0
                }
                metric("Page padding", setup.padding, Appearance.paddings, "pt") { model.appearance.padding = $0 }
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
                VStack(alignment: .leading, spacing: 6) {
                    Text("Пример ответа").bold()
                    Text("Кириллица, цифры и знаки: ёж, йод, № 42.")
                    Text("let value = 42").font(.system(size: CGFloat(setup.readingPoints) * 0.87, design: .monospaced))
                }
                .font(Font(Theme.Paint.readingFont(setup.fontFamily, size: CGFloat(setup.readingPoints))))
                .lineSpacing(CGFloat(setup.lineSpacing))
                .padding(CGFloat(setup.padding))
                .frame(maxWidth: .infinity, alignment: .leading)
                .background(Theme.paper2)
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
            }
            .padding(22)
            .frame(width: width / zoom, alignment: .leading)
            .zoomed(zoom)
        }
        .frame(width: width, height: min(680 * zoom, (NSScreen.main?.visibleFrame.height ?? 800) - 90))
        .background(Theme.paper)
        // Another scheme is drawn afresh: colours are read when a view is
        // made.
        .id(setup.colours.id)
    }

    private static let families = NSFontManager.shared.availableFontFamilies.sorted()

    private func metric(
        _ label: String, _ value: Int, _ range: ClosedRange<Int>, _ unit: String, step: Int = 1,
        set: @escaping (Int) -> Void
    ) -> some View {
        let binding = Binding(get: { value }, set: { set(min(range.upperBound, max(range.lowerBound, $0))) })
        return row(label) {
            TextField(label, value: binding, format: .number.grouping(.never))
                .labelsHidden().multilineTextAlignment(.trailing).frame(width: 58)
            Stepper(label, value: binding, in: range, step: step).labelsHidden()
            Text(unit).foregroundStyle(Theme.ink2)
        }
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
