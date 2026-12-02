import ChamberCore
import ChamberVM
import Foundation
import SwiftUI
import Testing

@testable import ChamberUI

/// Remembers nothing and finds no server on this machine.
private struct BlankKeeper: ConnectionKeeper {
    func savedURL() -> String? { nil }
    func saveURL(_ url: String) {}
    func token(for url: URL) -> String? { nil }
    func saveToken(_ token: String, for url: URL) {}
    func localToken() -> String? { nil }
}

private struct FixedProbe: ServerProbe {
    var answer: ProbeResult

    func probe(_ address: ServerAddress) async -> ProbeResult { answer }
}

@MainActor @Suite(.serialized, .enabled(if: Snapshot.canRender)) struct ConnectSnapshots {
    private let size = CGSize(width: 640, height: 400)

    private func form(_ model: ConnectModel) -> some View {
        ConnectView(model: model).environment(\.marksHoldStill, true)
    }

    @Test(arguments: [false, true]) func theFirstLaunch(dark: Bool) throws {
        let model = ConnectModel(keeper: BlankKeeper(), probe: FixedProbe(answer: .unauthorized))
        let verdict = try Snapshot.verify(
            form(model), named: dark ? "connect-first-dark" : "connect-first", size: size, dark: dark)
        #expect(verdict.matched, "\(verdict)")
    }

    @Test func aRefusedToken() async throws {
        let model = ConnectModel(keeper: BlankKeeper(), probe: FixedProbe(answer: .unauthorized))
        model.urlText = "mini.local:7777"
        model.tokenText = "not-the-token"
        await model.connect()
        let verdict = try Snapshot.verify(form(model), named: "connect-refused", size: size)
        #expect(verdict.matched, "\(verdict)")
    }
}
