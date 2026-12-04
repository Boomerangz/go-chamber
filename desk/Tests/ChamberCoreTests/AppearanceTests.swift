import Foundation
import Testing

@testable import ChamberCore

private func read(_ json: String) throws -> Appearance {
    try JSONDecoder().decode(Appearance.self, from: Data(json.utf8))
}

@Suite struct TheOwnersReadingSetup {
    @Test func leftAloneItFollowsTheSystemInChambersColours() {
        let setup = Appearance()
        #expect(setup.sheet == .system)
        #expect(setup.scheme == "chamber")
        #expect(setup.text == .standard)
        #expect(!setup.wide)
        #expect(setup.agentIcons == .mono)
        #expect(setup.colours == Schemes.chamber)
    }

    @Test func itIsKeptAndReadBackWhole() throws {
        var setup = Appearance()
        setup.sheet = .dark
        setup.scheme = "nord"
        setup.text = .large
        setup.wide = true
        setup.agentIcons = .color
        let kept = try JSONEncoder().encode(setup)
        #expect(try JSONDecoder().decode(Appearance.self, from: kept) == setup)
        // In the web client's words.
        let words = try #require(try JSONSerialization.jsonObject(with: kept) as? [String: Any])
        #expect(words["theme"] as? String == "dark")
        #expect(words["scheme"] as? String == "nord")
        #expect(words["text"] as? String == "large")
        #expect(words["wide"] as? Bool == true)
        #expect(words["agentIcons"] as? String == "color")
    }

    @Test func customDisplayMetricsSurviveRelaunch() throws {
        let json = #"{"pointSize":32,"fontFamily":"Georgia","lineSpacing":6,"padding":38,"interfaceZoom":135}"#
        let kept = try JSONEncoder().encode(read(json))
        let values = try #require(try JSONSerialization.jsonObject(with: kept) as? [String: Any])
        #expect(values["pointSize"] as? Int == 32)
        #expect(values["fontFamily"] as? String == "Georgia")
        #expect(values["lineSpacing"] as? Int == 6)
        #expect(values["padding"] as? Int == 38)
        #expect(values["interfaceZoom"] as? Int == 135)
    }

    @Test func theDefaultSizeIsKeptByTheWebsWord() throws {
        let kept = try JSONEncoder().encode(Appearance())
        let words = try #require(try JSONSerialization.jsonObject(with: kept) as? [String: Any])
        #expect(words["text"] as? String == "default")
    }

    /// A setup kept by another client, or a broken one, still opens.
    @Test func whatIsNotKnownIsLeftAtItsDefault() throws {
        #expect(try read("{}") == Appearance())
        let odd = try read(
            #"{"theme":"sepia","scheme":"neon","text":"huge","wide":"yes","agentIcons":7,"smoothing":false}"#)
        #expect(odd == Appearance())
        let part = try read(#"{"theme":"light","scheme":"gruvbox"}"#)
        #expect(part.sheet == .light)
        #expect(part.scheme == "gruvbox")
        #expect(part.text == .standard)
    }

    @Test func theSheetIsDarkByChoiceOrByTheSystem() {
        var setup = Appearance()
        #expect(setup.isDark(system: true))
        #expect(!setup.isDark(system: false))
        setup.sheet = .dark
        #expect(setup.isDark(system: false))
        setup.sheet = .light
        #expect(!setup.isDark(system: true))
    }

    @Test func theChoicesHaveTheirWords() {
        #expect(Appearance.Sheet.allCases.map(\.word) == ["System", "Light", "Dark"])
        #expect(Appearance.TextSize.allCases.map(\.word) == ["Small", "Default", "Large"])
        #expect(Appearance.TextSize.allCases.map(\.points) == [14, 15, 16])
        #expect(Appearance.AgentIcons.allCases.map(\.word) == ["Monochrome", "Color"])
    }
}

@Suite struct TheColourSchemes {
    @Test func chamberComesFirstAndTheWebsFollow() {
        #expect(Schemes.all.first == Schemes.chamber)
        #expect(
            Schemes.all.map(\.name) == [
                "Chamber", "Nord", "Gruvbox", "Solarized", "Catppuccin", "Tokyo Night", "Dracula", "Rosé Pine",
            ])
        #expect(Set(Schemes.all.map(\.id)).count == Schemes.all.count)
    }

    @Test func aSchemeIsFoundByItsIdAndChamberStandsInForAStranger() {
        #expect(Schemes.find("nord").name == "Nord")
        #expect(Schemes.find("neon") == Schemes.chamber)
        #expect(Schemes.find("") == Schemes.chamber)
    }

    @Test func eachSheetHasItsPalette() {
        let nord = Schemes.find("nord")
        #expect(nord.palette(dark: false).paper == 0xeceff4)
        #expect(nord.palette(dark: true).paper == 0x2e3440)
        #expect(Schemes.chamber.palette(dark: false).ink == 0x2c2b27)
        #expect(Schemes.chamber.palette(dark: true).ink == 0xd4cfc4)
    }

    /// Only Chamber's light sheet prints the mark lighter than the words.
    @Test func theMarkOfWhatNeedsTheOwner() {
        #expect(Schemes.chamber.reqMark(dark: false) == 0xb86a00)
        #expect(Schemes.chamber.reqMark(dark: true) == 0xe3a33a)
        let nord = Schemes.find("nord")
        #expect(nord.reqMark(dark: false) == nord.light.req)
        #expect(nord.reqMark(dark: true) == nord.dark.req)
    }

    /// Words must stay readable on their paper in every scheme.
    @Test func inkStandsOutFromPaperOnEverySheet() {
        func luminance(_ hex: UInt32) -> Double {
            func channel(_ value: UInt32) -> Double {
                let part = Double(value & 0xff) / 255
                return part <= 0.03928 ? part / 12.92 : pow((part + 0.055) / 1.055, 2.4)
            }
            return 0.2126 * channel(hex >> 16) + 0.7152 * channel(hex >> 8) + 0.0722 * channel(hex)
        }
        func contrast(_ one: UInt32, _ other: UInt32) -> Double {
            let (a, b) = (luminance(one), luminance(other))
            return (max(a, b) + 0.05) / (min(a, b) + 0.05)
        }
        for scheme in Schemes.all {
            for palette in [scheme.light, scheme.dark] {
                #expect(contrast(palette.ink, palette.paper) >= 4.5, "\(scheme.name) ink")
                #expect(contrast(palette.ink3, palette.paper) >= 4.5, "\(scheme.name) ink3")
            }
        }
    }
}
