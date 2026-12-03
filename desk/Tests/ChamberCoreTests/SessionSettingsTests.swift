import ChamberCore
import ChamberWire
import Testing

private let efforts = ["low", "medium", "high"]

private let claudes = [
    ModelInfo(id: "opus", name: "Opus", description: "Deep reasoning", efforts: efforts),
    ModelInfo(id: "haiku", name: "Haiku", description: "Fastest"),
]

private let routed = [
    ModelInfo(id: "anthropic/opus", name: "Opus", provider: "Anthropic", efforts: ["high"]),
    ModelInfo(id: "anthropic/haiku", name: "Haiku", description: "small", provider: "Anthropic"),
    ModelInfo(id: "openai/gpt", name: "GPT", provider: "OpenAI", efforts: ["minimal", "high"], default: true),
]

@Suite struct OfferingEfforts {
    @Test func aModelOffersItsOwn() {
        #expect(Models.efforts(for: "opus", among: claudes) == efforts)
        #expect(Models.efforts(for: "haiku", among: claudes).isEmpty)
    }

    @Test func theDefaultOffersWhatTheModelItStandsForTakes() {
        #expect(Models.efforts(for: "", among: routed) == ["minimal", "high"])
    }

    @Test func aDefaultNobodyNamedOffersEveryEffortThereIs() {
        #expect(Models.efforts(for: "", among: claudes) == efforts)
        // In the order they are met, each once.
        let mixed = [
            ModelInfo(id: "a", name: "A", efforts: ["high", "low"]),
            ModelInfo(id: "b", name: "B", efforts: ["low", "max"]),
        ]
        #expect(Models.efforts(for: "", among: mixed) == ["high", "low", "max"])
    }

    @Test func aModelTheListDoesNotHaveOffersEveryEffortToo() {
        #expect(Models.efforts(for: "gone", among: claudes) == efforts)
    }

    @Test func anEffortTheModelDoesNotTakeIsDropped() {
        let kept = Models.settled(ModelChoice(model: "opus", effort: "high"), among: claudes)
        #expect(kept == ModelChoice(model: "opus", effort: "high"))
        let dropped = Models.settled(ModelChoice(model: "haiku", effort: "high"), among: claudes)
        #expect(dropped == ModelChoice(model: "haiku", effort: ""))
    }

    @Test func theEffortIsNamedAsTheAgentNamesIt() {
        #expect(Models.effortWord(for: .claude) == "Reasoning effort")
        #expect(Models.effortWord(for: .opencode) == "Variant")
    }
}

@Suite struct NamingAModel {
    @Test func theNameComesFromTheList() {
        #expect(Models.label(ModelChoice(model: "opus", effort: ""), among: claudes) == "Opus")
        #expect(Models.label(ModelChoice(model: "opus", effort: "high"), among: claudes) == "Opus · high")
    }

    @Test func aModelTheListDoesNotHaveKeepsItsOwnName() {
        #expect(Models.label(ModelChoice(model: "claude-x", effort: ""), among: []) == "claude-x")
    }

    @Test func noModelIsTheDefaultOne() {
        #expect(Models.label(ModelChoice(model: "", effort: ""), among: claudes) == "Default model")
        #expect(Models.label(ModelChoice(model: "", effort: "low"), among: claudes) == "Default model · low")
    }

    @Test func theDefaultSaysWhereItComesFrom() {
        #expect(Models.defaultNote(among: claudes, agent: .claude) == "From Claude settings")
        #expect(Models.defaultNote(among: routed, agent: .opencode) == "GPT, from OpenCode config")
        #expect(Models.defaultNote(among: [], agent: .codex) == "From Codex config")
        #expect(Models.defaultNote(among: [], agent: .native) == "From Native providers")
        #expect(Models.defaultNote(among: [], agent: .unknown("pi")) == "From the agent's config")
    }
}

@Suite struct ListingModels {
    @Test func aPlainListIsShownAsItCame() {
        let options = Models.options(among: claudes)
        #expect(options.map(\.id) == ["opus", "haiku"])
        #expect(options.map(\.name) == ["Opus", "Haiku"])
        #expect(options.map(\.note) == ["Deep reasoning", "Fastest"])
        #expect(options.allSatisfy { $0.heading == nil })
    }

    @Test func modelsOfProvidersStandUnderTheirProvider() {
        let options = Models.options(among: routed)
        #expect(options.map(\.heading) == ["Anthropic", nil, "OpenAI"])
        // Two providers may name a model alike: the id tells them apart.
        #expect(options.map(\.note) == ["anthropic/opus", "anthropic/haiku · small", "openai/gpt"])
    }

    @Test func aSearchLooksAtNameIdAndProvider() {
        #expect(Models.options(among: routed, matching: "hai").map(\.id) == ["anthropic/haiku"])
        #expect(Models.options(among: routed, matching: "OPENAI").map(\.id) == ["openai/gpt"])
        #expect(Models.options(among: routed, matching: "  ").count == 3)
        #expect(Models.options(among: routed, matching: "nothing").isEmpty)
        // The first one left of a provider carries its heading.
        #expect(Models.options(among: routed, matching: "haiku").map(\.heading) == ["Anthropic"])
    }

    @Test func onlyLongListsAreSearched() {
        #expect(!Models.isSearched(for: .claude))
        #expect(!Models.isSearched(for: .codex))
        #expect(Models.isSearched(for: .opencode))
        #expect(Models.isSearched(for: .native))
    }

    @Test func onlyOpenCodeListsModelsPerFolder() {
        #expect(Models.folder(for: .opencode, in: "/w") == "/w")
        #expect(Models.folder(for: .claude, in: "/w") == nil)
    }

    @Test func aListThatCouldNotBeRefreshedSaysSo() {
        #expect(!Models.isStale(claudes))
        var old = claudes
        old[1].stale = true
        #expect(Models.isStale(old))
    }

    @Test func aSessionsChoiceIsReadFromItsSnapshot() {
        var session = SessionSnapshot(id: "s", agent: .claude, cwd: "/w", status: .idle)
        #expect(ModelChoice(of: session) == ModelChoice(model: "", effort: ""))
        session.model = "opus"
        session.effort = "high"
        #expect(ModelChoice(of: session) == ModelChoice(model: "opus", effort: "high"))
    }
}

@Suite struct ChoosingAPermissionMode {
    @Test func everyAgentHasItsOwnModes() {
        #expect(
            PermissionModes.offered(by: .claude).map(\.id) == ["default", "acceptEdits", "plan", "bypassPermissions"])
        #expect(
            PermissionModes.offered(by: .claude).map(\.label)
                == ["ask before edits", "accept edits", "plan only", "bypass permissions"])
        #expect(PermissionModes.offered(by: .codex).map(\.id) == ["read-only", "auto", "full-access"])
        #expect(PermissionModes.offered(by: .codex).map(\.label) == ["read only", "auto", "full access"])
        #expect(
            PermissionModes.offered(by: .native).map(\.label) == ["read only", "ask before changes", "full access"])
        #expect(PermissionModes.offered(by: .opencode).isEmpty)
        #expect(PermissionModes.offered(by: .unknown("pi")).isEmpty)
    }

    @Test func aModeIsNamedAsItsAgentNamesIt() {
        #expect(PermissionModes.label(of: "", for: .claude) == "Default mode")
        #expect(PermissionModes.label(of: "plan", for: .claude) == "plan only")
        #expect(PermissionModes.label(of: "auto", for: .native) == "ask before changes")
        // A mode this client has not heard of keeps its own word.
        #expect(PermissionModes.label(of: "dontAsk", for: .claude) == "dontAsk")
    }

    @Test func someModesNeverAsk() {
        #expect(PermissionModes.neverAsks("bypassPermissions"))
        #expect(PermissionModes.neverAsks("full-access"))
        #expect(PermissionModes.neverAsks("danger-full-access"))
        #expect(!PermissionModes.neverAsks("plan"))
        #expect(!PermissionModes.neverAsks(""))
        #expect(!PermissionModes.neverAsks(nil))
    }

    @Test func goingToAModeThatNeverAsksIsConfirmedFirst() {
        #expect(PermissionModes.wantsConfirming("bypassPermissions", after: ""))
        #expect(PermissionModes.wantsConfirming("full-access", after: "auto"))
        #expect(!PermissionModes.wantsConfirming("plan", after: ""))
        // Already there: nothing new to agree to.
        #expect(!PermissionModes.wantsConfirming("full-access", after: "danger-full-access"))
    }

    @Test func theQuestionSaysWhatTheModeMeans() {
        #expect(
            PermissionModes.warning(before: "bypassPermissions", for: .claude)
                == "bypass permissions: the agent won't ask before acting. It restarts to apply it.")
        #expect(
            PermissionModes.warning(before: "full-access", for: .codex)
                == "full access: the agent won't ask before acting.")
    }

    @Test func aSessionThatNeverAsksIsMarked() {
        #expect(PermissionModes.unguardedWord(for: .claude) == "no approvals")
        #expect(PermissionModes.unguardedWord(for: .codex) == "full access")
    }
}

@Suite struct AChoiceTheServerKeeps {
    @Test func untilTheOwnerChoosesTheServersValueShows() {
        let chosen = Chosen<String>()
        #expect(chosen.shown(over: "plan") == "plan")
        #expect(!chosen.isUnsettled)
    }

    @Test func aChoiceShowsAtOnceAndIsUnsettledUntilAnswered() {
        var chosen = Chosen<String>()
        let ticket = chosen.ask("plan")
        #expect(chosen.shown(over: "") == "plan")
        #expect(chosen.isUnsettled)
        let took = chosen.answered(ticket)
        #expect(took)
        #expect(!chosen.isUnsettled)
        // Agreed or refused, what the server has is what shows.
        #expect(chosen.shown(over: "") == "")
        #expect(chosen.shown(over: "plan") == "plan")
    }

    @Test func onlyTheLastChoiceIsAnsweredFor() {
        var chosen = Chosen<String>()
        let first = chosen.ask("plan")
        let second = chosen.ask("acceptEdits")
        // The answer to a choice already replaced says nothing.
        let stale = chosen.answered(first)
        #expect(!stale)
        #expect(chosen.shown(over: "") == "acceptEdits")
        #expect(chosen.isUnsettled)
        let took = chosen.answered(second)
        #expect(took)
        #expect(!chosen.isUnsettled)
    }
}
