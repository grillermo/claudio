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

@Test func explainerModelFieldsFollowTheServerUntilEdited() {
    var original = ModelSettings()
    original.agyExplainerModel = "gemini-pro"
    var edited = original
    edited.agyExplainerEffort = "low"
    var saved = original
    saved.agyExplainerModel = "gemini-flash"
    saved.agyExplainerEffort = "high"
    let form = ModelSettingsEdit.following(edited, from: original, to: saved)
    #expect(form.agyExplainerModel == "gemini-flash")
    #expect(form.agyExplainerEffort == "low")
}

/// The value went 3, 5 (missed, then fetched), 3: the last event must still be a change.
@Test func aFetchedSettingIsRememberedSoAReturnToAnOldValueShows() {
    var setting = SavedSetting<Int>()
    setting.received(3)
    let fetch = setting.beginFetch()
    setting.fetched(5, fetch: fetch)
    #expect(setting.value == 5)
    setting.received(3)
    #expect(setting.value == 3)
}

@Test func aSlowSettingFetchDoesNotUndoANewerEventOrSave() {
    var setting = SavedSetting<Int>()
    let first = setting.beginFetch()
    setting.received(4)
    setting.fetched(3, fetch: first)
    #expect(setting.value == 4)

    let second = setting.beginFetch()
    setting.saved(6, eventsAtStart: setting.events)
    setting.fetched(4, fetch: second)
    #expect(setting.value == 6)
}

/// Which is newer cannot be known, so the event's value stays and the screen fetches again.
@Test func aSaveOvertakenByAnEventIsNotRecorded() {
    var setting = SavedSetting<Int>()
    let start = setting.events
    setting.received(5)
    setting.saved(6, eventsAtStart: start)
    #expect(setting.value == 5)
    #expect(setting.events != start)
    let again = setting.beginFetch()
    setting.fetched(6, fetch: again)
    #expect(setting.value == 6)
}

@Test func aPushHadToWaitOnlyAfterThreeSeconds() {
    #expect(!PushDestination.hadToWait(.seconds(2)))
    #expect(!PushDestination.hadToWait(.seconds(3)))
    #expect(PushDestination.hadToWait(.seconds(4)))
}
