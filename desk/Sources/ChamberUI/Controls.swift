import SwiftUI

/// A plain typed command on paper: 6px corners, a 1px border, 30px tall.
/// One primary per group.
struct ChamberButton: ButtonStyle {
    enum Kind {
        case plain, primary
        /// The answer inside a request: solid ink, so the block holds one hue.
        case answer
        /// Refusal and destruction: red edge and words.
        case danger
    }

    private let kind: Kind
    private let small: Bool
    @Environment(\.isEnabled) private var enabled

    init(_ kind: Kind = .plain, small: Bool = false) {
        self.kind = kind
        self.small = small
    }

    func makeBody(configuration: Configuration) -> some View {
        Hovering { hovered in
            let filled = (kind == .primary || kind == .answer) && enabled
            configuration.label
                .font(Theme.sans(Theme.Size.small))
                .foregroundStyle(words(filled: filled))
                .padding(.horizontal, small ? 8 : 12)
                .frame(height: small ? 24 : 30)
                .background(
                    RoundedRectangle(cornerRadius: Theme.corner)
                        .fill(fill(filled: filled, hovered: (hovered || configuration.isPressed) && enabled))
                )
                .overlay(
                    RoundedRectangle(cornerRadius: Theme.corner)
                        .strokeBorder(border(filled: filled, hovered: hovered && enabled), lineWidth: 1)
                )
                .contentShape(Rectangle())
        }
    }

    private func words(filled: Bool) -> Color {
        if !enabled { return Theme.ink3 }
        switch kind {
        case .primary: return Theme.actInk
        case .answer: return Theme.paper
        case .danger: return Theme.bad
        case .plain: return Theme.ink
        }
    }

    private func fill(filled: Bool, hovered: Bool) -> Color {
        switch kind {
        case .primary where filled: Theme.act
        case .answer where filled: hovered ? Theme.ink2 : Theme.ink
        case .danger: hovered ? Theme.badWash : Theme.paper
        default: hovered ? Theme.paper2 : Theme.paper
        }
    }

    private func border(filled: Bool, hovered: Bool) -> Color {
        switch kind {
        case .primary where filled: hovered ? Theme.ink : Theme.act
        case .answer where filled: hovered ? Theme.ink2 : Theme.ink
        case .danger where enabled: Theme.bad
        default: hovered ? Theme.ruleStrong : Theme.rule
        }
    }
}

/// A field without a label above it: the same edge, for a line inside a
/// block that already says what is asked.
struct BareField: View {
    let label: String
    @Binding var text: String
    var prompt = ""
    var mono = false
    /// What it holds was refused: the edge says so until it is edited.
    var invalid = false
    /// Takes the keyboard when it comes on screen.
    var focusOnAppear = false
    var submit: () -> Void = {}
    @FocusState private var focused: Bool
    @Environment(\.marksHoldStill) private var still

    var body: some View {
        TextField(label, text: $text, prompt: Text(prompt))
            .textFieldStyle(.plain)
            .labelsHidden()
            .font(mono ? Theme.mono() : Theme.sans(Theme.Size.small))
            .foregroundStyle(Theme.ink)
            .focused($focused)
            .onSubmit(submit)
            .heldLine(mono ? Theme.Paint.mono() : Theme.Paint.sans(Theme.Size.small))
            .padding(.horizontal, 10)
            .frame(height: 30)
            .background(RoundedRectangle(cornerRadius: Theme.corner).fill(Theme.paper))
            .overlay(
                RoundedRectangle(cornerRadius: Theme.corner)
                    .strokeBorder(
                        invalid ? Theme.bad : focused ? Theme.act : Theme.ruleStrong, lineWidth: focused ? 2 : 1)
            )
            .accessibilityLabel(label)
            .onAppear { if focusOnAppear, !still { focused = true } }
    }
}

extension View {
    /// Holds a one-line field at the height of its font's line, hung from
    /// the top. SwiftUI now and then measures a text field before the font
    /// has reached it, as 16pt of the system face, and a field centred by
    /// that measure sits a point off; hung from the top it cannot.
    func heldLine(_ font: NSFont) -> some View {
        frame(height: ceil(NSLayoutManager().defaultLineHeight(for: font)), alignment: .top)
    }
}

/// A field: 32px, a strong-rule edge on paper; ink-blue while it has focus.
struct ChamberField: View {
    let label: String
    @Binding var text: String
    var prompt = ""
    var secret = false
    var mono = false
    @FocusState private var focused: Bool

    var body: some View {
        VStack(alignment: .leading, spacing: 4) {
            Text(label).font(Theme.sans(Theme.Size.label)).foregroundStyle(Theme.ink3)
            Group {
                if secret {
                    SecureField(label, text: $text, prompt: Text(prompt))
                } else {
                    TextField(label, text: $text, prompt: Text(prompt))
                }
            }
            .textFieldStyle(.plain)
            .labelsHidden()
            .font(mono ? Theme.mono(13) : Theme.sans(Theme.Size.small))
            .foregroundStyle(Theme.ink)
            .focused($focused)
            .heldLine(mono ? Theme.Paint.mono(13) : Theme.Paint.sans(Theme.Size.small))
            .padding(.horizontal, 10)
            .frame(height: 32)
            .background(RoundedRectangle(cornerRadius: Theme.corner).fill(Theme.paper))
            .overlay(
                RoundedRectangle(cornerRadius: Theme.corner)
                    .strokeBorder(focused ? Theme.act : Theme.ruleStrong, lineWidth: focused ? 2 : 1)
            )
        }
    }
}

/// One of the choices in a row of segments.
struct Segment<ID: Hashable> {
    var id: ID
    var label: String
    /// Why it cannot be taken, when it cannot.
    var missing: String?
}

/// One choice of a few, as joined segments: the taken one is pressed into
/// the paper, one that cannot be taken says why.
struct Segments<ID: Hashable>: View {
    /// What is being chosen, for those who cannot see the row.
    let name: String
    let segments: [Segment<ID>]
    let chosen: ID
    let pick: (ID) -> Void

    var body: some View {
        HStack(spacing: 0) {
            ForEach(Array(segments.enumerated()), id: \.offset) { index, segment in
                if index > 0 { Rectangle().fill(Theme.rule).frame(width: 1) }
                Button {
                    pick(segment.id)
                } label: {
                    Text(segment.label)
                        .font(Theme.sans(Theme.Size.meta, segment.id == chosen ? .semibold : .regular))
                        .foregroundStyle(
                            segment.missing != nil ? Theme.ink3 : segment.id == chosen ? Theme.ink : Theme.ink2
                        )
                        .fixedSize()
                        .padding(.horizontal, 7)
                        .frame(maxWidth: .infinity, minHeight: 26)
                        .background(segment.id == chosen ? Theme.paper3 : Theme.paper)
                        .contentShape(Rectangle())
                }
                .buttonStyle(.plain)
                .disabled(segment.missing != nil)
                .help(segment.missing ?? "")
                .accessibilityAddTraits(segment.id == chosen ? .isSelected : [])
            }
        }
        .frame(height: 26)
        .clipShape(RoundedRectangle(cornerRadius: Theme.corner))
        .overlay(RoundedRectangle(cornerRadius: Theme.corner).strokeBorder(Theme.ruleStrong, lineWidth: 1))
        .accessibilityElement(children: .contain)
        .accessibilityLabel(name)
    }
}
