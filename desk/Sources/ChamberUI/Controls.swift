import SwiftUI

/// A plain typed command on paper: 6px corners, a 1px border, 30px tall.
/// One primary per group.
struct ChamberButton: ButtonStyle {
    enum Kind {
        case plain, primary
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
            let filled = kind == .primary && enabled
            configuration.label
                .font(Theme.sans(Theme.Size.small))
                .foregroundStyle(!enabled ? Theme.ink3 : filled ? Theme.actInk : Theme.ink)
                .padding(.horizontal, small ? 8 : 12)
                .frame(height: small ? 24 : 30)
                .background(
                    RoundedRectangle(cornerRadius: Theme.corner)
                        .fill(filled ? Theme.act : hovered || configuration.isPressed ? Theme.paper2 : Theme.paper)
                )
                .overlay(
                    RoundedRectangle(cornerRadius: Theme.corner)
                        .strokeBorder(border(filled: filled, hovered: hovered && enabled), lineWidth: 1)
                )
                .contentShape(Rectangle())
        }
    }

    private func border(filled: Bool, hovered: Bool) -> Color {
        if filled { return hovered ? Theme.ink : Theme.act }
        return hovered ? Theme.ruleStrong : Theme.rule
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
