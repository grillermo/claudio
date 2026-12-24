import Foundation
import Testing
import ClaudioCore

/// S8: what `settings.updated` carries (internal/model Event).
@Test func settingsEventsDecode() throws {
    let agents = try JSON.decoder.decode(ServerEvent.self, from: Data("""
    {"type":"settings.updated","agent_settings":{"max_agents":6,"effective":6,"source":"setting"}}
    """.utf8))
    #expect(agents.agentSettings?.maxAgents == 6)
    let models = try JSON.decoder.decode(ServerEvent.self, from: Data("""
    {"type":"settings.updated","settings":{"plan_model":"opus"}}
    """.utf8))
    #expect(models.settings?.planModel == "opus")
}

/// E7: B opened the limit at 4 and A set 6. B sees 6 and can save 4 again.
@Test func theAgentLimitFollowsTheServerUntilItIsMoved() {
    let four = AgentSettings(maxAgents: 4, effective: 4, source: "setting")
    let six = AgentSettings(maxAgents: 6, effective: 6, source: "setting")
    #expect(AgentSettingsEdit.following(4, from: four, to: six) == 6)
    #expect(AgentSettingsEdit.following(8, from: four, to: six) == 8)
    #expect(AgentSettingsEdit.canSave(six, value: 4, saving: false))
}

@Test func untouchedModelFieldsFollowTheServer() {
    var original = ModelSettings()
    original.planModel = "opus"
    var edited = original
    edited.executeModel = "haiku"
    var saved = original
    saved.planModel = "sonnet"
    saved.executeModel = "opus"
    let form = ModelSettingsEdit.following(edited, from: original, to: saved)
    #expect(form.planModel == "sonnet")
    #expect(form.executeModel == "haiku")
}
