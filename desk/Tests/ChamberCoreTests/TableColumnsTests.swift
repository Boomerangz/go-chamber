import Testing

@testable import ChamberCore

@Suite struct TheColumnsOfATable {
    @Test func aTableThatFitsKeepsItsOwnWidths() {
        #expect(TableColumns.widths(natural: [60, 200, 40], least: [30, 50, 40], room: 600) == [60, 200, 40])
        #expect(TableColumns.widths(natural: [300, 300], least: [10, 10], room: 600) == [300, 300])
    }

    @Test func theLongColumnGivesWayAndTheShortOnesStay() {
        #expect(TableColumns.widths(natural: [60, 900, 40], least: [60, 80, 40], room: 600) == [60, 500, 40])
    }

    @Test func longColumnsShareTheRoomByWhatTheyWouldTake() {
        #expect(TableColumns.widths(natural: [300, 600], least: [50, 50], room: 500) == [175, 325])
    }

    @Test func aColumnIsNeverSetWiderThanItsText() {
        // A longest word measured wider than the cell itself counts as the cell.
        #expect(TableColumns.widths(natural: [30, 500], least: [80, 100], room: 300) == [30, 270])
    }

    @Test func whenEvenTheLongestWordsDoNotFitTheRoomIsSharedByThem() {
        #expect(TableColumns.widths(natural: [400, 400], least: [300, 300], room: 300) == [150, 150])
        #expect(TableColumns.widths(natural: [400, 800], least: [100, 300], room: 200) == [50, 150])
    }

    @Test func nothingToSetTakesNothing() {
        #expect(TableColumns.widths(natural: [], least: [], room: 600).isEmpty)
        #expect(TableColumns.widths(natural: [10], least: [0], room: 0) == [0])
        #expect(TableColumns.widths(natural: [0, 0], least: [0, 0], room: 100) == [0, 0])
    }

    @Test func aColumnWithoutAMeasuredWordIsTakenAsItsText() {
        #expect(TableColumns.widths(natural: [100, 100], least: [100], room: 150) == [75, 75])
    }
}
