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
