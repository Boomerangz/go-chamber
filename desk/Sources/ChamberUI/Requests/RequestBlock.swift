import ChamberCore
import ChamberVM
import ChamberWire
import SwiftUI

/// The REQUIRES block: what an agent waits on the owner for, with the
/// answer in it. Amber for a permission, ink-blue for a question or a form.
/// The title and the answer stay in sight; what is asked scrolls between
/// them once it is taller than the block allows.
struct RequestBlock: View {
    /// How tall what is asked may stand before it scrolls.
    static let tallest: CGFloat = 300

    let model: RequestModel
    /// Where this one stands among the requests that wait, when several do.
    var position: (index: Int, count: Int)?
    /// A link in what is asked was pressed.
    var follow: (String) -> Void = { _ in }

    private var asksToChoose: Bool {
        if case .permission = model.card.body { false } else { true }
    }

    var body: some View {
        let tint = asksToChoose ? Theme.act : Theme.reqMark
        let shape = RoundedRectangle(cornerRadius: Theme.corner)
        VStack(alignment: .leading, spacing: 8) {
            title
            Capped(height: Self.tallest) {
                VStack(alignment: .leading, spacing: 8) {
                    if let prompt = model.card.prompt {
                        Text(prompt)
                            .font(Theme.sans(Theme.Size.body))
                            .foregroundStyle(Theme.ink2)
                            .fixedSize(horizontal: false, vertical: true)
                            .textSelection(.enabled)
                    }
                    switch model.card.body {
                    case .permission(let permission): PermissionBody(permission: permission, follow: follow)
                    case .questions(let questions): QuestionsBody(model: model, questions: questions)
                    case .form(let message, let fields): FormBody(model: model, message: message, fields: fields)
                    }
                }
                .frame(maxWidth: .infinity, alignment: .leading)
            }
            switch model.card.body {
            case .permission(let permission): PermissionAnswer(model: model, permission: permission)
            case .questions: QuestionsAnswer(model: model)
            case .form: FormAnswer(model: model)
            }
            if let failure = model.failure {
                Text(failure)
                    .font(Theme.sans(Theme.Size.small))
                    .foregroundStyle(Theme.bad)
                    .fixedSize(horizontal: false, vertical: true)
            }
        }
        .padding(EdgeInsets(top: 14, leading: 14, bottom: 14, trailing: 14))
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(Theme.paper)
        .overlay(alignment: .top) { Rectangle().fill(tint).frame(height: 3) }
        .clipShape(shape)
        .overlay(shape.strokeBorder(tint, lineWidth: 1))
    }

    private var title: some View {
        HStack(alignment: .firstTextBaseline, spacing: 10) {
            Text(model.card.keyword)
                .font(Theme.sans(Theme.Size.small))
                .foregroundStyle(asksToChoose ? Theme.act : Theme.req)
                .fixedSize()
            Text(model.card.title)
                .font(Theme.sans(Theme.Size.title, .semibold))
                .foregroundStyle(Theme.ink)
                .lineLimit(2)
            if let position, position.count > 1 {
                Text("· \(position.index) of \(position.count)")
                    .font(Theme.sans(Theme.Size.meta))
                    .foregroundStyle(Theme.ink3)
                    .fixedSize()
            }
            Spacer(minLength: 0)
        }
    }
}

// MARK: - Permission

private struct PermissionBody: View {
    let permission: RequestCard.Permission
    let follow: (String) -> Void
    @State private var showsRaw = false

    var body: some View {
        if let tool = permission.tool {
            (Text("tool: ").foregroundStyle(Theme.ink3) + Text(tool).foregroundStyle(Theme.ink))
                .font(Theme.sans(Theme.Size.meta))
        }
        if let plan = permission.plan {
            ProseView(markdown: plan, link: follow).sharp()
        } else {
            if let note = permission.note {
                Text(note).font(Theme.sans(Theme.Size.small)).foregroundStyle(Theme.ink2)
                    .fixedSize(horizontal: false, vertical: true)
            }
            if let command = permission.command {
                OutputBlock(text: command, color: Theme.ink)
            } else if let path = permission.path {
                Text(path).font(Theme.mono()).foregroundStyle(Theme.ink).textSelection(.enabled)
            }
            if let raw = permission.raw {
                if permission.command == nil, permission.path == nil {
                    OutputBlock(text: raw, color: Theme.ink2)
                } else {
                    Button(showsRaw ? "−  Raw input" : "+  Raw input") { showsRaw.toggle() }
                        .buttonStyle(QuietLink())
                    if showsRaw { OutputBlock(text: raw, color: Theme.ink2) }
                }
            }
        }
    }
}

private struct PermissionAnswer: View {
    let model: RequestModel
    let permission: RequestCard.Permission

    var body: some View {
        @Bindable var model = model
        HStack(spacing: 8) {
            Button(model.acting == .allow ? "Allowing…" : "Allow") { model.allow() }
                .buttonStyle(ChamberButton(.answer))
                .disabled(model.acting != nil)
            if permission.perSession {
                Button(model.acting == .session ? "Allowing…" : "Allow for session") { model.allowForSession() }
                    .buttonStyle(ChamberButton(.plain))
                    .disabled(model.acting != nil)
            }
            Button("Deny") { model.denying.toggle() }
                .buttonStyle(ChamberButton(.danger))
                .disabled(model.acting != nil)
        }
        .padding(.top, 4)
        if permission.perSession, !permission.grants.isEmpty {
            Text("for session: " + permission.grants.joined(separator: " · "))
                .font(Theme.sans(Theme.Size.meta))
                .foregroundStyle(Theme.ink3)
                .fixedSize(horizontal: false, vertical: true)
        }
        if model.denying {
            HStack(spacing: 8) {
                BareField(label: "Deny reason", text: $model.reason, prompt: "Reason (optional)") { model.deny() }
                Button(model.acting == .deny ? "Denying…" : "Confirm deny") { model.deny() }
                    .buttonStyle(ChamberButton(.danger))
                    .disabled(model.acting != nil)
            }
        }
    }
}

// MARK: - Questions

private struct QuestionsBody: View {
    let model: RequestModel
    let questions: [RequestCard.Question]

    var body: some View {
        ForEach(Array(questions.enumerated()), id: \.offset) { _, question in
            VStack(alignment: .leading, spacing: 4) {
                if let header = question.header {
                    Text(header).font(Theme.sans(Theme.Size.label)).foregroundStyle(Theme.ink3)
                }
                Text(question.text)
                    .font(Theme.sans(Theme.Size.body, .semibold))
                    .foregroundStyle(Theme.ink)
                    .fixedSize(horizontal: false, vertical: true)
                    .padding(.bottom, 2)
                ForEach(Array(question.options.enumerated()), id: \.offset) { _, option in
                    OptionRow(
                        option: option, multi: question.multi,
                        checked: model.answers.isPicked(option.label, in: question)
                    ) {
                        model.answers.toggle(option.label, in: question)
                    }
                    .disabled(model.acting != nil)
                }
                if question.custom {
                    BareField(
                        label: "Other \(question.text)",
                        text: Binding(
                            get: { model.answers.typed(in: question) },
                            set: { model.answers.type($0, in: question) }), prompt: "Other…"
                    ) { model.submit() }
                    .disabled(model.acting != nil)
                }
            }
            .padding(.top, 4)
        }
    }
}

private struct QuestionsAnswer: View {
    let model: RequestModel

    var body: some View {
        HStack(spacing: 8) {
            Button(model.acting == .submit ? "Sending…" : "Submit") { model.submit() }
                .buttonStyle(ChamberButton(.answer))
                .disabled(model.acting != nil || !model.canSubmit)
            Button(model.acting == .decline ? "Skipping…" : "Skip") { model.decline() }
                .buttonStyle(ChamberButton(.plain))
                .disabled(model.acting != nil)
            if let progress = model.progress {
                Text(progress).font(Theme.sans(Theme.Size.meta)).foregroundStyle(Theme.ink3)
            }
        }
        .padding(.top, 4)
    }
}

/// One option of a question: a bordered row that washes blue when taken.
private struct OptionRow: View {
    let option: RequestCard.Option
    let multi: Bool
    let checked: Bool
    let toggle: () -> Void

    var body: some View {
        Button(action: toggle) {
            Hovering { hovered in
                HStack(alignment: .firstTextBaseline, spacing: 10) {
                    ChoiceMark(checked: checked, multi: multi)
                        .alignmentGuide(.firstTextBaseline) { $0[.bottom] - 1 }
                    VStack(alignment: .leading, spacing: 2) {
                        Text(option.label)
                            .font(Theme.sans(Theme.Size.body, .semibold))
                            .foregroundStyle(Theme.ink)
                        if let description = option.description {
                            Text(description)
                                .font(Theme.sans(Theme.Size.meta))
                                .foregroundStyle(Theme.ink2)
                                .fixedSize(horizontal: false, vertical: true)
                        }
                        if let preview = option.preview {
                            OutputBlock(text: preview, color: Theme.ink2).padding(.top, 4)
                        }
                    }
                    Spacer(minLength: 0)
                }
                .padding(.horizontal, 10)
                .padding(.vertical, 8)
                .background(RoundedRectangle(cornerRadius: Theme.corner).fill(checked ? Theme.actWash : Theme.paper))
                .overlay(
                    RoundedRectangle(cornerRadius: Theme.corner)
                        .strokeBorder(checked ? Theme.act : hovered ? Theme.ink3 : Theme.rule, lineWidth: 1)
                )
                .contentShape(Rectangle())
            }
        }
        .buttonStyle(.plain)
        .accessibilityAddTraits(checked ? .isSelected : [])
    }
}

/// A radio or a checkbox: a 12px square on the sheet, ink-blue when taken;
/// the radio keeps a paper gap inside, the checkbox a paper tick.
struct ChoiceMark: View {
    let checked: Bool
    let multi: Bool

    var body: some View {
        ZStack {
            RoundedRectangle(cornerRadius: 1)
                .fill(checked && multi ? Theme.act : Theme.paper)
            RoundedRectangle(cornerRadius: 1)
                .strokeBorder(checked ? Theme.act : Theme.ruleStrong, lineWidth: 1)
            if checked, multi {
                Image(systemName: "checkmark")
                    .font(.system(size: 8, weight: .bold))
                    .foregroundStyle(Theme.paper)
            } else if checked {
                Rectangle().fill(Theme.act).padding(3)
            }
        }
        .frame(width: 12, height: 12)
    }
}

// MARK: - Form

private struct FormBody: View {
    let model: RequestModel
    let message: String?
    let fields: [RequestCard.Field]

    var body: some View {
        if let message {
            Text(message)
                .font(Theme.sans(Theme.Size.body))
                .foregroundStyle(Theme.ink2)
                .fixedSize(horizontal: false, vertical: true)
        }
        ForEach(fields, id: \.name) { field in
            VStack(alignment: .leading, spacing: 4) {
                switch field.kind {
                case .flag:
                    Button {
                        model.values.set(!model.values.flag(of: field.name), for: field.name)
                    } label: {
                        HStack(spacing: 8) {
                            ChoiceMark(checked: model.values.flag(of: field.name), multi: true)
                            label(of: field)
                        }
                        .contentShape(Rectangle())
                    }
                    .buttonStyle(.plain)
                case .choice(let options):
                    label(of: field)
                    Picker(field.label, selection: text(of: field)) {
                        Text("").tag("")
                        ForEach(options, id: \.self) { Text($0).tag($0) }
                    }
                    .labelsHidden()
                    .pickerStyle(.menu)
                    .fixedSize()
                case .text, .number:
                    label(of: field)
                    BareField(label: field.label, text: text(of: field)) { model.submit() }
                }
                if let description = field.description {
                    Text(description)
                        .font(Theme.sans(Theme.Size.meta))
                        .foregroundStyle(Theme.ink3)
                        .fixedSize(horizontal: false, vertical: true)
                }
            }
            .disabled(model.acting != nil)
        }
    }

    private func label(of field: RequestCard.Field) -> some View {
        Text(field.required ? field.label + " *" : field.label)
            .font(Theme.sans(Theme.Size.small))
            .foregroundStyle(Theme.ink)
    }

    private func text(of field: RequestCard.Field) -> Binding<String> {
        Binding(get: { model.values.text(of: field.name) }, set: { model.values.set($0, for: field.name) })
    }
}

private struct FormAnswer: View {
    let model: RequestModel

    var body: some View {
        HStack(spacing: 8) {
            Button(model.acting == .submit ? "Sending…" : "Accept") { model.submit() }
                .buttonStyle(ChamberButton(.answer))
                .disabled(model.acting != nil || !model.canSubmit)
            Button(model.acting == .decline ? "Declining…" : "Decline") { model.decline() }
                .buttonStyle(ChamberButton(.danger))
                .disabled(model.acting != nil)
        }
        .padding(.top, 4)
    }
}

// MARK: - Pieces

/// What an agent would run or send: mono on pressed paper beside a rule.
struct OutputBlock: View {
    let text: String
    let color: Color

    var body: some View {
        Text(text)
            .font(Theme.mono())
            .foregroundStyle(color)
            .lineSpacing(3)
            .textSelection(.enabled)
            .fixedSize(horizontal: false, vertical: true)
            .frame(maxWidth: .infinity, alignment: .leading)
            .padding(.horizontal, 12)
            .padding(.vertical, 8)
            .background(Theme.paper2)
            .overlay(alignment: .leading) { Rectangle().fill(Theme.ruleStrong).frame(width: 1) }
    }
}

/// As tall as what it holds, up to a height; from there it scrolls.
struct Capped<Content: View>: View {
    let height: CGFloat
    @ViewBuilder var content: Content

    var body: some View {
        CapLayout(cap: height) {
            ViewThatFits(in: .vertical) {
                content
                ScrollView { content }
            }
        }
    }
}

/// Never taller than what it holds, never taller than the cap: a frame
/// with a greatest height would also grow into room it is offered.
private struct CapLayout: Layout {
    let cap: CGFloat

    func sizeThatFits(proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) -> CGSize {
        guard let held = subviews.first else { return .zero }
        let whole = held.sizeThatFits(ProposedViewSize(width: proposal.width, height: nil))
        return CGSize(width: whole.width, height: min(whole.height, cap))
    }

    func placeSubviews(in bounds: CGRect, proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) {
        subviews.first?.place(at: bounds.origin, proposal: ProposedViewSize(bounds.size))
    }
}
