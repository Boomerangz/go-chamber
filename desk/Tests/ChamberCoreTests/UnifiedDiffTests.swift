import ChamberCore
import Testing

@Test func readsHunksWithoutCountingHeadersOrMissingNewlineMarkers() {
    let rows = UnifiedDiff.rows(
        """
        diff --git a/old b/new
        --- a/old
        +++ b/new
        @@ -4,2 +8,2 @@ symbol
         keep
        -removed
        +added
        \\ No newline at end of file
        @@ -20,0 +25 @@
        ++begins with plus
        """)
    #expect(rows.map(\.kind) == [.hunk, .context, .deletion, .addition, .note, .hunk, .addition])
    #expect(rows.map(\.oldLine) == [nil, 4, 5, nil, nil, nil, nil])
    #expect(rows.map(\.newLine) == [nil, 8, nil, 9, nil, nil, 25])
    #expect(rows.last?.text == "+begins with plus")
    #expect(UnifiedDiff.rows("Binary files a and b differ").first?.kind == .note)
}

@Test func keepsLineNumbersAcrossLargePatchesWithCRLFFiles() {
    let lines = 16_384
    let patch = "@@ -0,0 +1,\(lines) @@\n" + String(repeating: "+строка\r\n", count: lines)
    let rows = UnifiedDiff.rows(patch)
    #expect(rows.count == lines + 1)
    #expect(rows.last?.newLine == lines)
    #expect(rows.last?.text == "строка")
}

@Test func aBlankLineGitWroteWithoutItsSpaceIsStillALineOfTheFile() {
    // diff.suppressBlankEmpty leaves an empty context line with nothing in it.
    let rows = UnifiedDiff.rows("@@ -1,3 +1,3 @@\n one\n\n-three\n+THREE\n")
    #expect(rows.map(\.kind) == [.hunk, .context, .context, .deletion, .addition])
    #expect(rows.map(\.oldLine) == [nil, 1, 2, 3, nil])
    #expect(rows.map(\.newLine) == [nil, 1, 2, nil, 3])
    #expect(rows[2].text.isEmpty)
    #expect(UnifiedDiff.rows("\n\ndiff --git a/x b/x\n").isEmpty)
}
