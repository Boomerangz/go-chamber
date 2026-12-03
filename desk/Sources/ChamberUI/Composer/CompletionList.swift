import ChamberCore
import ChamberVM
import SwiftUI

/// What the composer offers for the word under the caret: files of the
/// session's folder, or the agent's commands. While the next list is
/// looked up the last one stays, dimmed; a lookup that has nothing to show
/// says so in a quiet line.
struct CompletionList: View {
    /// The tallest the list grows before it scrolls.
    static let tallest: CGFloat = 248

    let completion: CompletionModel
    let take: (Completion.Option) -> Void

    var body: some View {
        if completion.isOpen {
            let options = completion.options
            ScrollViewReader { proxy in
                Capped(height: Self.tallest) {
                    VStack(alignment: .leading, spacing: 0) {
                        ForEach(Array(options.enumerated()), id: \.element.id) { index, option in
                            CompletionRow(option: option, active: index == completion.active) {
                                take(option)
                            } point: {
                                completion.point(at: index)
                            }
                            .id(option.id)
                        }
                    }
                    .padding(.vertical, 4)
                }
                .onChange(of: completion.active) { _, active in
                    if options.indices.contains(active) { proxy.scrollTo(options[active].id) }
                }
            }
            .opacity(completion.isStale ? 0.55 : 1)
            .modifier(Sheet())
            .accessibilityLabel(completion.token?.kind == .file ? "Files" : "Commands")
        } else if let note = completion.note {
            if completion.isSearching {
                // A quick answer never flashes "searching…".
                Late { line(note) }
            } else {
                line(note)
            }
        }
    }

    private func line(_ note: String) -> some View {
        Text(note)
            .font(Theme.sans(Theme.Size.meta))
            .foregroundStyle(Theme.ink3)
            .lineLimit(2)
            .padding(.horizontal, 12)
            .padding(.vertical, 8)
            .frame(maxWidth: .infinity, alignment: .leading)
            .modifier(Sheet())
    }

    /// Shows what it holds after a moment; in a picture, at once.
    private struct Late<Content: View>: View {
        @ViewBuilder var content: Content
        @State private var shown = false
        @Environment(\.marksHoldStill) private var still

        var body: some View {
            content
                .opacity(shown || still ? 1 : 0)
                .task {
                    try? await Task.sleep(for: .milliseconds(180))
                    shown = true
                }
        }
    }

    /// The same paper as everything else, set apart by an ink border alone.
    private struct Sheet: ViewModifier {
        func body(content: Content) -> some View {
            content
                .frame(maxWidth: .infinity, alignment: .leading)
                .background(RoundedRectangle(cornerRadius: Theme.corner).fill(Theme.paper))
                .clipShape(RoundedRectangle(cornerRadius: Theme.corner))
                .overlay(RoundedRectangle(cornerRadius: Theme.corner).strokeBorder(Theme.ink, lineWidth: 1))
        }
    }
}

/// One thing to take: how it is written and, for a command, what it does.
private struct CompletionRow: View {
    let option: Completion.Option
    let active: Bool
    let take: () -> Void
    let point: () -> Void

    var body: some View {
        Button(action: take) {
            HStack(alignment: .firstTextBaseline, spacing: 10) {
                Text(option.label)
                    .font(Theme.sans(Theme.Size.small))
                    .foregroundStyle(active ? Theme.act : Theme.ink)
                    .lineLimit(1)
                    .truncationMode(.middle)
                    .layoutPriority(1)
                if let detail = option.detail {
                    Text(detail)
                        .font(Theme.sans(Theme.Size.meta))
                        .foregroundStyle(Theme.ink2)
                        .lineLimit(1)
                }
                Spacer(minLength: 0)
            }
            .padding(.horizontal, 12)
            .frame(minHeight: 30)
            .background(active ? Theme.actWash : Color.clear)
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .onHover { if $0 { point() } }
        .accessibilityAddTraits(active ? .isSelected : [])
    }
}
