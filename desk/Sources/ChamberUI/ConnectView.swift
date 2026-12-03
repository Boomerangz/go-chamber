import ChamberVM
import SwiftUI

/// The step before any window content: which server, with what token.
public struct ConnectView: View {
    @Bindable private var model: ConnectModel

    public init(model: ConnectModel) {
        self.model = model
    }

    private var checking: Bool { model.state == .checking }

    public var body: some View {
        VStack(alignment: .leading, spacing: 14) {
            Text("Connect to go-chamber")
                .font(Theme.sans(Theme.Size.title, .semibold))
                .foregroundStyle(Theme.ink)
            Text(
                "A go-chamber on this Mac is found by itself. For one elsewhere, paste the address it printed when it started."
            )
            .font(Theme.sans(Theme.Size.small))
            .foregroundStyle(Theme.ink2)
            .fixedSize(horizontal: false, vertical: true)
            ChamberField(label: "Server", text: $model.urlText, prompt: ConnectModel.localServer, mono: true) {
                Task { await model.connect() }
            }
            ChamberField(
                label: "Token", text: $model.tokenText, prompt: "not needed for a server on this Mac", secret: true
            ) { Task { await model.connect() } }
            if case .failed(let reason) = model.state {
                Text(reason)
                    .font(Theme.sans(Theme.Size.small))
                    .foregroundStyle(Theme.bad)
                    .fixedSize(horizontal: false, vertical: true)
            }
            HStack {
                Spacer()
                Button {
                    Task { await model.connect() }
                } label: {
                    HStack(spacing: 7) {
                        if checking { BusyRing() }
                        Text(checking ? "Connecting…" : "Connect")
                    }
                }
                .buttonStyle(ChamberButton(.primary))
                .keyboardShortcut(.defaultAction)
                .disabled(checking)
            }
        }
        .frame(width: 380)
        .frame(maxWidth: .infinity, maxHeight: .infinity)
        .background(Theme.paper)
    }
}
