import ChamberCore
import ChamberVM
import ChamberWire
import SwiftUI

/// What stands under the open transcript, in its column: what the agent
/// waits on the owner for, why the owner's last word did not get through,
/// a turn that was cut short, and the composer.
struct ComposerDock: View {
    let workspace: WorkspaceModel
    let composer: ComposerModel
    /// Whether the field takes the keyboard when it shows; not for pictures.
    var takesFocus = true
    @Environment(\.look) private var look

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            // One at a time, the oldest first: the next shows once this
            // one is answered.
            if let request = workspace.requests.first {
                RequestBlock(model: request, position: (1, workspace.requests.count)) { workspace.go($0) }
                    .id(request.id)
                    .padding(.bottom, 4)
            }
            if let failure = composer.failure {
                Text(failure)
                    .font(Theme.sans(Theme.Size.meta))
                    .foregroundStyle(Theme.bad)
                    .fixedSize(horizontal: false, vertical: true)
                    .textSelection(.enabled)
            }
            if composer.canContinue {
                InterruptedBanner(
                    session: workspace.sidebar.session(composer.sessionID), continuing: composer.isContinuing
                ) { composer.resume() }
            }
            ComposerTray(composer: composer, takesFocus: takesFocus) { workspace.submit() }
        }
        .frame(maxWidth: TranscriptDocumentView.column(wide: look.wide), alignment: .leading)
        .padding(.horizontal, look.padding)
        .padding(.top, 10)
        .padding(.bottom, 14)
        .frame(maxWidth: .infinity)
        .background(Theme.paper)
    }
}

/// A turn that ended before it was done, and the way to go on with it.
struct InterruptedBanner: View {
    let session: SessionSnapshot?
    let continuing: Bool
    let resume: () -> Void

    var body: some View {
        HStack(alignment: .firstTextBaseline, spacing: 10) {
            (Text("Turn interrupted").foregroundStyle(Theme.req)
                + Text("  " + Composer.interrupted(session?.interruption)).foregroundStyle(Theme.ink2))
                .font(Theme.sans(Theme.Size.small))
                .fixedSize(horizontal: false, vertical: true)
            Spacer(minLength: 0)
            // Only a session its agent knows by name can be gone on with.
            if session?.nativeId != nil {
                Button(continuing ? "Continuing…" : "Continue", action: resume)
                    .buttonStyle(ChamberButton(.plain, small: true))
                    .disabled(continuing)
            }
        }
        .padding(.horizontal, 12)
        .padding(.vertical, 8)
        .background(Theme.reqWash)
        .overlay(Rectangle().strokeBorder(Theme.reqMark, lineWidth: 1))
    }
}

/// The composer: a tray of pressed paper holding the text and, inside it,
/// what can be done with it. A draft of several lines takes the whole
/// width and the buttons go under it.
struct ComposerTray: View {
    let composer: ComposerModel
    var takesFocus = true
    let submit: () -> Void

    @State private var focused = false
    /// Pictures are being dragged over the field.
    @State private var dragging = false

    var body: some View {
        @Bindable var composer = composer
        Hovering { hovered in
            VStack(alignment: .leading, spacing: 4) {
                if !composer.attachments.isEmpty {
                    AttachmentStrip(composer: composer)
                        .padding(.top, 8)
                        .padding(.trailing, 8)
                }
                tray(text: $composer.text)
            }
            .padding(EdgeInsets(top: 4, leading: 12, bottom: 4, trailing: 4))
            .background(RoundedRectangle(cornerRadius: 12).fill(Theme.paper2))
            .overlay(
                // Dashed while pictures hang over it: not settled yet.
                RoundedRectangle(cornerRadius: 12)
                    .strokeBorder(
                        dragging ? Theme.act : focused || hovered ? Theme.ruleStrong : Theme.rule,
                        style: StrokeStyle(lineWidth: 1, dash: dragging ? [4, 3] : []))
            )
        }
        // The list stands over the transcript, its foot just above the tray.
        .overlay(alignment: .top) {
            CompletionList(completion: composer.completion) { composer.take($0) }
                .alignmentGuide(.top) { $0[.bottom] + 8 }
        }
    }

    private func tray(text: Binding<String>) -> some View {
        TrayLayout {
            ComposerField(
                text: text, placeholder: composer.placeholder,
                submit: { if composer.canSubmit { submit() } },
                escape: { if composer.text.isEmpty, composer.isBusy { composer.stop() } },
                focus: {
                    focused = $0
                    if !$0 { composer.leftField() }
                }, focusOnAppear: takesFocus, steer: { composer.steer($0) },
                caret: { composer.caret(at: $0, in: $1) }, place: composer.caretAsked,
                placed: { composer.caretPlaced() }, files: { composer.attach($0) },
                dragging: { dragging = $0 }
            )
            .sharp()
            actions
        }
    }

    private var actions: some View {
        HStack(spacing: 6) {
            Button {
                // A running turn takes words only, and the tray says so.
                if composer.isBusy {
                    composer.attach([])
                } else {
                    PickedFiles.ask { composer.attach($0) }
                }
            } label: {
                Image(systemName: "paperclip").font(.system(size: 14))
            }
            .buttonStyle(TrayButton(filled: false, bare: true))
            .help(composer.isBusy ? "Images go with the next message" : "Attach images (or paste / drop them)")
            .accessibilityLabel("Attach images")
            if composer.isBusy {
                Button(action: composer.stop) {
                    Image(systemName: "stop.fill").font(.system(size: 11))
                }
                .buttonStyle(TrayButton(filled: false))
                .disabled(composer.isStopping)
                .help(composer.isStopping ? "Stopping…" : "Stop the turn  ⌘.")
                .accessibilityLabel(composer.isStopping ? "Stopping…" : "Stop")
                .keyboardShortcut(".", modifiers: .command)
            }
            Button(action: submit) {
                Image(systemName: composer.isBusy ? "arrow.turn.down.right" : "arrow.up")
                    .font(.system(size: 13, weight: .semibold))
            }
            .buttonStyle(TrayButton(filled: true))
            .disabled(!composer.canSubmit)
            .help(composer.sendLabel)
            .accessibilityLabel(composer.sendLabel)
        }
    }
}

/// The text and, beside it, the buttons; a text of several lines takes
/// the whole width and the buttons go under it, at the right.
struct TrayLayout: Layout {
    var beside: CGFloat = 8
    var under: CGFloat = 4

    private struct Plan {
        var stacked: Bool
        var text: CGSize
        var buttons: CGSize
        var height: CGFloat
    }

    private func plan(_ width: CGFloat, _ subviews: Subviews) -> Plan {
        let buttons = subviews[1].sizeThatFits(.unspecified)
        let narrow = max(0, width - buttons.width - beside)
        let inline = subviews[0].sizeThatFits(ProposedViewSize(width: narrow, height: nil))
        if inline.height <= ComposerField.oneLine + 1 {
            return Plan(
                stacked: false, text: CGSize(width: narrow, height: inline.height), buttons: buttons,
                height: max(inline.height, buttons.height))
        }
        let whole = subviews[0].sizeThatFits(ProposedViewSize(width: width, height: nil))
        return Plan(
            stacked: true, text: CGSize(width: width, height: whole.height), buttons: buttons,
            height: whole.height + under + buttons.height)
    }

    func sizeThatFits(proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) -> CGSize {
        let width = proposal.width ?? 480
        return CGSize(width: width, height: plan(width, subviews).height)
    }

    func placeSubviews(in bounds: CGRect, proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) {
        let plan = plan(bounds.width, subviews)
        subviews[0].place(
            at: bounds.origin, proposal: ProposedViewSize(width: plan.text.width, height: plan.text.height))
        subviews[1].place(
            at: CGPoint(x: bounds.maxX, y: bounds.maxY), anchor: .bottomTrailing,
            proposal: ProposedViewSize(plan.buttons))
    }
}

/// A 32px icon in the composer's tray.
struct TrayButton: ButtonStyle {
    let filled: Bool
    /// No frame until pointed at: for what is done now and then.
    var bare = false
    @Environment(\.isEnabled) private var enabled

    func makeBody(configuration: Configuration) -> some View {
        Hovering { hovered in
            let solid = filled && enabled
            configuration.label
                .foregroundStyle(
                    !enabled ? Theme.ink3 : solid ? Theme.actInk : bare && !hovered ? Theme.ink2 : Theme.ink
                )
                .frame(width: 32, height: 32)
                .background(
                    RoundedRectangle(cornerRadius: Theme.corner)
                        .fill(solid ? Theme.act : hovered && enabled ? Theme.paper3 : Color.clear)
                )
                .overlay(
                    RoundedRectangle(cornerRadius: Theme.corner)
                        .strokeBorder(
                            bare
                                ? Color.clear
                                : solid ? (hovered ? Theme.ink : Theme.act) : filled ? Theme.rule : Theme.ruleStrong,
                            lineWidth: 1)
                )
                .opacity(configuration.isPressed ? 0.8 : 1)
                .contentShape(Rectangle())
        }
    }
}
