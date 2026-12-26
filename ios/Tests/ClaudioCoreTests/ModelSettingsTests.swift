import Foundation
import Testing
import ClaudioCore

@Test func modelSettingsDecodeTheServerJSON() throws {
    let json = """
    {"plan_model":"opus","plan_effort":"high","execute_model":"sonnet","execute_effort":"",
     "agy_plan_model":"gemini-pro","agy_plan_effort":"max","agy_execute_model":"gemini-flash",
     "agy_execute_effort":"low","agy_task_model":"gemini-default"}
    """
    let s = try JSON.decoder.decode(ModelSettings.self, from: Data(json.utf8))
    #expect(s.planModel == "opus")
    #expect(s.planEffort == "high")
    #expect(s.executeModel == "sonnet")
    #expect(s.executeEffort == "")
    #expect(s.agyPlanModel == "gemini-pro")
    #expect(s.agyPlanEffort == "max")
    #expect(s.agyExecuteModel == "gemini-flash")
    #expect(s.agyExecuteEffort == "low")
    #expect(s.agyTaskModel == "gemini-default")
}

@Test func modelSettingsTreatMissingKeysAsUnset() throws {
    let s = try JSON.decoder.decode(ModelSettings.self, from: Data(#"{"plan_model":"opus","extra":1}"#.utf8))
    var want = ModelSettings()
    want.planModel = "opus"
    #expect(s == want)
}

@Test func explainerModelSettingsRoundTrip() throws {
    let json = #"{"plan_model":"opus","agy_explainer_model":"gemini-pro","agy_explainer_effort":"high"}"#
    let s = try JSON.decoder.decode(ModelSettings.self, from: Data(json.utf8))
    #expect(s.agyExplainerModel == "gemini-pro")
    #expect(s.agyExplainerEffort == "high")

    let encoded = try JSON.encoder.encode(s)
    #expect(try JSON.decoder.decode(ModelSettings.self, from: encoded) == s)
    let body = try #require(JSONSerialization.jsonObject(with: encoded) as? [String: String])
    #expect(body["agy_explainer_model"] == "gemini-pro")
    #expect(body["agy_explainer_effort"] == "high")
    #expect(body["supports_explainer"] == nil)
}

/// An unset key is still sent ("") by a server that knows it; an older server leaves it out.
@Test func explainerSupportIsReadFromTheServersKeys() throws {
    let new = try JSON.decoder.decode(ModelSettings.self, from: Data(#"{"agy_explainer_model":"","agy_explainer_effort":""}"#.utf8))
    #expect(new.supportsExplainer)
    let old = try JSON.decoder.decode(ModelSettings.self, from: Data(#"{"plan_model":"opus","agy_task_model":""}"#.utf8))
    #expect(!old.supportsExplainer)
    #expect(old.agyExplainerModel == "" && old.agyExplainerEffort == "")
}

@Test func explainerEditsSendOnlyTheirChangedKeys() throws {
    var old = ModelSettings()
    old.agyExplainerModel = "gemini-pro"
    old.agyExplainerEffort = "high"
    var new = old
    new.agyExplainerModel = " gemini-flash "
    let model = try ModelSettingsEdit.update(from: old, to: new).get()
    let body = try #require(JSONSerialization.jsonObject(with: JSON.encoder.encode(model)) as? [String: String])
    #expect(body == ["agy_explainer_model": "gemini-flash"])

    new = old
    new.agyExplainerEffort = ""
    let effort = try ModelSettingsEdit.update(from: old, to: new).get()
    #expect(effort.agyExplainerModel == nil && effort.agyExplainerEffort == "")

    new.agyExplainerEffort = "extreme"
    #expect(ModelSettingsEdit.update(from: old, to: new) == .failure(.invalidEffort(field: "Explain agy effort", value: "extreme")))
}

@Test func unchangedSettingsGiveAnEmptyUpdate() throws {
    var s = ModelSettings()
    s.planModel = "opus"
    s.agyPlanEffort = "high"
    let u = try ModelSettingsEdit.update(from: s, to: s).get()
    #expect(u.isEmpty)
    #expect(String(data: try JSON.encoder.encode(u), encoding: .utf8) == "{}")
}

@Test func updateSendsOnlyChangedKeysWithServerNames() throws {
    var old = ModelSettings()
    old.planModel = "opus"
    old.executeModel = "sonnet"
    old.agyTaskModel = "gemini"
    var new = old
    new.planModel = "  opus-4  "
    new.agyExecuteEffort = "medium"
    new.agyTaskModel = ""
    let u = try ModelSettingsEdit.update(from: old, to: new).get()
    var want = ModelSettingsUpdate()
    want.planModel = "opus-4"
    want.agyExecuteEffort = "medium"
    want.agyTaskModel = ""
    #expect(u == want)

    let body = try #require(JSONSerialization.jsonObject(with: JSON.encoder.encode(u)) as? [String: String])
    #expect(body == ["plan_model": "opus-4", "agy_execute_effort": "medium", "agy_task_model": ""])
}

@Test func whitespaceOnlyModelEditIsNoChange() throws {
    var old = ModelSettings()
    old.executeModel = "sonnet"
    var new = old
    new.executeModel = " sonnet\n"
    #expect(try ModelSettingsEdit.update(from: old, to: new).get().isEmpty)
}

@Test func invalidEffortIsRejected() {
    var new = ModelSettings()
    new.agyPlanEffort = "extreme"
    #expect(ModelSettingsEdit.update(from: ModelSettings(), to: new) == .failure(.invalidEffort(field: "Plan agy effort", value: "extreme")))
}

@Test func everyServerEffortIsAccepted() throws {
    for level in ModelEffort.all {
        var new = ModelSettings()
        new.planEffort = level
        new.executeEffort = level
        new.agyPlanEffort = level
        new.agyExecuteEffort = level
        let u = try ModelSettingsEdit.update(from: ModelSettings(), to: new).get()
        #expect(u.planEffort == (level.isEmpty ? nil : level))
    }
    #expect(ModelEffort.label("") == "Default")
    #expect(ModelEffort.label("xhigh") == "xhigh")
}

@Test func missingEndpointStatuses() {
    #expect(ModelSettingsEdit.isMissingEndpoint(statusCode: 404))
    #expect(ModelSettingsEdit.isMissingEndpoint(statusCode: 405))
    #expect(!ModelSettingsEdit.isMissingEndpoint(statusCode: 500))
    #expect(!ModelSettingsEdit.isMissingEndpoint(statusCode: 422))
}

@Test func availableModelsDecodeFullServerJSON() throws {
    let json = """
    {
      "claude": ["fable", "opus", "sonnet"],
      "agy": ["gemini-4-neon-high", "claude-sonnet-5-5-high"],
      "efforts": {
        "claude": ["low", "medium", "high", "xhigh", "max"],
        "agy": ["none", "low", "medium", "high", "xhigh", "max"]
      },
      "sources": {
        "claude": "claude --help aliases + fallback aliases",
        "agy": "agy models"
      },
      "fetched_at": "2026-12-22T17:42:44Z",
      "model_warning": {
        "agent": "agy",
        "model": "gemini-3-pro",
        "fallback": "gemini-4-neon-low",
        "task_id": 8,
        "message": "agy does not offer model \\"gemini-3-pro\\". Task #8 launched with gemini-4-neon-low instead.",
        "at": "2026-12-22T17:45:00Z"
      }
    }
    """
    let a = try JSON.decoder.decode(AvailableModels.self, from: Data(json.utf8))
    #expect(a.claude == ["fable", "opus", "sonnet"])
    #expect(a.agy == ["gemini-4-neon-high", "claude-sonnet-5-5-high"])
    #expect(a.efforts.claude == ["low", "medium", "high", "xhigh", "max"])
    #expect(a.efforts.agy == ["none", "low", "medium", "high", "xhigh", "max"])
    #expect(a.sources == ["claude": "claude --help aliases + fallback aliases", "agy": "agy models"])
    #expect(a.fetchedAt != nil)
    let w = try #require(a.modelWarning)
    #expect(w.agent == "agy")
    #expect(w.model == "gemini-3-pro")
    #expect(w.fallback == "gemini-4-neon-low")
    #expect(w.taskId == 8)
    #expect(a.warningText == #"agy does not offer model "gemini-3-pro". Task #8 launched with gemini-4-neon-low instead."#)
}

@Test func availableModelsDecodeEmptyAndNullFields() throws {
    let json = """
    {"claude":[],"agy":[],"efforts":{"claude":[],"agy":[]},"fetched_at":null,"model_warning":null}
    """
    let a = try JSON.decoder.decode(AvailableModels.self, from: Data(json.utf8))
    #expect(a == AvailableModels())
    #expect(a.warningText == nil)
}

@Test func modelPickerOptionsIncludeDefaultAndStaleValue() {
    let opts = ModelPicker.modelOptions(available: ["opus", "sonnet", "opus"], current: "")
    #expect(opts == [
        ModelPickerOption(value: "", label: "Default (runner)"),
        ModelPickerOption(value: "opus", label: "opus"),
        ModelPickerOption(value: "sonnet", label: "sonnet"),
    ])

    let withStale = ModelPicker.modelOptions(available: ["opus", "sonnet"], current: "claude-old-1")
    #expect(withStale == [
        ModelPickerOption(value: "", label: "Default (runner)"),
        ModelPickerOption(value: "opus", label: "opus"),
        ModelPickerOption(value: "sonnet", label: "sonnet"),
        ModelPickerOption(value: "claude-old-1", label: "claude-old-1 (no longer available)", isStale: true),
    ])
}

@Test func availableModelsDecodeClaudeLabelsAndPickerUsesThem() throws {
    let json = """
    {
      "claude": ["default", "claude-opus-5-6", "claude-haiku-4-5-20251001"],
      "claude_labels": {
        "default": "Default (recommended)",
        "claude-opus-5-6": "Opus 5.6"
      },
      "agy": [],
      "efforts": {"claude": ["low", "medium"], "agy": []},
      "sources": {"claude": "claude model-catalog"},
      "fetched_at": "2026-12-25T15:00:00Z",
      "model_warning": null
    }
    """
    let a = try JSON.decoder.decode(AvailableModels.self, from: Data(json.utf8))
    #expect(a.claudeLabels == [
        "default": "Default (recommended)",
        "claude-opus-5-6": "Opus 5.6",
    ])

    let opts = ModelPicker.modelOptions(
        available: a.claude,
        labels: a.claudeLabels,
        current: "opusplan"
    )
    #expect(opts == [
        ModelPickerOption(value: "", label: "Default (runner)"),
        ModelPickerOption(value: "default", label: "Default (recommended)"),
        ModelPickerOption(value: "claude-opus-5-6", label: "Opus 5.6"),
        ModelPickerOption(value: "claude-haiku-4-5-20251001", label: "claude-haiku-4-5-20251001"),
        ModelPickerOption(value: "opusplan", label: "opusplan (no longer available)", isStale: true),
    ])
}

@Test func effortPickerOptionsUseAgentListAndFallback() {
    let claudeOpts = ModelPicker.effortOptions(available: ["low", "high"], current: "high")
    #expect(claudeOpts == [
        ModelPickerOption(value: "", label: "Default"),
        ModelPickerOption(value: "low", label: "low"),
        ModelPickerOption(value: "high", label: "high"),
    ])

    let fallbackOpts = ModelPicker.effortOptions(available: [], current: "weird")
    #expect(fallbackOpts.first == ModelPickerOption(value: "", label: "Default"))
    #expect(fallbackOpts.contains(ModelPickerOption(value: "xhigh", label: "xhigh")))
    #expect(fallbackOpts.last == ModelPickerOption(value: "weird", label: "weird (no longer available)", isStale: true))
}

@Test func modelWarningDisplayTextFallsBackWhenMessageIsBlank() {
    let w = ModelWarning(
        agent: "agy",
        model: "gemini-3-pro",
        fallback: "",
        taskId: 12,
        message: "   ",
        at: Date(timeIntervalSince1970: 0)
    )
    #expect(w.displayText == #"agy rejected model "gemini-3-pro". Task #12 launched with the agent's default instead; pick another model in Settings."#)
}
