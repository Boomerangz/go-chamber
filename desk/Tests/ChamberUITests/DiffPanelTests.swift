import ChamberCore
import SwiftUI
import Testing

@testable import ChamberUI

@MainActor @Suite(.enabled(if: Snapshot.canRender)) struct DiffPanelTests {
    @Test func nativeDiffDisplaysBothLineNumbersAndChangeSigns() throws {
        let raw = "@@ -8,2 +8,2 @@\n контекст\n-прежде\n+теперь\n"
        let result = try Snapshot.verify(
            DiffLines(rows: UnifiedDiff.rows(raw)), named: "worktree-diff",
            size: CGSize(width: 540, height: 180))
        #expect(result.matched, "\(result)")
    }
}
